package protent

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"

	"github.com/go-sphere/protent/ent/dialect"
)

// Tx is a transaction that can be used as a driver, so a client can run on it.
// Starting a transaction on it fails with ErrTxStarted, and Close does nothing.
type Tx struct {
	tx      dialect.Tx
	dialect string
}

// TxOption configures the transaction of WithTx.
type TxOption func(*stdsql.TxOptions)

// Isolation sets the isolation level.
func Isolation(level stdsql.IsolationLevel) TxOption {
	return func(o *stdsql.TxOptions) { o.Isolation = level }
}

// BeginTx starts a transaction. Nil options mean the defaults of the database.
// The transaction is rolled back when ctx is cancelled.
func BeginTx(ctx context.Context, drv dialect.Driver, opts *stdsql.TxOptions) (*Tx, error) {
	var tx dialect.Tx
	var err error
	if b, ok := drv.(txBeginner); ok {
		tx, err = b.BeginTx(ctx, opts)
	} else if opts == nil {
		tx, err = drv.Tx(ctx)
	} else {
		err = errors.New("protent: the driver does not support transaction options")
	}
	if err != nil {
		return nil, fmt.Errorf("protent: begin transaction: %w", err)
	}
	return &Tx{tx: tx, dialect: drv.Dialect()}, nil
}

// WithTx runs fn in a transaction. It commits if fn returns nil and rolls back
// if fn returns an error or panics. fn must use the driver it receives.
func WithTx(ctx context.Context, drv dialect.Driver, fn func(ctx context.Context, drv dialect.Driver) error, opts ...TxOption) error {
	var o stdsql.TxOptions
	for _, opt := range opts {
		opt(&o)
	}
	tx, err := BeginTx(ctx, drv, &o)
	if err != nil {
		return err
	}
	returned := false
	defer func() {
		// Without recover, the panic keeps its stack, and runtime.Goexit is
		// covered as well.
		if !returned {
			_ = tx.Rollback()
		}
	}()
	err = fn(ctx, tx)
	returned = true
	if err != nil {
		return rollback(tx, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("protent: commit: %w", err)
	}
	return nil
}

// rollback undoes the transaction because of err. A transaction that ended by
// itself, for example with its context, is not another error.
func rollback(tx interface{ Rollback() error }, err error) error {
	if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, stdsql.ErrTxDone) {
		return errors.Join(err, fmt.Errorf("protent: rollback: %w", rerr))
	}
	return err
}

// Commit ends the transaction and keeps its changes.
func (t *Tx) Commit() error { return t.tx.Commit() }

// Rollback ends the transaction and drops its changes.
func (t *Tx) Rollback() error { return t.tx.Rollback() }

// Exec implements dialect.Driver.
func (t *Tx) Exec(ctx context.Context, query string, args, v any) error {
	return t.tx.Exec(ctx, query, args, v)
}

// Query implements dialect.Driver.
func (t *Tx) Query(ctx context.Context, query string, args, v any) error {
	return t.tx.Query(ctx, query, args, v)
}

// ExecContext runs a hand-written statement in the transaction.
func (t *Tx) ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error) {
	return ExecContext(ctx, t.tx, query, args...)
}

// QueryContext runs a hand-written query in the transaction.
func (t *Tx) QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error) {
	return QueryContext(ctx, t.tx, query, args...)
}

// Tx implements dialect.Driver for the builders that need several statements:
// they join this transaction, and ending theirs does nothing.
func (t *Tx) Tx(context.Context) (dialect.Tx, error) { return dialect.NopTx(t), nil }

// BeginTx returns ErrTxStarted.
func (t *Tx) BeginTx(context.Context, *stdsql.TxOptions) (dialect.Tx, error) {
	return nil, ErrTxStarted
}

// Close does nothing: the transaction does not own the connection pool.
func (t *Tx) Close() error { return nil }

// Dialect implements dialect.Driver.
func (t *Tx) Dialect() string { return t.dialect }
