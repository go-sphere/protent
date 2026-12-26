package protent

import (
	"context"
	stdsql "database/sql"

	"github.com/go-sphere/protent/internal/option"
)

// TxOption configures the transaction of WithTx.
type TxOption func(*option.Tx)

// Isolation sets the isolation level.
func Isolation(level stdsql.IsolationLevel) TxOption {
	return func(o *option.Tx) { o.SQL.Isolation = level }
}

// ReadOnly starts a read-only transaction. SQLite does not reject writes in it.
func ReadOnly() TxOption {
	return func(o *option.Tx) { o.SQL.ReadOnly = true }
}

// Retry runs the function of WithTx again, up to n times, if the transaction
// failed because of another one: after a deadlock, a lock that was not released
// in time, a changed snapshot on MariaDB, or a busy SQLite database. The
// function must return the error of the statement or wrap it.
//
// The function starts from the beginning in a new transaction. Everything else
// it does is repeated, so leave calls to other systems to OnCommit.
func Retry(n int) TxOption {
	return func(o *option.Tx) { o.Retries = n }
}

// InTx is WithTx of a generated client for a function that returns a value:
//
//	order, err := protent.InTx(ctx, client, func(ctx context.Context, tx *db.Client) (*shopdb.Order, error) {
//		return tx.Order.Create().SetOrder(o).Save(ctx)
//	})
//
// If the transaction fails, the value is zero: what the function returned was
// rolled back.
func InTx[T any, C interface {
	WithTx(ctx context.Context, fn func(ctx context.Context, tx C) error, opts ...TxOption) error
}](ctx context.Context, client C, fn func(ctx context.Context, tx C) (T, error), opts ...TxOption) (T, error) {
	var out T
	err := client.WithTx(ctx, func(ctx context.Context, tx C) (err error) {
		out, err = fn(ctx, tx)
		return err
	}, opts...)
	if err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}
