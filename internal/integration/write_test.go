package integration_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/sqljson"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/admin"
	"github.com/go-sphere/protent/internal/integration/db/adminsession"
	"github.com/go-sphere/protent/internal/integration/db/sample"
	"github.com/go-sphere/protent/internal/integration/db/setting"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/other"
)

func validationColumn(t *testing.T, err error, column string) {
	t.Helper()
	if ve, ok := errors.AsType[*protent.ValidationError](err); !ok || ve.Column != column {
		t.Errorf("err = %v, want a ValidationError on %q", err, column)
	}
}

func TestCreate(t *testing.T) {
	client := open(t)
	ctx := t.Context()

	t.Run("defaults", func(t *testing.T) {
		start := time.Now().Unix()
		a := must[*dbpb.Admin](t)(client.Admin.Create().SetUsername("a").SetPassword("p").Save(ctx))
		if a.Id < 1000 {
			t.Errorf("id = %d, want one from default_func", a.Id)
		}
		if a.CreatedAt < start || a.CreatedAt != a.UpdatedAt {
			t.Errorf("created_at %d, updated_at %d, want the same time from %d on", a.CreatedAt, a.UpdatedAt, start)
		}
		b := must[*dbpb.Admin](t)(client.Admin.Create().SetId(5).SetCreatedAt(6).SetUsername("b").SetPassword("p").Save(ctx))
		if b.Id != 5 || b.CreatedAt != 6 {
			t.Errorf("explicit values: id %d, created_at %d", b.Id, b.CreatedAt)
		}
	})
	t.Run("validation", func(t *testing.T) {
		validationColumn(t, client.Admin.Create().SetPassword("p").Exec(ctx), admin.FieldUsername)
		validationColumn(t, client.Admin.Create().SetUsername("").SetPassword("p").Exec(ctx), admin.FieldUsername)
		validationColumn(t, client.Admin.Create().SetAdmin(nil).Exec(ctx), "")
		validationColumn(t, client.Admin.Create().SetAdmin(&dbpb.Admin{}, protent.Only("nope")).Exec(ctx), "nope")
		validationColumn(t, client.AdminSession.Create().SetSessionKey(strings.Repeat("字", 37)).Exec(ctx), adminsession.FieldSessionKey)
		validationColumn(t, client.Sample.Create().SetCode("x").SetBlob(make([]byte, 100001)).Exec(ctx), sample.FieldBlob)
		validationColumn(t, client.Setting.Create().Exec(ctx), setting.FieldId)
		if err := client.AdminSession.Create().SetSessionKey(strings.Repeat("字", 36)).Exec(ctx); err != nil {
			t.Errorf("a string of exactly the maximum length: %v", err)
		}
	})
	t.Run("constraint", func(t *testing.T) {
		err := client.Admin.Create().SetUsername("a").SetPassword("p").Exec(ctx)
		if !protent.IsConstraintError(err) || protent.IsNotFound(err) {
			t.Errorf("duplicate username: %v", err)
		}
	})
	t.Run("string key", func(t *testing.T) {
		s := must[*dbpb.Setting](t)(client.Setting.Create().SetId("k").SetValue([]byte("v")).Save(ctx))
		equal(t, "Get", must[*dbpb.Setting](t)(client.Setting.Get(ctx, "k")), s)
	})
}

func TestCreateBulk(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if ms := must[[]*dbpb.Sample](t)(client.Sample.CreateBulk().Save(ctx)); len(ms) != 0 {
		t.Errorf("an empty bulk returned %v", ms)
	}
	// Leave gaps, so that the keys cannot be right by accident.
	seed(t, client)
	if _, err := client.Sample.Delete().Where(sample.I64GT(2)).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var builders []*db.SampleCreate
	for _, code := range []string{"z", "y", "x"} {
		builders = append(builders, client.Sample.Create().SetCode(code))
	}
	for _, m := range must[[]*dbpb.Sample](t)(client.Sample.CreateBulk(builders...).Save(ctx)) {
		equal(t, "Get", must[*dbpb.Sample](t)(client.Sample.Get(ctx, m.Id)), m)
	}

	n := must[int](t)(client.Sample.Query().Count(ctx))
	err := client.Sample.CreateBulk(client.Sample.Create().SetCode("ok"), client.Sample.Create()).Exec(ctx)
	validationColumn(t, err, sample.FieldCode)
	err = client.Sample.CreateBulk(client.Sample.Create().SetCode("ok"), client.Sample.Create().SetCode("z")).Exec(ctx)
	if !protent.IsConstraintError(err) {
		t.Errorf("duplicate code: %v", err)
	}
	err = client.Sample.CreateBulk(client.Sample.Create().SetCode("m"), client.Sample.Create().SetCode("n").SetId(9999)).Exec(ctx)
	validationColumn(t, err, sample.FieldId)
	if got := must[int](t)(client.Sample.Query().Count(ctx)); got != n {
		t.Errorf("failed bulks left %d rows", got-n)
	}
}

// TestSetMessage checks which fields are copied for each kind of builder.
func TestSetMessage(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	full := &dbpb.Admin{Id: 1, Username: "u", Nickname: "n", Avatar: "a", Password: "p", Roles: []string{"r"}, CreatedAt: 2, UpdatedAt: 3}
	created := must[*dbpb.Admin](t)(client.Admin.Create().SetAdmin(full).Save(ctx))
	if created.Id == 1 || created.CreatedAt == 2 || created.UpdatedAt == 3 {
		t.Errorf("create copied id or auto_time fields: %v", created)
	}
	if created.Roles[0] = "changed"; full.Roles[0] != "r" {
		t.Error("the saved message shares memory with the argument")
	}

	tests := []struct {
		name string
		msg  *dbpb.Admin
		opts []protent.SetOption
		want *dbpb.Admin // username, nickname, avatar, password, roles
	}{
		{"zero fields are written, except sensitive ones", &dbpb.Admin{Username: "u2"}, nil, &dbpb.Admin{Username: "u2", Password: "p"}},
		{"sensitive field", &dbpb.Admin{Username: "u", Password: "p2"}, nil, &dbpb.Admin{Username: "u", Password: "p2"}},
		{"only", &dbpb.Admin{Avatar: "a2", Nickname: "n2"}, []protent.SetOption{protent.Only(admin.FieldAvatar, admin.FieldRoles)}, &dbpb.Admin{Username: "u", Nickname: "n", Avatar: "a2", Password: "p"}},
		{"only nothing", &dbpb.Admin{Avatar: "a2"}, []protent.SetOption{protent.Only()}, full},
		{"except", &dbpb.Admin{Nickname: "n2"}, []protent.SetOption{protent.Except(admin.FieldUsername, admin.FieldRoles)}, &dbpb.Admin{Username: "u", Nickname: "n2", Password: "p", Roles: []string{"r"}}},
		{"skip zero of some", &dbpb.Admin{Username: "u"}, []protent.SetOption{protent.SkipZero(admin.FieldRoles)}, &dbpb.Admin{Username: "u", Password: "p", Roles: []string{"r"}}},
		{"skip every zero", &dbpb.Admin{Nickname: "n2"}, []protent.SetOption{protent.SkipZero()}, &dbpb.Admin{Username: "u", Nickname: "n2", Avatar: "a", Password: "p", Roles: []string{"r"}}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := must[*dbpb.Admin](t)(client.Admin.Create().SetAdmin(full).SetUsername("row" + string(rune('a'+i))).SetCreatedAt(7).SetUpdatedAt(8).Save(ctx))
			tt.msg.Id, tt.msg.CreatedAt, tt.msg.UpdatedAt = 1, 2, 3
			if tt.msg.Username == "u" || tt.want.Username == "u" {
				// The username is unique: give each row its own.
				if tt.msg.Username == "u" {
					tt.msg.Username = row.Username
				}
				tt.want = proto.CloneOf(tt.want)
				tt.want.Username = row.Username
			}
			got := must[*dbpb.Admin](t)(client.Admin.UpdateOneID(row.Id).SetAdmin(tt.msg, tt.opts...).Save(ctx))
			if got.CreatedAt != 7 || got.UpdatedAt <= 8 {
				t.Errorf("created_at %d, updated_at %d", got.CreatedAt, got.UpdatedAt)
			}
			want := proto.CloneOf(tt.want)
			want.Id, want.CreatedAt, want.UpdatedAt = row.Id, got.CreatedAt, got.UpdatedAt
			equal(t, "UpdateOneID", got, want)
		})
	}

	t.Run("immutable", func(t *testing.T) {
		s := must[*dbpb.AdminSession](t)(client.AdminSession.Create().SetAdminSession(&dbpb.AdminSession{Uid: 1, SessionKey: "k", Expires: 9}).Save(ctx))
		got := must[*dbpb.AdminSession](t)(client.AdminSession.UpdateOneID(s.Id).SetAdminSession(&dbpb.AdminSession{Uid: 2, SessionKey: "k2", IsRevoked: true}).Save(ctx))
		if got.Uid != 1 || got.SessionKey != "k" || got.Expires != 9 || !got.IsRevoked {
			t.Errorf("got %v", got)
		}
	})
	t.Run("a string key without default_func", func(t *testing.T) {
		m := must[*dbpb.Setting](t)(client.Setting.Create().SetSetting(&dbpb.Setting{Id: "k", Value: []byte("v")}).Save(ctx))
		if m.Id != "k" {
			t.Errorf("created %v", m)
		}
		m = must[*dbpb.Setting](t)(client.Setting.UpdateOneID("k").SetSetting(&dbpb.Setting{Id: "other", Value: []byte("w")}).Save(ctx))
		if m.Id != "k" || string(m.Value) != "w" {
			t.Errorf("updated %v", m)
		}
		if err := client.Setting.Create().SetSetting(&dbpb.Setting{Id: "x"}, protent.Except(setting.FieldId)).Exec(ctx); !protent.IsValidationError(err) {
			t.Errorf("without the key: %v", err)
		}
	})
	t.Run("the later call wins", func(t *testing.T) {
		b := client.Sample.Create().SetLang("x").SetSample(&dbpb.Sample{Code: "c1", Note: "n"}).SetNote("n2")
		m := must[*dbpb.Sample](t)(b.Save(ctx))
		if m.Lang != "x" || m.Note != "n2" {
			t.Errorf("lang %q, note %q", m.Lang, m.Note)
		}
		m = must[*dbpb.Sample](t)(client.Sample.UpdateOneID(m.Id).SetI64(5).AddI64(2).AddI64(3).AddF64(1).SetF64(9).Save(ctx))
		if m.I64 != 5 || m.F64 != 9 {
			t.Errorf("i64 = %d, want 0+5; f64 = %v, want 9", m.I64, m.F64)
		}
	})
	t.Run("nullable fields become NULL", func(t *testing.T) {
		m := must[*dbpb.Sample](t)(client.Sample.Create().SetSample(fullSample(t)).Save(ctx))
		must[*dbpb.Sample](t)(client.Sample.UpdateOneID(m.Id).SetSample(&dbpb.Sample{Code: "nulls"}).Save(ctx))
		q := client.Sample.Query().Where(sample.IdEQ(m.Id), sample.OptStrIsNil(), sample.OptI64IsNil(), sample.OptBlobIsNil(), sample.OptStatusIsNil(), sample.AtIsNil(), sample.ProfileIsNil(), sample.ExtraIsNil())
		if n := must[int](t)(q.Count(ctx)); n != 1 {
			t.Error("not every nullable column is NULL")
		}
	})
}

func TestUpdate(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	seed(t, client)
	id := must[int64](t)(client.Sample.Query().Where(sample.CodeEQ("a")).OnlyID(ctx))

	t.Run("add and clear", func(t *testing.T) {
		m := must[*dbpb.Sample](t)(client.Sample.UpdateOneID(id).AddI32(-3).AddU32(5).AddU32(-1).AddF64(0.5).AddOptI64(4).ClearOptStr().SetAt(timestamppb.Now()).ClearAt().Save(ctx))
		if m.I32 != -3 || m.U32 != 4 || m.F64 != 0.5 || m.GetOptI64() != 4 || m.OptStr != nil || m.At != nil {
			t.Errorf("got %v", m)
		}
	})
	t.Run("not found", func(t *testing.T) {
		if err := client.Sample.UpdateOneID(-1).SetNote("x").Exec(ctx); !protent.IsNotFound(err) {
			t.Errorf("missing row: %v", err)
		}
		if err := client.Sample.UpdateOneID(id).Where(sample.CodeEQ("b")).SetNote("x").Exec(ctx); !protent.IsNotFound(err) {
			t.Errorf("predicate that does not match: %v", err)
		}
		if err := client.Setting.UpdateOneID("none").Exec(ctx); !protent.IsNotFound(err) {
			t.Errorf("missing row without changes: %v", err)
		}
	})
	t.Run("same values", func(t *testing.T) {
		// MySQL reports no affected row here, which must not read as not found.
		must[*dbpb.Setting](t)(client.Setting.Create().SetId("s").SetValue([]byte("v")).Save(ctx))
		if err := client.Setting.UpdateOneID("s").Where(setting.IdHasPrefix("s")).SetValue([]byte("v")).Exec(ctx); err != nil {
			t.Error(err)
		}
		if err := client.Setting.UpdateOneID("s").Exec(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Run("changing what the predicate tests", func(t *testing.T) {
		m, err := client.Sample.UpdateOneID(id).Where(sample.FlagEQ(true)).SetFlag(false).Save(ctx)
		if err != nil || m.Flag {
			t.Errorf("got %v, %v", m, err)
		}
	})
	t.Run("validation", func(t *testing.T) {
		validationColumn(t, client.Sample.UpdateOneID(id).SetCode("").Exec(ctx), sample.FieldCode)
		validationColumn(t, client.Sample.Update().SetCode(strings.Repeat("x", 33)).Exec(ctx), sample.FieldCode)
	})
	t.Run("many", func(t *testing.T) {
		before := must[*dbpb.Sample](t)(client.Sample.Query().Where(sample.CodeEQ("d")).Only(ctx))
		time.Sleep(2 * time.Millisecond)
		if n := must[int](t)(client.Sample.Update().Where(sample.I64GT(3)).SetNote("many").Save(ctx)); n != 2 {
			t.Errorf("updated %d rows, want 2", n)
		}
		after := must[*dbpb.Sample](t)(client.Sample.Query().Where(sample.CodeEQ("d")).Only(ctx))
		if after.Note != "many" || after.UpdatedAt <= before.UpdatedAt || !proto.Equal(after.CreatedAt, before.CreatedAt) {
			t.Errorf("got %v after %v", after, before)
		}
		if n := must[int](t)(client.Setting.Update().Save(ctx)); n != 0 {
			t.Errorf("an update without changes reports %d rows", n)
		}
	})
	t.Run("exec does not read the row", func(t *testing.T) {
		if _, err := client.ExecContext(ctx, "UPDATE samples SET opt_status = 'gone' WHERE code = 'e'"); err != nil {
			t.Fatal(err)
		}
		e := must[int64](t)(client.Sample.Query().Where(sample.CodeEQ("e")).OnlyID(ctx))
		if err := client.Sample.UpdateOneID(e).SetNote("x").Exec(ctx); err != nil {
			t.Error(err)
		}
		if err := client.Sample.UpdateOneID(e).ClearOptStatus().Exec(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Run("modify", func(t *testing.T) {
		m := must[*dbpb.Sample](t)(client.Sample.UpdateOneID(id).SetNote("m").Modify(func(b *sql.UpdateBuilder) {
			b.Set(sample.FieldI64, sql.ExprFunc(func(b *sql.Builder) { b.WriteString("i64 * 2 + ").Arg(40) }))
			sqljson.Append(b, sample.FieldTags, []string{"new"})
		}).Save(ctx))
		if m.Note != "m" || m.I64 != 42 || !slices.Equal(m.Tags, []string{"a", "all", "new"}) {
			t.Errorf("got %v", m)
		}
		n := must[int](t)(client.Setting.Update().Modify(func(b *sql.UpdateBuilder) { b.Set(setting.FieldValue, "all") }).Save(ctx))
		if n != 1 {
			t.Errorf("updated %d settings with a modifier only", n)
		}
	})
	t.Run("too long for the default size", func(t *testing.T) {
		long := strings.Repeat("ä", 256)
		if err := client.Sample.UpdateOneID(id).SetLang(long).Exec(ctx); !protent.IsValidationError(err) {
			t.Errorf("256 characters: %v", err)
		}
		if err := client.Sample.UpdateOneID(id).SetLang(long[2:]).SetNote(long).Exec(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Run("condition in a modifier", func(t *testing.T) {
		if onMySQL {
			t.Skip("MySQL does not tell a condition that failed from values that were already there")
		}
		update := func() *db.SampleUpdateOne {
			return client.Sample.UpdateOneID(id).SetNote("never").Modify(func(b *sql.UpdateBuilder) {
				b.Where(sql.EQ(sample.FieldCode, "nobody"))
			})
		}
		if m, err := update().Save(ctx); !protent.IsNotFound(err) {
			t.Errorf("Save = %v, %v", m, err)
		}
		if err := update().Exec(ctx); !protent.IsNotFound(err) {
			t.Errorf("Exec: %v", err)
		}
	})
	t.Run("predicates that are more than conditions", func(t *testing.T) {
		n := must[int](t)(client.Sample.Query().Count(ctx))
		for name, p := range map[string]func(*sql.Selector){
			"limit": func(s *sql.Selector) { s.Limit(1) },
			"order": func(s *sql.Selector) { s.OrderBy(s.C(sample.FieldId)) },
			"join": func(s *sql.Selector) {
				a := sql.Table(admin.Table)
				s.Join(a).On(s.C(sample.FieldId), a.C(admin.FieldId))
			},
		} {
			_, err1 := client.Sample.Update().Where(p).SetNote("x").Save(ctx)
			_, err2 := client.Sample.Delete().Where(p).Exec(ctx)
			if !protent.IsValidationError(err1) || !protent.IsValidationError(err2) {
				t.Errorf("%s: update %v, delete %v", name, err1, err2)
			}
		}
		if got := must[int](t)(client.Sample.Query().Where(sample.NoteNEQ("x")).Count(ctx)); got != n-1 {
			t.Errorf("%d of %d rows are unchanged, want all but e", got, n)
		}
	})
	t.Run("selector error", func(t *testing.T) {
		bad := func(s *sql.Selector) { s.AddError(errors.New("bad predicate")) }
		_, err1 := client.Sample.Update().Where(bad).SetNote("x").Save(ctx)
		_, err2 := client.Sample.UpdateOneID(id).Where(bad).SetNote("x").Save(ctx)
		_, err3 := client.Sample.Delete().Where(bad).Exec(ctx)
		_, err4 := client.Sample.Query().Where(bad).All(ctx)
		_, err5 := client.Sample.Query().Where(bad).Count(ctx)
		for i, err := range []error{err1, err2, err3, err4, err5} {
			if err == nil || !strings.Contains(err.Error(), "bad predicate") {
				t.Errorf("%d: %v", i, err)
			}
		}
	})
}

// TestOptimisticLock: a condition on a stale version must fail even in a
// transaction whose snapshot still shows the old version.
func TestOptimisticLock(t *testing.T) {
	if onSQLite {
		t.Skip("SQLite does not let another connection write during the transaction")
	}
	client := open(t)
	m := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("a").SetI64(1).Save(t.Context()))
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		if _, err := tx.Sample.Get(ctx, m.Id); err != nil { // takes the snapshot
			return err
		}
		if err := client.Sample.UpdateOneID(m.Id).AddI64(1).Exec(ctx); err != nil {
			return err
		}
		return tx.Sample.UpdateOneID(m.Id).Where(sample.I64EQ(1)).AddI64(1).Exec(ctx)
	})
	if !protent.IsNotFound(err) {
		t.Errorf("err = %v, want a NotFoundError", err)
	}
}

// TestUpdateReturnsTheLatestRow: the update sees what others committed after
// the snapshot of the transaction, so the returned row must show it as well.
func TestUpdateReturnsTheLatestRow(t *testing.T) {
	if onSQLite {
		t.Skip("SQLite does not let another connection write during the transaction")
	}
	client := open(t)
	m := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("a").SetNote("old").Save(t.Context()))
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		if onMySQL {
			if _, err := tx.ExecContext(ctx, "SET SESSION innodb_snapshot_isolation = OFF"); err != nil && !strings.Contains(err.Error(), "Unknown system variable") {
				return err
			}
		}
		if _, err := tx.Sample.Get(ctx, m.Id); err != nil { // takes the snapshot
			return err
		}
		if err := client.Sample.UpdateOneID(m.Id).SetNote("new").SetFlag(true).Exec(ctx); err != nil {
			return err
		}
		for _, flag := range []bool{true, false} { // the first one changes nothing
			got, err := tx.Sample.UpdateOneID(m.Id).SetFlag(flag).SetUpdatedAt(1).Save(ctx)
			if err != nil {
				return err
			}
			if got.Note != "new" || got.Flag != flag {
				t.Errorf("Save returned note %q, flag %v", got.Note, got.Flag)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

func TestDelete(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	seed(t, client)
	id := must[int64](t)(client.Sample.Query().Where(sample.CodeEQ("a")).OnlyID(ctx))
	if err := client.Sample.DeleteOneID(id).Where(sample.CodeEQ("b")).Exec(ctx); !protent.IsNotFound(err) {
		t.Errorf("predicate that does not match: %v", err)
	}
	if err := client.Sample.DeleteOneID(id).Exec(ctx); err != nil {
		t.Error(err)
	}
	if err := client.Sample.DeleteOneID(id).Exec(ctx); !protent.IsNotFound(err) {
		t.Errorf("deleting twice: %v", err)
	}
	if n := must[int](t)(client.Sample.Delete().Where(sample.I64In(2, 3)).Exec(ctx)); n != 2 {
		t.Errorf("deleted %d rows, want 2", n)
	}
	if n := must[int](t)(client.Sample.Delete().Exec(ctx)); n != 2 {
		t.Errorf("deleted %d rows, want the other 2", n)
	}
}

func TestUpsert(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	start := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("a").SetNote("n").SetLang("fr").SetI64(5).SetUpdatedAt(1).SetCreatedAt(timestamppb.New(time.Unix(100, 0))).Save(ctx))
	get := func() *dbpb.Sample { return must[*dbpb.Sample](t)(client.Sample.Get(ctx, start.Id)) }
	run := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	run(client.Sample.Create().SetCode("a").SetNote("ignored").OnConflictColumns(sample.FieldCode).Ignore().Exec(ctx))
	equal(t, "Ignore", get(), start)

	run(client.Sample.Create().SetCode("a").SetNote("n2").OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx))
	got := get()
	if got.Note != "n2" || got.UpdatedAt == 1 {
		t.Errorf("UpdateNewValues: note %q, updated_at %d", got.Note, got.UpdatedAt)
	}
	if got.Lang != "fr" || got.I64 != 5 || !proto.Equal(got.CreatedAt, start.CreatedAt) {
		t.Errorf("UpdateNewValues changed columns that were not set: %v", got)
	}

	run(client.Sample.Create().SetCode("a").SetNote("n3").SetI64(100).OnConflictColumns(sample.FieldCode).AddI64(2).SetLang("de").Exec(ctx))
	if got = get(); got.Note != "n2" || got.I64 != 7 || got.Lang != "de" {
		t.Errorf("setters: note %q, i64 %d, lang %q", got.Note, got.I64, got.Lang)
	}
	run(client.Sample.Create().SetCode("a").SetNote("n4").SetI64(100).OnConflictColumns(sample.FieldCode).UpdateNewValues().AddI64(1).Exec(ctx))
	if got = get(); got.Note != "n4" || got.I64 != 8 {
		t.Errorf("UpdateNewValues with AddI64: note %q, i64 %d", got.Note, got.I64)
	}
	run(client.Sample.Create().SetCode("a").SetNote("n5").OnConflict(sql.ConflictColumns(sample.FieldCode), sql.ResolveWith(func(s *sql.UpdateSet) { s.SetExcluded(sample.FieldNote) })).Exec(ctx))
	if got = get(); got.Note != "n5" {
		t.Errorf("OnConflict: note %q", got.Note)
	}

	run(client.Sample.Create().SetCode("new").SetNote("x").OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx))
	if n := must[int](t)(client.Sample.Query().Count(ctx)); n != 2 {
		t.Errorf("%d rows, want 2", n)
	}

	// The primary key is generated by default_func and must not change.
	a := must[*dbpb.Admin](t)(client.Admin.Create().SetUsername("u").SetPassword("p").Save(ctx))
	run(client.Admin.Create().SetUsername("u").SetPassword("p2").OnConflictColumns(admin.FieldUsername).UpdateNewValues().Exec(ctx))
	if b := must[*dbpb.Admin](t)(client.Admin.Query().Only(ctx)); b.Id != a.Id || b.Password != "p2" {
		t.Errorf("got %v, want id %d", b, a.Id)
	}
	run(client.Setting.Create().SetId("k").SetValue([]byte("1")).Exec(ctx))
	run(client.Setting.Create().SetId("k").OnConflictColumns(setting.FieldId).UpdateNewValues().Exec(ctx))
	run(client.Setting.Create().SetId("k").SetValue([]byte("2")).OnConflictColumns(setting.FieldId).UpdateNewValues().Exec(ctx))
	if s := must[*dbpb.Setting](t)(client.Setting.Get(ctx, "k")); !slices.Equal(s.Value, []byte("2")) {
		t.Errorf("value %q", s.Value)
	}

	create := func() *db.SampleCreate { return client.Sample.Create().SetCode("a") }
	validationColumn(t, create().OnConflictColumns(sample.FieldCode).Exec(ctx), "")
	validationColumn(t, create().OnConflictColumns(sample.FieldCode).Ignore().SetNote("x").Exec(ctx), "")
	validationColumn(t, create().OnConflictColumns().Ignore().Exec(ctx), "")
	validationColumn(t, create().OnConflictColumns("nope").Ignore().Exec(ctx), "nope")
}

func TestUpsertBulk(t *testing.T) {
	var statements int
	drv := openEmpty(t)
	if err := db.NewClient(drv).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	client := db.NewClient(protent.WrapDriver(drv, func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		statements++
		return next(ctx)
	}))
	ctx := t.Context()
	create := func(code string) *db.SampleCreate { return client.Sample.Create().SetCode(code) }
	get := func(code string) *dbpb.Sample {
		t.Helper()
		return must[*dbpb.Sample](t)(client.Sample.Query().Where(sample.CodeEQ(code)).Only(ctx))
	}
	run := func(want int, u interface{ Exec(context.Context) error }) {
		t.Helper()
		statements = 0
		if err := u.Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if statements != want {
			t.Errorf("%d statements, want %d", statements, want)
		}
	}
	a := must[*dbpb.Sample](t)(create("a").SetNote("a1").SetLang("fr").SetI64(5).Save(ctx))

	run(1, client.Sample.CreateBulk(create("a").SetNote("a2"), create("b").SetNote("b2")).OnConflictColumns(sample.FieldCode).UpdateNewValues())
	if got := get("a"); got.Id != a.Id || got.Note != "a2" || got.Lang != "fr" || got.I64 != 5 {
		t.Errorf("existing row: %v", got)
	}
	if got := get("b"); got.Note != "b2" || got.Lang != "en" {
		t.Errorf("new row: %v", got)
	}

	// A column that was set for one row only must not change in the others.
	run(2, client.Sample.CreateBulk(create("a").SetNote("a3"), create("b").SetNote("b3").SetI64(7), create("c").SetNote("c3").SetI64(8)).
		OnConflictColumns(sample.FieldCode).UpdateNewValues())
	if x, y, z := get("a"), get("b"), get("c"); x.Note != "a3" || x.I64 != 5 || y.Note != "b3" || y.I64 != 7 || z.I64 != 8 {
		t.Errorf("got %v, %v, %v", x, y, z)
	}

	run(1, client.Sample.CreateBulk(create("a").SetNote("x"), create("b").SetI64(1), create("d")).OnConflictColumns(sample.FieldCode).Ignore())
	if x, y := get("a"), get("b"); x.Note != "a3" || y.I64 != 7 || get("d").Id == 0 {
		t.Errorf("Ignore: got %v, %v", x, y)
	}
	run(1, client.Sample.CreateBulk(create("a"), create("b").SetNote("x")).OnConflictColumns(sample.FieldCode).AddI64(10))
	if x, y := get("a"), get("b"); x.I64 != 15 || y.I64 != 17 || y.Note != "b3" {
		t.Errorf("AddI64: got %v, %v", x, y)
	}
	run(1, client.Sample.CreateBulk(create("a").SetNote("a4"), create("e").SetNote("e4")).
		OnConflict(sql.ConflictColumns(sample.FieldCode), sql.ResolveWith(func(s *sql.UpdateSet) { s.SetExcluded(sample.FieldNote) })))
	if x, y := get("a"), get("e"); x.Note != "a4" || y.Note != "e4" {
		t.Errorf("OnConflict: got %v, %v", x, y)
	}
	// Rows with and without a primary key, and the same row twice: the later wins.
	run(3, client.Sample.CreateBulk(create("f").SetNote("f1"), create("g").SetId(900), create("f").SetNote("f2")).OnConflictColumns(sample.FieldCode).UpdateNewValues())
	if x, y := get("f"), get("g"); x.Note != "f2" || y.Id != 900 {
		t.Errorf("got %v, %v", x, y)
	}
	run(0, client.Sample.CreateBulk().OnConflictColumns(sample.FieldCode).UpdateNewValues())
	run(0, client.Sample.CreateBulk().OnConflict(sql.ConflictColumns(sample.FieldCode), sql.DoNothing()))

	validationColumn(t, client.Sample.CreateBulk(create("h"), create("")).OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx), sample.FieldCode)
	// If a later statement fails, the first one is undone.
	fail := errors.New("second statement")
	n := 0
	broken := db.NewClient(protent.WrapDriver(drv, func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		if n++; n == 2 {
			return fail
		}
		return next(ctx)
	}))
	err := broken.Sample.CreateBulk(create("i"), create("j").SetNote("x")).OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx)
	if exists := must[bool](t)(client.Sample.Query().Where(sample.CodeIn("h", "i", "j")).Exist(ctx)); !errors.Is(err, fail) || exists {
		t.Errorf("err = %v, rows written: %v", err, exists)
	}
	// In a transaction the statements join it.
	err = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		if err := tx.Sample.CreateBulk(create("k"), create("l").SetNote("x")).OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		return fail
	})
	if exists := must[bool](t)(client.Sample.Query().Where(sample.CodeIn("k", "l")).Exist(ctx)); !errors.Is(err, fail) || exists {
		t.Errorf("err = %v, rows written: %v", err, exists)
	}
}

func TestCreateBulkChunking(t *testing.T) {
	drv := openEmpty(t)
	if err := db.NewClient(drv).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	var inserts int
	client := db.NewClient(protent.WrapDriver(drv, func(ctx context.Context, query string, _ []any, next func(context.Context) error) error {
		if strings.HasPrefix(query, "INSERT") {
			inserts++
		}
		return next(ctx)
	}))
	ctx := t.Context()

	t.Run("validation", func(t *testing.T) {
		for _, n := range []int{0, -1} {
			if _, err := client.Sample.CreateBulk(client.Sample.Create().SetCode("bad")).BatchSize(n).Save(ctx); !protent.IsValidationError(err) {
				t.Errorf("Save BatchSize(%d): %v", n, err)
			}
			if err := client.Sample.CreateBulk(client.Sample.Create().SetCode("bad")).BatchSize(n).OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx); !protent.IsValidationError(err) {
				t.Errorf("Upsert BatchSize(%d): %v", n, err)
			}
		}
	})

	t.Run("explicit BatchSize and rollback", func(t *testing.T) {
		builders := make([]*db.SampleCreate, 10)
		for i := range builders {
			builders[i] = client.Sample.Create().SetCode(fmt.Sprintf("b-%02d", i)).SetI64(int64(i))
		}
		inserts = 0
		saved := must[[]*dbpb.Sample](t)(client.Sample.CreateBulk(builders...).BatchSize(3).Save(ctx))
		if inserts != 4 || len(saved) != 10 {
			t.Fatalf("inserts=%d len=%d, want 4, 10", inserts, len(saved))
		}
		for i, m := range saved {
			if m.Id == 0 {
				t.Fatalf("row %d has zero ID", i)
			}
			if i > 0 && m.Id == saved[i-1].Id {
				t.Fatalf("duplicate ID %d", m.Id)
			}
		}
		equal(t, "first", must[*dbpb.Sample](t)(client.Sample.Get(ctx, saved[0].Id)), saved[0])
		equal(t, "last", must[*dbpb.Sample](t)(client.Sample.Get(ctx, saved[9].Id)), saved[9])

		// Failure in batch 2 rolls back batch 1 atomically.
		failing := []*db.SampleCreate{
			client.Sample.Create().SetCode("roll-1"),
			client.Sample.Create().SetCode("roll-2"),
			client.Sample.Create().SetCode("b-00"), // duplicate unique code in second batch
		}
		if err := client.Sample.CreateBulk(failing...).BatchSize(2).Exec(ctx); !protent.IsUniqueError(err) {
			t.Errorf("expected unique error, got %v", err)
		}
		if exists := must[bool](t)(client.Sample.Query().Where(sample.CodeIn("roll-1", "roll-2")).Exist(ctx)); exists {
			t.Error("batch 1 was committed despite failure in batch 2")
		}
	})

	t.Run("auto chunking over parameter limit and upsert", func(t *testing.T) {
		// Sample has 33 non-PK columns; 2000 rows exceed 32766 (SQLite) and 65535 (MySQL/Postgres) params.
		const total = 2000
		builders := make([]*db.SampleCreate, total)
		for i := range builders {
			builders[i] = client.Sample.Create().SetCode(fmt.Sprintf("auto-%04d", i)).SetI64(int64(i))
		}
		inserts = 0
		saved := must[[]*dbpb.Sample](t)(client.Sample.CreateBulk(builders...).Save(ctx))
		if inserts < 2 || len(saved) != total {
			t.Fatalf("inserts=%d len=%d, want >=2, %d", inserts, len(saved), total)
		}
		seen := make(map[int64]bool, total)
		for _, m := range saved {
			if m.Id == 0 || seen[m.Id] {
				t.Fatalf("invalid or duplicate ID %d", m.Id)
			}
			seen[m.Id] = true
		}
		equal(t, "auto first", must[*dbpb.Sample](t)(client.Sample.Get(ctx, saved[0].Id)), saved[0])
		equal(t, "auto last", must[*dbpb.Sample](t)(client.Sample.Get(ctx, saved[total-1].Id)), saved[total-1])

		// Chunked upsert updating existing rows and inserting one new row.
		upserts := make([]*db.SampleCreate, total+1)
		for i := range total {
			upserts[i] = client.Sample.Create().SetCode(fmt.Sprintf("auto-%04d", i)).SetI64(int64(i + 10000))
		}
		upserts[total] = client.Sample.Create().SetCode("auto-extra").SetI64(99999)
		inserts = 0
		if err := client.Sample.CreateBulk(upserts...).OnConflictColumns(sample.FieldCode).UpdateNewValues().Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if inserts < 2 {
			t.Errorf("upsert inserts=%d, want >=2 chunks", inserts)
		}
		if got := must[*dbpb.Sample](t)(client.Sample.Query().Where(sample.CodeEQ("auto-0000")).Only(ctx)); got.I64 != 10000 {
			t.Errorf("upserted i64=%d, want 10000", got.I64)
		}
		if got := must[*dbpb.Sample](t)(client.Sample.Query().Where(sample.CodeEQ("auto-extra")).Only(ctx)); got.I64 != 99999 {
			t.Errorf("inserted i64=%d, want 99999", got.I64)
		}
	})
}

func TestDeleteBatchAndLimit(t *testing.T) {
	drv := openEmpty(t)
	if err := db.NewClient(drv).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	var selects, deletes int
	var onDelete func(query string)
	client := db.NewClient(protent.WrapDriver(drv, func(ctx context.Context, query string, _ []any, next func(context.Context) error) error {
		switch {
		case strings.HasPrefix(query, "SELECT"):
			selects++
		case strings.HasPrefix(query, "DELETE"):
			deletes++
			if onDelete != nil {
				onDelete(query)
			}
		}
		return next(ctx)
	}))
	ctx := t.Context()

	reseed := func(n int) {
		t.Helper()
		if _, err := client.Sample.Delete().Exec(ctx); err != nil {
			t.Fatal(err)
		}
		builders := make([]*db.SampleCreate, n)
		for i := range builders {
			builders[i] = client.Sample.Create().SetCode(fmt.Sprintf("d-%02d", i)).SetI64(int64(i))
		}
		if err := client.Sample.CreateBulk(builders...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("validation and zero limit", func(t *testing.T) {
		if _, err := client.Sample.Delete().Limit(-1).Exec(ctx); !protent.IsValidationError(err) {
			t.Errorf("Limit(-1): %v", err)
		}
		for _, n := range []int{0, -2} {
			if _, err := client.Sample.Delete().BatchSize(n).Exec(ctx); !protent.IsValidationError(err) {
				t.Errorf("BatchSize(%d): %v", n, err)
			}
		}
		reseed(3)
		if n := must[int](t)(client.Sample.Delete().Limit(0).Exec(ctx)); n != 0 {
			t.Errorf("Limit(0) deleted %d", n)
		}
		if n := must[int](t)(client.Sample.Query().Count(ctx)); n != 3 {
			t.Errorf("remaining = %d, want 3", n)
		}
	})

	t.Run("Limit", func(t *testing.T) {
		reseed(7)
		if n := must[int](t)(client.Sample.Delete().Where(sample.I64LT(5)).Limit(3).Exec(ctx)); n != 3 {
			t.Errorf("deleted %d, want 3", n)
		}
		if n := must[int](t)(client.Sample.Query().Count(ctx)); n != 4 {
			t.Errorf("remaining = %d, want 4", n)
		}
	})

	t.Run("BatchSize and Limit", func(t *testing.T) {
		reseed(7)
		selects, deletes = 0, 0
		if n := must[int](t)(client.Sample.Delete().BatchSize(2).Exec(ctx)); n != 7 {
			t.Errorf("deleted %d, want 7", n)
		}
		if selects != 4 || deletes != 4 {
			t.Errorf("selects=%d deletes=%d, want 4, 4", selects, deletes)
		}
		if n := must[int](t)(client.Sample.Query().Count(ctx)); n != 0 {
			t.Errorf("remaining = %d, want 0", n)
		}

		reseed(7)
		selects, deletes = 0, 0
		if n := must[int](t)(client.Sample.Delete().BatchSize(2).Limit(5).Exec(ctx)); n != 5 {
			t.Errorf("BatchSize(2).Limit(5) deleted %d, want 5", n)
		}
		if selects != 3 || deletes != 3 {
			t.Errorf("selects=%d deletes=%d, want 3, 3", selects, deletes)
		}
		if n := must[int](t)(client.Sample.Query().Count(ctx)); n != 2 {
			t.Errorf("remaining = %d, want 2", n)
		}
	})

	t.Run("concurrent deletion preserves keyset progression", func(t *testing.T) {
		reseed(7)
		ids := must[[]int64](t)(client.Sample.Query().Order(sample.ById()).IDs(ctx))
		deletes = 0
		onDelete = func(string) {
			if deletes == 2 {
				// Concurrently delete the 2nd batch's keys right before DELETE runs so affected == 0.
				if _, err := drv.ExecContext(ctx, rebind("DELETE FROM samples WHERE id IN (?, ?)"), ids[2], ids[3]); err != nil {
					t.Error(err)
				}
			}
		}
		defer func() { onDelete = nil }()
		n := must[int](t)(client.Sample.Delete().BatchSize(2).Exec(ctx))
		if n != 5 {
			t.Errorf("BatchSize reported %d deleted (concurrently deleted 2), want 5", n)
		}
		if rem := must[int](t)(client.Sample.Query().Count(ctx)); rem != 0 {
			t.Errorf("remaining = %d, want 0 (stopped early after concurrent delete)", rem)
		}
	})

	t.Run("concurrent modification skips row no longer matching Where", func(t *testing.T) {
		reseed(7)
		matchingIDs := must[[]int64](t)(client.Sample.Query().Where(sample.I64LT(5)).Order(sample.ById()).IDs(ctx))
		if len(matchingIDs) != 5 {
			t.Fatalf("matchingIDs = %v, want 5 rows", matchingIDs)
		}
		targetID := matchingIDs[2]
		deletes = 0
		onDelete = func(string) {
			if deletes == 2 {
				// Concurrently update a row in batch 2 so it no longer matches Where(i64 < 5).
				if _, err := drv.ExecContext(ctx, rebind("UPDATE samples SET i64 = 99 WHERE id = ?"), targetID); err != nil {
					t.Error(err)
				}
			}
		}
		defer func() { onDelete = nil }()
		n := must[int](t)(client.Sample.Delete().Where(sample.I64LT(5)).BatchSize(2).Exec(ctx))
		if n != len(matchingIDs)-1 {
			t.Errorf("deleted %d, want %d (modified row should be skipped)", n, len(matchingIDs)-1)
		}
		row, err := client.Sample.Get(ctx, targetID)
		if err != nil {
			t.Fatalf("modified row %d should survive batch delete: %v", targetID, err)
		}
		if row.I64 != 99 {
			t.Errorf("modified row i64 = %d, want 99", row.I64)
		}
		if rem := must[int](t)(client.Sample.Query().Where(sample.I64LT(5)).Count(ctx)); rem != 0 {
			t.Errorf("remaining matching rows = %d, want 0", rem)
		}
	})
}

func TestConstraintErrors(t *testing.T) {
	client := open(t)
	ctx := t.Context()

	t.Run("unique", func(t *testing.T) {
		root := must[*dbpb.Admin](t)(client.Admin.Create().SetUsername("uniq").SetPassword("p").Save(ctx))
		_ = root
		err := client.Admin.Create().SetUsername("uniq").SetPassword("p").Exec(ctx)
		if !protent.IsUniqueError(err) || !protent.IsConstraintError(err) || protent.IsForeignKeyError(err) || protent.IsCheckError(err) {
			t.Errorf("unique violation classification wrong: %v", err)
		}
	})

	t.Run("foreign key", func(t *testing.T) {
		root := must[*dbpb.Admin](t)(client.Admin.Create().SetUsername("fk-admin").SetPassword("p").Save(ctx))
		tk := must[*other.Ticket](t)(client.Ticket.Create().SetCode("fk-t").Save(ctx))
		reply := must[*other.Reply](t)(client.Reply.Create().SetTicketId(tk.Id).SetAdminId(root.Id).Save(ctx))

		for name, err := range map[string]error{
			"insert missing parent": client.Reply.Create().SetTicketId(-1).Exec(ctx),
			"update missing parent": client.Reply.UpdateOneID(reply.Id).SetParentId(-1).Exec(ctx),
			"delete restricted":     client.Admin.DeleteOneID(root.Id).Exec(ctx),
		} {
			if !protent.IsForeignKeyError(err) || !protent.IsConstraintError(err) || protent.IsUniqueError(err) || protent.IsCheckError(err) {
				t.Errorf("%s classification wrong: %v", name, err)
			}
		}
	})

	t.Run("check", func(t *testing.T) {
		m := must[*other.Ticket](t)(client.Ticket.Create().SetCode("chk-ok").SetPriority(9).Save(ctx))
		for name, err := range map[string]error{
			"create priority": client.Ticket.Create().SetCode("chk-p").SetPriority(10).Exec(ctx),
			"create queue":    client.Ticket.Create().SetCode("chk-q").SetQueue("it's").Exec(ctx),
			"update priority": client.Ticket.UpdateOneID(m.Id).AddPriority(1).Exec(ctx),
		} {
			if !protent.IsCheckError(err) || !protent.IsConstraintError(err) || protent.IsUniqueError(err) || protent.IsForeignKeyError(err) {
				t.Errorf("%s classification wrong: %v", name, err)
			}
		}
	})

	if onPostgres {
		t.Run("postgres exclusion superset", func(t *testing.T) {
			if _, err := client.ExecContext(ctx, "ALTER TABLE samples ADD COLUMN span int4range DEFAULT '[1,5)'::int4range, ADD CONSTRAINT samples_span_excl EXCLUDE USING gist (span WITH &&)"); err != nil {
				t.Fatal(err)
			}
			if err := client.Sample.Create().SetCode("excl-1").Exec(ctx); err != nil {
				t.Fatal(err)
			}
			err := client.Sample.Create().SetCode("excl-2").Exec(ctx)
			if !protent.IsConstraintError(err) || protent.IsUniqueError(err) || protent.IsForeignKeyError(err) || protent.IsCheckError(err) {
				t.Errorf("exclusion violation classification wrong: %v", err)
			}
		})
	}
}
