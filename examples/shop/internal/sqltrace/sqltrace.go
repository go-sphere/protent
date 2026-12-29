// Package sqltrace counts and times the statements of a request, and logs slow ones.
package sqltrace

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/go-sphere/protent"
)

// Stats holds what the statements of one context took.
type Stats struct {
	statements, nanoseconds atomic.Int64
}

// Statements returns how many statements ran.
func (s *Stats) Statements() int64 { return s.statements.Load() }

// Time returns how long they took together.
func (s *Stats) Time() time.Duration { return time.Duration(s.nanoseconds.Load()) }

type statsKey struct{}

// WithStats returns a context whose statements are counted.
func WithStats(ctx context.Context) (context.Context, *Stats) {
	s := new(Stats)
	return context.WithValue(ctx, statsKey{}, s), s
}

// Interceptor counts the statements, and logs those that take longer than slow. It
// leaves out the arguments, since they can be secrets.
func Interceptor(log *slog.Logger, slow time.Duration) protent.Interceptor {
	return func(ctx context.Context, query string, args []any, next func(context.Context) error) error {
		start := time.Now()
		err := next(ctx)
		took := time.Since(start)
		if s, ok := ctx.Value(statsKey{}).(*Stats); ok {
			s.statements.Add(1)
			s.nanoseconds.Add(int64(took))
		}
		if took > slow {
			attrs := []any{"took", took, "query", query, "args", len(args), "error", err}
			if info, ok := protent.OpInfoFromContext(ctx); ok {
				attrs = append(attrs, "op", info.Op, "table", info.Table, "tx_id", info.TxID, "attempt", info.Attempt)
			}
			log.WarnContext(ctx, "slow statement", attrs...)
		}
		return err
	}
}
