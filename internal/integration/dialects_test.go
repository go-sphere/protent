package integration_test

import (
	"context"
	"math/rand/v2"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/entsql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/sample"
	"github.com/go-sphere/protent/runtime"
)

// TestTxAfterAnError: PostgreSQL gives up a transaction after any error. A function
// that ignores the error must not lose its writes without a word.
func TestTxAfterAnError(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	create := func(c *db.Client, code string) error { return c.Sample.Create().SetCode(code).Exec(ctx) }
	if err := create(client, "a"); err != nil {
		t.Fatal(err)
	}
	var second error
	err := client.WithTx(ctx, func(_ context.Context, tx *db.Client) error {
		if err := create(tx, "a"); !protent.IsConstraintError(err) {
			t.Errorf("the same code again: %v", err)
		}
		second = create(tx, "b")
		return nil
	})
	if (second != nil) != onPostgres || (err != nil) != onPostgres {
		t.Errorf("statement after the error: %v; commit: %v", second, err)
	}
	if exists := must[bool](t)(client.Sample.Query().Where(sample.CodeEQ("b")).Exist(ctx)); exists == onPostgres {
		t.Errorf("b exists: %v", exists)
	}
}

// TestOwnIDs: a row with an ID of its own does not move the sequence of PostgreSQL.
// The statement that does is in the README.
func TestOwnIDs(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if err := client.Sample.Create().SetId(1).SetCode("own").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if onPostgres {
		if err := client.Sample.Create().SetCode("taken").Exec(ctx); !protent.IsConstraintError(err) {
			t.Errorf("the sequence is after the ID: %v", err)
		}
		if _, err := client.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence('samples', 'id'), (SELECT MAX(id) FROM samples))"); err != nil {
			t.Fatal(err)
		}
	}
	if m, err := client.Sample.Create().SetCode("next").Save(ctx); err != nil || m.Id <= 1 {
		t.Errorf("got %v, %v", m, err)
	}
}

// TestPrefixOfLongValues: an index with a prefix accepts a value that is too long for
// an index.
func TestPrefixOfLongValues(t *testing.T) {
	body := make([]rune, 20000) // random, because PostgreSQL compresses
	for i := range body {
		body[i] = 'a' + rand.N[rune](26)
	}
	for name, columns := range map[string][]int{"first": {2, 1}, "last": {1, 2}} {
		t.Run(name, func(t *testing.T) {
			drv := openEmpty(t)
			tables := notes(func(t *schema.Table, idx *schema.Index) {
				idx.Columns = []*schema.Column{t.Columns[columns[0]], t.Columns[columns[1]]}
				idx.Annotation = &entsql.IndexAnnotation{PrefixColumns: map[string]uint{"body": 20}}
			})
			if err := runtime.Migrate(t.Context(), drv, tables); err != nil {
				t.Fatal(err)
			}
			if _, err := drv.ExecContext(t.Context(), rebind("INSERT INTO notes (body) VALUES (?)"), string(body)); err != nil {
				t.Error(err)
			}
			var stmts []string
			if err := runtime.Migrate(t.Context(), drv, tables, recordStatements(&stmts)); err != nil || len(stmts) != 0 {
				t.Errorf("a repeated migration: %q, %v", stmts, err)
			}
		})
	}
}

// TestCitext: the column type that stands in for a collation on PostgreSQL.
func TestCitext(t *testing.T) {
	if !onPostgres {
		t.Skip("only PostgreSQL has the type")
	}
	drv, ctx := openEmpty(t), t.Context()
	exec := func(query string) error { _, err := drv.ExecContext(ctx, query); return err }
	if err := exec("CREATE EXTENSION citext"); err != nil {
		t.Fatal(err)
	}
	tables := notes(func(t *schema.Table, idx *schema.Index) {
		t.Columns[3].SchemaType = map[string]string{dialect.Postgres: "citext"}
		idx.Columns, idx.Unique = t.Columns[3:4], true
	})
	for range 2 {
		var stmts []string
		if err := runtime.Migrate(ctx, drv, tables, recordStatements(&stmts)); err != nil {
			t.Fatal(err)
		}
		if err := exec("INSERT INTO notes (title) VALUES ('Text')"); len(stmts) > 0 && err != nil {
			t.Error(err)
		} else if len(stmts) == 0 && err == nil {
			t.Error("the same title twice")
		}
	}
	if err := exec("INSERT INTO notes (title) VALUES ('tEXT')"); err == nil {
		t.Error("a title that differs only in case")
	}
}
