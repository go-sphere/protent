package integration_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/setting"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/runtime"
)

func TestWithTx(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	set := func(ctx context.Context, c *db.Client, id string) error {
		return c.Setting.Create().SetId(id).Exec(ctx)
	}
	exists := func(id string) bool {
		t.Helper()
		return must[bool](t)(client.Setting.Query().Where(setting.IdEQ(id)).Exist(ctx))
	}

	t.Run("commit", func(t *testing.T) {
		var saved *dbpb.Setting
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) (err error) {
			if saved, err = tx.Setting.Create().SetId("commit").Save(ctx); err != nil {
				return err
			}
			// An update of one row runs several statements; they must join.
			saved, err = tx.Setting.UpdateOneID("commit").SetValue([]byte("v")).Save(ctx)
			return err
		}, protent.Isolation(stdsql.LevelSerializable))
		if err != nil || !exists("commit") || string(saved.Value) != "v" {
			t.Errorf("err %v, saved %v", err, saved)
		}
	})
	t.Run("error", func(t *testing.T) {
		failure := errors.New("failure")
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if err := set(ctx, tx, "error"); err != nil {
				return err
			}
			if err := tx.Setting.UpdateOneID("error").SetValue([]byte("v")).Exec(ctx); err != nil {
				return err
			}
			return failure
		})
		if err != failure || exists("error") {
			t.Errorf("err = %v; row exists: %v", err, exists("error"))
		}
	})
	t.Run("failed update leaves the transaction usable", func(t *testing.T) {
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if err := tx.Setting.UpdateOneID("none").SetValue(nil).Exec(ctx); !protent.IsNotFound(err) {
				t.Errorf("err = %v", err)
			}
			return set(ctx, tx, "after")
		})
		if err != nil || !exists("after") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("panic", func(t *testing.T) {
		defer func() {
			if p := recover(); p != "boom" {
				t.Errorf("recovered %v", p)
			}
			if exists("panic") {
				t.Error("the row was committed")
			}
		}()
		_ = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if err := set(ctx, tx, "panic"); err != nil {
				t.Error(err)
			}
			panic("boom")
		})
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if err := set(ctx, tx, "cancelled"); err != nil {
				return err
			}
			cancel()
			return ctx.Err()
		})
		if !errors.Is(err, context.Canceled) || errors.Is(err, stdsql.ErrTxDone) || exists("cancelled") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("nested", func(t *testing.T) {
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if _, err := tx.BeginTx(ctx, nil); !errors.Is(err, protent.ErrTxStarted) {
				t.Errorf("BeginTx: %v", err)
			}
			return tx.WithTx(ctx, func(context.Context, *db.Client) error { return nil })
		})
		if !errors.Is(err, protent.ErrTxStarted) {
			t.Errorf("WithTx: %v", err)
		}
	})
	t.Run("closing the client of a transaction", func(t *testing.T) {
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error { return tx.Close() })
		if err != nil || !exists("commit") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestBeginTx(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	tx := must[*db.Tx](t)(client.BeginTx(ctx, nil))
	if _, err := tx.ExecContext(ctx, "INSERT INTO settings (id, value) VALUES ('a', '')"); err != nil {
		t.Fatal(err)
	}
	if ms := must[[]*dbpb.Setting](t)(tx.Setting.Raw(ctx, "SELECT * FROM settings")); len(ms) != 1 {
		t.Errorf("Raw in the transaction returned %d rows", len(ms))
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n := must[int](t)(client.Setting.Query().Count(ctx)); n != 0 {
		t.Errorf("%d rows after the rollback", n)
	}
	tx = must[*db.Tx](t)(client.BeginTx(ctx, &stdsql.TxOptions{Isolation: stdsql.LevelSerializable}))
	if err := tx.Setting.Create().SetId("b").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := must[int](t)(client.Setting.Query().Count(ctx)); n != 1 {
		t.Errorf("%d rows after the commit", n)
	}
}

func TestInTx(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	saved, err := protent.InTx(ctx, client, func(ctx context.Context, tx *db.Client) (*dbpb.Setting, error) {
		return tx.Setting.Create().SetId("a").Save(ctx)
	})
	if err != nil || saved.GetId() != "a" || must[int](t)(client.Setting.Query().Count(ctx)) != 1 {
		t.Errorf("saved %v, err = %v", saved, err)
	}
	failure := errors.New("failure")
	saved, err = protent.InTx(ctx, client, func(ctx context.Context, tx *db.Client) (*dbpb.Setting, error) {
		m, err := tx.Setting.Create().SetId("b").Save(ctx)
		return m, errors.Join(err, failure)
	})
	if saved != nil || !errors.Is(err, failure) || must[int](t)(client.Setting.Query().Count(ctx)) != 1 {
		t.Errorf("saved %v, err = %v", saved, err)
	}
	runs := 0
	_, err = protent.InTx(ctx, client, func(context.Context, *db.Client) (int, error) {
		runs++
		return runs, errors.New("Error 1213 (40001): Deadlock found")
	}, protent.Retry(1))
	if err == nil || runs != 2 {
		t.Errorf("%d runs, err = %v", runs, err)
	}
}

// TestInterruptedStatement: SQLite ends the transaction when a write is
// interrupted, and runs later statements outside of it.
func TestInterruptedStatement(t *testing.T) {
	if !onSQLite {
		t.Skip("a server closes the connection")
	}
	client := open(t)
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		if err := tx.Setting.Create().SetId("before").Exec(ctx); err != nil {
			return err
		}
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		_, err := tx.ExecContext(short, "INSERT INTO settings (id, value) WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT i, '' FROM n")
		if err == nil {
			t.Error("the endless statement ended")
		}
		if err := tx.Setting.Create().SetId("after").Exec(ctx); err == nil {
			t.Error("a statement ran after the transaction")
		}
		return nil // ignores the errors
	})
	if err == nil {
		t.Error("the commit succeeded")
	}
	if ids := must[[]string](t)(client.Setting.Query().IDs(t.Context())); len(ids) != 0 {
		t.Errorf("rows were kept: %q", ids)
	}
}

// TestConnectionsAreReturned: a panic or an error in user code that runs inside a
// statement must not keep a connection.
func TestConnectionsAreReturned(t *testing.T) {
	pool := openEmpty(t)
	var after error
	var boom bool
	client := db.NewClient(protent.WrapDriver(pool, func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		if boom {
			panic("boom")
		}
		return errors.Join(next(ctx), after)
	}))
	ctx := t.Context()
	if err := client.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.Setting.Create().SetId("a").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	after = errors.New("after the statement")
	if _, err := client.Setting.Get(ctx, "a"); !errors.Is(err, after) {
		t.Errorf("Get: %v", err)
	}
	if rows, err := client.QueryContext(ctx, "SELECT 1"); rows != nil || !errors.Is(err, after) { //nolint:rowserrcheck,sqlclosecheck // it fails
		t.Errorf("QueryContext: %v, %v", rows, err)
	}
	boom = true
	func() {
		defer func() { _ = recover() }()
		_, _ = client.Setting.UpdateOneID("a").SetValue(nil).Save(ctx)
	}()
	if n := pool.DB().Stats().InUse; n != 0 {
		t.Errorf("%d connections are still in use", n)
	}
}

// TestDriverWithoutBeginTx: a transaction needs a driver that can start one with
// options.
func TestDriverWithoutBeginTx(t *testing.T) {
	client := db.NewClient(struct{ dialect.Driver }{openEmpty(t)})
	_, err1 := client.BeginTx(t.Context(), nil)
	err2 := client.WithTx(t.Context(), func(context.Context, *db.Client) error { return nil })
	for i, err := range []error{err1, err2} {
		if err == nil || !strings.Contains(err.Error(), "does not support BeginTx") {
			t.Errorf("%d: %v", i, err)
		}
	}
}

// TestWrapDriver runs every kind of call through a wrapped and debugged
// driver, migration included.
func TestWrapDriver(t *testing.T) {
	var seen []string
	var fault error
	drv := protent.WrapDriver(dialect.Debug(openEmpty(t), func(...any) {}), func(ctx context.Context, query string, _ []any, next func(context.Context) error) error {
		seen = append(seen, query)
		if fault != nil {
			return fault
		}
		return next(ctx)
	})
	client := db.NewClient(drv)
	ctx := t.Context()
	if err := client.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)

	seen = nil
	err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		if err := tx.Setting.Create().SetId("a").Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, rebind("DELETE FROM settings WHERE id = ?"), "b"); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id FROM settings")
		if err != nil {
			return err
		}
		return rows.Close()
	}, protent.Isolation(stdsql.LevelSerializable))
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || !strings.HasPrefix(seen[0], "INSERT") || !strings.HasPrefix(seen[1], "DELETE") || !strings.HasPrefix(seen[2], "SELECT") {
		t.Errorf("statements in the transaction: %q", seen)
	}

	fault = errors.New("injected")
	_, err1 := client.Setting.Get(ctx, "a")
	_, err2 := client.Setting.UpdateOneID("a").SetValue([]byte("x")).Save(ctx)
	_, err3 := client.ExecContext(ctx, "DELETE FROM settings")
	_, err4 := client.QueryContext(ctx, "SELECT 1") //nolint:rowserrcheck,sqlclosecheck // it fails
	for i, err := range []error{err1, err2, err3, err4} {
		if !errors.Is(err, fault) {
			t.Errorf("%d: %v", i, err)
		}
	}
}

func TestDebugKeepsTheTransaction(t *testing.T) {
	client := open(t)
	failure := errors.New("failure")
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		tx = tx.Debug()
		if err := tx.Setting.Create().SetId("a").Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.BeginTx(ctx, nil); !errors.Is(err, protent.ErrTxStarted) {
			t.Errorf("BeginTx: %v", err)
		}
		return failure
	})
	if err != failure || must[int](t)(client.Setting.Query().Count(t.Context())) != 0 {
		t.Errorf("err = %v, or the row was committed", err)
	}
}

// lockByUpdate and lockByRead lock the row of a setting in two ways. The second
// one also locks and returns a row before it.
func lockByUpdate(ctx context.Context, tx *db.Client, id string) error {
	return tx.Setting.Update().Where(setting.IdEQ(id)).SetValue([]byte("v")).Exec(ctx)
}

func lockByRead(ctx context.Context, tx *db.Client, id string) error {
	_, err := tx.Setting.Query().Where(setting.IdIn("before "+id, id)).Order(setting.ById()).ForUpdate().All(ctx)
	return err
}

// lockByReport reads the same rows with QueryAs, which does not know the table.
func lockByReport(ctx context.Context, tx *db.Client, id string) error {
	s := sql.Select("id").From(sql.Table(setting.Table)).Where(sql.In("id", "before "+id, id)).OrderBy("id").ForUpdate()
	_, err := protent.QueryAs[dbpb.Setting](ctx, tx, s)
	return err
}

// crossLock runs two transactions that lock two rows in opposite order, so that
// the database ends one of them. The second lock is taken by lock, and fn gets its
// error. The result has the errors of WithTx.
func crossLock(t *testing.T, client *db.Client, lock func(ctx context.Context, tx *db.Client, id string) error, fn func(ctx context.Context, tx *db.Client, err error) error, opts ...protent.TxOption) []error {
	t.Helper()
	if onSQLite {
		t.Skip("SQLite locks the database, not rows")
	}
	ctx := t.Context()
	for _, id := range []string{"before x", "before y", "x", "y"} {
		if err := client.Setting.Create().SetId(id).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var barrier, done sync.WaitGroup
	barrier.Add(2)
	errs := make([]error, 2)
	for i, ids := range [][2]string{{"x", "y"}, {"y", "x"}} {
		done.Go(func() {
			var once sync.Once
			errs[i] = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
				err := lockByUpdate(ctx, tx, ids[0])
				once.Do(func() { barrier.Done(); barrier.Wait() })
				if err != nil {
					return err
				}
				return fn(ctx, tx, lock(ctx, tx, ids[1]))
			}, opts...)
		})
	}
	done.Wait()
	return errs
}

// TestIgnoredDeadlock: the database has rolled back the transaction, and runs
// later statements outside of it. They must not be kept.
func TestIgnoredDeadlock(t *testing.T) {
	for name, lock := range map[string]func(context.Context, *db.Client, string) error{
		"update": lockByUpdate, "read": lockByRead, "report": lockByReport,
	} {
		t.Run(name, func(t *testing.T) {
			client := open(t)
			errs := crossLock(t, client, lock, func(ctx context.Context, tx *db.Client, err error) error {
				if err != nil {
					_ = tx.Setting.Create().SetId("victim").Exec(ctx)
					_, _ = tx.ExecContext(ctx, "INSERT INTO settings (id, value) VALUES ('victim', '')")
				}
				return nil // ignores err
			})
			if (errs[0] == nil) == (errs[1] == nil) {
				t.Errorf("one transaction must fail: %v", errs)
			}
			if must[bool](t)(client.Setting.Query().Where(setting.IdEQ("victim")).Exist(t.Context())) {
				t.Error("a row written after the deadlock was kept")
			}
		})
	}
}

func TestRetryAfterDeadlock(t *testing.T) {
	client := open(t)
	var runs atomic.Int64
	errs := crossLock(t, client, lockByUpdate, func(ctx context.Context, tx *db.Client, err error) error {
		runs.Add(1)
		return err
	}, protent.Retry(3))
	if errs[0] != nil || errs[1] != nil || runs.Load() < 3 {
		t.Errorf("errors %v after %d runs", errs, runs.Load())
	}
}

// TestRetryAfterSnapshotConflict writes a row that changed after the
// transaction read it. SQLite, PostgreSQL and MariaDB with innodb_snapshot_isolation
// refuse that.
func TestRetryAfterSnapshotConflict(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if err := client.Setting.Create().SetId("a").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	for _, retries := range []int{0, 1} {
		runs := 0
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			runs++
			if onMySQL {
				if _, err := tx.ExecContext(ctx, "SET SESSION innodb_snapshot_isolation = ON"); err != nil {
					t.Skip("the server does not have it")
				}
			}
			if _, err := tx.Setting.Get(ctx, "a"); err != nil {
				return err
			}
			if runs == 1 {
				if err := client.Setting.UpdateOneID("a").SetValue(fmt.Appendf(nil, "other %d", retries)).Exec(ctx); err != nil {
					t.Error(err)
				}
			}
			return tx.Setting.UpdateOneID("a").SetValue([]byte("mine")).Exec(ctx)
		}, protent.Retry(retries), protent.Isolation(stdsql.LevelRepeatableRead))
		if (err == nil) != (retries == 1) || runs != retries+1 {
			t.Errorf("Retry(%d): %d runs, err = %v", retries, runs, err)
		}
	}
	if a := must[*dbpb.Setting](t)(client.Setting.Get(ctx, "a")); string(a.Value) != "mine" {
		t.Errorf("value = %q", a.Value)
	}
}

func TestRetry(t *testing.T) {
	deadlock := errors.New("Error 1213 (40001): Deadlock found")
	client := open(t)
	for _, tt := range []struct {
		name          string
		err           error
		retries, runs int
	}{
		{"no option", deadlock, 0, 1},
		{"all fail", deadlock, 2, 3},
		{"lock wait timeout", errors.New("Error 1205 (HY000): Lock wait timeout exceeded"), 1, 2},
		{"another error", errors.New("Error 1062 (23000): Duplicate entry"), 2, 1},
	} {
		runs := 0
		err := client.WithTx(t.Context(), func(context.Context, *db.Client) error {
			runs++
			return fmt.Errorf("service: %w", tt.err)
		}, protent.Retry(tt.retries))
		if !errors.Is(err, tt.err) || runs != tt.runs {
			t.Errorf("%s: %d runs, want %d; err = %v", tt.name, runs, tt.runs, err)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	runs := 0
	err := client.WithTx(ctx, func(context.Context, *db.Client) error {
		runs++
		if runs == 2 {
			cancel()
		}
		return deadlock
	}, protent.Retry(5))
	if err == nil || runs != 2 {
		t.Errorf("cancelled: %d runs, err = %v", runs, err)
	}
}

func TestReadOnly(t *testing.T) {
	client := open(t)
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		if _, err := tx.Setting.Query().All(ctx); err != nil {
			t.Error(err)
		}
		return tx.Setting.Create().SetId("a").Exec(ctx)
	}, protent.ReadOnly())
	if (!onSQLite) != (err != nil) {
		t.Errorf("err = %v; only SQLite must accept the write", err)
	}
}

func TestOnCommitAndOnRollback(t *testing.T) {
	client := open(t)
	failure := errors.New("failure")
	var got []string
	register := func(c *db.Client) {
		c.OnCommit(func() { got = append(got, "commit 1") })
		c.OnRollback(func() { got = append(got, "rollback 1") })
		c.OnCommit(func() { got = append(got, "commit 2") })
		c.OnRollback(func() { got = append(got, "rollback 2") })
	}
	committed, rolledBack := []string{"commit 1", "commit 2"}, []string{"rollback 1", "rollback 2"}
	check := func(name string, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
		got = nil
	}
	withTx := func(ctx context.Context, fn func(tx *db.Client) error, opts ...protent.TxOption) error {
		return client.WithTx(ctx, func(_ context.Context, tx *db.Client) error {
			register(tx)
			if len(got) != 0 {
				t.Errorf("ran in the transaction: %q", got)
			}
			return fn(tx)
		}, opts...)
	}

	register(client)
	check("no transaction", committed)

	if err := withTx(t.Context(), func(*db.Client) error { return nil }); err != nil {
		t.Error(err)
	}
	check("commit", committed)

	if err := withTx(t.Context(), func(*db.Client) error { return failure }); err != failure {
		t.Error(err)
	}
	check("error", rolledBack)

	func() {
		defer func() { _ = recover() }()
		_ = withTx(t.Context(), func(*db.Client) error { panic("boom") })
	}()
	check("panic", rolledBack)

	ctx, cancel := context.WithCancel(t.Context())
	if err := withTx(ctx, func(*db.Client) error { cancel(); return nil }); err == nil {
		t.Error("the commit of a cancelled transaction succeeded")
	}
	check("failed commit", rolledBack)

	runs := 0
	err := client.WithTx(t.Context(), func(_ context.Context, tx *db.Client) error {
		register(tx)
		if runs++; runs == 1 {
			return errors.New("Error 1213 (40001): Deadlock found")
		}
		return nil
	}, protent.Retry(1))
	if err != nil {
		t.Error(err)
	}
	check("retry", slices.Concat(rolledBack, committed))

	tx := must[*db.Tx](t)(client.BeginTx(t.Context(), nil))
	register(tx.Client)
	if err := tx.Commit(); err != nil {
		t.Error(err)
	}
	if err := tx.Rollback(); !errors.Is(err, stdsql.ErrTxDone) {
		t.Errorf("Rollback after Commit: %v", err)
	}
	check("rollback after commit", committed)

	// A function may register another one: the outcome is known by then.
	if err := withTx(t.Context(), func(tx *db.Client) error {
		tx.OnCommit(func() { register(tx) })
		return nil
	}); err != nil {
		t.Error(err)
	}
	check("nested", slices.Concat(committed, committed))

	// The transaction is found behind the drivers around it.
	if err := withTx(t.Context(), func(tx *db.Client) error { register(tx.Debug()); return failure }); err != failure {
		t.Error(err)
	}
	check("debug", slices.Concat(rolledBack, rolledBack))
	err = runtime.WithTx(t.Context(), openEmpty(t), func(_ context.Context, drv dialect.Driver) error {
		register(db.NewClient(protent.WrapDriver(drv, nil)))
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	check("wrapped", committed)
}

func TestObserveTxAndOpInfo(t *testing.T) {
	var (
		mu     sync.Mutex
		events []protent.TxEvent
		ops    []protent.OpInfo
	)
	recordOp := func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		if info, ok := protent.OpInfoFromContext(ctx); ok {
			mu.Lock()
			ops = append(ops, info)
			mu.Unlock()
		}
		return next(ctx)
	}
	recordTx := func(_ context.Context, ev protent.TxEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	// Compose ObserveTx outside WrapDriver so WrapDriver sees TxID/Attempt attached by ObserveTx/runtime.
	drv := protent.ObserveTx(protent.WrapDriver(openEmpty(t), recordOp), recordTx)
	client := db.NewClient(drv)
	ctx := t.Context()
	if err := client.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	migrateOps := slices.Clone(ops)
	ops = nil
	events = nil
	mu.Unlock()
	if len(migrateOps) == 0 || !slices.ContainsFunc(migrateOps, func(info protent.OpInfo) bool {
		return info.Op == "migrate" && info.Dialect == drv.Dialect()
	}) {
		t.Errorf("migrate OpInfo missing: %+v", migrateOps)
	}

	t.Run("operations outside tx", func(t *testing.T) {
		mu.Lock()
		ops = nil
		mu.Unlock()
		if err := client.Setting.Create().SetId("op1").SetValue([]byte("v")).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := client.Setting.Create().SetId("op1").SetValue([]byte("v2")).OnConflictColumns(setting.FieldId).UpdateNewValues().Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := client.Setting.Update().Where(setting.IdEQ("op1")).SetValue([]byte("v3")).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Setting.Query().Where(setting.IdEQ("op1")).All(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Setting.Query().Aggregate(protent.Count()).Int(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := protent.QueryAs[dbpb.Setting](ctx, client, sql.Expr("SELECT id FROM settings")); err != nil {
			t.Fatal(err)
		}
		if _, err := protent.RawAs[dbpb.Setting](ctx, client, "SELECT id FROM settings"); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Setting.Delete().Where(setting.IdEQ("op1")).Exec(ctx); err != nil {
			t.Fatal(err)
		}

		wantOps := []string{"insert into", "upsert into", "update", "query", "aggregate", "query", "raw", "delete from"}
		mu.Lock()
		got := slices.Clone(ops)
		mu.Unlock()
		if len(got) != len(wantOps) {
			t.Fatalf("got %d ops %+v, want %d (%v)", len(got), got, len(wantOps), wantOps)
		}
		for i, wantOp := range wantOps {
			if got[i].Op != wantOp || got[i].TxID != 0 || got[i].Attempt != 0 {
				t.Errorf("op[%d] = %+v, want Op=%q TxID=0 Attempt=0", i, got[i], wantOp)
			}
		}
	})

	t.Run("commit and OpInfo inside WithTx", func(t *testing.T) {
		mu.Lock()
		events, ops = nil, nil
		mu.Unlock()

		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if err := tx.Setting.Create().SetId("c1").Exec(ctx); err != nil {
				return err
			}
			_, err := tx.Setting.Query().Where(setting.IdEQ("c1")).All(ctx)
			return err
		}, protent.Isolation(stdsql.LevelSerializable))
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		evs, recorded := slices.Clone(events), slices.Clone(ops)
		mu.Unlock()
		if len(evs) != 2 || evs[0].Phase != protent.TxBegin || evs[1].Phase != protent.TxCommit || evs[1].Err != nil {
			t.Fatalf("events = %+v", evs)
		}
		if evs[0].TxID == 0 || evs[0].TxID != evs[1].TxID || evs[0].Attempt != 1 || evs[0].Isolation != stdsql.LevelSerializable {
			t.Errorf("event metadata mismatch: %+v", evs)
		}
		if len(recorded) != 2 || recorded[0].TxID != evs[0].TxID || recorded[0].Attempt != 1 || recorded[0].Table != setting.Table {
			t.Errorf("recorded OpInfo inside tx: %+v", recorded)
		}
	})

	t.Run("rollback and BeginTx raw calls", func(t *testing.T) {
		mu.Lock()
		events, ops = nil, nil
		mu.Unlock()

		tx := must[*db.Tx](t)(client.BeginTx(ctx, &stdsql.TxOptions{ReadOnly: onPostgres}))
		rows, err := tx.QueryContext(ctx, "SELECT id FROM settings")
		if err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}

		mu.Lock()
		evs, recorded := slices.Clone(events), slices.Clone(ops)
		mu.Unlock()
		if len(evs) != 2 || evs[0].Phase != protent.TxBegin || evs[1].Phase != protent.TxRollback || evs[0].ReadOnly != onPostgres {
			t.Fatalf("BeginTx events = %+v", evs)
		}
		if len(recorded) != 1 || recorded[0].TxID != evs[0].TxID || recorded[0].Attempt != 1 {
			t.Errorf("BeginTx QueryContext OpInfo = %+v", recorded)
		}
	})

	t.Run("retries track attempt with same TxID", func(t *testing.T) {
		mu.Lock()
		events, ops = nil, nil
		mu.Unlock()

		runs := 0
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			runs++
			_ = tx.Setting.Create().SetId(fmt.Sprintf("retry-%d", runs)).Exec(ctx)
			if runs == 1 {
				return errors.New("Error 1213 (40001): Deadlock found")
			}
			return nil
		}, protent.Retry(2))
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		evs, recorded := slices.Clone(events), slices.Clone(ops)
		mu.Unlock()
		if len(evs) != 4 {
			t.Fatalf("expected 4 events (begin/rollback, begin/commit), got %+v", evs)
		}
		if evs[0].Phase != protent.TxBegin || evs[1].Phase != protent.TxRollback || evs[0].Attempt != 1 || evs[1].Attempt != 1 {
			t.Errorf("attempt 1 events = %+v", evs[:2])
		}
		if evs[2].Phase != protent.TxBegin || evs[3].Phase != protent.TxCommit || evs[2].Attempt != 2 || evs[3].Attempt != 2 {
			t.Errorf("attempt 2 events = %+v", evs[2:])
		}
		if evs[0].TxID == 0 || evs[0].TxID != evs[2].TxID {
			t.Errorf("expected same non-zero TxID across WithTx retries, got %d vs %d", evs[0].TxID, evs[2].TxID)
		}
		if len(recorded) != 2 || recorded[0].Attempt != 1 || recorded[0].TxID != evs[0].TxID || recorded[1].Attempt != 2 || recorded[1].TxID != evs[2].TxID {
			t.Errorf("retry OpInfo = %+v", recorded)
		}
	})

	t.Run("WrapDriver outside ObserveTx also works", func(t *testing.T) {
		c2 := db.NewClient(protent.WrapDriver(protent.ObserveTx(openEmpty(t), recordTx), recordOp))
		if err := c2.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		events, ops = nil, nil
		mu.Unlock()
		err := c2.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			return tx.Setting.Create().SetId("w").Exec(ctx)
		})
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		evs := slices.Clone(events)
		mu.Unlock()
		if len(evs) != 2 || evs[0].Phase != protent.TxBegin || evs[1].Phase != protent.TxCommit {
			t.Errorf("events = %+v", evs)
		}
	})

	t.Run("ctx inside WithTx does not taint outer client or independent BeginTx", func(t *testing.T) {
		var (
			mu2     sync.Mutex
			ops2    []protent.OpInfo
			events2 []protent.TxEvent
		)
		recordOp2 := func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
			if info, ok := protent.OpInfoFromContext(ctx); ok {
				mu2.Lock()
				ops2 = append(ops2, info)
				mu2.Unlock()
			}
			return next(ctx)
		}
		recordTx2 := func(_ context.Context, ev protent.TxEvent) {
			mu2.Lock()
			events2 = append(events2, ev)
			mu2.Unlock()
		}
		c2 := db.NewClient(protent.ObserveTx(protent.WrapDriver(openEmpty(t), recordOp2), recordTx2))
		if err := c2.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		events, ops = nil, nil
		mu.Unlock()
		mu2.Lock()
		events2, ops2 = nil, nil
		mu2.Unlock()

		var tx2 *db.Tx
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			if err := tx.Setting.Create().SetId("iso-tx").Exec(ctx); err != nil {
				return err
			}
			// Using outer non-tx client with callback ctx must report TxID=0, Attempt=0.
			if _, err := client.Setting.Query().Count(ctx); err != nil {
				return err
			}
			// Starting an independent BeginTx on another client with callback ctx must get its own TxID.
			var err error
			tx2, err = c2.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			rows, err := tx2.QueryContext(ctx, "SELECT id FROM settings")
			if err != nil {
				_ = tx2.Rollback()
				return err
			}
			_ = rows.Close()
			return tx2.Rollback()
		})
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		evs1, recorded1 := slices.Clone(events), slices.Clone(ops)
		mu.Unlock()
		mu2.Lock()
		evs2, recorded2 := slices.Clone(events2), slices.Clone(ops2)
		mu2.Unlock()

		if len(evs1) != 2 || evs1[0].TxID == 0 {
			t.Fatalf("evs1 = %+v", evs1)
		}
		if len(recorded1) != 2 {
			t.Fatalf("recorded1 = %+v, want 2 ops (tx insert + outer count)", recorded1)
		}
		if recorded1[0].TxID != evs1[0].TxID || recorded1[0].Attempt != 1 {
			t.Errorf("tx op OpInfo = %+v, want TxID=%d Attempt=1", recorded1[0], evs1[0].TxID)
		}
		if recorded1[1].TxID != 0 || recorded1[1].Attempt != 0 {
			t.Errorf("outer client op OpInfo = %+v, want TxID=0 Attempt=0", recorded1[1])
		}
		if len(evs2) != 2 || evs2[0].TxID == 0 || evs2[0].TxID == evs1[0].TxID || evs2[0].Attempt != 1 {
			t.Errorf("independent BeginTx events = %+v (outer TxID=%d)", evs2, evs1[0].TxID)
		}
		if len(recorded2) != 1 || recorded2[0].TxID != evs2[0].TxID || recorded2[0].Attempt != 1 {
			t.Errorf("independent BeginTx op OpInfo = %+v, want TxID=%d Attempt=1", recorded2, evs2[0].TxID)
		}
	})
}
