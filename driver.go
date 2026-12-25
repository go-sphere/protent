package orm

import (
	"context"
	stdsql "database/sql"
	"fmt"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql/schema"
)

// The drivers of ent have these methods, but dialect.Driver does not.
type (
	execer interface {
		ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error)
	}
	queryer interface {
		QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error)
	}
	txBeginner interface {
		BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
	}
)

// ExecContext runs a hand-written statement on a driver or a transaction.
func ExecContext(ctx context.Context, conn dialect.ExecQuerier, query string, args ...any) (stdsql.Result, error) {
	e, ok := conn.(execer)
	if !ok {
		return nil, fmt.Errorf("orm: %T does not support ExecContext", conn)
	}
	return e.ExecContext(ctx, query, args...)
}

// QueryContext runs a hand-written query on a driver or a transaction. The
// caller closes the rows.
func QueryContext(ctx context.Context, conn dialect.ExecQuerier, query string, args ...any) (*stdsql.Rows, error) {
	q, ok := conn.(queryer)
	if !ok {
		return nil, fmt.Errorf("orm: %T does not support QueryContext", conn)
	}
	return q.QueryContext(ctx, query, args...)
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
	return c.fn(ctx, query, list, func(ctx context.Context) error {
		return c.conn.Query(ctx, query, args, v)
	})
}

func (c wrappedConn) ExecContext(ctx context.Context, query string, args ...any) (res stdsql.Result, err error) {
	err = c.fn(ctx, query, args, func(ctx context.Context) error {
		res, err = ExecContext(ctx, c.conn, query, args...)
		return err
	})
	return res, err
}

func (c wrappedConn) QueryContext(ctx context.Context, query string, args ...any) (rows *stdsql.Rows, err error) {
	err = c.fn(ctx, query, args, func(ctx context.Context) error {
		rows, err = QueryContext(ctx, c.conn, query, args...)
		return err
	})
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
	b, ok := d.drv.(txBeginner)
	if !ok {
		return nil, fmt.Errorf("orm: %T does not support BeginTx", d.drv)
	}
	return d.wrapTx(b.BeginTx(ctx, opts))
}

func (d *wrappedDriver) wrapTx(tx dialect.Tx, err error) (dialect.Tx, error) {
	if err != nil {
		return nil, err
	}
	return &wrappedTx{wrappedConn: wrappedConn{conn: tx, fn: d.fn}, tx: tx}, nil
}

func (d *wrappedDriver) Close() error { return d.drv.Close() }

func (d *wrappedDriver) Dialect() string { return d.drv.Dialect() }

type wrappedTx struct {
	wrappedConn
	tx dialect.Tx
}

func (t *wrappedTx) Commit() error { return t.tx.Commit() }

func (t *wrappedTx) Rollback() error { return t.tx.Rollback() }

// Migrate creates the missing tables, columns and indexes, and changes the
// ones that differ. It drops nothing unless schema.WithDropColumn or
// schema.WithDropIndex is given. SQLite rebuilds a table to change a column:
// make a backup first.
func Migrate(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts ...schema.MigrateOption) error {
	m, err := schema.NewMigrate(drv, opts...)
	if err != nil {
		return fmt.Errorf("orm: migrate: %w", err)
	}
	// The migration writes to the tables it is given.
	tables, err = schema.CopyTables(tables)
	if err != nil {
		return fmt.Errorf("orm: migrate: %w", err)
	}
	if err := m.Create(ctx, tables...); err != nil {
		return fmt.Errorf("orm: migrate: %w", err)
	}
	return nil
}
