package integration_test

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"ariga.io/atlas/sql/migrate"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/integration/db"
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
	if !onSQLite {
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
	if !onSQLite {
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
	if !onSQLite {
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
	hook := runtime.WithSchemaOptions(schema.WithApplyHook(func(next schema.Applier) schema.Applier {
		return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
			cancel()
			return next.Apply(ctx, conn, plan)
		})
	}))
	if err := runtime.Migrate(cancelled, drv, family(schema.Cascade, "c"), hook); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	check()
}

// TestRebuildKeepsTheRest: SQLite rebuilds a table to change a column. What the tables of
// the messages do not mention has to survive that.
func TestRebuildKeepsTheRest(t *testing.T) {
	if !onSQLite {
		t.Skip("only SQLite rebuilds tables")
	}
	for _, name := range []string{"Migrate", "WriteMigration"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			drv := openEmpty(t)
			pool := drv.DB()
			if err := runtime.Migrate(ctx, drv, family(schema.Cascade, "a")); err != nil {
				t.Fatal(err)
			}
			for _, stmt := range []string{
				"CREATE TABLE log (entry TEXT)",
				"CREATE TRIGGER `on parent` AFTER INSERT ON parents BEGIN INSERT INTO log VALUES ('parent; ' || NEW.name); END",
				"CREATE TRIGGER on_child AFTER INSERT ON children BEGIN INSERT INTO log SELECT 'child of ' || name FROM parents WHERE id = NEW.parent_id; END",
				"CREATE VIEW names AS SELECT name FROM parents",
				"ALTER TABLE parents ADD COLUMN removed TEXT NOT NULL DEFAULT 'none'",
				"CREATE INDEX by_removed ON parents (removed) WHERE removed <> 'none'",
				"INSERT INTO parents (id, name, removed) VALUES (1, 'one', 'kept'), (10, 'ten', 'kept')",
				"DELETE FROM parents WHERE id = 10",
				"DELETE FROM log",
			} {
				if _, err := pool.ExecContext(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			next := family(schema.Cascade, "b")
			if name == "Migrate" {
				if err := runtime.Migrate(ctx, drv, next); err != nil {
					t.Fatal(err)
				}
			} else {
				var script bytes.Buffer
				if err := runtime.WriteMigration(ctx, drv, &script, next); err != nil {
					t.Fatal(err)
				}
				if err := runScript(ctx, db.NewClient(drv), script.String()); err != nil {
					t.Fatal(err)
				}
			}
			var stmts []string
			if err := runtime.Migrate(ctx, drv, next, recordStatements(&stmts)); err != nil || len(stmts) > 0 {
				t.Errorf("a repeated migration: %v, %v", stmts, err)
			}
			text := func(query string) string {
				t.Helper()
				var out stdsql.NullString
				if err := pool.QueryRowContext(ctx, query).Scan(&out); err != nil {
					t.Errorf("%s: %v", query, err)
				}
				return out.String
			}
			if got := text("SELECT removed FROM parents WHERE id = 1"); got != "kept" {
				t.Errorf("the column without a field has %q", got)
			}
			if got := text("SELECT sql FROM sqlite_master WHERE name = 'by_removed'"); !strings.Contains(got, "WHERE") {
				t.Errorf("the index of that column is %q", got)
			}
			if got := text("INSERT INTO parents DEFAULT VALUES RETURNING id"); got != "11" {
				t.Errorf("the next key is %s: that of a deleted row is used again", got)
			}
			text("INSERT INTO children (parent_id) VALUES (11) RETURNING id")
			if got := text("SELECT group_concat(entry, ', ') FROM log"); got != "parent; b, child of b" {
				t.Errorf("the triggers wrote %q", got)
			}
			if got := text("SELECT group_concat(name) FROM names"); got != "one,b" {
				t.Errorf("the view has %q", got)
			}
			if got := text("PRAGMA legacy_alter_table"); got != "0" {
				t.Error("the connection has another setting")
			}
		})
	}
}

// TestRebuildOfAForeignTable: the table has a constraint, a key and columns that Migrate
// would not have created. They stay, unless the caller wants the columns to go.
func TestRebuildOfAForeignTable(t *testing.T) {
	if !onSQLite {
		t.Skip("only SQLite rebuilds tables")
	}
	code := &schema.Column{Name: "code", Type: field.TypeString}
	tables := []*schema.Table{{
		Name:       "items",
		Columns:    []*schema.Column{code, {Name: "name", Type: field.TypeString, Default: "new"}},
		PrimaryKey: []*schema.Column{code},
	}}
	for name, tt := range map[string]struct {
		opts []protent.MigrateOption
		want string
	}{
		"keep": {want: "code,name,sku,size,area items_sku,by_size"},
		"drop": {opts: []protent.MigrateOption{protent.DropColumns()}, want: "code,name "},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			drv := openEmpty(t)
			for _, stmt := range []string{
				"CREATE TABLE items (code text NOT NULL PRIMARY KEY, name text NOT NULL DEFAULT 'old', sku text NOT NULL UNIQUE, size integer NOT NULL, area integer AS (size * size) STORED)",
				"CREATE INDEX by_size ON items (size DESC)",
				"INSERT INTO items (code, sku, size) VALUES ('a', 'x', 3)",
			} {
				if _, err := drv.ExecContext(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := runtime.Migrate(ctx, drv, tables, tt.opts...); err != nil {
					t.Fatal(err)
				}
			}
			var got string
			if err := drv.DB().QueryRowContext(ctx, `SELECT (SELECT group_concat(name) FROM pragma_table_xinfo('items')) || ' ' ||
				COALESCE((SELECT group_concat(name) FROM sqlite_master WHERE type = 'index' AND sql IS NOT NULL), '')`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("the table has %q, want %q", got, tt.want)
			}
			if name == "drop" {
				return
			}
			var area int
			if err := drv.DB().QueryRowContext(ctx, "SELECT area FROM items WHERE sku = 'x'").Scan(&area); err != nil || area != 9 {
				t.Errorf("the row has the area %d, %v", area, err)
			}
		})
	}
}
