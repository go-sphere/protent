package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/event"
	"github.com/go-sphere/protent/examples/shop/internal/db/idempotencykey"
	"github.com/go-sphere/protent/examples/shop/internal/db/notification"
	"github.com/go-sphere/protent/examples/shop/internal/db/session"
)

// maxAttempts is how often a worker tries to deliver an event.
const maxAttempts = 5

// publish writes an event in the transaction of the change it tells of.
func publish(ctx context.Context, tx *db.Client, m proto.Message) error {
	payload, err := anypb.New(m)
	if err != nil {
		return err
	}
	return tx.Event.Create().SetPayload(payload).SetAvailableAt(timestamppb.Now()).Exec(ctx)
}

// ClaimEvents gives up to n events to the caller, which has them alone until the lease
// ends. It works without row locks, so on SQLite as well: only one update finds an
// event that is still available.
func (s *Service) ClaimEvents(ctx context.Context, n int, lease time.Duration) ([]*shopdb.Event, error) {
	now := time.Now()
	available := event.And(event.StatusEQ(shopdb.EventStatus_EVENT_STATUS_PENDING), event.AvailableAtLTE(now))
	ids, err := s.db.Event.Query().Where(available).Order(event.ByAvailableAt(), event.ById()).Limit(n).IDs(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	key := rand.Text()
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) ([]*shopdb.Event, error) {
		err := tx.Event.Update().
			Where(event.IdIn(ids...), available).
			SetLease(key).
			SetAvailableAt(timestamppb.New(now.Add(lease))).
			AddAttempts(1).
			Exec(ctx)
		if err != nil {
			return nil, err
		}
		return tx.Event.Query().Where(event.IdIn(ids...), event.LeaseEQ(key)).Order(event.ById()).All(ctx)
	}, protent.Retry(3))
}

// FinishEvent records how the delivery of a claimed event went. After a failure it is
// available again, later each time, until it failed too often. If the lease ended and
// another worker has the event, nothing changes.
func (s *Service) FinishEvent(ctx context.Context, e *shopdb.Event, failure error) error {
	update := s.db.Event.UpdateOneID(e.Id).Where(event.LeaseEQ(e.Lease)).SetLease("")
	switch {
	case failure == nil:
		update.SetStatus(shopdb.EventStatus_EVENT_STATUS_DONE)
	case e.Attempts >= maxAttempts:
		update.SetStatus(shopdb.EventStatus_EVENT_STATUS_DEAD).SetLastError(failure.Error())
	default:
		update.SetAvailableAt(timestamppb.New(time.Now().Add(time.Second << e.Attempts))).SetLastError(failure.Error())
	}
	err := update.Exec(ctx)
	if protent.IsNotFound(err) {
		return nil
	}
	return err
}

// Notify writes the notification of an event. It can run twice for the same event.
func (s *Service) Notify(ctx context.Context, e *shopdb.Event) error {
	m, err := e.Payload.UnmarshalNew()
	if err != nil {
		return err
	}
	create := s.db.Notification.Create().SetEventId(e.Id)
	switch m := m.(type) {
	case *shopv1.OrderEvent:
		create.SetUserId(m.UserId).SetText(fmt.Sprintf("Order %s is %s", m.OrderNo, orderText[m.Status]))
	case *shopv1.RefundEvent:
		create.SetUserId(m.UserId).SetText(fmt.Sprintf("The refund of order %s was rejected", m.OrderNo))
		if m.Status == shopdb.RefundStatus_REFUND_STATUS_APPROVED {
			create.SetText(fmt.Sprintf("You got %d.%02d back for order %s", m.Amount/100, m.Amount%100, m.OrderNo))
		}
	default:
		return fmt.Errorf("no notification for %T", m)
	}
	return create.OnConflictColumns(notification.FieldEventId).Ignore().Exec(ctx)
}

var orderText = map[shopdb.OrderStatus]string{
	shopdb.OrderStatus_ORDER_STATUS_PAID:      "paid",
	shopdb.OrderStatus_ORDER_STATUS_SHIPPED:   "on its way",
	shopdb.OrderStatus_ORDER_STATUS_COMPLETED: "complete",
	shopdb.OrderStatus_ORDER_STATUS_CANCELLED: "cancelled",
}

// Unread returns the notifications that a user did not read, the newest first.
func (s *Service) Unread(ctx context.Context, userID int64) ([]*shopdb.Notification, error) {
	return s.db.Notification.Query().
		Where(notification.UserIdEQ(userID), notification.ReadAtIsNil()).
		Order(protent.Desc(notification.FieldId)).
		Limit(100).
		All(ctx)
}

// MarkRead marks notifications of a user. Those of others stay as they are.
func (s *Service) MarkRead(ctx context.Context, userID int64, ids []int64) error {
	return s.db.Notification.Update().
		Where(notification.UserIdEQ(userID), notification.IdIn(ids...), notification.ReadAtIsNil()).
		SetReadAt(timestamppb.Now()).
		Exec(ctx)
}

// Purge deletes what nobody needs any more: sessions that ended, and events and
// idempotency keys from before the given time. It returns how many rows.
func (s *Service) Purge(ctx context.Context, before time.Time) (int, error) {
	sessions, err := deleteInBatches(ctx,
		s.db.Session.Query().Where(session.ExpiresAtLT(time.Now())).Limit(purgeBatch).IDs,
		func(ctx context.Context, ids []string) (int, error) {
			return s.db.Session.Delete().Where(session.IdIn(ids...)).Exec(ctx)
		})
	if err != nil {
		return sessions, err
	}
	events, err := deleteInBatches(ctx,
		s.db.Event.Query().Where(event.StatusEQ(shopdb.EventStatus_EVENT_STATUS_DONE), event.AvailableAtLT(before)).Limit(purgeBatch).IDs,
		func(ctx context.Context, ids []int64) (int, error) {
			return s.db.Event.Delete().Where(event.IdIn(ids...)).Exec(ctx)
		})
	if err != nil {
		return sessions + events, err
	}
	keys, err := deleteInBatches(ctx,
		s.db.IdempotencyKey.Query().Where(idempotencykey.CreatedAtLT(before)).Limit(purgeBatch).IDs,
		func(ctx context.Context, ids []string) (int, error) {
			return s.db.IdempotencyKey.Delete().Where(idempotencykey.IdIn(ids...)).Exec(ctx)
		})
	return sessions + events + keys, err
}

const purgeBatch = 500

// deleteInBatches deletes the rows that find returns until there are none. One large
// delete would hold its locks for as long as it takes.
func deleteInBatches[K any](ctx context.Context, find func(context.Context) ([]K, error), del func(context.Context, []K) (int, error)) (int, error) {
	total := 0
	for {
		ids, err := find(ctx)
		if err != nil || len(ids) == 0 {
			return total, err
		}
		n, err := del(ctx, ids)
		total += n
		if err != nil {
			return total, err
		}
	}
}
