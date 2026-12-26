package protent

import (
	"context"
	stdsql "database/sql"
	"fmt"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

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
