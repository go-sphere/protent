package example_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/internal/example/db"
	"github.com/go-sphere/protent/internal/example/db/setting"
	"github.com/go-sphere/protent/internal/example/dbpb"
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
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE id = ?", "b"); err != nil {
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
