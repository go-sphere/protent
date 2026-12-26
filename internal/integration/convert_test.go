package integration_test

import (
	"io"
	"strings"
	"testing"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/alert"
	"github.com/go-sphere/protent/internal/integration/db/migrate"
	"github.com/go-sphere/protent/internal/integration/names"
	"github.com/go-sphere/protent/runtime"
)

// numbered returns the tables with the level of an alert as a number, as they were before
// the enum got enum_string.
func numbered(t *testing.T) []*schema.Table {
	t.Helper()
	tables := must[[]*schema.Table](t)(schema.CopyTables(migrate.Tables))
	for _, table := range tables {
		for _, c := range table.Columns {
			if table.Name == alert.Table && c.Name == alert.FieldLevel {
				c.Type, c.Default, c.Enums = field.TypeInt32, 0, nil
				return tables
			}
		}
	}
	t.Fatal("there is no such column")
	return nil
}

// TestEnumBecomesString: the numbers in the column are not the strings of the enum, and
// after the migration no row could be read.
func TestEnumBecomesString(t *testing.T) {
	ctx := t.Context()
	client := db.NewClient(openEmpty(t))
	drv := client.Driver()
	if err := runtime.Migrate(ctx, drv, numbered(t)); err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := client.ExecContext(ctx, rebind(query)); err != nil {
			t.Fatal(err)
		}
	}
	insert, args := sql.Dialect(drv.Dialect()).Insert(alert.Table).Columns(alert.FieldLevel).Values(names.Level_LEVEL_HIGH).Query()
	if err := drv.Exec(ctx, insert, args, nil); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"Migrate": client.Migrate(ctx), "WriteMigration": client.WriteMigration(ctx, io.Discard)} {
		if err == nil || !strings.Contains(err.Error(), `"level"`) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Nothing has changed, so the old version still works.
	var stmts []string
	if err := runtime.Migrate(ctx, drv, numbered(t), recordStatements(&stmts)); err != nil || len(stmts) > 0 {
		t.Errorf("the tables have changed: %v, %v", stmts, err)
	}

	// What the README says to do.
	switch {
	case onMySQL:
		exec("ALTER TABLE `alerts` MODIFY `level` varchar(255) NOT NULL DEFAULT 'none'")
	case onPostgres:
		exec("ALTER TABLE `alerts` ALTER `level` DROP DEFAULT, ALTER `level` TYPE varchar")
	}
	exec("UPDATE `alerts` SET `level` = CASE `level` WHEN '1' THEN 'high' ELSE 'none' END")
	if err := client.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)
	if m := must[*names.Alert](t)(client.Alert.Query().Only(ctx)); m.Level != names.Level_LEVEL_HIGH {
		t.Errorf("the level is %v", m.Level)
	}
}

func TestEnumOfAnEmptyTableBecomesString(t *testing.T) {
	client := db.NewClient(openEmpty(t))
	if err := runtime.Migrate(t.Context(), client.Driver(), numbered(t)); err != nil {
		t.Fatal(err)
	}
	if err := client.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)
}

// TestStringBecomesNumber: SQLite would keep the text in the column of numbers. The other
// databases refuse it.
func TestStringBecomesNumber(t *testing.T) {
	tables := func(typ field.Type, value any) []*schema.Table {
		id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
		return []*schema.Table{{
			Name:       "items",
			Columns:    []*schema.Column{id, {Name: "size", Type: typ, Default: value}},
			PrimaryKey: []*schema.Column{id},
		}}
	}
	for value, ok := range map[string]bool{"12": true, "-3": true, "large": false} {
		t.Run(value, func(t *testing.T) {
			ctx := t.Context()
			drv := openEmpty(t)
			if err := runtime.Migrate(ctx, drv, tables(field.TypeString, "")); err != nil {
				t.Fatal(err)
			}
			insert, args := sql.Dialect(drv.Dialect()).Insert("items").Columns("size").Values(value).Query()
			if err := drv.Exec(ctx, insert, args, nil); err != nil {
				t.Fatal(err)
			}
			err := runtime.Migrate(ctx, drv, tables(field.TypeInt32, 0))
			if drv.Dialect() == dialect.Postgres {
				ok = false // it converts no string without USING
			}
			if (err == nil) != ok {
				t.Errorf("Migrate: %v", err)
			}
		})
	}
}
