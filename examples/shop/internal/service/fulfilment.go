package service

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/order"
	"github.com/go-sphere/protent/examples/shop/internal/db/orderitem"
	"github.com/go-sphere/protent/examples/shop/internal/db/predicate"
	"github.com/go-sphere/protent/examples/shop/internal/db/refund"
	"github.com/go-sphere/protent/examples/shop/internal/db/refunditem"
	"github.com/go-sphere/protent/examples/shop/internal/db/shipment"
)

// Every change here starts with an update of the order, which locks it: changes of one
// order wait for each other. The ID is read before the transaction, whose snapshot must
// not be older than the lock.

var openRefund = order.HasRefundByOrderIdWith(refund.StatusEQ(shopdb.RefundStatus_REFUND_STATUS_REQUESTED))

// moveOrder gives an order a new status if the predicates match, and tells the user.
func moveOrder(ctx context.Context, tx *db.Client, id int64, to shopdb.OrderStatus, where ...predicate.Order) (*shopdb.Order, error) {
	update := tx.Order.UpdateOneID(id).Where(where...).SetStatus(to)
	if to == shopdb.OrderStatus_ORDER_STATUS_COMPLETED {
		update.SetClosedAt(timestamppb.Now())
	}
	o, err := update.Save(ctx)
	if protent.IsNotFound(err) {
		return nil, ErrOrderStatus
	}
	if err != nil {
		return nil, err
	}
	return o, publish(ctx, tx, &shopv1.OrderEvent{UserId: o.UserId, OrderNo: o.OrderNo, Status: to})
}

// Ship records the parcel of a paid order. An open refund comes first.
func (s *Service) Ship(ctx context.Context, actor int64, req *shopv1.ShipRequest) (*shopdb.Shipment, error) {
	id, err := s.db.Order.Query().Where(order.OrderNoEQ(req.OrderNo)).OnlyID(ctx)
	if err != nil {
		return nil, err
	}
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Shipment, error) {
		_, err := moveOrder(ctx, tx, id, shopdb.OrderStatus_ORDER_STATUS_SHIPPED,
			order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_PAID), order.Not(openRefund))
		if err != nil {
			return nil, err
		}
		parcel, err := tx.Shipment.Create().SetOrderId(id).SetCarrier(req.Carrier).SetTrackingNo(req.TrackingNo).Save(ctx)
		if err != nil {
			return nil, err
		}
		return parcel, audit(ctx, tx, &actor, "order.ship", map[string]any{"order_no": req.OrderNo, "tracking_no": req.TrackingNo})
	}, protent.Retry(3))
}

// ConfirmDelivery completes an order that the user received.
func (s *Service) ConfirmDelivery(ctx context.Context, userID int64, orderNo string) error {
	id, err := s.db.Order.Query().Where(order.OrderNoEQ(orderNo), order.UserIdEQ(userID)).OnlyID(ctx)
	if err != nil {
		return err
	}
	return s.complete(ctx, id)
}

// CompleteShipped completes up to limit orders that were shipped before the given time
// and that nobody confirmed. It returns how many.
func (s *Service) CompleteShipped(ctx context.Context, before time.Time, limit int) (int, error) {
	parcels, err := s.db.Shipment.Query().
		Where(shipment.DeliveredAtIsNil(), shipment.CreatedAtLT(before), shipment.HasOrderIdWith(order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_SHIPPED))).
		Order(shipment.ByCreatedAt(), shipment.ById()).
		Limit(limit).
		All(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range parcels {
		switch err := s.complete(ctx, p.OrderId); err {
		case nil:
			n++
		case ErrOrderStatus: // confirmed in the meantime
		default:
			return n, err
		}
	}
	return n, nil
}

func (s *Service) complete(ctx context.Context, id int64) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		_, err := moveOrder(ctx, tx, id, shopdb.OrderStatus_ORDER_STATUS_COMPLETED, order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_SHIPPED))
		if err != nil {
			return err
		}
		return tx.Shipment.Update().Where(shipment.OrderIdEQ(id)).SetDeliveredAt(timestamppb.Now()).Exec(ctx)
	}, protent.Retry(3))
}

// RequestRefund asks for the money for some of the items. The staff decides.
func (s *Service) RequestRefund(ctx context.Context, req *shopv1.RefundRequest) (*shopdb.Refund, error) {
	wanted := make(map[int64]int64)
	for _, l := range req.Lines {
		if l.Quantity == 0 {
			return nil, ErrNoLines
		}
		wanted[l.OrderItemId] += int64(l.Quantity)
	}
	if len(wanted) == 0 {
		return nil, ErrNoLines
	}
	id, err := s.db.Order.Query().Where(order.OrderNoEQ(req.OrderNo), order.UserIdEQ(req.UserId)).OnlyID(ctx)
	if err != nil {
		return nil, err
	}
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Refund, error) {
		o, err := tx.Order.UpdateOneID(id).Where(sold, order.Not(openRefund)).Save(ctx)
		if protent.IsNotFound(err) {
			return nil, ErrOrderStatus
		}
		if err != nil {
			return nil, err
		}
		items, err := tx.OrderItem.Query().Where(orderitem.OrderIdEQ(id)).Order(orderitem.ById()).All(ctx)
		if err != nil {
			return nil, err
		}
		var goods int64
		rest := false // is something left that the user pays for
		found := 0
		for _, item := range items {
			left, n := int64(item.Quantity-item.Refunded), wanted[item.Id]
			if n > left {
				return nil, ErrRefund
			}
			if n > 0 {
				found++
			}
			rest = rest || n < left
			goods += item.Price * n
		}
		if found != len(wanted) {
			return nil, ErrRefund // an item of another order
		}
		// The discount is spread over the goods. The last refund gets what rounding left.
		amount := o.TotalAmount - o.RefundedAmount
		if rest {
			amount = goods * o.TotalAmount / o.GoodsAmount
		}
		created, err := tx.Refund.Create().SetOrderId(id).SetAmount(amount).SetReason(req.Reason).Save(ctx)
		if err != nil {
			return nil, err
		}
		var lines []*db.RefundItemCreate
		for _, item := range items {
			if n := wanted[item.Id]; n > 0 {
				lines = append(lines, tx.RefundItem.Create().SetRefundId(created.Id).SetOrderItemId(item.Id).SetQuantity(uint32(n)))
			}
		}
		created.Items, err = tx.RefundItem.CreateBulk(lines...).Save(ctx)
		return created, err
	}, protent.Retry(3))
}

// ReviewRefund approves or rejects a refund. An approved one goes to the balance of the
// user, and the goods to the stock if they never left.
func (s *Service) ReviewRefund(ctx context.Context, actor, id int64, approve bool) error {
	r, err := s.db.Refund.Get(ctx, id)
	if err != nil {
		return err
	}
	status, action := shopdb.RefundStatus_REFUND_STATUS_REJECTED, "refund.reject"
	if approve {
		status, action = shopdb.RefundStatus_REFUND_STATUS_APPROVED, "refund.approve"
	}
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		o, err := tx.Order.UpdateOneID(r.OrderId).Save(ctx)
		if err != nil {
			return err
		}
		err = tx.Refund.UpdateOneID(id).
			Where(refund.StatusEQ(shopdb.RefundStatus_REFUND_STATUS_REQUESTED)).
			SetStatus(status).
			SetReviewerId(actor).
			SetReviewedAt(timestamppb.Now()).
			Exec(ctx)
		if protent.IsNotFound(err) {
			return ErrRefund
		}
		if err != nil {
			return err
		}
		if approve {
			if err := payBack(ctx, tx, o, r); err != nil {
				return err
			}
		}
		if err := audit(ctx, tx, &actor, action, map[string]any{"refund_id": fmt.Sprint(id)}); err != nil {
			return err
		}
		return publish(ctx, tx, &shopv1.RefundEvent{UserId: o.UserId, OrderNo: o.OrderNo, Status: status, Amount: r.Amount})
	}, protent.Retry(3))
}

func payBack(ctx context.Context, tx *db.Client, o *shopdb.Order, r *shopdb.Refund) error {
	lines, err := tx.RefundItem.Query().Where(refunditem.RefundIdEQ(r.Id)).All(ctx)
	if err != nil {
		return err
	}
	items, err := tx.RefundItem.LoadOrderItemId(ctx, lines...)
	if err != nil {
		return err
	}
	returned := make([]*shopdb.OrderItem, len(lines))
	for i, l := range lines {
		if err := tx.OrderItem.UpdateOneID(l.OrderItemId).AddRefunded(int32(l.Quantity)).Exec(ctx); err != nil {
			return err
		}
		returned[i] = &shopdb.OrderItem{SkuId: items[l.OrderItemId].SkuId, Quantity: l.Quantity}
	}
	shipped, err := tx.Shipment.Query().Where(shipment.OrderIdEQ(o.Id)).Exist(ctx)
	if err != nil {
		return err
	}
	if !shipped {
		if err := restock(ctx, tx, o.Id, returned, shopdb.StockReason_STOCK_REASON_REFUND); err != nil {
			return err
		}
	}
	rest, err := tx.OrderItem.Query().
		Where(orderitem.OrderIdEQ(o.Id), sql.FieldsLT(orderitem.FieldRefunded, orderitem.FieldQuantity)).
		Exist(ctx)
	if err != nil {
		return err
	}
	update := tx.Order.UpdateOneID(o.Id).AddRefundedAmount(r.Amount)
	if !rest {
		update.SetStatus(shopdb.OrderStatus_ORDER_STATUS_REFUNDED).SetClosedAt(timestamppb.Now())
	}
	if err := update.Exec(ctx); err != nil {
		return err
	}
	return tx.User.UpdateOneID(o.UserId).AddBalance(r.Amount).Exec(ctx)
}
