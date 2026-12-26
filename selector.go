package protent

import (
	"time"

	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/tablectx"
)

// Asc sorts by columns given by name, in ascending order. The names can come from
// a request: a query of the generated client fails with a *ValidationError if its
// table does not have one of them, and any other selector fails if one is not a
// plain name. Every column is accepted, sensitive ones included: sorting by one
// tells the caller something about its values.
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

// AggregateFunc returns an SQL expression for the select list. The functions of
// this package that take a column check it as Asc does.
//
// Scan of a GroupBy reads the result as count, sum, max, min or avg. The column has
// no name in the database: QueryAs and a sort by it need one given with As.
type AggregateFunc func(*sql.Selector) string

// Count counts rows.
func Count() AggregateFunc {
	return func(*sql.Selector) string { return sql.Count("*") }
}

// Sum adds up a column.
func Sum(column string) AggregateFunc {
	return aggregate(sql.Sum, column)
}

// Max returns the largest value of a column.
func Max(column string) AggregateFunc {
	return aggregate(sql.Max, column)
}

// Min returns the smallest value of a column.
func Min(column string) AggregateFunc {
	return aggregate(sql.Min, column)
}

// Mean returns the average of a column. Scan reads it as avg.
func Mean(column string) AggregateFunc {
	return aggregate(sql.Avg, column)
}

// As names the result column of an aggregate, for QueryAs or to sort by it.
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

// Time returns t as Timestamp columns store it: in UTC and cut to
// microseconds. Hand-written selectors need it to compare with such a column.
func Time(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// Times is Time for a list, such as the values of an IN predicate.
func Times(ts ...time.Time) []time.Time {
	out := make([]time.Time, len(ts))
	for i, t := range ts {
		out[i] = Time(t)
	}
	return out
}
