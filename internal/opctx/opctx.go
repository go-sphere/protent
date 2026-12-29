// Package opctx attaches read-only operation and transaction metadata to
// context.Context. It stores only plain value fields and never holds a driver,
// client, transaction handle, or callback.
package opctx

import "context"

// Info describes the current database operation and transaction attempt.
type Info struct {
	Dialect string
	Table   string
	Op      string
	TxID    uint64
	Attempt int
}

type key struct{}

// With returns a context carrying info while preserving any existing TxID,
// Attempt, Dialect, Table, or Op on ctx that info leaves at its zero value.
func With(ctx context.Context, info Info) context.Context {
	if existing, ok := From(ctx); ok {
		if info.Dialect == "" {
			info.Dialect = existing.Dialect
		}
		if info.Table == "" {
			info.Table = existing.Table
		}
		if info.Op == "" {
			info.Op = existing.Op
		}
		if info.TxID == 0 {
			info.TxID = existing.TxID
		}
		if info.Attempt == 0 {
			info.Attempt = existing.Attempt
		}
	}
	return context.WithValue(ctx, key{}, info)
}

// WithTx returns a context carrying txID and attempt while preserving any
// existing Dialect, Table, and Op on ctx.
func WithTx(ctx context.Context, txID uint64, attempt int) context.Context {
	info, _ := From(ctx)
	info.TxID = txID
	info.Attempt = attempt
	return context.WithValue(ctx, key{}, info)
}

// From returns the operation metadata attached to ctx, if any.
func From(ctx context.Context) (Info, bool) {
	if ctx == nil {
		return Info{}, false
	}
	info, ok := ctx.Value(key{}).(Info)
	return info, ok
}
