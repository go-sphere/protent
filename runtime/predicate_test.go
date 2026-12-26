package runtime

import (
	"reflect"
	"strings"
	"testing"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

type predicate func(*sql.Selector)

func eq(column string, v any) predicate { return predicate(sql.FieldEQ(column, v)) }

// where returns the condition that a predicate adds to a query of users.
func where(t *testing.T, name string, p func(*sql.Selector)) (string, []any) {
	t.Helper()
	b := sql.Dialect(name)
	s := b.Select("*").From(b.Table("users"))
	p(s)
	query, args := s.Query()
	if err := s.Err(); err != nil {
		t.Error(err)
	}
	_, cond, _ := strings.Cut(query, " WHERE ")
	return strings.NewReplacer("`", "", `"`, "").Replace(cond), args
}

func TestPredicates(t *testing.T) {
	nothing := predicate(func(*sql.Selector) {})
	two := predicate(func(s *sql.Selector) { s.Where(sql.EQ("a", 1)); s.Where(sql.EQ("b", 2)) })
	ref := Reference{Table: "users", Key: "id", Column: "team_id", RefTable: "teams", RefKey: "tid"}
	back := Reference{Table: "posts", Key: "pid", Column: "author_id", RefTable: "users", RefKey: "id"}
	for name, tt := range map[string]struct {
		dialect string
		p       func(*sql.Selector)
		want    string
		args    []any
	}{
		"Or":              {dialect.MySQL, Or(eq("a", 1), eq("b", 2)), "users.a = ? OR users.b = ?", []any{1, 2}},
		"Or of nothing":   {dialect.MySQL, Or[predicate](), "FALSE", nil},
		"Or with all":     {dialect.MySQL, Or(eq("a", 1), nothing), "users.a = ? OR (NOT (FALSE))", []any{1}},
		"Or keeps AND":    {dialect.MySQL, Or(two, eq("c", 3)), "(a = ? AND b = ?) OR users.c = ?", []any{1, 2, 3}},
		"Not":             {dialect.MySQL, Not(eq("a", 1)), "NOT (users.a = ?)", []any{1}},
		"Not of two":      {dialect.MySQL, Not(two), "NOT (a = ? AND b = ?)", []any{1, 2}},
		"HasReferenced":   {dialect.MySQL, HasReferenced(ref, eq("name", "x")), "EXISTS (SELECT teams.tid FROM teams WHERE users.team_id = teams.tid AND teams.name = ?)", []any{"x"}},
		"HasReferencing":  {dialect.MySQL, HasReferencing[predicate](back), "EXISTS (SELECT posts.author_id FROM posts WHERE users.id = posts.author_id)", nil},
		"EqualFold MySQL": {dialect.MySQL, EqualFold("a", "É"), "users.a COLLATE utf8mb4_general_ci = ?", []any{"É"}},
		"EqualFold":       {dialect.Postgres, EqualFold("a", "É"), "LOWER(users.a) = LOWER($1)", []any{"É"}},
		"Contains MySQL":  {dialect.MySQL, ContainsFold("a", `5%_\`), "users.a COLLATE utf8mb4_general_ci LIKE ?", []any{`%5\%\_\\%`}},
		"Contains":        {dialect.Postgres, ContainsFold("a", "x"), "users.a ILIKE $1", []any{"%x%"}},
		"Contains SQLite": {dialect.SQLite, ContainsFold("a", "5%"), "users.a LIKE ? ESCAPE ?", []any{`%5\%%`, `\`}},
	} {
		got, args := where(t, tt.dialect, tt.p)
		if got != tt.want || len(args) != len(tt.args) || len(args) > 0 && !reflect.DeepEqual(args, tt.args) {
			t.Errorf("%s: %s %v, want %s %v", name, got, args, tt.want, tt.args)
		}
	}
}

func TestBlob(t *testing.T) {
	if got := Blobs(nil, []byte("a")); !reflect.DeepEqual(got, [][]byte{{}, []byte("a")}) {
		t.Errorf("Blobs = %#v", got)
	}
}
