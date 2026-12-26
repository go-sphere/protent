package service

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/address"
	"github.com/go-sphere/protent/examples/shop/internal/db/coupon"
	"github.com/go-sphere/protent/examples/shop/internal/db/order"
	"github.com/go-sphere/protent/examples/shop/internal/db/orderitem"
	"github.com/go-sphere/protent/examples/shop/internal/db/payment"
	"github.com/go-sphere/protent/examples/shop/internal/db/product"
	"github.com/go-sphere/protent/examples/shop/internal/db/sku"
	"github.com/go-sphere/protent/examples/shop/internal/db/usercoupon"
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
// nothing.
func (s *Service) PlaceOrder(ctx context.Context, req *shopv1.PlaceOrderRequest) (*shopdb.Order, error) {
	if len(req.Lines) == 0 {
		return nil, ErrNoLines
	}
	quantities := make(map[int64]int64) // the sum may not fit into the type of a line
	for _, l := range req.Lines {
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
	// Always in the same order, so that two orders cannot block each other. Other
	// changes of the same rows still can, hence Retry.
	ids := slices.Sorted(maps.Keys(quantities))

	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Order, error) {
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
		productIDs := make([]int64, len(skus))
		for i, v := range skus {
			productIDs[i] = v.ProductId
		}
		products, err := tx.Product.GetMany(ctx, productIDs...)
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
		placed, err := tx.Order.Create().SetOrder(o).Save(ctx)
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
		return placed, logStock(ctx, tx, placed, shopdb.StockReason_STOCK_REASON_ORDER, -1)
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

func logStock(ctx context.Context, tx *db.Client, o *shopdb.Order, reason shopdb.StockReason, sign int32) error {
	logs := make([]*db.StockLogCreate, len(o.Items))
	for i, item := range o.Items {
		logs[i] = tx.StockLog.Create().
			SetSkuId(item.SkuId).
			SetDelta(sign * int32(item.Quantity)).
			SetReason(reason).
			SetOrderId(o.Id)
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
		if err == nil && n == 0 {
			return ErrOrderNotPending
		}
		return err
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
		o.Items, err = tx.OrderItem.Query().Where(orderitem.OrderIdEQ(id)).Order(orderitem.BySkuId()).All(ctx)
		if err != nil {
			return err
		}
		for _, item := range o.Items {
			if err := tx.Sku.UpdateOneID(item.SkuId).AddStock(int64(item.Quantity)).Exec(ctx); err != nil {
				return err
			}
		}
		if err := tx.UserCoupon.Update().Where(usercoupon.OrderIdEQ(id)).ClearOrderId().Exec(ctx); err != nil {
			return err
		}
		return logStock(ctx, tx, o, shopdb.StockReason_STOCK_REASON_CANCEL, 1)
	}, protent.Retry(3))
}

// OrderDetail returns an order with everything around it. The caller clears
// the sensitive fields, with protent.RedactDeep, before it leaves the service.
func (s *Service) OrderDetail(ctx context.Context, orderNo string) (*shopv1.OrderDetail, error) {
	o, err := s.db.Order.Query().Where(order.OrderNoEQ(orderNo)).Only(ctx)
	if err != nil {
		return nil, err
	}
	if o.Items, err = s.db.OrderItem.Query().Where(orderitem.OrderIdEQ(o.Id)).Order(orderitem.ById()).All(ctx); err != nil {
		return nil, err
	}
	u, err := s.db.User.Get(ctx, o.UserId)
	if err != nil {
		return nil, err
	}
	payments, err := s.db.Payment.Query().Where(payment.OrderIdEQ(o.Id)).Order(payment.ById()).All(ctx)
	if err != nil {
		return nil, err
	}
	return &shopv1.OrderDetail{Order: o, User: u, Payments: payments}, nil
}
