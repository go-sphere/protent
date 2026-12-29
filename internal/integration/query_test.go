package integration_test

import (
	"context"
	stdsql "database/sql"
	"errors"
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
	"github.com/go-sphere/protent/internal/integration/db/predicate"
	"github.com/go-sphere/protent/internal/integration/db/sample"
	"github.com/go-sphere/protent/internal/integration/dbpb"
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
		{"Contains percent", sample.NoteContains("%"), "abcde"},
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
		{"Not And of nothing", sample.Not(sample.And()), ""},
		{"Or And of nothing", sample.Or(sample.CodeEQ("a"), sample.And()), "abcde"},
		{"Or with two conditions in one", sample.Or(func(s *sql.Selector) {
			s.Where(sql.EQ(s.C(sample.FieldCode), "a"))
			s.Where(sql.GT(s.C(sample.FieldI64), 1))
		}, sample.CodeEQ("e")), "e"},
		{"bytes EQ nil", sample.BlobEQ(nil), "abcde"},
		{"bytes In", sample.BlobIn([]byte{1}, nil), "abcde"},
		{"bytes NotIn", sample.BlobNotIn(nil), ""},
		{"nullable bytes NEQ", sample.OptBlobNEQ([]byte{1}), ""},
		{"selector function", func(s *sql.Selector) {
			s.Where(sql.P(func(b *sql.Builder) { b.Ident(s.C(sample.FieldI64)).WriteString(" % 2 = ").Arg(0) }))
		}, "bd"},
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

// TestFoldBeyondASCII: SQLite folds only ASCII letters, but the same text is
// always equal.
func TestFoldBeyondASCII(t *testing.T) {
	client := open(t)
	if err := client.Sample.Create().SetCode("Äb").Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		pred predicate.Sample
		want bool
	}{
		"EqualFold, same":     {sample.CodeEqualFold("Äb"), true},
		"EqualFold, ASCII":    {sample.CodeEqualFold("ÄB"), true},
		"EqualFold, other":    {sample.CodeEqualFold("äb"), !onSQLite},
		"ContainsFold, same":  {sample.CodeContainsFold("Ä"), true},
		"ContainsFold, other": {sample.CodeContainsFold("ä"), !onSQLite},
	} {
		if got := must[bool](t)(client.Sample.Query().Where(tt.pred).Exist(t.Context())); got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

// TestFoldLetters: some letters have no other case, or one that MySQL does not
// know, and are still equal to themselves.
func TestFoldLetters(t *testing.T) {
	client := open(t)
	for _, code := range []string{"ẞ", "İ", "50%_\\"} {
		if err := client.Sample.Create().SetCode(code).Exec(t.Context()); err != nil {
			t.Fatal(err)
		}
		for name, p := range map[string]predicate.Sample{
			"EqualFold":    sample.CodeEqualFold(code),
			"ContainsFold": sample.CodeContainsFold(code),
		} {
			if n := must[int](t)(client.Sample.Query().Where(p).Count(t.Context())); n != 1 {
				t.Errorf("%s(%q) matches %d rows", name, code, n)
			}
		}
	}
}

// TestClonedSelector: a clone writes the same conditions.
func TestClonedSelector(t *testing.T) {
	client := open(t)
	seed(t, client)
	s := sql.Dialect(client.Driver().Dialect()).Select("*").From(sql.Table("samples")).
		Where(sql.And(sql.GTE("i64", 2), sql.LTE("i64", 4), sql.GT("i64", 1), sql.LT("i64", 5), sql.Contains("note", "_c%")))
	ms := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](t.Context(), client, s.Clone()))
	if got := codes(ms); got != "c" {
		t.Errorf("got %q", got)
	}

	or := sql.Dialect(client.Driver().Dialect()).Select("*").From(sql.Table("samples")).
		Where(sql.Or(sql.EQ("code", "a"), sql.EQ("code", "b"))).Clone().Where(sql.EQ("i64", 2))
	if got := codes(must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](t.Context(), client, or))); got != "b" {
		t.Errorf("or: %q", got)
	}
	prefix := sql.Dialect(client.Driver().Dialect()).Select("*").From(sql.Table("samples")).
		Where(sql.ColumnsHasPrefix("code", "code")).OrderBy("code").Clone()
	if got := codes(must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](t.Context(), client, prefix))); got != "abcde" {
		t.Errorf("prefix: %q", got)
	}
}

// TestSubqueryError: a subquery that cannot be written stops every statement, and
// does not run without the part that failed.
func TestSubqueryError(t *testing.T) {
	client := open(t)
	seed(t, client)
	ctx := t.Context()
	broken := errors.New("broken")
	in := func(s *sql.Selector) {
		s.Where(sql.In(s.C("id"), sql.Select("id").From(sql.Table("samples")).
			Where(sql.P(func(b *sql.Builder) { b.WriteString("1 = 1"); b.AddError(broken) }))))
	}
	id := must[int64](t)(client.Sample.Query().Where(sample.CodeEQ("a")).OnlyID(ctx))
	query := func(p predicate.Sample) *db.SampleQuery { return client.Sample.Query().Where(p) }
	one := func(p predicate.Sample) *db.SampleUpdateOne { return client.Sample.UpdateOneID(id).Where(p) }
	for name, run := range map[string]func(p predicate.Sample) error{
		"All":       func(p predicate.Sample) error { _, err := query(p).All(ctx); return err },
		"Count":     func(p predicate.Sample) error { _, err := query(p).Count(ctx); return err },
		"Exist":     func(p predicate.Sample) error { _, err := query(p).Exist(ctx); return err },
		"Aggregate": func(p predicate.Sample) error { _, err := query(p).Aggregate(protent.Count()).Int(ctx); return err },
		"Scan": func(p predicate.Sample) error {
			var codes []string
			return query(p).GroupBy(sample.FieldCode).Scan(ctx, &codes)
		},
		"QueryAs": func(p predicate.Sample) error {
			_, err := protent.QueryAs[dbpb.Sample](ctx, client, query(p).GroupBy(sample.FieldCode))
			return err
		},
		"Update":         func(p predicate.Sample) error { return client.Sample.Update().Where(p).SetI32(9).Exec(ctx) },
		"UpdateOne.Save": func(p predicate.Sample) error { _, err := one(p).SetI32(9).Save(ctx); return err },
		"UpdateOne.Exec": func(p predicate.Sample) error { return one(p).SetI32(9).Exec(ctx) },
		"Delete":         func(p predicate.Sample) error { _, err := client.Sample.Delete().Where(p).Exec(ctx); return err },
		"DeleteOne":      func(p predicate.Sample) error { return client.Sample.DeleteOneID(id).Where(p).Exec(ctx) },
	} {
		for where, p := range map[string]predicate.Sample{
			"alone":         in,
			"in Not":        sample.Not(in),
			"in a relation": sample.HasParentIdWith(in),
		} {
			if err := run(p); err == nil || !strings.Contains(err.Error(), broken.Error()) {
				t.Errorf("%s, %s: %v", name, where, err)
			}
		}
	}
	set := func(b *sql.UpdateBuilder) {
		b.Set(sample.FieldI32, sql.P(func(b *sql.Builder) { b.WriteString("9"); b.AddError(broken) }))
	}
	if err := client.Sample.Update().Modify(set).Exec(ctx); err == nil || !strings.Contains(err.Error(), broken.Error()) {
		t.Errorf("Modify: %v", err)
	}
	if n := must[int](t)(client.Sample.Query().Where(sample.I32NEQ(9)).Count(ctx)); n != 5 {
		t.Errorf("%d of 5 rows are unchanged", n)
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
	t.Run("negative page", func(t *testing.T) {
		_, err1 := q.Clone().Limit(-1).All(ctx)
		_, err2 := q.Clone().Offset(-1).IDs(ctx)
		err3 := q.Clone().Limit(-1).GroupBy(sample.FieldFlag).Err()
		for i, err := range []error{err1, err2, err3} {
			if !protent.IsValidationError(err) {
				t.Errorf("%d: %v", i, err)
			}
		}
	})
	t.Run("GetMany", func(t *testing.T) {
		all := must[[]*dbpb.Sample](t)(q.Clone().Order(sample.ByCode()).All(ctx))
		got := must[map[int64]*dbpb.Sample](t)(client.Sample.GetMany(ctx, []int64{all[3].Id, all[0].Id, all[3].Id, -1}))
		if len(got) != 2 {
			t.Errorf("%d rows, want 2", len(got))
		}
		equal(t, "GetMany", got[all[3].Id], all[3])
		equal(t, "GetMany", got[all[0].Id], all[0])
		if got := must[map[int64]*dbpb.Sample](t)(client.Sample.GetMany(ctx, nil)); got == nil || len(got) != 0 {
			t.Errorf("no keys: %v", got)
		}
		filtered := must[map[int64]*dbpb.Sample](t)(client.Sample.GetMany(ctx, []int64{all[0].Id, all[3].Id}, func(q *db.SampleQuery) {
			q.Select(sample.FieldCode).Where(sample.I64GT(1))
		}))
		if len(filtered) != 1 || filtered[all[3].Id].GetCode() != all[3].Code || filtered[all[3].Id].GetNote() != "" {
			t.Errorf("GetMany with options: %v", filtered)
		}
		for name, page := range map[string]func(*db.SampleQuery){
			"Limit":  func(q *db.SampleQuery) { q.Limit(1) },
			"Offset": func(q *db.SampleQuery) { q.Offset(1) },
		} {
			if _, err := client.Sample.GetMany(ctx, []int64{all[0].Id}, page); !protent.IsValidationError(err) {
				t.Errorf("GetMany %s: %v", name, err)
			}
			if _, err := client.Sample.GetMany(ctx, nil, page); !protent.IsValidationError(err) {
				t.Errorf("GetMany empty %s: %v", name, err)
			}
		}
	})
	t.Run("count with a select expression", func(t *testing.T) {
		n := must[int](t)(q.Clone().Modify(func(s *sql.Selector) { s.AppendSelectExprAs(sql.Expr("1"), "x") }).Count(ctx))
		if n != 5 {
			t.Errorf("Count = %d", n)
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
		got := must[[]*dbpb.Sample](t)(client.Sample.Raw(ctx, rebind("SELECT code, i64 * 2 AS i64, 'x' AS other FROM samples WHERE i64 > ? ORDER BY i64"), 3))
		if codes(got) != "de" || got[0].I64 != 8 || got[0].Id != 0 {
			t.Errorf("got %v", got)
		}
		var n int
		rows := must[*stdsql.Rows](t)(client.QueryContext(ctx, rebind("SELECT COUNT(*) FROM samples WHERE i64 > ?"), 3))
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

	none := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, client, sql.Expr(rebind("SELECT id FROM samples WHERE id < ?"), 0)))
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

	// Groups of the client, with an enum that is stored as strings.
	groups := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, client,
		client.Sample.Query().Order(sample.ByStatus()).GroupBy(sample.FieldStatus).Aggregate(protent.As(protent.Count(), sample.FieldI64))))
	if len(groups) != 2 || groups[0].I64 != 2 || groups[1].I64 != 1 || groups[1].Status != dbpb.Status_STATUS_PAID {
		t.Errorf("groups: %v", groups)
	}
	_, err = protent.QueryAs[dbpb.Sample](ctx, client, client.Sample.Query().GroupBy("nope"))
	validationColumn(t, err, "nope")

	// Raw reads the same text as a time.
	if rows := must[[]*dbpb.Sample](t)(client.Sample.Raw(ctx, "SELECT MAX(at) AS at FROM samples")); !proto.Equal(rows[0].At, at) {
		t.Errorf("Raw: at = %v", rows[0].At)
	}
	if onSQLite {
		for _, text := range []string{
			"2026-01-02 03:04:05.6+00:00",       // github.com/mattn/go-sqlite3
			"2026-01-02 10:34:05.6 +0730 +0730", // a zone without a name, by modernc.org/sqlite
			"2026-01-02T03:04:05.6Z",
		} {
			rows := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, client, sql.Expr("SELECT ? AS at", text)))
			if !proto.Equal(rows[0].At, at) {
				t.Errorf("%s is read as %v", text, rows[0].At)
			}
		}
	}

	// A selector without a dialect, with a HAVING that a copy by ent would lose.
	a := sql.Table(sample.Table).As("a")
	having := sql.Select(a.C(sample.FieldCode)).From(a).GroupBy(a.C(sample.FieldCode)).Having(sql.GTE(sql.Count("*"), 1)).OrderBy(sql.Asc(a.C(sample.FieldCode)))
	if rows := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](ctx, client, having)); codes(rows) != "abc" {
		t.Errorf("having: %q", codes(rows))
	}

	for name, tt := range map[string]struct {
		query sql.Querier
		want  string
	}{
		"injection":      {sortedBy(protent.Asc("id`, SLEEP(1)")), "is not a column name"},
		"function":       {sortedBy(protent.Desc("(SELECT 1)")), "is not a column name"},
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

// sortedBy returns a selector that is not made by the client.
func sortedBy(order func(*sql.Selector)) *sql.Selector {
	s := sql.Select("id").From(sql.Table(sample.Table))
	order(s)
	return s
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
	if (onSQLite) != (err != nil) {
		t.Errorf("err = %v; only SQLite must fail", err)
	}
	if onSQLite {
		return
	}
	// The lock must hold: another transaction cannot lock the row.
	err = client.WithTx(t.Context(), func(ctx context.Context, tx *db.Client) error {
		if _, err := tx.Sample.Query().Where(sample.CodeEQ("a")).ForUpdate().Only(ctx); err != nil {
			return err
		}
		err := client.WithTx(ctx, func(ctx context.Context, other *db.Client) error {
			_, err := other.Sample.Query().Where(sample.CodeEQ("a")).ForUpdate(sql.WithLockAction(sql.NoWait)).Only(ctx)
			return err
		})
		if err == nil {
			t.Error("a second transaction locked the same row")
		}
		return nil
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

func TestStreamingAndSymmetry(t *testing.T) {
	drv := openEmpty(t)
	drv.DB().SetMaxOpenConns(1) // early break must release the single connection immediately
	client := db.NewClient(drv)
	ctx := t.Context()
	if err := client.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	seed(t, client)

	t.Run("AllSeq", func(t *testing.T) {
		var got []*dbpb.Sample
		for m, err := range client.Sample.Query().Order(sample.ByCode()).AllSeq(ctx) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, m)
		}
		if codes(got) != "abcde" {
			t.Errorf("AllSeq: %q", codes(got))
		}
		// Early break must close rows and free the single connection.
		var first string
		for m, err := range client.Sample.Query().Order(sample.ByCode()).AllSeq(ctx) {
			if err != nil {
				t.Fatal(err)
			}
			first = m.Code
			break
		}
		if first != "a" || drv.DB().Stats().InUse != 0 {
			t.Errorf("early break: first=%q inUse=%d", first, drv.DB().Stats().InUse)
		}
		// Subsequent query succeeds on single-connection pool.
		if n := must[int](t)(client.Sample.Query().Count(ctx)); n != 5 {
			t.Errorf("Count after early break = %d", n)
		}
		// Setup / validation error propagates.
		var gotErr error
		for _, err := range client.Sample.Query().Limit(-1).AllSeq(ctx) {
			gotErr = err
		}
		if !protent.IsValidationError(gotErr) {
			t.Errorf("AllSeq validation error = %v", gotErr)
		}
	})

	t.Run("RawSeq and RawQuery", func(t *testing.T) {
		rawSQL := rebind("SELECT code, i64 * 2 AS i64, 'ignored' AS extra_col FROM samples WHERE i64 > ? ORDER BY i64")
		var got []*dbpb.Sample
		for m, err := range client.Sample.RawSeq(ctx, rawSQL, 2) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, m)
		}
		if codes(got) != "cde" || got[0].I64 != 6 {
			t.Errorf("RawSeq: %q, i64=%d", codes(got), got[0].I64)
		}
		for _, err := range client.Sample.RawSeq(ctx, rawSQL, 2) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if drv.DB().Stats().InUse != 0 {
			t.Errorf("RawSeq early break leaked connection: %d", drv.DB().Stats().InUse)
		}

		sel := sql.Select("code", "i64").From(sql.Table(sample.Table)).Where(sql.GT("i64", 3)).OrderBy("i64")
		// RawQuery injects dialect and runs the same selector twice cleanly.
		for range 2 {
			rows := must[[]*dbpb.Sample](t)(client.Sample.RawQuery(ctx, sel))
			if codes(rows) != "de" {
				t.Errorf("RawQuery: %q", codes(rows))
			}
		}
		var streamed []*dbpb.Sample
		for m, err := range client.Sample.RawQuerySeq(ctx, sel) {
			if err != nil {
				t.Fatal(err)
			}
			streamed = append(streamed, m)
			break
		}
		if len(streamed) != 1 || streamed[0].Code != "d" || drv.DB().Stats().InUse != 0 {
			t.Errorf("RawQuerySeq early break: %v, inUse=%d", streamed, drv.DB().Stats().InUse)
		}

		// Mid-stream / invalid SQL error propagates.
		var sqlErr error
		for _, err := range client.Sample.RawSeq(ctx, "SELECT FROM") {
			sqlErr = err
		}
		if sqlErr == nil {
			t.Error("RawSeq invalid SQL returned nil error")
		}
		var qErr error
		for _, err := range client.Sample.RawQuerySeq(ctx, client.Sample.Query().GroupBy("nope")) {
			qErr = err
		}
		validationColumn(t, qErr, "nope")
	})

	t.Run("QueryAsSeq RawAs RawAsSeq", func(t *testing.T) {
		sel := sql.Select("code", "i64").From(sql.Table(sample.Table)).Where(sql.GTE("i64", 2)).OrderBy("i64")
		var got []*dbpb.Sample
		for m, err := range protent.QueryAsSeq[dbpb.Sample](ctx, client, sel) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, m)
		}
		if codes(got) != "bcde" {
			t.Errorf("QueryAsSeq: %q", codes(got))
		}
		for _, err := range protent.QueryAsSeq[dbpb.Sample](ctx, client, sel) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if drv.DB().Stats().InUse != 0 {
			t.Errorf("QueryAsSeq early break leaked connection: %d", drv.DB().Stats().InUse)
		}

		rawSQL := rebind("SELECT code, i64 FROM samples WHERE i64 >= ? ORDER BY i64")
		rawRows := must[[]*dbpb.Sample](t)(protent.RawAs[dbpb.Sample](ctx, client, rawSQL, 4))
		if codes(rawRows) != "de" {
			t.Errorf("RawAs: %q", codes(rawRows))
		}
		var rawSeqRows []*dbpb.Sample
		for m, err := range protent.RawAsSeq[dbpb.Sample](ctx, client, rawSQL, 3) {
			if err != nil {
				t.Fatal(err)
			}
			rawSeqRows = append(rawSeqRows, m)
			if len(rawSeqRows) == 2 {
				break
			}
		}
		if codes(rawSeqRows) != "cd" || drv.DB().Stats().InUse != 0 {
			t.Errorf("RawAsSeq early break: %q, inUse=%d", codes(rawSeqRows), drv.DB().Stats().InUse)
		}

		// Mid-stream scan error (e.g. second row fails conversion) propagates wrapped with message name.
		if err := client.Sample.Create().SetCode("z").SetI64(99).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		midSQL := rebind("SELECT code, CASE WHEN code = 'z' THEN 'bad' ELSE 'paid' END AS status FROM samples WHERE code IN ('a', 'z') ORDER BY code")
		var seen []string
		var midErr error
		for m, err := range protent.RawAsSeq[dbpb.Sample](ctx, client, midSQL) {
			if err != nil {
				midErr = err
				break
			}
			seen = append(seen, m.Code)
		}
		if !slices.Equal(seen, []string{"a"}) || midErr == nil || !strings.Contains(midErr.Error(), "dbpb.Sample") {
			t.Errorf("mid-stream error: seen=%v err=%v", seen, midErr)
		}
		if drv.DB().Stats().InUse != 0 {
			t.Errorf("RawAsSeq mid-stream error leaked connection: %d", drv.DB().Stats().InUse)
		}
	})
}
