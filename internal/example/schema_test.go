package example_test

import (
	"io"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/entsql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/example/db/ticket"
	"github.com/go-sphere/protent/internal/example/other"
	"github.com/go-sphere/protent/runtime"
)

func TestChecks(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	m := must[*other.Ticket](t)(client.Ticket.Create().SetCode("a").SetPriority(9).Save(ctx))
	if err := client.Ticket.Create().SetCode("b").SetPriority(10).Exec(ctx); !protent.IsConstraintError(err) {
		t.Errorf("Create: %v", err)
	}
	if err := client.Ticket.Create().SetCode("c").SetQueue("it's").Exec(ctx); !protent.IsConstraintError(err) {
		t.Errorf("Create: %v", err)
	}
	if err := client.Ticket.UpdateOneID(m.Id).AddPriority(1).Exec(ctx); !protent.IsConstraintError(err) {
		t.Errorf("UpdateOneID: %v", err)
	}
}

func TestCollation(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if err := client.Ticket.Create().SetCode("Ab").SetBody("Text").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	mysql := mysqlServer != ""
	if n := must[int](t)(client.Ticket.Query().Where(ticket.CodeEQ("aB"), ticket.BodyEQ("tEXT")).Count(ctx)); (n == 1) != mysql {
		t.Errorf("%d rows are equal without regard to case", n)
	}
	if err := client.Ticket.Create().SetCode("aB").Exec(ctx); protent.IsConstraintError(err) != mysql {
		t.Errorf("a code that differs only in case: %v", err)
	}
}

func TestUpdateFunc(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	m := must[*other.Ticket](t)(client.Ticket.Create().SetCode("a").Save(ctx))
	if m.Revision != 0 {
		t.Errorf("Create: revision %d", m.Revision)
	}
	changed := func(name string, last int64) int64 {
		t.Helper()
		got := must[*other.Ticket](t)(client.Ticket.Get(ctx, m.Id)).Revision
		if got <= last {
			t.Errorf("%s: revision %d after %d", name, got, last)
		}
		return got
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(client.Ticket.UpdateOneID(m.Id).SetPriority(1).Exec(ctx))
	last := changed("UpdateOneID", 0)
	check(client.Ticket.UpdateOneID(m.Id).SetTicket(m).Exec(ctx)) // with the old revision
	last = changed("SetTicket", last)
	check(client.Ticket.Update().Where(ticket.CodeEQ("a")).SetPriority(2).Exec(ctx))
	last = changed("Update", last)
	check(client.Ticket.Create().SetCode("a").SetPriority(3).OnConflictColumns(ticket.FieldCode).UpdateNewValues().Exec(ctx))
	changed("UpdateNewValues", last)

	check(client.Ticket.UpdateOneID(m.Id).SetRevision(-5).Exec(ctx))
	if got := must[*other.Ticket](t)(client.Ticket.Get(ctx, m.Id)); got.Revision != -5 || got.Priority != 3 {
		t.Errorf("SetRevision: %v", got)
	}
	created := must[*other.Ticket](t)(client.Ticket.Create().SetTicket(&other.Ticket{Code: "b", Revision: 7}).Save(ctx))
	if created.Revision != 7 {
		t.Errorf("Create with a message: revision %d", created.Revision)
	}
}

// notes returns a table with an index on the column n or text and the given
// options.
func notes(change func(t *schema.Table, idx *schema.Index)) []*schema.Table {
	columns := []*schema.Column{
		{Name: "id", Type: field.TypeInt64, Increment: true},
		{Name: "n", Type: field.TypeInt64, Default: 0},
		{Name: "body", Type: field.TypeString, Size: 1 << 30, Default: ""},
		{Name: "title", Type: field.TypeString, Default: ""},
	}
	idx := &schema.Index{Name: "note_index", Columns: columns[1:2]}
	table := &schema.Table{Name: "notes", Columns: columns, PrimaryKey: columns[:1], Indexes: []*schema.Index{idx}}
	change(table, idx)
	return []*schema.Table{table}
}

// TestChangeOptions changes the options of a table with rows. The migration has to
// notice every change, and nothing else.
func TestChangeOptions(t *testing.T) {
	type change = func(t *schema.Table, idx *schema.Index)
	index := func(column int, a *entsql.IndexAnnotation) change {
		return func(t *schema.Table, idx *schema.Index) { idx.Columns, idx.Annotation = t.Columns[column:column+1], a }
	}
	check := func(name, expr string) change {
		return func(t *schema.Table, _ *schema.Index) {
			t.Annotation = &entsql.Annotation{Checks: map[string]string{name: expr}}
		}
	}
	collation := func(name string) change {
		return func(t *schema.Table, _ *schema.Index) { t.Columns[2].Collation, t.Columns[3].Collation = name, name }
	}
	none := func(*schema.Table, *schema.Index) {}
	mysql := mysqlServer != ""
	for name, test := range map[string]struct {
		from, to change
		ignored  bool // by this database
	}{
		"desc added":        {from: none, to: index(1, &entsql.IndexAnnotation{DescColumns: map[string]bool{"n": true}})},
		"desc removed":      {from: index(1, &entsql.IndexAnnotation{DescColumns: map[string]bool{"n": true}}), to: none},
		"prefix changed":    {from: index(2, &entsql.IndexAnnotation{PrefixColumns: map[string]uint{"body": 20}}), to: index(2, &entsql.IndexAnnotation{PrefixColumns: map[string]uint{"body": 30}}), ignored: !mysql},
		"where added":       {from: none, to: index(1, &entsql.IndexAnnotation{Where: "n > 0 AND title IS NOT NULL"}), ignored: mysql},
		"where changed":     {from: index(1, &entsql.IndexAnnotation{Where: "n > 0"}), to: index(1, &entsql.IndexAnnotation{Where: "n > 1"}), ignored: mysql},
		"where removed":     {from: index(1, &entsql.IndexAnnotation{Where: "n > 0"}), to: none, ignored: mysql},
		"check added":       {from: none, to: check("a", "n >= 0 AND title <> 'it''s'")},
		"check changed":     {from: check("a", "n >= 0"), to: check("b", "n >= -1")},
		"check removed":     {from: check("a", "n >= 0"), to: none},
		"collation added":   {from: none, to: collation("utf8mb4_general_ci"), ignored: !mysql},
		"collation changed": {from: collation("utf8mb4_general_ci"), to: collation("utf8mb4_unicode_ci"), ignored: !mysql},
		"collation removed": {from: collation("utf8mb4_general_ci"), to: none, ignored: !mysql},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			drv := openEmpty(t)
			migrate := func(c change) int {
				t.Helper()
				var stmts []string
				if err := runtime.Migrate(ctx, drv, notes(c), recordStatements(&stmts)); err != nil {
					t.Fatal(err)
				}
				return len(stmts)
			}
			migrate(test.from)
			if _, err := drv.ExecContext(ctx, "INSERT INTO notes (n, body, title) VALUES (1, 'b', 't')"); err != nil {
				t.Fatal(err)
			}
			if n := migrate(test.to); (n == 0) != test.ignored {
				t.Errorf("the change has %d statements", n)
			}
			if n := migrate(test.to); n != 0 {
				t.Errorf("a repeated migration has %d statements", n)
			}
			var rows int
			if err := drv.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM notes WHERE n = 1 AND body = 'b' AND title = 't'").Scan(&rows); err != nil || rows != 1 {
				t.Errorf("%d rows, %v", rows, err)
			}
		})
	}
}

// TestCheckOnOldRows: a row that does not meet a new condition stops the migration.
func TestCheckOnOldRows(t *testing.T) {
	ctx := t.Context()
	drv := openEmpty(t)
	if err := runtime.Migrate(ctx, drv, notes(func(*schema.Table, *schema.Index) {})); err != nil {
		t.Fatal(err)
	}
	if _, err := drv.ExecContext(ctx, "INSERT INTO notes (n, body) VALUES (-1, 'b')"); err != nil {
		t.Fatal(err)
	}
	err := runtime.Migrate(ctx, drv, notes(func(t *schema.Table, _ *schema.Index) {
		t.Annotation = &entsql.Annotation{Checks: map[string]string{"positive": "n >= 0"}}
	}))
	if err == nil {
		t.Error("no error")
	}
	var n int
	if err := drv.DB().QueryRowContext(ctx, "SELECT n FROM notes").Scan(&n); err != nil || n != -1 {
		t.Errorf("n = %d, %v", n, err)
	}
}

// TestUniqueWithCondition: MySQL would make the column unique in all rows.
func TestUniqueWithCondition(t *testing.T) {
	ctx := t.Context()
	drv := openEmpty(t)
	tables := notes(func(_ *schema.Table, idx *schema.Index) {
		idx.Unique, idx.Annotation = true, &entsql.IndexAnnotation{Where: "n > 0"}
	})
	err := runtime.Migrate(ctx, drv, tables)
	if drv.Dialect() == dialect.MySQL {
		if err == nil || runtime.WriteMigration(ctx, drv, io.Discard, tables) == nil {
			t.Error("no error")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drv.ExecContext(ctx, "INSERT INTO notes (n) VALUES (0), (0), (1)"); err != nil {
		t.Error(err)
	}
	if _, err := drv.ExecContext(ctx, "INSERT INTO notes (n) VALUES (1)"); err == nil {
		t.Error("two rows with n = 1")
	}
}
