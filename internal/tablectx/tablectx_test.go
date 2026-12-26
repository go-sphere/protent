package tablectx

import (
	"errors"
	"testing"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

func selectFrom(table string) *sql.Selector {
	return sql.Dialect(dialect.MySQL).Select().From(sql.Table(table))
}

func TestCheckWithATable(t *testing.T) {
	first, second := errors.New("first"), errors.New("second")
	known := func(columns ...string) error {
		return map[string]error{"name": nil, "a": first, "b": second}[columns[0]]
	}
	s := selectFrom("users")
	s.WithContext(With(t.Context(), "users", known))
	if !Check(s, "name") || Err(s) != nil || s.Err() != nil {
		t.Errorf("a column of the table: %v, %v", Err(s), s.Err())
	}
	if Check(s, "a") || Check(s, "b") {
		t.Error("an unknown column can be used")
	}
	if Err(s) != first || s.Err() == nil {
		t.Errorf("Err = %v, and the selector has %v", Err(s), s.Err())
	}

	// The selector of a relation predicate has the context of the outer table.
	inner := selectFrom("posts").WithContext(s.Context())
	if !Check(inner, "a") {
		t.Error("the check of another table applies")
	}
	if Check(inner, "a; DROP TABLE users") {
		t.Error("text that is not a name can be used")
	}
}

func TestCheckWithoutATable(t *testing.T) {
	for column, want := range map[string]bool{
		"created_at": true, "größe": true, "c1": true,
		"": false, "a b": false, "a.b": false, "a`": false, "COUNT(*)": false, "a--": false,
	} {
		s := selectFrom("users")
		if Check(s, column) != want || (s.Err() == nil) != want {
			t.Errorf("Check(%q) = %t, %v", column, !want, s.Err())
		}
		if Err(s) != nil {
			t.Errorf("%q: Err = %v", column, Err(s))
		}
	}
}
