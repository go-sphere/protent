package worker_test

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/event"
	"github.com/go-sphere/protent/examples/shop/internal/dbtest"
	"github.com/go-sphere/protent/examples/shop/internal/service"
	"github.com/go-sphere/protent/examples/shop/internal/worker"
)

// TestDeliver has several workers that share the events.
func TestDeliver(t *testing.T) {
	client := dbtest.Open(t)
	ctx := context.WithoutCancel(t.Context())
	shop := service.New(client)
	u, err := shop.Register(ctx, &shopdb.User{Email: "ann@example.com", Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := anypb.New(&shopv1.OrderEvent{UserId: u.Id, OrderNo: "1", Status: shopdb.OrderStatus_ORDER_STATUS_PAID})
	if err != nil {
		t.Fatal(err)
	}
	const n = 200
	events := make([]*db.EventCreate, n)
	for i := range events {
		events[i] = client.Event.Create().SetPayload(payload).SetAvailableAt(timestamppb.Now())
	}
	if err := client.Event.CreateBulk(events...).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := worker.Deliver(ctx, shop); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	done, err := client.Event.Query().Where(event.StatusEQ(shopdb.EventStatus_EVENT_STATUS_DONE), event.AttemptsEQ(1)).Count(ctx)
	if err != nil || done != n {
		t.Errorf("%d events were delivered once, %v", done, err)
	}
	if sent, err := client.Notification.Query().Count(ctx); err != nil || sent != n {
		t.Errorf("%d notifications, %v", sent, err)
	}
}

func TestRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var good, bad atomic.Int64
		worker.Run(ctx, slog.New(slog.DiscardHandler), []worker.Job{
			{Name: "good", Every: 3 * time.Second, Run: func(context.Context) error { good.Add(1); return nil }},
			{Name: "bad", Every: 4 * time.Second, Run: func(context.Context) error { bad.Add(1); return context.DeadlineExceeded }},
		})
		if good.Load() != 4 || bad.Load() != 3 {
			t.Errorf("good ran %d times, bad %d", good.Load(), bad.Load())
		}
	})
}
