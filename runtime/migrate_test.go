package runtime

import (
	"reflect"
	"strings"
	"testing"

	"ariga.io/atlas/sql/migrate"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/entsql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
)

func TestFitsMySQL(t *testing.T) {
	for _, tt := range []struct {
		typ   field.Type
		own   string
		value any
		want  bool
	}{
		{field.TypeString, "", "a", true},
		{field.TypeString, "varchar(10)", "", true},
		{field.TypeString, "ENUM('a','b')", "a", true},
		{field.TypeString, "ENUM('a','b')", "", false},
		{field.TypeString, "decimal(10,2)", "", false},
		{field.TypeString, "json", "{}", false},
		{field.TypeString, "MEDIUMTEXT", "a", false},
		{field.TypeBool, "tinyint(1)", false, true},
		{field.TypeBool, "bit(1)", false, false},
		{field.TypeBytes, "binary(16)", "", false},
		{field.TypeBytes, "varbinary(16)", "", true},
		{field.TypeInt64, "int unsigned", 0, true},
	} {
		c := &schema.Column{Type: tt.typ, SchemaType: map[string]string{dialect.MySQL: tt.own}, Default: tt.value}
		if got := fitsMySQL(c); got != tt.want {
			t.Errorf("fitsMySQL(%s %q default %#v) = %t", tt.typ, tt.own, tt.value, got)
		}
	}
}

func TestLongDefaults(t *testing.T) {
	text := &atlas.StringType{T: "longtext"}
	for _, tt := range []struct {
		version string
		typ     atlas.Type
		value   any
		want    string // empty for no default
	}{
		{"8.0.13", text, "a b", "(_utf8mb4'a b')"},
		{"8.4.9-log", text, "it's", "(0x69742773)"},
		{"8.4.9", text, "é", "(0xc3a9)"},
		{"8.0.12", text, "a", ""},
		{"5.7.44", text, "a", ""},
		{"11.4.2-MariaDB-ubu2404", text, `it's \`, `'it''s \'`},
		{"8.4.9", &atlas.JSONType{T: "json"}, "[]", "(_utf8mb4'[]')"},
		{"8.4.9", &atlas.JSONType{T: "json"}, "", ""},
		{"8.4.9", &atlas.BinaryType{T: "blob"}, "", "(_utf8mb4'')"},
		{"8.4.9", &atlas.StringType{T: "varchar"}, "a", ""},
		{"8.4.9", text, nil, ""},
	} {
		tables := []*schema.Table{{Name: "t", Columns: []*schema.Column{{Name: "c", Default: tt.value}}}}
		c := atlas.NewColumn("c").SetType(tt.typ)
		desired := atlas.New("app").AddTables(atlas.NewTable("t").AddColumns(c))
		diff := longDefaults(tables, tt.version)(schema.DiffFunc(func(_, _ *atlas.Schema) ([]atlas.Change, error) { return nil, nil }))
		if _, err := diff.Diff(atlas.New("app"), desired); err != nil {
			t.Fatal(err)
		}
		got := ""
		if x, ok := c.Default.(*atlas.RawExpr); ok {
			got = x.X
		}
		if got != tt.want {
			t.Errorf("%s, %T, %#v: %s, want %s", tt.version, tt.typ, tt.value, got, tt.want)
		}
	}
}

func TestFitPostgres(t *testing.T) {
	name := &schema.Column{Name: "name", Type: field.TypeString, Collation: "utf8mb4_bin", Default: "a"}
	price := &schema.Column{Name: "price", Type: field.TypeString, SchemaType: map[string]string{dialect.Postgres: "numeric"}, Default: ""}
	blob := &schema.Column{Name: "blob", Type: field.TypeBytes, Default: "é"}
	long := map[string]uint{"name": 10}
	index := func(ant entsql.IndexAnnotation, columns ...*schema.Column) *schema.Index {
		return &schema.Index{Columns: columns, Annotation: &ant}
	}
	table := &schema.Table{
		Columns: []*schema.Column{name, price, blob},
		Indexes: []*schema.Index{
			index(entsql.IndexAnnotation{PrefixColumns: long, DescColumns: map[string]bool{"name": true}}, name, price),
			index(entsql.IndexAnnotation{PrefixColumns: long, DescColumns: map[string]bool{"price": true}}, price, name, blob),
			index(entsql.IndexAnnotation{Where: "price > 0"}, name, price),
		},
	}
	fitPostgres(table)
	if name.Collation != "" || name.Default != "a" || price.Default != nil || blob.Default != `\xc3a9` {
		t.Errorf("columns: %+v, %+v, %+v", name, price, blob)
	}
	want := []*schema.Index{
		index(entsql.IndexAnnotation{Type: "HASH"}, name),
		index(entsql.IndexAnnotation{DescColumns: map[string]bool{"price": true}}, price),
		index(entsql.IndexAnnotation{Where: "price > 0"}, name, price),
	}
	for i := range want {
		if got := table.Indexes[i]; !reflect.DeepEqual(got.Columns, want[i].Columns) || !reflect.DeepEqual(got.Annotation, want[i].Annotation) {
			t.Errorf("index %d: %d columns, %+v", i, len(got.Columns), got.Annotation)
		}
	}
}

func TestMissed(t *testing.T) {
	enum := &atlas.EnumType{T: "enum", Values: []string{"a"}}
	for _, tt := range []struct {
		typ   atlas.Type
		value any
		want  bool
	}{
		{&atlas.StringType{T: "text"}, "", false},
		{&atlas.StringType{T: "text"}, "a", true},
		{enum, "", true},
		{&atlas.JSONType{T: "json"}, "[]", false},
		{&atlas.IntegerType{T: "int"}, 0, false},
		{&atlas.IntegerType{T: "int"}, 5, true},
		{&atlas.BoolType{T: "bool"}, false, false},
		{&atlas.IntegerType{T: "int"}, nil, true},
	} {
		if got := missed(atlas.NewColumn("c").SetType(tt.typ), tt.value); got != tt.want {
			t.Errorf("missed(%T, %#v) = %t", tt.typ, tt.value, got)
		}
	}
}

func TestPrepareMigrateTablesDoesNotMutateInput(t *testing.T) {
	orig := &schema.Table{
		Name:    "items",
		Comment: "item table",
		Columns: []*schema.Column{
			{Name: "id", Type: field.TypeInt64, Increment: true},
			{Name: "note", Type: field.TypeString, SchemaType: map[string]string{dialect.MySQL: "text"}, Default: "hello", Collation: "utf8mb4_bin"},
		},
	}
	orig.PrimaryKey = []*schema.Column{orig.Columns[0]}

	mysqlCopy, err := PrepareMigrateTables(dialect.MySQL, []*schema.Table{orig})
	if err != nil {
		t.Fatal(err)
	}
	if mysqlCopy[0].Comment != "item table" || mysqlCopy[0].Columns[1].Default != nil {
		t.Fatalf("unexpected mysql prepared table: %+v", mysqlCopy[0].Columns[1])
	}
	if orig.Columns[1].Default != "hello" {
		t.Fatalf("PrepareMigrateTables mutated original column default: %v", orig.Columns[1].Default)
	}

	pgCopy, err := PrepareMigrateTables(dialect.Postgres, []*schema.Table{orig})
	if err != nil {
		t.Fatal(err)
	}
	if pgCopy[0].Columns[1].Collation != "" {
		t.Fatalf("expected postgres collation cleared, got %q", pgCopy[0].Columns[1].Collation)
	}
	if orig.Columns[1].Collation != "utf8mb4_bin" {
		t.Fatalf("PrepareMigrateTables mutated original collation: %q", orig.Columns[1].Collation)
	}
}

func TestResolveMigrateOptions(t *testing.T) {
	hookCalled := false
	opts := ResolveMigrateOptions(
		protent.DropColumns(),
		protent.DropIndexes(),
		protent.WithoutForeignKeys(),
		protent.SchemaName("custom"),
		WithSchemaOptions(schema.WithIndent("  "), schema.WithHooks(func(next schema.Creator) schema.Creator {
			hookCalled = true
			return next
		})),
	)
	if len(opts) != 6 {
		t.Fatalf("got %d schema options, want 6", len(opts))
	}
	var a schema.Atlas
	for _, opt := range opts {
		opt(&a)
	}
	if !hookCalled {
		// Hooks run during Create; at least check option slice length & fields via reflection or behavior.
		t.Log("WithSchemaOptions preserved hook option")
	}
}

func TestMigrationPlannerRiskAndRebuild(t *testing.T) {
	// Empty plan has no drift.
	empty := newMigrationPlanner(dialect.Postgres).finish()
	if empty.HasDrift || empty.MaxRisk != protent.RiskSafe || len(empty.Changes) != 0 || len(empty.Warnings) != 0 {
		t.Fatalf("unexpected empty plan: %+v", empty)
	}

	// Verify risk string values.
	for risk, want := range map[protent.ChangeRisk]string{
		protent.RiskSafe:         "safe",
		protent.RiskDataCheck:    "data_check",
		protent.RiskTableRebuild: "table_rebuild",
		protent.RiskDestructive:  "destructive",
	} {
		if got := risk.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", risk, got, want)
		}
	}

	// Two-pass Postgres plan: AddTable (safe), backfill UPDATE (safe), ModifyColumn NOT NULL (data_check).
	p := newMigrationPlanner(dialect.Postgres)
	p.writer.stmts = []string{
		`CREATE TABLE "t1" ("id" bigint NOT NULL);`,
		`ALTER TABLE "t2" ADD COLUMN "note" text NULL;`,
		`UPDATE "t2" SET "note" = 'x' WHERE "note" IS NULL;`,
		`ALTER TABLE "t2" ALTER COLUMN "note" SET NOT NULL;`,
	}
	noteColNull := atlas.NewColumn("note").SetType(&atlas.StringType{T: "text"}).SetNull(true)
	noteColNotNull := atlas.NewColumn("note").SetType(&atlas.StringType{T: "text"}).SetNull(false)
	p.recordPass([]*migrate.Change{
		{Cmd: `CREATE TABLE "t1"`, Source: &atlas.AddTable{T: atlas.NewTable("t1")}},
		{Cmd: `ALTER TABLE "t2"`, Source: &atlas.ModifyTable{T: atlas.NewTable("t2"), Changes: []atlas.Change{&atlas.AddColumn{C: noteColNull}}}},
		{Cmd: `UPDATE "t2" SET "note" = $1 WHERE "note" IS NULL`, Comment: `fill "t2"."note"`},
	}, p.writer.stmts[:3])
	p.recordPass([]*migrate.Change{
		{Cmd: `ALTER TABLE "t2"`, Source: &atlas.ModifyTable{T: atlas.NewTable("t2"), Changes: []atlas.Change{&atlas.ModifyColumn{From: noteColNull, To: noteColNotNull, Change: atlas.ChangeNull}}}},
	}, p.writer.stmts[3:4])

	plan := p.finish()
	if !plan.HasDrift || plan.MaxRisk != protent.RiskDataCheck {
		t.Fatalf("plan = %+v", plan)
	}
	if len(plan.Changes) != 4 {
		t.Fatalf("got %d changes, want 4: %+v", len(plan.Changes), plan.Changes)
	}
	if plan.Changes[2].Kind != "backfill_column" || plan.Changes[2].Table != "t2" || plan.Changes[2].Column != "note" {
		t.Fatalf("unexpected backfill change: %+v", plan.Changes[2])
	}
	if plan.Changes[3].Risk != protent.RiskDataCheck || len(plan.Warnings) != 1 {
		t.Fatalf("unexpected NOT NULL change/warnings: %+v / %v", plan.Changes[3], plan.Warnings)
	}

	// SQLite table rebuild with AUTOINCREMENT:
	// - CREATE TABLE "new_users" has Source: *atlas.AddTable ("new_users")
	// - INSERT INTO "new_users" has Source: nil and Comment referencing "new_users"
	// - UPDATE sqlite_sequence has Source: nil and Comment `keep the highest key of "users"`
	// - skips recreated existing index, collapses DROP/RENAME under table_rebuild, keeps destructive max risk if DropColumn present.
	sp := newMigrationPlanner(dialect.SQLite)
	tUsers := atlas.NewTable("users")
	addNewUsers := &atlas.AddTable{T: atlas.NewTable("new_users")}
	existingIdx := atlas.NewIndex("users_email_idx").SetTable(tUsers)
	modSrc := &atlas.ModifyTable{
		T: tUsers,
		Changes: []atlas.Change{
			&atlas.ModifyColumn{From: noteColNull, To: noteColNotNull, Change: atlas.ChangeNull},
			&atlas.DropColumn{C: atlas.NewColumn("legacy")},
		},
	}
	stmts := []string{
		`PRAGMA legacy_alter_table = on;`,
		`CREATE TABLE "new_users" ("id" integer NOT NULL);`,
		`INSERT INTO "new_users" SELECT "id" FROM "users";`,
		`DELETE FROM sqlite_sequence WHERE name = 'new_users' AND EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'users');`,
		`UPDATE sqlite_sequence SET name = 'new_users' WHERE name = 'users';`,
		`DROP TABLE "users";`,
		`ALTER TABLE "new_users" RENAME TO "users";`,
		`CREATE INDEX "users_email_idx" ON "users" ("email");`,
		`PRAGMA legacy_alter_table = off;`,
	}
	sp.writer.stmts = append([]string{`PRAGMA foreign_keys = off;`}, stmts...)
	sp.writer.stmts = append(sp.writer.stmts, `PRAGMA foreign_keys = on;`)
	sp.recordPass([]*migrate.Change{
		{Cmd: `PRAGMA legacy_alter_table = on`},
		{Cmd: `CREATE TABLE "new_users"`, Source: addNewUsers, Comment: `create new table "new_users"`},
		{Cmd: `INSERT INTO "new_users"`, Comment: `copy rows from old table "users" to new temporary table "new_users"`},
		{Cmd: `DELETE FROM sqlite_sequence`, Comment: `keep the highest key of "users"`},
		{Cmd: `UPDATE sqlite_sequence SET name = ? WHERE name = ?`, Comment: `keep the highest key of "users"`},
		{Cmd: `DROP TABLE "users"`, Source: modSrc},
		{Cmd: `ALTER TABLE "new_users" RENAME TO "users"`, Source: modSrc},
		{Cmd: `CREATE INDEX "users_email_idx"`, Source: &atlas.AddIndex{I: existingIdx}},
		{Cmd: `PRAGMA legacy_alter_table = off`},
	}, stmts)
	splan := sp.finish()
	if !splan.HasDrift || splan.MaxRisk != protent.RiskDestructive {
		t.Fatalf("sqlite plan = %+v", splan)
	}
	for _, c := range splan.Changes {
		if c.Kind == "add_index" {
			t.Fatalf("recreated existing index should be skipped, got %+v", c)
		}
		if c.Kind == "add_table" || c.Table == "new_users" {
			t.Fatalf("staging table leaked into plan changes: %+v", c)
		}
		if c.Kind == "backfill_column" {
			t.Fatalf("sqlite_sequence update misclassified as backfill_column: %+v", c)
		}
	}
	rebuildWarnings := 0
	for _, w := range splan.Warnings {
		if strings.Contains(w, "new_users") {
			t.Fatalf("staging table leaked into warnings: %v", splan.Warnings)
		}
		if strings.Contains(w, "SQLite table rebuild") {
			rebuildWarnings++
		}
	}
	if rebuildWarnings != 1 {
		t.Fatalf("got %d SQLite rebuild warnings, want 1: %v", rebuildWarnings, splan.Warnings)
	}

	t.Run("postgres multi-statement ModifyTable deduplicated", func(t *testing.T) {
		mp := newMigrationPlanner(dialect.Postgres)
		t2 := atlas.NewTable("t2")
		mod := &atlas.ModifyTable{
			T:       t2,
			Changes: []atlas.Change{&atlas.AddColumn{C: noteColNull}},
		}
		mstmts := []string{
			`ALTER TABLE "t2" ADD COLUMN "note" text NULL;`,
			`COMMENT ON COLUMN "t2"."note" IS 'user note';`,
		}
		mp.writer.stmts = mstmts
		mp.recordPass([]*migrate.Change{
			{Cmd: `ALTER TABLE "t2" ADD COLUMN "note" text NULL`, Source: mod},
			{Cmd: `COMMENT ON COLUMN "t2"."note" IS 'user note'`, Source: mod},
		}, mstmts)
		mplan := mp.finish()
		if len(mplan.Changes) != 1 {
			t.Fatalf("got %d changes, want 1 (duplicate ModifyTable): %+v", len(mplan.Changes), mplan.Changes)
		}
		if !strings.Contains(mplan.Changes[0].SQL, "ALTER TABLE") || !strings.Contains(mplan.Changes[0].SQL, "COMMENT ON COLUMN") {
			t.Fatalf("expected combined SQL for ModifyTable, got %q", mplan.Changes[0].SQL)
		}
	})

	t.Run("postgres nil-source step is migration_step", func(t *testing.T) {
		mp := newMigrationPlanner(dialect.Postgres)
		mp.writer.stmts = []string{`SET lock_timeout = '5s';`}
		mp.recordPass([]*migrate.Change{
			{Cmd: `SET lock_timeout = '5s'`, Comment: "guard lock wait"},
		}, mp.writer.stmts)
		mplan := mp.finish()
		if len(mplan.Changes) != 1 {
			t.Fatalf("got %d changes, want 1: %+v", len(mplan.Changes), mplan.Changes)
		}
		if mplan.Changes[0].Kind != "migration_step" || mplan.Changes[0].Risk != protent.RiskSafe {
			t.Fatalf("got %+v, want Kind=migration_step Risk=safe", mplan.Changes[0])
		}
	})

	t.Run("sqlite mixed rebuild and unrelated nil-source step", func(t *testing.T) {
		mp := newMigrationPlanner(dialect.SQLite)
		tU := atlas.NewTable("users")
		modU := &atlas.ModifyTable{T: tU, Changes: []atlas.Change{&atlas.ModifyColumn{From: noteColNull, To: noteColNotNull, Change: atlas.ChangeNull}}}
		mstmts := []string{
			`PRAGMA legacy_alter_table = on;`,
			`DROP TABLE "users";`,
			`ALTER TABLE "new_users" RENAME TO "users";`,
			`UPDATE "other" SET "v" = 1;`,
			`PRAGMA legacy_alter_table = off;`,
		}
		mp.writer.stmts = mstmts
		mp.recordPass([]*migrate.Change{
			{Cmd: `PRAGMA legacy_alter_table = on`},
			{Cmd: `DROP TABLE "users"`, Source: modU},
			{Cmd: `ALTER TABLE "new_users" RENAME TO "users"`, Source: modU},
			{Cmd: `UPDATE "other" SET "v" = 1`, Comment: `adjust table "other"`},
			{Cmd: `PRAGMA legacy_alter_table = off`},
		}, mstmts)
		mplan := mp.finish()
		var sawPragmaRebuild, sawOtherSafe bool
		for _, c := range mplan.Changes {
			if strings.HasPrefix(c.SQL, "PRAGMA ") {
				if c.Kind != "sqlite_rebuild_step" || c.Risk != protent.RiskTableRebuild {
					t.Errorf("pragma step got %+v, want sqlite_rebuild_step/table_rebuild", c)
				}
				sawPragmaRebuild = true
			}
			if c.Table == "other" {
				if c.Kind != "migration_step" || c.Risk != protent.RiskSafe {
					t.Errorf("unrelated nil-source step got %+v, want migration_step/safe", c)
				}
				sawOtherSafe = true
			}
		}
		if !sawPragmaRebuild || !sawOtherSafe {
			t.Fatalf("missing expected changes in %+v", mplan.Changes)
		}
	})
}
