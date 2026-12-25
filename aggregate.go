package protent

import (
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/tablectx"
)

// AggregateFunc returns an SQL expression for the select list. The functions of
// this package that take a column make the query fail with a *ValidationError if
// the table does not have it.
type AggregateFunc func(*sql.Selector) string

// Count counts rows. The result column is named count.
func Count() AggregateFunc {
	return func(*sql.Selector) string { return sql.Count("*") }
}

// Sum adds up a column. The result column is named sum.
func Sum(column string) AggregateFunc {
	return aggregate(sql.Sum, column)
}

// Max returns the largest value of a column. The result column is named max.
func Max(column string) AggregateFunc {
	return aggregate(sql.Max, column)
}

// Min returns the smallest value of a column. The result column is named min.
func Min(column string) AggregateFunc {
	return aggregate(sql.Min, column)
}

// Mean returns the average of a column. The result column is named avg.
func Mean(column string) AggregateFunc {
	return aggregate(sql.Avg, column)
}

// As names the result column of an aggregate. Sorting groups by an aggregate
// needs such a name.
func As(fn AggregateFunc, name string) AggregateFunc {
	return func(s *sql.Selector) string { return sql.As(fn(s), name) }
}

func aggregate(fn func(string) string, column string) AggregateFunc {
	return func(s *sql.Selector) string {
		if !tablectx.Check(s, column) {
			return ""
		}
		return fn(s.C(column))
	}
}
