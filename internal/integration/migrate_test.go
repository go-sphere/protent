package integration_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	esql "github.com/go-sphere/protent/ent/dialect/entsql"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/migrate"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/entdb"
	"github.com/go-sphere/protent/internal/integration/other"
	"github.com/go-sphere/protent/runtime"
)

func TestMigrateTwice(t *testing.T) {
	mustNotMigrate(t, open(t))
}

// TestMigrateAddsColumns gives rows that are older than most columns of the
// table, and reads and updates them.
func TestMigrateAddsColumns(t *testing.T) {
	drv := openEmpty(t)
	id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	old := &schema.Table{Name: "samples", PrimaryKey: []*schema.Column{id}, Columns: []*schema.Column{
		id, {Name: "code", Type: field.TypeString, Unique: true, Size: 32},
	}}
	if err := runtime.Migrate(t.Context(), drv, []*schema.Table{old}); err != nil {
		t.Fatal(err)
	}
	client := db.NewClient(drv)
	if _, err := client.ExecContext(t.Context(), "INSERT INTO samples (code) VALUES ('old')"); err != nil {
		t.Fatal(err)
	}
	if err := client.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)
	m := must[*dbpb.Sample](t)(client.Sample.Query().Only(t.Context()))
	equal(t, "Only", m, &dbpb.Sample{Id: m.Id, Code: "old", Lang: "en"})
	if err := client.Sample.UpdateOneID(m.Id).SetNums([]int64{1}).Exec(t.Context()); err != nil {
		t.Error(err)
	}
}

// TestNewColumnDefault: a row that is older than a column gets the default of it, also
// where MySQL has none in the database.
func TestNewColumnDefault(t *testing.T) {
	ctx := t.Context()
	id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	old := &schema.Table{Name: "bookings", PrimaryKey: []*schema.Column{id}, Columns: []*schema.Column{id}}
	for name, migrate := range map[string]func(*db.Client) error{
		"Migrate": func(client *db.Client) error { return client.Migrate(ctx) },
		"WriteMigration": func(client *db.Client) error {
			var script bytes.Buffer
			if err := client.WriteMigration(ctx, &script); err != nil {
				return err
			}
			return runScript(ctx, client, script.String())
		},
	} {
		t.Run(name, func(t *testing.T) {
			drv := openEmpty(t)
			if err := runtime.Migrate(ctx, drv, []*schema.Table{old}); err != nil {
				t.Fatal(err)
			}
			client := db.NewClient(drv)
			if _, err := client.ExecContext(ctx, "INSERT INTO bookings (id) VALUES (1)"); err != nil {
				t.Fatal(err)
			}
			if err := migrate(client); err != nil {
				t.Fatal(err)
			}
			mustNotMigrate(t, client)
			m := must[*other.Booking](t)(client.Booking.Get(ctx, 1))
			if m.Note != "none" || m.Size != "s" || m.Status != dbpb.Status_STATUS_CLOSED || !m.GetOpen() || m.Terms != "standard" || m.Paid {
				t.Errorf("got %v", m)
			}
		})
	}
	if !onMySQL {
		return
	}
	// The first value of an ENUM is not an unset one.
	drv := openEmpty(t)
	if err := runtime.Migrate(ctx, drv, []*schema.Table{old}); err != nil {
		t.Fatal(err)
	}
	if _, err := drv.DB().ExecContext(ctx, "INSERT INTO bookings (id) VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	state := &schema.Column{Name: "state", Type: field.TypeString, Default: "", SchemaType: map[string]string{"mysql": "enum('paid','closed')"}}
	next := &schema.Table{Name: "bookings", PrimaryKey: []*schema.Column{id}, Columns: []*schema.Column{id, state}}
	if err := runtime.Migrate(ctx, drv, []*schema.Table{next}); err == nil {
		t.Error("the row silently became paid")
	}
}

// TestRequiredColumnOfOldRows: there is no value for the rows that have none, and the
// migration does not make one up.
func TestRequiredColumnOfOldRows(t *testing.T) {
	ctx := t.Context()
	id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	table := func(columns ...*schema.Column) []*schema.Table {
		return []*schema.Table{{Name: "jobs", PrimaryKey: []*schema.Column{id}, Columns: append([]*schema.Column{id}, columns...)}}
	}
	nullable := table(&schema.Column{Name: "n", Type: field.TypeInt64, Nullable: true})
	required := table(&schema.Column{Name: "n", Type: field.TypeInt64})
	for name, old := range map[string][]*schema.Table{"new column": table(), "column with NULL": nullable} {
		t.Run(name, func(t *testing.T) {
			drv := openEmpty(t)
			migrate := func(tables []*schema.Table) error { return runtime.Migrate(ctx, drv, tables) }
			if err := migrate(old); err != nil {
				t.Fatal(err)
			}
			if _, err := drv.ExecContext(ctx, "INSERT INTO jobs (id) VALUES (1)"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := migrate(required); err == nil {
					t.Fatal("no error for a row without a value")
				}
			}
			// The way out: make the column nullable, fill it, and require it.
			if err := migrate(nullable); err != nil {
				t.Fatal(err)
			}
			if _, err := drv.ExecContext(ctx, "UPDATE jobs SET n = 5"); err != nil {
				t.Fatal(err)
			}
			if err := migrate(required); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := drv.DB().QueryRowContext(ctx, "SELECT n FROM jobs").Scan(&n); err != nil || n != 5 {
				t.Errorf("n = %d, %v", n, err)
			}
			if _, err := drv.ExecContext(ctx, "INSERT INTO jobs (id, n) VALUES (2, NULL)"); err == nil {
				t.Error("the column accepts NULL")
			}
		})
	}
	t.Run("new column of an empty table", func(t *testing.T) {
		drv := openEmpty(t)
		for _, tables := range [][]*schema.Table{table(), required} {
			if err := runtime.Migrate(ctx, drv, tables); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := drv.ExecContext(ctx, "INSERT INTO jobs (id) VALUES (1)"); err == nil {
			t.Error("the column accepts a row without a value")
		}
	})
}

// runScript runs the statements of WriteMigration.
func runScript(ctx context.Context, client *db.Client, script string) error {
	conn, err := client.Driver().(*sql.Driver).DB().Conn(ctx) // one, for PRAGMA foreign_keys
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	for stmt := range strings.SplitSeq(script, ";\n") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("%w:\n%s", err, stmt)
		}
	}
	return nil
}

// TestWriteMigration runs the written statements by hand on a database of ent,
// after which there is nothing left to migrate.
func TestWriteMigration(t *testing.T) {
	ctx := t.Context()
	drv := openEmpty(t)
	old := entdb.NewClient(entdb.Driver(entsql.OpenDB(drv.Dialect(), drv.DB())))
	if err := old.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	id := must[*entdb.Sample](t)(old.Sample.Create().
		SetCode("a").SetI32(1).SetI64(2).SetU32(0).SetU64(0).SetF32(0).SetF64(0).SetNums(nil).SetCreatedAt(time.Unix(1, 0)).Save(ctx)).ID

	client := db.NewClient(drv)
	write := func() string {
		t.Helper()
		var script bytes.Buffer
		if err := client.WriteMigration(ctx, &script); err != nil {
			t.Fatal(err)
		}
		return script.String()
	}
	script := write()
	if script == "" || write() != script {
		t.Fatalf("writing changed the database, or there is no script:\n%s", script)
	}
	if err := runScript(ctx, client, script); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)
	if again := write(); again != "" {
		t.Errorf("a second script is not empty:\n%s", again)
	}
	if m := must[*dbpb.Sample](t)(client.Sample.Get(ctx, id)); m.Code != "a" || m.I64 != 2 || m.Lang != "en" {
		t.Errorf("got %v", m)
	}
}

// TestTakeOverEntDatabase creates and fills a database with the code ent
// generates from entdb/schema, and takes it over.
func TestTakeOverEntDatabase(t *testing.T) {
	ctx := t.Context()
	drv := openEmpty(t)
	old := entdb.NewClient(entdb.Driver(entsql.OpenDB(drv.Dialect(), drv.DB())))
	if err := old.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	admin := must[*entdb.Admin](t)(old.Admin.Create().
		SetID(1 << 60).SetUsername("bob").SetPassword("p").SetRoles([]string{"all"}).SetCreatedAt(5).SetUpdatedAt(6).Save(ctx))
	least := must[*entdb.Sample](t)(old.Sample.Create().
		SetCode("least").SetI32(0).SetI64(0).SetU32(0).SetU64(0).SetF32(0).SetF64(0).SetNums(nil).SetCreatedAt(at).Save(ctx))
	full := must[*entdb.Sample](t)(old.Sample.Create().
		SetCode("full").SetNote("长").SetLang("zh").SetI32(math.MinInt32).SetI64(math.MaxInt64).SetU32(math.MaxUint32).SetU64(math.MaxInt64).
		SetF32(math.Pi).SetF64(math.Pi).SetFlag(true).SetBlob([]byte{1, 0}).SetKind(2).SetStatus("paid").
		SetOptStr("").SetOptI64(0).SetOptFlag(false).SetOptStatus("closed").SetAt(at).
		SetProfile(&dbpb.Profile{Bio: "<b>", Score: math.MaxInt64, Friend: &dbpb.Profile{Bio: "f"}}).
		SetExtra(map[string]any{"a": 1.5, "b": []any{"x", nil}}).
		SetTags([]string{"x", "<y>"}).SetNums([]int64{math.MaxInt64}).SetCounts(map[string]int64{"n": 1}).
		SetParentID(least.ID).SetCreatedAt(at).Save(ctx))

	client := db.NewClient(drv)
	if err := client.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)

	equal(t, "Admin.Get", must[*dbpb.Admin](t)(client.Admin.Get(ctx, admin.ID)),
		&dbpb.Admin{Id: 1 << 60, Username: "bob", Password: "p", Roles: []string{"all"}, CreatedAt: 5, UpdatedAt: 6})
	equal(t, "Sample.Get", must[*dbpb.Sample](t)(client.Sample.Get(ctx, least.ID)),
		&dbpb.Sample{Id: least.ID, Code: "least", Lang: "en", CreatedAt: timestamppb.New(at)})
	extra, err := structpb.NewStruct(map[string]any{"a": 1.5, "b": []any{"x", nil}})
	if err != nil {
		t.Fatal(err)
	}
	want := &dbpb.Sample{
		Id: full.ID, Code: "full", Note: "长", Lang: "zh", I32: math.MinInt32, I64: math.MaxInt64, U32: math.MaxUint32, U64: math.MaxInt64,
		F32: math.Pi, F64: math.Pi, Flag: true, Blob: []byte{1, 0}, Kind: dbpb.Kind_KIND_EXTRA, Status: dbpb.Status_STATUS_PAID,
		OptStr: new(""), OptI64: new(int64(0)), OptFlag: new(false), OptStatus: dbpb.Status_STATUS_CLOSED.Enum(), At: timestamppb.New(at),
		Profile: &dbpb.Profile{Bio: "<b>", Score: math.MaxInt64, Friend: &dbpb.Profile{Bio: "f"}}, Extra: extra,
		Tags: []string{"x", "<y>"}, Nums: []int64{math.MaxInt64}, Counts: map[string]int64{"n": 1},
		ParentId: least.ID, CreatedAt: timestamppb.New(at),
	}
	equal(t, "Sample.Get", must[*dbpb.Sample](t)(client.Sample.Get(ctx, full.ID)), want)

	// Values the columns of ent do not accept: a string that is not in the ENUM,
	// and 0 for "no parent" where there was a foreign key.
	next := must[*dbpb.Sample](t)(client.Sample.UpdateOneID(full.ID).SetStatus(0).SetParentId(0).Save(ctx))
	want.Status, want.ParentId, want.UpdatedAt = 0, 0, next.UpdatedAt
	equal(t, "UpdateOneID", next, want)
	created := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("new").Save(ctx))
	if created.Id <= full.ID {
		t.Errorf("the new row has id %d after %d", created.Id, full.ID)
	}
}

func TestMigrateOptions(t *testing.T) {
	ctx := t.Context()

	t.Run("DropColumns and DropIndexes", func(t *testing.T) {
		drv := openEmpty(t)
		client := db.NewClient(drv)
		if err := client.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := drv.ExecContext(ctx, "ALTER TABLE settings ADD COLUMN extra_col VARCHAR(32) NOT NULL DEFAULT ''"); err != nil {
			t.Fatal(err)
		}
		if _, err := drv.ExecContext(ctx, "CREATE INDEX idx_settings_extra ON settings (extra_col)"); err != nil {
			t.Fatal(err)
		}
		// Default PlanMigration/Migrate keeps extra column and index.
		plan, err := client.PlanMigration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if plan.HasDrift {
			t.Errorf("default plan should ignore extra col/index, got %+v", plan)
		}
		// DropIndexes only.
		planIdx, err := client.PlanMigration(ctx, protent.DropIndexes())
		if err != nil {
			t.Fatal(err)
		}
		if !planIdx.HasDrift || len(planIdx.SQL) == 0 || !strings.Contains(strings.Join(planIdx.SQL, "\n"), "idx_settings_extra") {
			t.Errorf("DropIndexes plan = %+v", planIdx)
		}
		if !onSQLite && planIdx.MaxRisk != protent.RiskDestructive {
			t.Errorf("DropIndexes MaxRisk = %v, want destructive", planIdx.MaxRisk)
		}
		if err := client.Migrate(ctx, protent.DropIndexes()); err != nil {
			t.Fatal(err)
		}
		// DropColumns removes the leftover column.
		planCol, err := client.PlanMigration(ctx, protent.DropColumns())
		if err != nil {
			t.Fatal(err)
		}
		if !planCol.HasDrift || planCol.MaxRisk != protent.RiskDestructive && !onSQLite {
			t.Errorf("DropColumns plan = %+v", planCol)
		}
		var script bytes.Buffer
		if err := client.WriteMigration(ctx, &script, protent.DropColumns()); err != nil {
			t.Fatal(err)
		}
		if onSQLite {
			if !strings.Contains(script.String(), "CREATE TABLE `new_settings`") {
				t.Errorf("WriteMigration(DropColumns) did not rebuild settings on SQLite:\n%s", script.String())
			}
		} else if !strings.Contains(script.String(), "extra_col") {
			t.Errorf("WriteMigration(DropColumns) did not mention extra_col:\n%s", script.String())
		}
		if err := client.Migrate(ctx, protent.DropColumns()); err != nil {
			t.Fatal(err)
		}
		mustNotMigrate(t, client)
	})

	t.Run("WithoutForeignKeys", func(t *testing.T) {
		drv := openEmpty(t)
		client := db.NewClient(drv)
		var script bytes.Buffer
		if err := client.WriteMigration(ctx, &script, protent.WithoutForeignKeys()); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToUpper(script.String()), "FOREIGN KEY") || strings.Contains(strings.ToUpper(script.String()), "REFERENCES") {
			t.Errorf("WithoutForeignKeys emitted FK constraint:\n%s", script.String())
		}
		if err := client.Migrate(ctx, protent.WithoutForeignKeys()); err != nil {
			t.Fatal(err)
		}
		// Dangling parent reference is accepted because FKs were omitted.
		tk := must[*other.Ticket](t)(client.Ticket.Create().SetCode("nofk").Save(ctx))
		if err := client.Reply.Create().SetTicketId(tk.Id).SetParentId(-99).Exec(ctx); err != nil {
			t.Errorf("insert with omitted FK failed: %v", err)
		}
	})

	t.Run("SchemaName", func(t *testing.T) {
		drv := openEmpty(t)
		client := db.NewClient(drv)
		var opts []protent.MigrateOption
		switch {
		case onPostgres:
			opts = append(opts, protent.SchemaName("public"))
		case onMySQL:
			var dbName string
			if err := drv.DB().QueryRowContext(ctx, "SELECT DATABASE()").Scan(&dbName); err != nil {
				t.Fatal(err)
			}
			opts = append(opts, protent.SchemaName(dbName))
		default:
			opts = append(opts, protent.SchemaName("main"))
		}
		if err := client.Migrate(ctx, opts...); err != nil {
			t.Fatal(err)
		}
		plan, err := client.PlanMigration(ctx, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if plan.HasDrift {
			t.Errorf("SchemaName repeated plan had drift: %+v", plan)
		}
	})
}

func TestPlanMigration(t *testing.T) {
	ctx := t.Context()

	t.Run("client initial drift and idempotent second plan", func(t *testing.T) {
		drv := openEmpty(t)
		client := db.NewClient(drv)

		plan, err := client.PlanMigration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !plan.HasDrift || len(plan.Changes) < len(migrate.Tables) || len(plan.SQL) == 0 || plan.MaxRisk > protent.RiskDataCheck {
			t.Fatalf("unexpected initial plan: HasDrift=%v MaxRisk=%v Changes=%d SQL=%d", plan.HasDrift, plan.MaxRisk, len(plan.Changes), len(plan.SQL))
		}
		// PlanMigration must not modify the database.
		if _, err := client.Sample.Query().Count(ctx); err == nil {
			t.Fatal("PlanMigration created tables on the database")
		}
		if err := client.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		second, err := client.PlanMigration(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if second.HasDrift || len(second.Changes) != 0 || len(second.SQL) != 0 || len(second.Warnings) != 0 {
			t.Errorf("expected empty second plan, got %+v", second)
		}
	})

	t.Run("PlanMigration fails inside transaction", func(t *testing.T) {
		client := open(t)
		err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
			_, err := tx.PlanMigration(ctx)
			return err
		})
		if !errors.Is(err, protent.ErrTxStarted) {
			t.Errorf("err = %v, want ErrTxStarted", err)
		}
	})

	t.Run("risk levels and two-pass backfill", func(t *testing.T) {
		makeTables := func(extraCol *schema.Column, extraIdx *schema.Index, checkExpr string) []*schema.Table {
			id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
			code := &schema.Column{Name: "code", Type: field.TypeString, Size: 32, Default: ""}
			cols := []*schema.Column{id, code}
			if extraCol != nil {
				cols = append(cols, extraCol)
			}
			var idxs []*schema.Index
			if extraIdx != nil {
				idxs = append(idxs, extraIdx)
			}
			tbl := &schema.Table{Name: "items", PrimaryKey: []*schema.Column{id}, Columns: cols, Indexes: idxs}
			if checkExpr != "" {
				tbl.Annotation = &esql.Annotation{Checks: map[string]string{"items_check": checkExpr}}
			}
			return []*schema.Table{tbl}
		}

		drv := openEmpty(t)
		base := makeTables(nil, nil, "")
		if err := runtime.Migrate(ctx, drv, base); err != nil {
			t.Fatal(err)
		}

		// Additive nullable column -> RiskSafe.
		optCol := &schema.Column{Name: "note", Type: field.TypeString, Nullable: true}
		safePlan, err := runtime.PlanMigration(ctx, drv, makeTables(optCol, nil, ""))
		if err != nil {
			t.Fatal(err)
		}
		if !safePlan.HasDrift || safePlan.MaxRisk != protent.RiskSafe {
			t.Errorf("safe plan = %+v", safePlan)
		}

		// Adding unique index / check constraint -> RiskDataCheck (or RiskTableRebuild on SQLite) + warning.
		uniqIdx := &schema.Index{Name: "items_code_key", Columns: []*schema.Column{base[0].Columns[1]}, Unique: true}
		dataPlan, err := runtime.PlanMigration(ctx, drv, makeTables(nil, uniqIdx, "code <> 'bad'"))
		if err != nil {
			t.Fatal(err)
		}
		wantDataRisk := protent.RiskDataCheck
		if onSQLite {
			wantDataRisk = protent.RiskTableRebuild
		}
		if !dataPlan.HasDrift || dataPlan.MaxRisk != wantDataRisk || len(dataPlan.Warnings) == 0 {
			t.Errorf("data_check plan = %+v", dataPlan)
		}
		uniqOnlyPlan, err := runtime.PlanMigration(ctx, drv, makeTables(nil, uniqIdx, ""))
		if err != nil {
			t.Fatal(err)
		}
		if !uniqOnlyPlan.HasDrift || uniqOnlyPlan.MaxRisk != protent.RiskDataCheck || len(uniqOnlyPlan.Warnings) == 0 {
			t.Errorf("unique-only data_check plan = %+v", uniqOnlyPlan)
		}

		// SQLite table rebuild when default changes -> RiskTableRebuild + warning.
		if onSQLite {
			rebuildPlan, err := runtime.PlanMigration(ctx, drv, family(schema.Cascade, "a"))
			if err != nil {
				t.Fatal(err)
			}
			if err := runtime.Migrate(ctx, drv, family(schema.Cascade, "a")); err != nil {
				t.Fatal(err)
			}
			_ = rebuildPlan
			rb, err := runtime.PlanMigration(ctx, drv, family(schema.Cascade, "b"))
			if err != nil {
				t.Fatal(err)
			}
			if !rb.HasDrift || rb.MaxRisk != protent.RiskTableRebuild || len(rb.Warnings) == 0 {
				t.Errorf("table_rebuild plan = %+v", rb)
			}
		}

		// Two-pass createFilled (nullable -> NOT NULL with default on existing row).
		if err := runtime.Migrate(ctx, drv, makeTables(optCol, nil, "")); err != nil {
			t.Fatal(err)
		}
		if _, err := drv.ExecContext(ctx, "INSERT INTO items (code, note) VALUES ('r1', NULL)"); err != nil {
			t.Fatal(err)
		}
		reqDefault := &schema.Column{Name: "note", Type: field.TypeString, Default: "filled"}
		fillPlan, err := runtime.PlanMigration(ctx, drv, makeTables(reqDefault, nil, ""))
		if err != nil {
			t.Fatal(err)
		}
		if !fillPlan.HasDrift || len(fillPlan.SQL) == 0 {
			t.Errorf("two-pass plan empty: %+v", fillPlan)
		}
		if !onSQLite && !slices.ContainsFunc(fillPlan.Changes, func(c protent.MigrationChange) bool {
			return c.Kind == "backfill_column" && c.Table == "items" && c.Column == "note"
		}) {
			t.Errorf("expected backfill_column in two-pass plan: %+v", fillPlan.Changes)
		}

		// Destructive change -> RiskDestructive + warning.
		if err := runtime.Migrate(ctx, drv, makeTables(optCol, nil, "")); err != nil {
			t.Fatal(err)
		}
		destPlan, err := runtime.PlanMigration(ctx, drv, makeTables(nil, nil, ""), protent.DropColumns())
		if err != nil {
			t.Fatal(err)
		}
		if !destPlan.HasDrift || destPlan.MaxRisk != protent.RiskDestructive || len(destPlan.Warnings) == 0 {
			t.Errorf("destructive plan = %+v", destPlan)
		}
	})

	t.Run("SQLite AUTOINCREMENT table rebuild", func(t *testing.T) {
		if !onSQLite {
			t.Skip("SQLite-specific AUTOINCREMENT table rebuild test")
		}
		drv := openEmpty(t)
		makeAuto := func(def string) []*schema.Table {
			id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
			return []*schema.Table{{
				Name:       "auto_items",
				PrimaryKey: []*schema.Column{id},
				Columns: []*schema.Column{
					id,
					{Name: "label", Type: field.TypeString, Default: def},
				},
			}}
		}
		if err := runtime.Migrate(ctx, drv, makeAuto("a")); err != nil {
			t.Fatal(err)
		}
		// Insert a row so sqlite_sequence exists and triggers UPDATE sqlite_sequence on rebuild.
		if _, err := drv.ExecContext(ctx, "INSERT INTO auto_items (label) VALUES ('first')"); err != nil {
			t.Fatal(err)
		}
		plan, err := runtime.PlanMigration(ctx, drv, makeAuto("b"))
		if err != nil {
			t.Fatal(err)
		}
		if !plan.HasDrift || plan.MaxRisk != protent.RiskTableRebuild {
			t.Fatalf("got HasDrift=%v MaxRisk=%v, want true / table_rebuild: %+v", plan.HasDrift, plan.MaxRisk, plan)
		}
		for _, c := range plan.Changes {
			if strings.HasPrefix(c.Table, "new_") {
				t.Errorf("staging table leaked into change: %+v", c)
			}
			if c.Kind == "backfill_column" {
				t.Errorf("unexpected backfill_column (sqlite_sequence misclassified): %+v", c)
			}
		}
		var rebuildWarnings int
		for _, w := range plan.Warnings {
			if strings.Contains(w, `"new_`) {
				t.Errorf("staging table leaked into warning: %q", w)
			}
			if strings.Contains(w, `table "auto_items" requires a SQLite table rebuild`) {
				rebuildWarnings++
			}
		}
		if rebuildWarnings != 1 {
			t.Errorf("got %d rebuild warnings for auto_items, want 1: %v", rebuildWarnings, plan.Warnings)
		}
	})
}
