package protent_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
)

// callDriver is a driver, and its own transaction, that records the calls.
type callDriver struct {
	calls []string
	err   error
}

func (d *callDriver) call(name string) error {
	d.calls = append(d.calls, name)
	return d.err
}

func (d *callDriver) Exec(_ context.Context, query string, _, _ any) error {
	return d.call("exec " + query)
}
func (d *callDriver) Query(_ context.Context, query string, _, _ any) error {
	return d.call("query " + query)
}
func (d *callDriver) ExecContext(_ context.Context, query string, _ ...any) (stdsql.Result, error) {
	return nil, d.call("exec context " + query)
}
func (d *callDriver) QueryContext(_ context.Context, query string, _ ...any) (*stdsql.Rows, error) {
	return nil, d.call("query context " + query)
}
func (d *callDriver) Commit() error   { return d.call("commit") }
func (d *callDriver) Rollback() error { return d.call("rollback") }
func (d *callDriver) Close() error    { return d.call("close") }
func (d *callDriver) Dialect() string { return dialect.SQLite }
func (d *callDriver) Tx(context.Context) (dialect.Tx, error) {
	return d, d.call("tx")
}

// beginDriver is one that accepts options as well.
type beginDriver struct{ *callDriver }

func (d beginDriver) BeginTx(context.Context, *stdsql.TxOptions) (dialect.Tx, error) {
	return d.callDriver, d.call("begin tx")
}

type contextConn interface {
	ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error)
}

// statements runs one of each kind.
func statements(ctx context.Context, conn dialect.ExecQuerier) []error {
	_, execErr := conn.(contextConn).ExecContext(ctx, "c", 1)
	_, queryErr := conn.(contextConn).QueryContext(ctx, "d", 1)
	return []error{conn.Exec(ctx, "a", []any{1}, nil), conn.Query(ctx, "b", []any{1}, nil), execErr, queryErr}
}

func TestWrapDriverCalls(t *testing.T) {
	ctx := t.Context()
	inner := &callDriver{}
	var seen []string
	drv := protent.WrapDriver(beginDriver{inner}, func(ctx context.Context, query string, args []any, next func(context.Context) error) error {
		if !slices.Equal(args, []any{1}) {
			t.Errorf("%s has the arguments %v", query, args)
		}
		seen = append(seen, query)
		return next(ctx)
	})
	tx, err := drv.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	begun, err := drv.(interface {
		BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
	}).BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	inner.calls = nil
	for name, conn := range map[string]dialect.ExecQuerier{"driver": drv, "Tx": tx, "BeginTx": begun} {
		seen, inner.calls = nil, nil
		if err := errors.Join(statements(ctx, conn)...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if want := []string{"c", "d", "a", "b"}; !slices.Equal(seen, want) {
			t.Errorf("%s: the interceptor saw %v", name, seen)
		}
		if want := []string{"exec context c", "query context d", "exec a", "query b"}; !slices.Equal(inner.calls, want) {
			t.Errorf("%s: the driver got %v", name, inner.calls)
		}
	}
	seen, inner.calls = nil, nil
	if err := errors.Join(tx.Commit(), begun.Rollback(), drv.Close()); err != nil {
		t.Error(err)
	}
	if want := []string{"commit", "rollback", "close"}; !slices.Equal(inner.calls, want) || len(seen) > 0 {
		t.Errorf("the driver got %v, and the interceptor saw %v", inner.calls, seen)
	}
	if drv.Dialect() != dialect.SQLite {
		t.Errorf("Dialect = %s", drv.Dialect())
	}
}

func TestWrapDriverErrors(t *testing.T) {
	ctx := t.Context()
	refused, failed := errors.New("refused"), errors.New("failed")
	t.Run("interceptor", func(t *testing.T) {
		inner := &callDriver{}
		drv := protent.WrapDriver(inner, func(context.Context, string, []any, func(context.Context) error) error { return refused })
		for _, err := range statements(ctx, drv) {
			if err != refused {
				t.Errorf("err = %v", err)
			}
		}
		if len(inner.calls) > 0 {
			t.Errorf("the driver got %v", inner.calls)
		}
	})
	t.Run("driver", func(t *testing.T) {
		inner := beginDriver{&callDriver{err: failed}}
		drv := protent.WrapDriver(inner, func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error { return next(ctx) })
		for _, err := range statements(ctx, drv) {
			if err != failed {
				t.Errorf("err = %v", err)
			}
		}
		if tx, err := drv.Tx(ctx); tx != nil || err != failed {
			t.Errorf("Tx: %v, %v", tx, err)
		}
	})
}
