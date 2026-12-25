package protent

import "github.com/go-sphere/protent/ent/dialect/sql"

// AggregateFunc returns an SQL expression for the select list.
type AggregateFunc func(*sql.Selector) string

// Count counts rows. The result column is named count.
func Count() AggregateFunc {
	return func(*sql.Selector) string { return sql.Count("*") }
}

// Sum adds up a column. The result column is named sum.
func Sum(column string) AggregateFunc {
	return func(s *sql.Selector) string { return sql.Sum(s.C(column)) }
}

// Max returns the largest value of a column. The result column is named max.
func Max(column string) AggregateFunc {
	return func(s *sql.Selector) string { return sql.Max(s.C(column)) }
}

// Min returns the smallest value of a column. The result column is named min.
func Min(column string) AggregateFunc {
	return func(s *sql.Selector) string { return sql.Min(s.C(column)) }
}

// Mean returns the average of a column. The result column is named avg.
func Mean(column string) AggregateFunc {
	return func(s *sql.Selector) string { return sql.Avg(s.C(column)) }
}

// As names the result column of an aggregate.
func As(fn AggregateFunc, name string) AggregateFunc {
	return func(s *sql.Selector) string { return sql.As(fn(s), name) }
}
