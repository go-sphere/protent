package integration_test

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/integration/db"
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
