package runtime

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
	"github.com/go-sphere/protent/internal/option"
)

var nextTxID atomic.Uint64

// Tx is a transaction that can be used as a driver, so a client can run on it.
// Starting a transaction on it fails with ErrTxStarted, and Close does nothing.
//
// Some errors, such as a deadlock on MySQL or any error on PostgreSQL, make the
// database roll back the whole transaction. From then on every statement and Commit
// fail: MySQL would run and keep them outside of the transaction.
type Tx struct {
	tx      dialect.Tx
	dialect string
	txID    uint64
	attempt int

	mu         sync.Mutex
	aborted    error // why the database rolled back the transaction
	ended      bool
	committed  bool
	onCommit   []func()
	onRollback []func()
}

// BeginTx starts a transaction. Nil options mean the defaults of the database.
// The transaction is rolled back when ctx is cancelled.
func BeginTx(ctx context.Context, drv dialect.Driver, opts *stdsql.TxOptions) (*Tx, error) {
	return beginTx(ctx, drv, opts, nextTxID.Add(1), 1)
}

func beginTx(ctx context.Context, drv dialect.Driver, opts *stdsql.TxOptions, txID uint64, attempt int) (*Tx, error) {
	b, ok := drv.(interface {
		BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
	})
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support BeginTx: use protent.WrapDriver to wrap a driver", drv)
	}
	tx, err := b.BeginTx(opctx.WithTx(ctx, txID, attempt), opts)
	if err != nil {
		return nil, fmt.Errorf("protent: begin transaction: %w", err)
	}
	return &Tx{tx: tx, dialect: drv.Dialect(), txID: txID, attempt: attempt}, nil
}

// WithTx runs fn in a transaction. It commits if fn returns nil and rolls back
// if fn returns an error or panics. fn must use the driver it receives.
func WithTx(ctx context.Context, drv dialect.Driver, fn func(ctx context.Context, drv dialect.Driver) error, opts ...protent.TxOption) error {
	var o option.Tx
	for _, opt := range opts {
		opt(&o)
	}
	txID := nextTxID.Add(1)
	for n := range o.Retries {
		err := runTx(ctx, drv, fn, &o.SQL, txID, n+1)
		if !isConflict(err) {
			return err
		}
		if !pause(ctx, n) {
			return err
		}
	}
	return runTx(ctx, drv, fn, &o.SQL, txID, o.Retries+1)
}

// pause waits before attempt n+1, for a random time so that the same transactions do
// not meet again. It reports false if ctx ends first.
func pause(ctx context.Context, n int) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(rand.N(10 * time.Millisecond << min(n, 6))):
		return true
	}
}

func runTx(ctx context.Context, drv dialect.Driver, fn func(ctx context.Context, drv dialect.Driver) error, opts *stdsql.TxOptions, txID uint64, attempt int) error {
	tx, err := beginTx(ctx, drv, opts, txID, attempt)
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

// endsTx reports whether the error made the database roll back the whole
// transaction. The module knows no driver, so it reads the text.
func endsTx(name string, err error) bool {
	switch name {
	case dialect.Postgres:
		// After any error it refuses further statements, and COMMIT rolls back.
		return err != nil
	case dialect.SQLite:
		// An interrupted write ends the transaction. An interrupted read does not,
		// but the error does not tell them apart.
		return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
			contains(err, "interrupted", "database or disk is full", "disk I/O error")
	}
	// A deadlock, a row that is newer than the snapshot on MariaDB, and a full
	// lock table.
	return contains(err, "Error 1213 (", "Error 1020 (", "Error 1206 (")
}

// isConflict reports whether the transaction can succeed if it runs again:
// after a deadlock, a row that is newer than the snapshot, a lock wait timeout,
// or on a busy SQLite database.
func isConflict(err error) bool {
	switch sqlState(err) {
	case "40001", "40P01", "55P03": // serialization failure, deadlock, lock timeout
		return true
	}
	return contains(err, "Error 1213 (", "Error 1020 (", "Error 1205 (", "database is locked")
}

func contains(err error, texts ...string) bool {
	return err != nil && slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(err.Error(), text) })
}

// rollback undoes the transaction because of err. A transaction that ended by
// itself, for example with its context, is not another error.
func rollback(tx interface{ Rollback() error }, err error) error {
	if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, stdsql.ErrTxDone) {
		return errors.Join(err, fmt.Errorf("protent: rollback: %w", rerr))
	}
	return err
}

// Commit ends the transaction and keeps its changes. Then it runs the functions
// of OnCommit, or those of OnRollback if it fails.
func (t *Tx) Commit() error {
	err := t.check()
	if err != nil {
		_ = t.tx.Rollback() // releases the connection
	} else {
		err = t.tx.Commit()
	}
	t.finish(err == nil)
	return err
}

// Rollback ends the transaction and drops its changes. Then it runs the
// functions of OnRollback. After Commit it only returns sql.ErrTxDone, so it can
// be deferred.
func (t *Tx) Rollback() error {
	err := t.tx.Rollback()
	if t.check() != nil {
		err = nil // the database was first, and may say so
	}
	t.finish(false)
	return err
}

// finish runs the functions for the end of the transaction, once.
func (t *Tx) finish(committed bool) {
	t.mu.Lock()
	if t.ended {
		t.mu.Unlock()
		return
	}
	t.ended, t.committed = true, committed
	fns := t.onRollback
	if committed {
		fns = t.onCommit
	}
	t.onCommit, t.onRollback = nil, nil
	t.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// after runs fn when the transaction ends with the given outcome, at once if it
// already has: a function of OnCommit may register another one.
func (t *Tx) after(commit bool, fn func()) {
	t.mu.Lock()
	switch {
	case !t.ended && commit:
		t.onCommit = append(t.onCommit, fn)
	case !t.ended:
		t.onRollback = append(t.onRollback, fn)
	case t.committed == commit:
		defer fn()
	}
	t.mu.Unlock()
}

// txOf returns the transaction behind a driver, or nil.
func txOf(drv dialect.Driver) *Tx {
	for {
		switch d := drv.(type) {
		case *Tx:
			return d
		case *dialect.DebugDriver:
			drv = d.Driver
		case interface{ Unwrap() dialect.Driver }:
			drv = d.Unwrap()
		default:
			return nil
		}
	}
}

// check returns an error if the database has rolled back the transaction.
func (t *Tx) check() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.aborted != nil {
		return fmt.Errorf("protent: the database has rolled back the transaction: %w", t.aborted)
	}
	return nil
}

// run runs a statement unless the transaction is over, and looks at its error.
func (t *Tx) run(statement func() error) error {
	if err := t.check(); err != nil {
		return err
	}
	return t.note(statement())
}

func (t *Tx) note(err error) error {
	if endsTx(t.dialect, err) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.aborted = err
	}
	return err
}

func (t *Tx) enrichCtx(ctx context.Context) context.Context {
	return opctx.WithTx(ctx, t.txID, t.attempt)
}

// Exec implements dialect.Driver.
func (t *Tx) Exec(ctx context.Context, query string, args, v any) error {
	return t.run(func() error { return t.tx.Exec(t.enrichCtx(ctx), query, args, v) })
}

// Query implements dialect.Driver.
func (t *Tx) Query(ctx context.Context, query string, args, v any) error {
	return t.run(func() error {
		err := t.tx.Query(t.enrichCtx(ctx), query, args, v)
		if rows, ok := v.(*sql.Rows); ok && err == nil {
			rows.ColumnScanner = txRows{rows.ColumnScanner, t}
		}
		return err
	})
}

// txRows looks at the error of a query that fails while its rows are read.
type txRows struct {
	sql.ColumnScanner
	tx *Tx
}

func (r txRows) Err() error { return r.tx.note(r.ColumnScanner.Err()) }

// ExecContext runs a hand-written statement in the transaction.
func (t *Tx) ExecContext(ctx context.Context, query string, args ...any) (res stdsql.Result, err error) {
	err = t.run(func() error {
		res, err = execContext(t.enrichCtx(ctx), t.tx, query, args...)
		return err
	})
	return res, err
}

// QueryContext runs a hand-written query in the transaction. The transaction
// does not see an error that only the rows report, so do not ignore rows.Err.
func (t *Tx) QueryContext(ctx context.Context, query string, args ...any) (rows *stdsql.Rows, err error) {
	err = t.run(func() error {
		rows, err = queryContext(t.enrichCtx(ctx), t.tx, query, args...)
		return err
	})
	return rows, err
}

// Tx implements dialect.Driver for the builders that need several statements:
// they join this transaction, and ending theirs does nothing.
func (t *Tx) Tx(context.Context) (dialect.Tx, error) { return dialect.NopTx(t), nil }

// BeginTx returns ErrTxStarted.
func (t *Tx) BeginTx(context.Context, *stdsql.TxOptions) (dialect.Tx, error) {
	return nil, protent.ErrTxStarted
}

// Close does nothing: the transaction does not own the connection pool.
func (t *Tx) Close() error { return nil }

// Dialect implements dialect.Driver.
func (t *Tx) Dialect() string { return t.dialect }

// inTx runs fn in the transaction that drv already is, or in one of its own.
func inTx(ctx context.Context, drv dialect.Driver, fn func(conn dialect.ExecQuerier) error) error {
	if txOf(drv) != nil {
		return fn(drv)
	}
	return runTx(ctx, drv, func(_ context.Context, drv dialect.Driver) error { return fn(drv) }, nil, nextTxID.Add(1), 1)
}
