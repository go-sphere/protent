// Package worker runs the jobs of the shop in the background. Any number of processes
// can run it on the same database.
package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/go-sphere/protent/examples/shop/internal/service"
)

// Job runs again and again.
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}

// Jobs returns the jobs of the shop.
func Jobs(shop *service.Service) []Job {
	const batch = 100
	return []Job{
		{"deliver events", time.Second, func(ctx context.Context) error { return Deliver(ctx, shop) }},
		{"cancel unpaid orders", time.Minute, func(ctx context.Context) error {
			_, err := shop.CancelExpired(ctx, time.Now().Add(-30*time.Minute), batch)
			return err
		}},
		{"complete shipped orders", time.Hour, func(ctx context.Context) error {
			_, err := shop.CompleteShipped(ctx, time.Now().Add(-14*24*time.Hour), batch)
			return err
		}},
		{"sum up sales", 10 * time.Minute, func(ctx context.Context) error {
			// Yesterday as well: its last orders came after the last run.
			if err := shop.RefreshDay(ctx, time.Now().Add(-24*time.Hour)); err != nil {
				return err
			}
			return shop.RefreshDay(ctx, time.Now())
		}},
		{"purge", time.Hour, func(ctx context.Context) error {
			_, err := shop.Purge(ctx, time.Now().Add(-7*24*time.Hour))
			return err
		}},
	}
}

// Run runs the jobs until ctx ends, and returns when all of them have stopped. A job
// that fails is logged, and runs again next time.
func Run(ctx context.Context, log *slog.Logger, jobs []Job) {
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Go(func() {
			tick := time.NewTicker(job.Every)
			defer tick.Stop()
			for {
				if err := job.Run(ctx); err != nil && ctx.Err() == nil {
					log.ErrorContext(ctx, "job failed", "job", job.Name, "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		})
	}
	wg.Wait()
}

// Deliver hands every event that is available to the shop, until there are none.
func Deliver(ctx context.Context, shop *service.Service) error {
	for {
		events, err := shop.ClaimEvents(ctx, 20, time.Minute)
		if err != nil || len(events) == 0 {
			return err
		}
		for _, e := range events {
			if err := shop.FinishEvent(ctx, e, shop.Notify(ctx, e)); err != nil {
				return err
			}
		}
	}
}
