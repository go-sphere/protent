// Package tablectx tells the functions of the root package which columns the
// table of a selector has. Package runtime puts the check into the context of
// the selectors it makes.
package tablectx

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/go-sphere/protent/ent/dialect/sql"
)

type key struct{}

type check struct {
	table string
	known func(columns ...string) error
	err   error // the first failure; the selector keeps only its text
}

// With returns a context that carries the column check of a table. It is for one
// selector: the context also keeps the failures.
func With(ctx context.Context, table string, known func(columns ...string) error) context.Context {
	return context.WithValue(ctx, key{}, &check{table: table, known: known})
}

// Check adds an error to s if its table does not have the column, and reports
// whether the column can be used. Selectors that callers build themselves have
// no check. Those of a relation predicate inherit the context of another table,
// whose check does not apply to them. For both, the column only has to be a
// name: ent does not quote other text, such as an expression.
func Check(s *sql.Selector, column string) bool {
	c, ok := s.Context().Value(key{}).(*check)
	if !ok || c.table != s.TableName() {
		if column == "" || strings.ContainsFunc(column, notInName) {
			s.AddError(fmt.Errorf("protent: %q is not a column name", column))
			return false
		}
		return true
	}
	if err := c.known(column); err != nil {
		if c.err == nil {
			c.err = err
		}
		s.AddError(err)
		return false
	}
	return true
}

func notInName(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }

// AddError records err on s and preserves its concrete type in the selector's
// tablectx so render returns it instead of a flattened Builder error string.
func AddError(s *sql.Selector, err error) {
	if err == nil {
		return
	}
	if c, ok := s.Context().Value(key{}).(*check); ok && c.err == nil {
		c.err = err
	}
	s.AddError(err)
}

// Err returns the first failed check of the selector with its type.
func Err(s *sql.Selector) error {
	if c, ok := s.Context().Value(key{}).(*check); ok {
		return c.err
	}
	return nil
}
