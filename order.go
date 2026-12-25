package protent

import (
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/tablectx"
)

// Asc sorts by columns given by name, in ascending order. A query fails with a
// *ValidationError if its table does not have one of them, so the name can come
// from a request. Every column is accepted, sensitive ones included: sorting by
// one tells the caller something about its values.
//
// To sort by a column known in advance, use the By functions of the generated
// package.
func Asc(columns ...string) func(*sql.Selector) { return orderBy(sql.Asc, columns) }

// Desc is Asc in descending order.
func Desc(columns ...string) func(*sql.Selector) { return orderBy(sql.Desc, columns) }

func orderBy(direction func(string) string, columns []string) func(*sql.Selector) {
	return func(s *sql.Selector) {
		for _, column := range columns {
			if tablectx.Check(s, column) {
				s.OrderBy(direction(s.C(column)))
			}
		}
	}
}
