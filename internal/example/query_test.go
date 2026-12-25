package example_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/sqljson"
	"github.com/go-sphere/protent/internal/example/db"
	"github.com/go-sphere/protent/internal/example/db/admin"
	"github.com/go-sphere/protent/internal/example/db/adminsession"
	"github.com/go-sphere/protent/internal/example/db/predicate"
	"github.com/go-sphere/protent/internal/example/db/sample"
	"github.com/go-sphere/protent/internal/example/dbpb"
)

// seed creates samples a to e with i64 1 to 5; opt_str is set on a and b.
func seed(t testing.TB, client *db.Client) {
	t.Helper()
	var builders []*db.SampleCreate
	for i, code := range []string{"a", "b", "c", "d", "e"} {
		b := client.Sample.Create().SetCode(code).SetI64(int64(i + 1)).SetNote("Note_" + code + "%").SetTags([]string{code, "all"}).SetFlag(i%2 == 0)
		if i < 2 {
			b.SetOptStr("s")
		}
		builders = append(builders, b)
	}
	if err := client.Sample.CreateBulk(builders...).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func codes(ms []*dbpb.Sample) string {
	var out string
	for _, m := range ms {
		out += m.Code
	}
	return out
}

func TestPredicates(t *testing.T) {
	client := open(t)
	seed(t, client)
	tests := []struct {
		name string
		pred predicate.Sample
		want string
	}{
		{"EQ", sample.CodeEQ("b"), "b"},
		{"NEQ", sample.CodeNEQ("b"), "acde"},
		{"GT", sample.I64GT(4), "e"},
		{"GTE", sample.I64GTE(4), "de"},
		{"LT", sample.I64LT(2), "a"},
		{"LTE", sample.I64LTE(2), "ab"},
		{"In", sample.I64In(1, 5, 9), "ae"},
		{"In nothing", sample.I64In(), ""},
		{"NotIn", sample.I64NotIn(1, 5), "bcd"},
		{"NotIn nothing", sample.I64NotIn(), "abcde"},
		{"Contains", sample.NoteContains("te_c"), "c"},
		{"Contains is case sensitive only on SQLite", sample.NoteContains("%"), "abcde"},
		{"HasPrefix", sample.NoteHasPrefix("Note_d"), "d"},
		{"HasSuffix", sample.NoteHasSuffix("e%"), "e"},
		{"wildcards are literal", sample.NoteHasSuffix("_"), ""},
		{"EqualFold", sample.NoteEqualFold("nOTE_A%"), "a"},
		{"ContainsFold", sample.NoteContainsFold("NOTE_B"), "b"},
		{"bool", sample.FlagEQ(false), "bd"},
		{"enum", sample.KindEQ(dbpb.Kind_KIND_UNSPECIFIED), "abcde"},
		{"IsNil", sample.OptStrIsNil(), "cde"},
		{"NotNil", sample.OptStrNotNil(), "ab"},
		{"And", sample.And(sample.I64GT(1), sample.I64LT(4)), "bc"},
		{"Or", sample.Or(sample.CodeEQ("a"), sample.And(sample.I64GT(1), sample.I64LT(3))), "ab"},
		{"And of nothing", sample.And(), "abcde"},
		{"Or of nothing", sample.Or(), ""},
		{"Not", sample.Not(sample.Or(sample.CodeEQ("a"), sample.CodeEQ("b"))), "cde"},
		{"selector function", func(s *sql.Selector) { s.Where(sql.ExprP(s.C(sample.FieldI64)+" % 2 = ?", 0)) }, "bd"},
		{"sqljson", func(s *sql.Selector) { s.Where(sqljson.ValueContains(sample.FieldTags, "c")) }, "c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := client.Sample.Query().Where(tt.pred).Order(sample.ByI64())
			if got := codes(must[[]*dbpb.Sample](t)(q.All(t.Context()))); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if got := must[int](t)(q.Count(t.Context())); got != len(tt.want) {
				t.Errorf("Count = %d, want %d", got, len(tt.want))
			}
			if got := must[bool](t)(q.Exist(t.Context())); got != (tt.want != "") {
				t.Errorf("Exist = %v", got)
			}
		})
	}
}

func TestQuery(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if ms := must[[]*dbpb.Sample](t)(client.Sample.Query().All(ctx)); ms == nil || len(ms) != 0 {
		t.Errorf("All on an empty table = %#v, want an empty slice", ms)
	}
	seed(t, client)
	q := client.Sample.Query()

	t.Run("pages", func(t *testing.T) {
		desc := q.Clone().Order(sample.ByI64(sql.OrderDesc()))
		for _, tt := range []struct {
			q    *db.SampleQuery
			want string
		}{
			{desc.Clone(), "edcba"},
			{desc.Clone().Limit(2), "ed"},
			{desc.Clone().Limit(2).Offset(1), "dc"},
			{desc.Clone().Offset(3), "ba"},
			{desc.Clone().Limit(0), ""},
			{q.Clone().Order(sample.ByFlag(), sample.ByCode(sql.OrderDesc())), "dbeca"},
		} {
			if got := codes(must[[]*dbpb.Sample](t)(tt.q.All(ctx))); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		}
		if n := must[int](t)(desc.Limit(2).Offset(4).Count(ctx)); n != 5 {
			t.Errorf("Count of a page = %d, want the total 5", n)
		}
	})
	t.Run("one row", func(t *testing.T) {
		if _, err := q.Clone().Only(ctx); !protent.IsNotSingular(err) {
			t.Errorf("Only with 5 rows: %v", err)
		}
		none := q.Clone().Where(sample.CodeEQ("x"))
		_, err1 := none.Only(ctx)
		_, err2 := none.First(ctx)
		_, err3 := none.FirstID(ctx)
		_, err4 := none.OnlyID(ctx)
		_, err5 := client.Sample.Get(ctx, -1)
		for i, err := range []error{err1, err2, err3, err4, err5} {
			if !protent.IsNotFound(err) {
				t.Errorf("%d: %v, want a NotFoundError", i, err)
			}
		}
		m := must[*dbpb.Sample](t)(q.Clone().Where(sample.CodeEQ("b")).Only(ctx))
		if id := must[int64](t)(q.Clone().Order(sample.ByI64()).Offset(1).FirstID(ctx)); id != m.Id {
			t.Errorf("FirstID = %d, want %d", id, m.Id)
		}
		if id := must[int64](t)(q.Clone().Where(sample.CodeEQ("b")).OnlyID(ctx)); id != m.Id {
			t.Errorf("OnlyID = %d, want %d", id, m.Id)
		}
	})
	t.Run("clone", func(t *testing.T) {
		base := q.Clone().Where(sample.I64GT(1))
		x, y := base.Clone().Where(sample.CodeEQ("b")), base.Clone().Where(sample.CodeEQ("c"))
		if a, b, c := must[int](t)(x.Count(ctx)), must[int](t)(y.Count(ctx)), must[int](t)(base.Count(ctx)); a != 1 || b != 1 || c != 4 {
			t.Errorf("counts %d %d %d, want 1 1 4", a, b, c)
		}
	})
	t.Run("select", func(t *testing.T) {
		m := must[*dbpb.Sample](t)(q.Clone().Where(sample.CodeEQ("a")).Select(sample.FieldTags).Only(ctx))
		if m.Id == 0 || m.Code != "" || !slices.Equal(m.Tags, []string{"a", "all"}) {
			t.Errorf("got %v, want only id and tags", m)
		}
		if _, err := q.Clone().Select("nope").All(ctx); !protent.IsValidationError(err) {
			t.Errorf("unknown column: %v", err)
		}
	})
	t.Run("aggregate", func(t *testing.T) {
		if n := must[int](t)(q.Clone().Limit(1).Offset(3).Aggregate(protent.Sum(sample.FieldI64)).Int(ctx)); n != 15 {
			t.Errorf("sum = %d", n)
		}
		if n := must[int](t)(q.Clone().Where(sample.CodeEQ("x")).Aggregate(protent.Sum(sample.FieldI64)).Int(ctx)); n != 0 {
			t.Errorf("sum of nothing = %d", n)
		}
		var groups []struct {
			Flag  bool    `json:"flag"`
			Count int     `json:"count"`
			Top   int64   `json:"top"`
			Low   int64   `json:"min"`
			Mean  float64 `json:"avg"`
		}
		err := q.Clone().Order(sample.ByFlag()).GroupBy(sample.FieldFlag).
			Aggregate(protent.Count(), protent.As(protent.Max(sample.FieldI64), "top"), protent.Min(sample.FieldI64), protent.Mean(sample.FieldI64)).
			Scan(ctx, &groups)
		if err != nil {
			t.Fatal(err)
		}
		if len(groups) != 2 || groups[0].Count != 2 || groups[0].Top != 4 || groups[0].Low != 2 || groups[0].Mean != 3 || groups[1].Count != 3 || !groups[1].Flag {
			t.Errorf("groups = %+v", groups)
		}
		var names []string
		if err := q.Clone().Order(sample.ByCode()).Limit(2).GroupBy(sample.FieldCode).Scan(ctx, &names); err != nil || !slices.Equal(names, []string{"a", "b"}) {
			t.Errorf("names = %v, %v", names, err)
		}
		if err := q.Clone().GroupBy("nope").Scan(ctx, &names); !protent.IsValidationError(err) {
			t.Errorf("unknown column: %v", err)
		}
		if err := q.Clone().GroupBy(sample.FieldCode).Aggregate(protent.Max("nope")).Scan(ctx, &names); !protent.IsValidationError(err) {
			t.Errorf("unknown column of an aggregate: %v", err)
		}
		if f := must[float64](t)(q.Clone().Where(sample.I64LTE(2)).Aggregate(protent.Mean(sample.FieldI64)).Float64(ctx)); f != 1.5 {
			t.Errorf("mean = %v", f)
		}
		if f := must[float64](t)(q.Clone().Where(sample.CodeEQ("x")).Aggregate(protent.Mean(sample.FieldI64)).Float64(ctx)); f != 0 {
			t.Errorf("mean of nothing = %v", f)
		}
		var top []struct {
			Flag  bool `json:"flag"`
			Count int  `json:"n"`
		}
		err = q.Clone().Order(func(s *sql.Selector) { s.OrderBy(sql.Desc("n")) }).Limit(1).
			Modify(func(s *sql.Selector) { s.Having(sql.GT(sql.Count("*"), 1)) }).
			GroupBy(sample.FieldFlag).Aggregate(protent.As(protent.Count(), "n")).Scan(ctx, &top)
		if err != nil || len(top) != 1 || !top[0].Flag || top[0].Count != 3 {
			t.Errorf("largest group = %+v, %v", top, err)
		}
	})
	t.Run("order by name", func(t *testing.T) {
		if got := codes(must[[]*dbpb.Sample](t)(q.Clone().Order(protent.Desc("flag"), protent.Asc("i64")).All(ctx))); got != "acebd" {
			t.Errorf("got %q", got)
		}
		if got := codes(must[[]*dbpb.Sample](t)(q.Clone().Order(protent.Desc("flag", "code")).All(ctx))); got != "ecadb" {
			t.Errorf("got %q", got)
		}
		// Names from a request must not reach the statement, which would not
		// quote these.
		for _, name := range []string{"", "nope", "samples.i64", "i64` DESC, `code", "SLEEP(1)", "*"} {
			for _, term := range []func(*sql.Selector){protent.Asc(name), protent.Desc("i64", name)} {
				_, err := q.Clone().Order(term).All(ctx)
				validationColumn(t, err, name)
			}
			_, err := q.Clone().Aggregate(protent.Sum(name)).Int(ctx)
			validationColumn(t, err, name)
		}
	})
	t.Run("modify", func(t *testing.T) {
		got := must[[]*dbpb.Sample](t)(q.Clone().Order(sample.ByCode()).Modify(func(s *sql.Selector) {
			s.Where(sql.GT(s.C(sample.FieldI64), 3)).AppendSelectExprAs(sql.Expr("1"), "unknown")
		}).All(ctx))
		if codes(got) != "de" {
			t.Errorf("got %q", codes(got))
		}
	})
	t.Run("raw", func(t *testing.T) {
		got := must[[]*dbpb.Sample](t)(client.Sample.Raw(ctx, "SELECT code, i64 * 2 AS i64, 'x' AS other FROM samples WHERE i64 > ? ORDER BY i64", 3))
		if codes(got) != "de" || got[0].I64 != 8 || got[0].Id != 0 {
			t.Errorf("got %v", got)
		}
		var n int
		rows := must[*stdsql.Rows](t)(client.QueryContext(ctx, "SELECT COUNT(*) FROM samples WHERE i64 > ?", 3))
		defer func() { _ = rows.Close() }()
		if !rows.Next() || rows.Scan(&n) != nil || n != 2 {
			t.Errorf("QueryContext counted %d", n)
		}
	})
}

func TestQueryAs(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	at := timestamppb.New(time.Date(2026, 1, 2, 3, 4, 5, 600000000, time.UTC))
	first := client.Sample.Create().SetCode("a").SetStatus(dbpb.Status_STATUS_PAID).SetAt(at)
	if err := client.Sample.CreateBulk(first, client.Sample.Create().SetCode("b")).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// SQLite returns the aggregate of a time as text. A field with ignore can
	// take a value that is computed.
	s := sql.Expr("SELECT MAX(at) AS at, MAX(status) AS status, 'x' AS computed, NULL AS i64 FROM samples")
	got := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, client, s))
	equal(t, "QueryAs", got[0], &dbpb.Sample{At: at, Status: dbpb.Status_STATUS_PAID, Computed: "x"})

	none := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, client, sql.Expr("SELECT id FROM samples WHERE id < ?", 0)))
	if none == nil || len(none) != 0 {
		t.Errorf("no rows: %v", none)
	}
	err := client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		if err := tx.Sample.Create().SetCode("c").Exec(ctx); err != nil {
			return err
		}
		if rows := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, tx, sql.Expr("SELECT id FROM samples"))); len(rows) != 3 {
			t.Errorf("%d rows in the transaction", len(rows))
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}

	for name, tt := range map[string]struct {
		query sql.Querier
		want  string
	}{
		"unknown column": {sql.Expr("SELECT 1 AS nope"), `column "nope"`},
		"unknown enum":   {sql.Expr("SELECT 'lost' AS status"), `"lost" is not a stored value of dbpb.Status`},
		"overflow":       {sql.Expr("SELECT 3000000000 AS i32"), "i32"},
		"not a time":     {sql.Expr("SELECT 'soon' AS at"), `"soon" is not a time`},
		"invalid SQL":    {sql.Expr("SELECT FROM"), "dbpb.Sample"},
		"selector error": {sql.Select("id").From(sql.Table(sample.Table)).Where(sql.P(func(b *sql.Builder) { b.AddError(errors.New("broken")) })), "broken"},
	} {
		if _, err := protent.QueryAs[dbpb.Sample](ctx, client, tt.query); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLock(t *testing.T) {
	client := open(t)
	seed(t, client)
	err := client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		_, err := tx.Sample.Query().Where(sample.CodeEQ("a")).ForUpdate().Only(ctx)
		if err != nil {
			return err
		}
		_, err = tx.Sample.Query().Where(sample.CodeEQ("a")).ForShare().Only(ctx)
		return err
	})
	if (mysqlServer == "") != (err != nil) {
		t.Errorf("err = %v; only SQLite must fail", err)
	}
	if mysqlServer == "" {
		return
	}
	// The lock must hold: another transaction cannot lock the row.
	err = client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		if _, err := tx.Sample.Query().Where(sample.CodeEQ("a")).ForUpdate().Only(ctx); err != nil {
			return err
		}
		return client.WithTx(ctx, func(ctx context.Context, other *db.Client) error {
			_, err := other.Sample.Query().Where(sample.CodeEQ("a")).ForUpdate(sql.WithLockAction(sql.NoWait)).Only(ctx)
			if err == nil {
				t.Error("a second transaction locked the same row")
			}
			return nil
		})
	})
	if err != nil {
		t.Error(err)
	}
}

func TestReferences(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	newAdmin := func(name string) *dbpb.Admin {
		return must[*dbpb.Admin](t)(client.Admin.Create().SetUsername(name).SetPassword("p").Save(ctx))
	}
	root, bob, _ := newAdmin("root"), newAdmin("bob"), newAdmin("idle")
	session := func(uid int64, revoked bool) *dbpb.AdminSession {
		return must[*dbpb.AdminSession](t)(client.AdminSession.Create().SetUid(uid).SetSessionKey("k").SetExpires(time.Now().Unix()).SetIsRevoked(revoked).Save(ctx))
	}
	s1, s2, s3 := session(root.Id, false), session(bob.Id, true), session(-5, false)

	sessions := func(name string, p predicate.AdminSession, want ...int64) {
		t.Helper()
		if got := must[[]int64](t)(client.AdminSession.Query().Where(p).Order(adminsession.ById()).IDs(ctx)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	sessions("HasUid leaves out a dangling reference", adminsession.HasUid(), s1.Id, s2.Id)
	sessions("Not HasUid", adminsession.Not(adminsession.HasUid()), s3.Id)
	sessions("HasUidWith", adminsession.HasUidWith(admin.UsernameEQ("root")), s1.Id)
	sessions("nested", adminsession.HasUidWith(admin.HasAdminSessionByUidWith(adminsession.IsRevokedEQ(true))), s2.Id)

	admins := func(name string, p predicate.Admin, want ...int64) {
		t.Helper()
		if got := must[[]int64](t)(client.Admin.Query().Where(p).Order(admin.ById()).IDs(ctx)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	admins("HasAdminSessionByUid", admin.HasAdminSessionByUid(), root.Id, bob.Id)
	admins("With", admin.HasAdminSessionByUidWith(adminsession.IsRevokedEQ(false)), root.Id)

	if n := must[int](t)(client.AdminSession.Update().Where(adminsession.HasUidWith(admin.UsernameEQ("root"))).SetIsRevoked(true).Save(ctx)); n != 1 {
		t.Errorf("updated %d sessions", n)
	}
	if n := must[int](t)(client.AdminSession.Delete().Where(adminsession.Not(adminsession.HasUid())).Exec(ctx)); n != 1 {
		t.Errorf("deleted %d sessions", n)
	}

	broken := func(s *sql.Selector) { s.AddError(errors.New("broken predicate")) }
	if _, err := client.AdminSession.Query().Where(adminsession.HasUidWith(broken)).All(ctx); err == nil {
		t.Error("the error of a nested predicate is lost")
	}

	// A table that references itself.
	parent := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("parent").Save(ctx))
	child := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("child").SetParentId(parent.Id).Save(ctx))
	if id := must[int64](t)(client.Sample.Query().Where(sample.HasParentIdWith(sample.CodeEQ("parent"))).OnlyID(ctx)); id != child.Id {
		t.Errorf("child = %d, want %d", id, child.Id)
	}
	if id := must[int64](t)(client.Sample.Query().Where(sample.HasSampleByParentIdWith(sample.CodeEQ("child"))).OnlyID(ctx)); id != parent.Id {
		t.Errorf("parent = %d, want %d", id, parent.Id)
	}
}
