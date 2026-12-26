package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/address"
	"github.com/go-sphere/protent/examples/shop/internal/db/cartitem"
	"github.com/go-sphere/protent/examples/shop/internal/db/coupon"
	"github.com/go-sphere/protent/examples/shop/internal/db/order"
	"github.com/go-sphere/protent/examples/shop/internal/db/orderitem"
	"github.com/go-sphere/protent/examples/shop/internal/db/payment"
	"github.com/go-sphere/protent/examples/shop/internal/db/product"
	"github.com/go-sphere/protent/examples/shop/internal/db/refund"
	"github.com/go-sphere/protent/examples/shop/internal/db/refunditem"
	"github.com/go-sphere/protent/examples/shop/internal/db/shipment"
	"github.com/go-sphere/protent/examples/shop/internal/db/sku"
	"github.com/go-sphere/protent/examples/shop/internal/db/usercoupon"
	"github.com/go-sphere/protent/examples/shop/internal/id"
)

// ClaimCoupon gives a coupon to a user, as long as the quota lasts.
func (s *Service) ClaimCoupon(ctx context.Context, userID int64, code string) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		now := time.Now()
		c, err := tx.Coupon.Query().Where(coupon.CodeEQ(code), coupon.StartsAtLTE(now), coupon.EndsAtGT(now)).Only(ctx)
		if err != nil {
			return couponError(err)
		}
		// The condition compares two columns, so it is written by hand.
		n, err := tx.Coupon.Update().Where(coupon.IdEQ(c.Id), belowQuota).AddClaimed(1).Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrCouponInvalid
		}
		return couponError(tx.UserCoupon.Create().SetUserId(userID).SetCouponId(c.Id).Exec(ctx))
	})
}

func couponError(err error) error {
	if protent.IsNotFound(err) || protent.IsConstraintError(err) {
		return ErrCouponInvalid
	}
	return err
}

// PlaceOrder takes the goods from the stock and creates the order, or does
// nothing. With an idempotency key, a repeated request returns the order of the first.
func (s *Service) PlaceOrder(ctx context.Context, req *shopv1.PlaceOrderRequest) (*shopdb.Order, error) {
	if req.IdempotencyKey == "" {
		return s.placeOrder(ctx, req, nil)
	}
	content, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(content)
	key := &shopdb.IdempotencyKey{Id: fmt.Sprintf("%d:%s", req.UserId, req.IdempotencyKey), RequestHash: hash[:]}
	o, err := s.placeOrder(ctx, req, key)
	if err == nil {
		return o, nil
	}
	// The key is taken if the first request succeeded. This one may have failed before
	// it came to that, because the cart is empty now.
	first, ferr := s.db.IdempotencyKey.Get(ctx, key.Id)
	switch {
	case protent.IsNotFound(ferr):
		return nil, err
	case ferr != nil:
		return nil, ferr
	case !bytes.Equal(first.RequestHash, key.RequestHash):
		return nil, ErrKeyReused
	}
	o, err = s.db.Order.Get(ctx, first.OrderId)
	if err != nil {
		return nil, err
	}
	return o, s.loadItems(ctx, o)
}

// quantitiesOf returns how many of each SKU the lines have.
func quantitiesOf(lines []*shopv1.PlaceOrderRequest_Line) (map[int64]int64, error) {
	if len(lines) == 0 {
		return nil, ErrNoLines
	}
	quantities := make(map[int64]int64) // the sum may not fit into the type of a line
	for _, l := range lines {
		if l.Quantity == 0 {
			return nil, ErrNoLines
		}
		quantities[l.SkuId] += int64(l.Quantity)
	}
	for _, n := range quantities {
		if n > math.MaxInt32 { // the type of a log entry
			return nil, ErrOutOfStock
		}
	}
	return quantities, nil
}

// emptyCart takes everything out of the cart. If two requests order the same cart, the
// second one finds less than it read, and fails.
func emptyCart(ctx context.Context, tx *db.Client, userID int64) ([]*shopv1.PlaceOrderRequest_Line, error) {
	items, err := tx.CartItem.Query().Where(cartitem.UserIdEQ(userID)).All(ctx)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	ids := make([]int64, len(items))
	lines := make([]*shopv1.PlaceOrderRequest_Line, len(items))
	for i, item := range items {
		ids[i] = item.Id
		lines[i] = &shopv1.PlaceOrderRequest_Line{SkuId: item.SkuId, Quantity: item.Quantity}
	}
	n, err := tx.CartItem.Delete().Where(cartitem.IdIn(ids...)).Exec(ctx)
	if err == nil && n != len(items) {
		return nil, ErrChangedElsewhere
	}
	return lines, err
}

func (s *Service) placeOrder(ctx context.Context, req *shopv1.PlaceOrderRequest, key *shopdb.IdempotencyKey) (*shopdb.Order, error) {
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Order, error) {
		orderID := id.Next()
		if key != nil {
			// First, so that a request that comes at the same time waits here.
			if err := tx.IdempotencyKey.Create().SetIdempotencyKey(key).SetOrderId(orderID).Exec(ctx); err != nil {
				return nil, err
			}
		}
		lines := req.Lines
		if len(lines) == 0 {
			var err error
			if lines, err = emptyCart(ctx, tx, req.UserId); err != nil {
				return nil, err
			}
		}
		quantities, err := quantitiesOf(lines)
		if err != nil {
			return nil, err
		}
		// Always in the same order, so that two orders cannot block each other. Other
		// changes of the same rows still can, hence Retry.
		ids := slices.Sorted(maps.Keys(quantities))

		shipTo, err := tx.Address.Query().Where(address.IdEQ(req.AddressId), address.UserIdEQ(req.UserId)).Only(ctx)
		if err != nil {
			return nil, err
		}
		skus, err := tx.Sku.Query().
			Where(
				sku.IdIn(ids...),
				sku.EnabledEQ(true),
				sku.HasProductIdWith(product.StatusEQ(shopdb.ProductStatus_PRODUCT_STATUS_ON_SALE), product.DeletedAtIsNil()),
			).
			Order(sku.ById()).
			All(ctx)
		if err != nil {
			return nil, err
		}
		if len(skus) != len(ids) {
			return nil, ErrNotOnSale
		}
		products, err := tx.Sku.LoadProductId(ctx, skus...)
		if err != nil {
			return nil, err
		}

		o := &shopdb.Order{UserId: req.UserId, ShipTo: shipTo, Remark: req.Remark}
		var items []*db.OrderItemCreate
		for _, v := range skus {
			n := quantities[v.Id]
			// The database compares and subtracts in one step, so there is no
			// need for a lock.
			taken, err := tx.Sku.Update().Where(sku.IdEQ(v.Id), sku.StockGTE(n)).AddStock(-n).Save(ctx)
			if err != nil {
				return nil, err
			}
			if taken == 0 {
				return nil, fmt.Errorf("%w: %s", ErrOutOfStock, v.Code)
			}
			o.GoodsAmount += v.Price * n
			items = append(items, tx.OrderItem.Create().
				SetProductId(v.ProductId).
				SetSkuId(v.Id).
				SetTitle(products[v.ProductId].Title).
				SetSpecs(v.Specs).
				SetPrice(v.Price).
				SetQuantity(uint32(n)))
		}
		claim, err := useCoupon(ctx, tx, req.CouponCode, o)
		if err != nil {
			return nil, err
		}
		o.TotalAmount = o.GoodsAmount - o.Discount
		placed, err := tx.Order.Create().SetOrder(o).SetId(orderID).Save(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			item.SetOrderId(placed.Id)
		}
		if placed.Items, err = tx.OrderItem.CreateBulk(items...).Save(ctx); err != nil {
			return nil, err
		}
		if claim != nil {
			// Another order may have used it since it was read.
			err := tx.UserCoupon.UpdateOneID(claim.Id).Where(usercoupon.OrderIdIsNil()).SetOrderId(placed.Id).Exec(ctx)
			if err != nil {
				return nil, couponError(err)
			}
		}
		return placed, logStock(ctx, tx, placed.Id, placed.Items, shopdb.StockReason_STOCK_REASON_ORDER, -1)
	}, protent.Retry(3))
}

// useCoupon sets the discount of an order, and returns what the user claimed.
func useCoupon(ctx context.Context, tx *db.Client, code string, o *shopdb.Order) (*shopdb.UserCoupon, error) {
	if code == "" {
		return nil, nil
	}
	now := time.Now()
	c, err := tx.Coupon.Query().
		Where(coupon.CodeEQ(code), coupon.StartsAtLTE(now), coupon.EndsAtGT(now), coupon.MinAmountLTE(o.GoodsAmount)).
		Only(ctx)
	if err != nil {
		return nil, couponError(err)
	}
	claim, err := tx.UserCoupon.Query().
		Where(usercoupon.UserIdEQ(o.UserId), usercoupon.CouponIdEQ(c.Id), usercoupon.OrderIdIsNil()).
		Only(ctx)
	if err != nil {
		return nil, couponError(err)
	}
	o.CouponId = &c.Id
	o.Discount = min(c.Value, o.GoodsAmount)
	if c.Kind == shopdb.CouponKind_COUPON_KIND_PERCENT {
		o.Discount = o.GoodsAmount * c.Value / 100
	}
	return claim, nil
}

func logStock(ctx context.Context, tx *db.Client, orderID int64, items []*shopdb.OrderItem, reason shopdb.StockReason, sign int32) error {
	logs := make([]*db.StockLogCreate, len(items))
	for i, item := range items {
		logs[i] = tx.StockLog.Create().
			SetSkuId(item.SkuId).
			SetDelta(sign * int32(item.Quantity)).
			SetReason(reason).
			SetOrderId(orderID)
	}
	return tx.StockLog.CreateBulk(logs...).Exec(ctx)
}

// Pay handles the notification of a payment provider. Providers repeat them:
// the unique index on provider and trade_no makes the second one do nothing.
func (s *Service) Pay(ctx context.Context, orderNo string, p *shopdb.Payment) error {
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		o, err := tx.Order.Query().Where(order.OrderNoEQ(orderNo)).Only(ctx)
		if err != nil {
			return err
		}
		if err := tx.Payment.Create().SetPayment(p).SetOrderId(o.Id).Exec(ctx); err != nil {
			return err
		}
		n, err := tx.Order.Update().
			Where(order.IdEQ(o.Id), order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_PENDING), order.TotalAmountEQ(p.Amount)).
			SetStatus(shopdb.OrderStatus_ORDER_STATUS_PAID).
			SetPaidAt(timestamppb.Now()).
			Save(ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrOrderNotPending
		}
		return publish(ctx, tx, &shopv1.OrderEvent{UserId: o.UserId, OrderNo: o.OrderNo, Status: shopdb.OrderStatus_ORDER_STATUS_PAID})
	}, protent.Retry(3))
	if !protent.IsConstraintError(err) {
		return err
	}
	// It is only a repetition if it is the same payment of the same order.
	repeated, qerr := s.db.Payment.Query().
		Where(
			payment.ProviderEQ(p.Provider),
			payment.TradeNoEQ(p.TradeNo),
			payment.AmountEQ(p.Amount),
			payment.HasOrderIdWith(order.OrderNoEQ(orderNo)),
		).
		Exist(ctx)
	if repeated {
		return nil
	}
	return cmp.Or(qerr, err)
}

// CancelExpired cancels up to limit orders that were not paid in time, and
// returns how many. Each has a transaction of its own.
func (s *Service) CancelExpired(ctx context.Context, before time.Time, limit int) (int, error) {
	expired, err := s.db.Order.Query().
		Where(order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_PENDING), order.CreatedAtLT(before.UnixMilli())).
		Order(order.ByCreatedAt(), order.ById()).
		Limit(limit).
		IDs(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range expired {
		switch err := s.Cancel(ctx, id); {
		case err == nil:
			n++
		case protent.IsNotFound(err): // paid in the meantime
		default:
			return n, err
		}
	}
	return n, nil
}

// Cancel cancels a pending order, and returns the goods and the coupon.
func (s *Service) Cancel(ctx context.Context, id int64) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		o, err := tx.Order.UpdateOneID(id).
			Where(order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_PENDING)).
			SetStatus(shopdb.OrderStatus_ORDER_STATUS_CANCELLED).
			SetClosedAt(timestamppb.Now()).
			Save(ctx)
		if err != nil {
			return err
		}
		o.Items, err = tx.OrderItem.Query().Where(orderitem.OrderIdEQ(id)).All(ctx)
		if err != nil {
			return err
		}
		if err := restock(ctx, tx, id, o.Items, shopdb.StockReason_STOCK_REASON_CANCEL); err != nil {
			return err
		}
		if err := tx.UserCoupon.Update().Where(usercoupon.OrderIdEQ(id)).ClearOrderId().Exec(ctx); err != nil {
			return err
		}
		return publish(ctx, tx, &shopv1.OrderEvent{UserId: o.UserId, OrderNo: o.OrderNo, Status: o.Status})
	}, protent.Retry(3))
}

// CancelOrder is Cancel for the user of the order.
func (s *Service) CancelOrder(ctx context.Context, userID int64, orderNo string) error {
	id, err := s.db.Order.Query().Where(order.OrderNoEQ(orderNo), order.UserIdEQ(userID)).OnlyID(ctx)
	if err != nil {
		return err
	}
	err = s.Cancel(ctx, id)
	if protent.IsNotFound(err) {
		return ErrOrderNotPending
	}
	return err
}

// restock puts goods of an order back, in the order of the SKUs as everywhere.
func restock(ctx context.Context, tx *db.Client, orderID int64, items []*shopdb.OrderItem, reason shopdb.StockReason) error {
	slices.SortFunc(items, func(a, b *shopdb.OrderItem) int { return cmp.Compare(a.SkuId, b.SkuId) })
	for _, item := range items {
		if err := tx.Sku.UpdateOneID(item.SkuId).AddStock(int64(item.Quantity)).Exec(ctx); err != nil {
			return err
		}
	}
	return logStock(ctx, tx, orderID, items, reason, 1)
}

// ListOrders returns the orders of a user, the newest first. A page starts after the
// last order of the one before, so the database reads only what it returns, and new
// orders do not move the pages.
func (s *Service) ListOrders(ctx context.Context, req *shopv1.ListOrdersRequest) (*shopv1.ListOrdersResponse, error) {
	size := int(req.PageSize)
	if size <= 0 || size > 100 {
		size = 20
	}
	q := s.db.Order.Query().
		Where(order.UserIdEQ(req.UserId)).
		Order(protent.Desc(order.FieldCreatedAt, order.FieldId)).
		Limit(size + 1)
	if req.Status != shopdb.OrderStatus_ORDER_STATUS_UNSPECIFIED {
		q.Where(order.StatusEQ(req.Status))
	}
	if req.PageToken != "" {
		var at, id int64
		if _, err := fmt.Sscanf(req.PageToken, "%d.%d", &at, &id); err != nil {
			return nil, ErrPageToken
		}
		q.Where(order.Or(order.CreatedAtLT(at), order.And(order.CreatedAtEQ(at), order.IdLT(id))))
	}
	orders, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	res := &shopv1.ListOrdersResponse{Orders: orders}
	if len(orders) > size {
		last := orders[size-1]
		res.Orders, res.NextPageToken = orders[:size], fmt.Sprintf("%d.%d", last.CreatedAt, last.Id)
	}
	return res, s.loadItems(ctx, res.Orders...)
}

func (s *Service) loadItems(ctx context.Context, orders ...*shopdb.Order) error {
	items, err := s.db.Order.LoadOrderItemByOrderId(ctx, orders, func(q *db.OrderItemQuery) { q.Order(orderitem.ById()) })
	for _, o := range orders {
		o.Items = items[o.Id]
	}
	return err
}

// OrderDetail returns an order with everything around it. The caller clears
// the sensitive fields, with protent.RedactDeep, before it leaves the service.
func (s *Service) OrderDetail(ctx context.Context, orderNo string) (*shopv1.OrderDetail, error) {
	o, err := s.db.Order.Query().Where(order.OrderNoEQ(orderNo)).Only(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.loadItems(ctx, o); err != nil {
		return nil, err
	}
	detail := &shopv1.OrderDetail{Order: o}
	if detail.User, err = s.db.User.Get(ctx, o.UserId); err != nil {
		return nil, err
	}
	if detail.Payments, err = s.db.Payment.Query().Where(payment.OrderIdEQ(o.Id)).Order(payment.ById()).All(ctx); err != nil {
		return nil, err
	}
	detail.Shipment, err = s.db.Shipment.Query().Where(shipment.OrderIdEQ(o.Id)).Only(ctx)
	if err != nil && !protent.IsNotFound(err) {
		return nil, err
	}
	if detail.Refunds, err = s.db.Refund.Query().Where(refund.OrderIdEQ(o.Id)).Order(refund.ById()).All(ctx); err != nil {
		return nil, err
	}
	lines, err := s.db.Refund.LoadRefundItemByRefundId(ctx, detail.Refunds, func(q *db.RefundItemQuery) { q.Order(refunditem.ById()) })
	for _, r := range detail.Refunds {
		r.Items = lines[r.Id]
	}
	return detail, err
}
