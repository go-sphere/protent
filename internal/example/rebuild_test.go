package example_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"ariga.io/atlas/sql/migrate"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/example/db"
	"github.com/go-sphere/protent/runtime"
)

// family returns a table and one that refers to it. A new default of name makes
// SQLite rebuild the first.
func family(on schema.ReferenceOption, name string) []*schema.Table {
	id := func() *schema.Column { return &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true} }
	parent := &schema.Table{Name: "parents", Columns: []*schema.Column{id(), {Name: "name", Type: field.TypeString, Default: name}}}
	child := &schema.Table{Name: "children", Columns: []*schema.Column{id(), {Name: "parent_id", Type: field.TypeInt64, Nullable: true}}}
	parent.PrimaryKey, child.PrimaryKey = parent.Columns[:1], child.Columns[:1]
	child.ForeignKeys = []*schema.ForeignKey{{Symbol: "fk", Columns: child.Columns[1:], RefTable: parent, RefColumns: parent.Columns[:1], OnDelete: on}}
	return []*schema.Table{parent, child}
}

// TestRebuildKeepsReferences: SQLite drops a table to rebuild it. With foreign keys
// on, that deletes or clears the rows that refer to it, and they can only be turned
// off on the connection of the transaction, before it starts.
func TestRebuildKeepsReferences(t *testing.T) {
	if mysqlServer != "" {
		t.Skip("only SQLite rebuilds tables")
	}
	pass := func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error { return next(ctx) }
	drivers := map[string]func(*sql.Driver) dialect.Driver{
		"plain": func(drv *sql.Driver) dialect.Driver { return drv },
		"wrapped": func(drv *sql.Driver) dialect.Driver {
			return protent.WrapDriver(dialect.Debug(protent.WrapDriver(drv, pass), func(...any) {}), pass)
		},
	}
	for name, wrap := range drivers {
		for _, on := range []schema.ReferenceOption{schema.Cascade, schema.SetNull, schema.Restrict} {
			// The keys of a database of ent are dropped in the same migration.
			for _, keep := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s %s keep=%t", name, on, keep), func(t *testing.T) {
					ctx := t.Context()
					pool := openEmpty(t)
					pool.DB().SetMaxIdleConns(-1) // every statement gets a new connection
					drv := wrap(pool)
					if err := runtime.Migrate(ctx, drv, family(on, "a")); err != nil {
						t.Fatal(err)
					}
					for _, stmt := range []string{"INSERT INTO parents (id) VALUES (1)", "INSERT INTO children (parent_id) VALUES (1)"} {
						if _, err := pool.ExecContext(ctx, stmt); err != nil {
							t.Fatal(err)
						}
					}
					var stmts []string
					next := family(on, "b")
					if !keep {
						next[1].ForeignKeys = nil
					}
					if err := runtime.Migrate(ctx, drv, next, recordStatements(&stmts)); err != nil {
						t.Fatal(err)
					}
					if len(stmts) == 0 {
						t.Fatal("the table was not rebuilt")
					}
					if n := references(t, pool); n != 1 {
						t.Errorf("%d of 1 references are left", n)
					}
				})
			}
		}
	}
}

func references(t *testing.T, drv *sql.Driver) (n int) {
	t.Helper()
	if err := drv.DB().QueryRowContext(t.Context(), "SELECT COUNT(parent_id) FROM children").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestMigrateInTx: SQLite cannot turn foreign keys off in a transaction, and MySQL
// ends it with the first statement.
func TestMigrateInTx(t *testing.T) {
	client := open(t)
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		return tx.Debug().Migrate(ctx)
	})
	if !errors.Is(err, protent.ErrTxStarted) {
		t.Errorf("err = %v", err)
	}
}

// foreignDriver hides the pool of a driver.
type foreignDriver struct{ dialect.Driver }

// TestRebuildWithForeignDriver: without access to the pool, the connection cannot be
// chosen, and a rebuild that would delete rows has to fail.
func TestRebuildWithForeignDriver(t *testing.T) {
	if mysqlServer != "" {
		t.Skip("only SQLite rebuilds tables")
	}
	ctx := t.Context()
	pool := openEmpty(t)
	pool.DB().SetMaxIdleConns(-1)
	drv := foreignDriver{pool}
	if err := runtime.Migrate(ctx, drv, family(schema.Cascade, "a")); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"INSERT INTO parents (id) VALUES (1)", "INSERT INTO children (parent_id) VALUES (1)"} {
		if _, err := pool.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.Migrate(ctx, drv, family(schema.Cascade, "b")); err == nil {
		t.Error("the migration did not refuse to rebuild the table")
	}
	if n := references(t, pool); n != 1 {
		t.Errorf("%d of 1 references are left", n)
	}
}

// TestMigrateLeavesForeignKeysOn looks at every connection of the pool.
func TestMigrateLeavesForeignKeysOn(t *testing.T) {
	if mysqlServer != "" {
		t.Skip("only SQLite turns foreign keys off")
	}
	ctx := t.Context()
	drv := openEmpty(t)
	pool := drv.DB()
	const conns = 4
	pool.SetMaxIdleConns(conns)
	check := func() {
		t.Helper()
		for i := range conns {
			conn, err := pool.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			var on bool
			if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil {
				t.Fatal(err)
			}
			if !on {
				t.Errorf("foreign keys are off on connection %d", i)
			}
		}
	}
	check() // and open the connections
	for _, name := range []string{"a", "b"} {
		if err := runtime.Migrate(ctx, drv, family(schema.Cascade, name)); err != nil {
			t.Fatal(err)
		}
		check()
	}
	cancelled, cancel := context.WithCancel(ctx)
	hook := schema.WithApplyHook(func(next schema.Applier) schema.Applier {
		return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
			cancel()
			return next.Apply(ctx, conn, plan)
		})
	})
	if err := runtime.Migrate(cancelled, drv, family(schema.Cascade, "c"), hook); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	check()
}
