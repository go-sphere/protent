package protent

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
)

// OpInfo describes the current database operation attached to ctx.
// All fields are read-only metadata; no client or transaction handle is exposed.
type OpInfo struct {
	Dialect string
	Table   string
	Op      string
	TxID    uint64
	Attempt int
}

// OpInfoFromContext returns the read-only metadata of the operation running on ctx.
func OpInfoFromContext(ctx context.Context) (OpInfo, bool) {
	info, ok := opctx.From(ctx)
	if !ok {
		return OpInfo{}, false
	}
	return OpInfo(info), true
}

// TxPhase identifies a transaction lifecycle event.
type TxPhase uint8

const (
	TxBegin TxPhase = iota
	TxCommit
	TxRollback
)

// String returns the phase name ("begin", "commit", or "rollback").
func (p TxPhase) String() string {
	switch p {
	case TxBegin:
		return "begin"
	case TxCommit:
		return "commit"
	case TxRollback:
		return "rollback"
	default:
		return fmt.Sprintf("TxPhase(%d)", p)
	}
}

// TxEvent describes a read-only transaction lifecycle event.
type TxEvent struct {
	Dialect   string
	TxID      uint64
	Attempt   int
	Isolation stdsql.IsolationLevel
	ReadOnly  bool
	Phase     TxPhase
	Duration  time.Duration // 0 for TxBegin
	Err       error
}

// TxObserver receives read-only transaction lifecycle events.
type TxObserver func(ctx context.Context, event TxEvent)

// ObserveTx wraps drv to report transaction begin, commit, and rollback events
// to fn. It is strictly read-only and does not alter execution or intercept queries.
func ObserveTx(drv dialect.Driver, fn TxObserver) dialect.Driver {
	if fn == nil {
		return drv
	}
	return &observedDriver{
		drv:      drv,
		fn:       fn,
		nextTxID: new(atomic.Uint64),
	}
}

type observedDriver struct {
	drv      dialect.Driver
	fn       TxObserver
	nextTxID *atomic.Uint64
}

func (d *observedDriver) Exec(ctx context.Context, query string, args, v any) error {
	return d.drv.Exec(ctx, query, args, v)
}

func (d *observedDriver) Query(ctx context.Context, query string, args, v any) error {
	return d.drv.Query(ctx, query, args, v)
}

func (d *observedDriver) ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error) {
	eq, ok := d.drv.(sql.ExecQuerier)
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support ExecContext", d.drv)
	}
	return eq.ExecContext(ctx, query, args...)
}

func (d *observedDriver) QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error) {
	eq, ok := d.drv.(sql.ExecQuerier)
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support QueryContext", d.drv)
	}
	return eq.QueryContext(ctx, query, args...)
}

func (d *observedDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.startTx(ctx, nil, func(ctx context.Context) (dialect.Tx, error) {
		return d.drv.Tx(ctx)
	})
}

func (d *observedDriver) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	return d.startTx(ctx, opts, func(ctx context.Context) (dialect.Tx, error) {
		b, ok := d.drv.(interface {
			BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
		})
		if !ok {
			return nil, fmt.Errorf("protent: %T does not support BeginTx", d.drv)
		}
		return b.BeginTx(ctx, opts)
	})
}

func (d *observedDriver) startTx(ctx context.Context, opts *stdsql.TxOptions, open func(context.Context) (dialect.Tx, error)) (dialect.Tx, error) {
	info, _ := opctx.From(ctx)
	txID := info.TxID
	if txID == 0 {
		txID = d.nextTxID.Add(1)
	}
	attempt := info.Attempt
	if attempt == 0 {
		attempt = 1
	}
	if info.TxID == 0 || info.Attempt == 0 {
		ctx = opctx.WithTx(ctx, txID, attempt)
	}
	var iso stdsql.IsolationLevel
	var readOnly bool
	if opts != nil {
		iso = opts.Isolation
		readOnly = opts.ReadOnly
	}
	base := TxEvent{
		Dialect:   d.drv.Dialect(),
		TxID:      txID,
		Attempt:   attempt,
		Isolation: iso,
		ReadOnly:  readOnly,
		Phase:     TxBegin,
	}
	start := time.Now()
	tx, err := open(ctx)
	base.Err = err
	d.fn(ctx, base)
	if err != nil {
		return nil, err
	}
	base.Err = nil
	return &observedTx{
		tx:    tx,
		ctx:   ctx,
		fn:    d.fn,
		start: start,
		base:  base,
	}, nil
}

// Unwrap lets package runtime find the driver or transaction behind ObserveTx.
func (d *observedDriver) Unwrap() dialect.Driver { return d.drv }

// Rewrap lets package runtime run a migration on one connection.
func (d *observedDriver) Rewrap(drv dialect.Driver) dialect.Driver {
	return &observedDriver{drv: drv, fn: d.fn, nextTxID: d.nextTxID}
}

func (d *observedDriver) Close() error { return d.drv.Close() }

func (d *observedDriver) Dialect() string { return d.drv.Dialect() }

type observedTx struct {
	tx    dialect.Tx
	ctx   context.Context
	fn    TxObserver
	start time.Time
	base  TxEvent
	ended atomic.Bool
}

func (t *observedTx) Exec(ctx context.Context, query string, args, v any) error {
	return t.tx.Exec(t.enrichCtx(ctx), query, args, v)
}

func (t *observedTx) Query(ctx context.Context, query string, args, v any) error {
	return t.tx.Query(t.enrichCtx(ctx), query, args, v)
}

func (t *observedTx) ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error) {
	eq, ok := t.tx.(sql.ExecQuerier)
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support ExecContext", t.tx)
	}
	return eq.ExecContext(t.enrichCtx(ctx), query, args...)
}

func (t *observedTx) QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error) {
	eq, ok := t.tx.(sql.ExecQuerier)
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support QueryContext", t.tx)
	}
	return eq.QueryContext(t.enrichCtx(ctx), query, args...)
}

func (t *observedTx) enrichCtx(ctx context.Context) context.Context {
	if info, ok := opctx.From(ctx); ok && info.TxID != 0 {
		return ctx
	}
	return opctx.WithTx(ctx, t.base.TxID, t.base.Attempt)
}

func (t *observedTx) Commit() error {
	err := t.tx.Commit()
	if t.ended.CompareAndSwap(false, true) {
		ev := t.base
		ev.Phase = TxCommit
		ev.Duration = time.Since(t.start)
		ev.Err = err
		t.fn(t.ctx, ev)
	}
	return err
}

func (t *observedTx) Rollback() error {
	err := t.tx.Rollback()
	if t.ended.CompareAndSwap(false, true) {
		ev := t.base
		ev.Phase = TxRollback
		ev.Duration = time.Since(t.start)
		ev.Err = err
		t.fn(t.ctx, ev)
	}
	return err
}

// Interceptor runs around every statement. It must call next once and return
// its error, or return an error of its own. The arguments can hold secrets.
type Interceptor func(ctx context.Context, query string, args []any, next func(context.Context) error) error

// WrapDriver returns a driver that passes every statement through fn, inside
// and outside of transactions. It serves tracing, slow query logs and fault
// injection in tests. Reading the rows of a query is not part of the call.
func WrapDriver(drv dialect.Driver, fn Interceptor) dialect.Driver {
	return &wrappedDriver{wrappedConn: wrappedConn{conn: drv, fn: fn}, drv: drv}
}

type wrappedConn struct {
	conn dialect.ExecQuerier
	fn   Interceptor
}

func (c wrappedConn) Exec(ctx context.Context, query string, args, v any) error {
	list, _ := args.([]any)
	return c.fn(ctx, query, list, func(ctx context.Context) error {
		return c.conn.Exec(ctx, query, args, v)
	})
}

func (c wrappedConn) Query(ctx context.Context, query string, args, v any) error {
	list, _ := args.([]any)
	opened := false
	err := c.fn(ctx, query, list, func(ctx context.Context) error {
		err := c.conn.Query(ctx, query, args, v)
		opened = err == nil
		return err
	})
	if rows, ok := v.(*sql.Rows); ok && opened && err != nil {
		_ = rows.Close() // the caller sees only the error of fn
	}
	return err
}

func (c wrappedConn) ExecContext(ctx context.Context, query string, args ...any) (res stdsql.Result, err error) {
	err = c.fn(ctx, query, args, func(ctx context.Context) error {
		res, err = c.conn.(sql.ExecQuerier).ExecContext(ctx, query, args...)
		return err
	})
	return res, err
}

func (c wrappedConn) QueryContext(ctx context.Context, query string, args ...any) (rows *stdsql.Rows, err error) {
	err = c.fn(ctx, query, args, func(ctx context.Context) error {
		rows, err = c.conn.(sql.ExecQuerier).QueryContext(ctx, query, args...)
		return err
	})
	if err != nil && rows != nil {
		_ = rows.Close() // the caller sees only the error of fn
		return nil, err
	}
	return rows, err
}

type wrappedDriver struct {
	wrappedConn
	drv dialect.Driver
}

func (d *wrappedDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.wrapTx(d.drv.Tx(ctx))
}

func (d *wrappedDriver) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error) {
	b, ok := d.drv.(interface {
		BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
	})
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support BeginTx", d.drv)
	}
	return d.wrapTx(b.BeginTx(ctx, opts))
}

func (d *wrappedDriver) wrapTx(tx dialect.Tx, err error) (dialect.Tx, error) {
	if err != nil {
		return nil, err
	}
	return &wrappedTx{wrappedConn: wrappedConn{conn: tx, fn: d.fn}, tx: tx}, nil
}

// Unwrap lets package runtime find the transaction behind the driver.
func (d *wrappedDriver) Unwrap() dialect.Driver { return d.drv }

// Rewrap lets package runtime run a migration on one connection.
func (d *wrappedDriver) Rewrap(drv dialect.Driver) dialect.Driver { return WrapDriver(drv, d.fn) }

func (d *wrappedDriver) Close() error { return d.drv.Close() }

func (d *wrappedDriver) Dialect() string { return d.drv.Dialect() }

type wrappedTx struct {
	wrappedConn
	tx dialect.Tx
}

func (t *wrappedTx) Commit() error { return t.tx.Commit() }

func (t *wrappedTx) Rollback() error { return t.tx.Rollback() }
