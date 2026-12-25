package example_test

import (
	"math"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/schema/field"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db"
	"github.com/go-sphere/orm/internal/example/dbpb"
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
	if err := orm.Migrate(t.Context(), drv, []*schema.Table{old}); err != nil {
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

// TestTakeOverEntDatabase starts from the schema and the encoding of ent:
// no defaults, a timestamp column, a float column and an ENUM column.
func TestTakeOverEntDatabase(t *testing.T) {
	drv := openEmpty(t)
	id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	ent := &schema.Table{Name: "samples", PrimaryKey: []*schema.Column{id}, Columns: []*schema.Column{
		id,
		{Name: "code", Type: field.TypeString, Unique: true, Size: 32},
		{Name: "f32", Type: field.TypeFloat32},
		{Name: "status", Type: field.TypeEnum, Enums: []string{"paid", "closed"}},
		{Name: "opt_str", Type: field.TypeString, Nullable: true},
		{Name: "at", Type: field.TypeTime, Nullable: true},
		{Name: "tags", Type: field.TypeJSON},
		{Name: "blob", Type: field.TypeBytes},
	}}
	if err := orm.Migrate(t.Context(), drv, []*schema.Table{ent}); err != nil {
		t.Fatal(err)
	}
	client := db.NewClient(drv)
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	_, err := client.ExecContext(t.Context(), "INSERT INTO samples (code, f32, status, at, tags, `blob`) VALUES (?, ?, ?, ?, ?, ?)",
		"a", float32(math.Pi), "paid", at, `["x","y"]`, []byte{1, 0})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)
	want := &dbpb.Sample{
		Code: "a", Lang: "en", F32: math.Pi, Status: dbpb.Status_STATUS_PAID, At: timestamppb.New(at), Tags: []string{"x", "y"}, Blob: []byte{1, 0},
	}
	got := must[[]*dbpb.Sample](t)(client.Sample.Query().All(t.Context()))[0]
	want.Id = got.Id
	equal(t, "All", got, want)
	next := must[*dbpb.Sample](t)(client.Sample.UpdateOneID(got.Id).SetStatus(dbpb.Status_STATUS_UNSPECIFIED).Save(t.Context()))
	want = proto.CloneOf(want)
	want.Status, want.UpdatedAt = 0, next.UpdatedAt
	equal(t, "UpdateOneID", next, want)
}
