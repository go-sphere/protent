package protent_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/internal/opctx"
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

func TestOpInfoAndOpCtx(t *testing.T) {
	if _, ok := protent.OpInfoFromContext(nil); ok { //nolint:staticcheck // testing nil context safety
		t.Fatal("OpInfoFromContext(nil) should be false")
	}
	if _, ok := protent.OpInfoFromContext(t.Context()); ok {
		t.Fatal("OpInfoFromContext(empty) should be false")
	}

	ctx := opctx.WithTx(t.Context(), 42, 2)
	ctx = opctx.With(ctx, opctx.Info{Dialect: dialect.Postgres, Table: "orders", Op: "insert into"})
	info, ok := protent.OpInfoFromContext(ctx)
	if !ok {
		t.Fatal("OpInfoFromContext returned false")
	}
	want := protent.OpInfo{Dialect: dialect.Postgres, Table: "orders", Op: "insert into", TxID: 42, Attempt: 2}
	if info != want {
		t.Fatalf("OpInfo = %+v, want %+v", info, want)
	}

	// WithTx preserves existing Dialect/Table/Op while updating TxID and Attempt.
	ctx2 := opctx.WithTx(ctx, 43, 3)
	info2, ok := protent.OpInfoFromContext(ctx2)
	if !ok {
		t.Fatal("OpInfoFromContext returned false after WithTx")
	}
	want2 := protent.OpInfo{Dialect: dialect.Postgres, Table: "orders", Op: "insert into", TxID: 43, Attempt: 3}
	if info2 != want2 {
		t.Fatalf("OpInfo after WithTx = %+v, want %+v", info2, want2)
	}
}

func TestObserveTx(t *testing.T) {
	ctx := t.Context()

	t.Run("nil observer is no-op", func(t *testing.T) {
		inner := &callDriver{}
		if got := protent.ObserveTx(inner, nil); got != inner {
			t.Fatalf("ObserveTx(drv, nil) = %T, want inner", got)
		}
	})

	t.Run("commit and trailing rollback emit once", func(t *testing.T) {
		inner := beginDriver{&callDriver{}}
		var events []protent.TxEvent
		var infos []protent.OpInfo
		drv := protent.ObserveTx(inner, func(ctx context.Context, ev protent.TxEvent) {
			events = append(events, ev)
			if info, ok := protent.OpInfoFromContext(ctx); ok {
				infos = append(infos, info)
			}
		})

		tx, err := drv.(interface {
			BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
		}).BeginTx(ctx, &stdsql.TxOptions{Isolation: stdsql.LevelSerializable, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(statements(ctx, drv)...); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(statements(ctx, tx)...); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		// Trailing defer Rollback() must not emit a second terminal event.
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}

		if len(events) != 2 {
			t.Fatalf("got %d events, want 2: %+v", len(events), events)
		}
		if events[0].Phase != protent.TxBegin || events[0].Duration != 0 || events[0].Err != nil ||
			events[0].TxID != 1 || events[0].Attempt != 1 ||
			events[0].Isolation != stdsql.LevelSerializable || !events[0].ReadOnly ||
			events[0].Dialect != dialect.SQLite {
			t.Fatalf("unexpected begin event: %+v", events[0])
		}
		if events[1].Phase != protent.TxCommit || events[1].Err != nil ||
			events[1].TxID != 1 || events[1].Attempt != 1 {
			t.Fatalf("unexpected commit event: %+v", events[1])
		}
		if len(infos) != 2 || infos[0].TxID != 1 || infos[1].TxID != 1 {
			t.Fatalf("unexpected op infos: %+v", infos)
		}
		if want := []string{
			"begin tx",
			"exec context c", "query context d", "exec a", "query b",
			"exec context c", "query context d", "exec a", "query b",
			"commit", "rollback",
		}; !slices.Equal(inner.calls, want) {
			t.Fatalf("inner calls = %v, want %v", inner.calls, want)
		}
	})

	t.Run("rollback propagates pre-attached TxID and Attempt", func(t *testing.T) {
		inner := beginDriver{&callDriver{}}
		var events []protent.TxEvent
		drv := protent.ObserveTx(inner, func(_ context.Context, ev protent.TxEvent) {
			events = append(events, ev)
		})
		txCtx := opctx.WithTx(ctx, 99, 3)
		tx, err := drv.Tx(txCtx)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if len(events) != 2 || events[0].Phase != protent.TxBegin || events[1].Phase != protent.TxRollback {
			t.Fatalf("events = %+v", events)
		}
		if events[1].TxID != 99 || events[1].Attempt != 3 {
			t.Fatalf("TxID/Attempt = %d/%d, want 99/3", events[1].TxID, events[1].Attempt)
		}
		if want := "begin"; events[0].Phase.String() != want {
			t.Errorf("Phase.String() = %q", events[0].Phase.String())
		}
		if want := "rollback"; events[1].Phase.String() != want {
			t.Errorf("Phase.String() = %q", events[1].Phase.String())
		}
		if want := "commit"; protent.TxCommit.String() != want {
			t.Errorf("TxCommit.String() = %q", protent.TxCommit.String())
		}
	})

	t.Run("begin error emits TxBegin with error", func(t *testing.T) {
		failed := errors.New("begin failed")
		inner := beginDriver{&callDriver{err: failed}}
		var events []protent.TxEvent
		drv := protent.ObserveTx(inner, func(_ context.Context, ev protent.TxEvent) {
			events = append(events, ev)
		})
		tx, err := drv.(interface {
			BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
		}).BeginTx(ctx, nil)
		if tx != nil || !errors.Is(err, failed) {
			t.Fatalf("BeginTx = (%v, %v), want (nil, %v)", tx, err, failed)
		}
		if len(events) != 1 || events[0].Phase != protent.TxBegin || !errors.Is(events[0].Err, failed) {
			t.Fatalf("events = %+v", events)
		}

		// Driver without BeginTx also emits TxBegin with error.
		noBegin := protent.ObserveTx(&callDriver{}, func(_ context.Context, ev protent.TxEvent) {
			events = append(events, ev)
		})
		_, err = noBegin.(interface {
			BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
		}).BeginTx(ctx, nil)
		if err == nil {
			t.Fatal("expected error for missing BeginTx")
		}
		if len(events) != 2 || events[1].Phase != protent.TxBegin || events[1].Err == nil {
			t.Fatalf("events = %+v", events)
		}
	})

	t.Run("composes with WrapDriver in both orders and supports Unwrap/Rewrap", func(t *testing.T) {
		for _, order := range []string{"observe-outer", "wrap-outer"} {
			t.Run(order, func(t *testing.T) {
				inner := beginDriver{&callDriver{}}
				var seen []string
				var phases []protent.TxPhase
				var txIDs []uint64
				interceptor := func(ctx context.Context, query string, _ []any, next func(context.Context) error) error {
					seen = append(seen, query)
					if info, ok := protent.OpInfoFromContext(ctx); ok {
						txIDs = append(txIDs, info.TxID)
					}
					return next(ctx)
				}
				observer := func(_ context.Context, ev protent.TxEvent) {
					phases = append(phases, ev.Phase)
				}
				var drv dialect.Driver
				if order == "observe-outer" {
					drv = protent.ObserveTx(protent.WrapDriver(inner, interceptor), observer)
				} else {
					drv = protent.WrapDriver(protent.ObserveTx(inner, observer), interceptor)
				}

				tx, err := drv.(interface {
					BeginTx(ctx context.Context, opts *stdsql.TxOptions) (dialect.Tx, error)
				}).BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(statements(ctx, tx)...); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				if want := []string{"c", "d", "a", "b"}; !slices.Equal(seen, want) {
					t.Errorf("interceptor saw %v, want %v", seen, want)
				}
				if want := []protent.TxPhase{protent.TxBegin, protent.TxCommit}; !slices.Equal(phases, want) {
					t.Errorf("phases = %v, want %v", phases, want)
				}
				if order == "observe-outer" {
					// ObserveTx enriches ctx on observedTx before forwarding to inner WrapDriver.
					if want := []uint64{1, 1, 1, 1}; !slices.Equal(txIDs, want) {
						t.Errorf("txIDs = %v, want %v", txIDs, want)
					}
				}

				// Unwrap + Rewrap preserves wrappers on a new driver.
				other := beginDriver{&callDriver{}}
				u1 := drv.(interface{ Unwrap() dialect.Driver }).Unwrap()
				u2 := u1.(interface{ Unwrap() dialect.Driver }).Unwrap()
				if u2 != inner {
					t.Fatalf("Unwrap chain did not reach inner driver")
				}
				rewrapped1 := u1.(interface {
					Rewrap(dialect.Driver) dialect.Driver
				}).Rewrap(other)
				rewrapped := drv.(interface {
					Rewrap(dialect.Driver) dialect.Driver
				}).Rewrap(rewrapped1)
				seen = nil
				phases = nil
				tx2, err := rewrapped.Tx(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := tx2.Exec(ctx, "rewrapped", []any{1}, nil); err != nil {
					t.Fatal(err)
				}
				if err := tx2.Rollback(); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(seen, []string{"rewrapped"}) {
					t.Errorf("rewrapped interceptor saw %v", seen)
				}
				if !slices.Equal(phases, []protent.TxPhase{protent.TxBegin, protent.TxRollback}) {
					t.Errorf("rewrapped phases = %v", phases)
				}
			})
		}
	})
}
