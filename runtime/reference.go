package runtime

import (
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/sqlgraph"
)

// Reference is a column that holds the primary key of another table, or of
// the same one. There need not be a foreign key.
type Reference struct {
	Table, Key, Column string // the table with the column
	RefTable, RefKey   string // the table it points to
}

// HasReferenced matches the rows whose column points to an existing row that
// matches all predicates.
func HasReferenced[P ~func(*sql.Selector)](r Reference, preds ...P) func(*sql.Selector) {
	step := sqlgraph.NewStep(
		sqlgraph.From(r.Table, r.Key),
		sqlgraph.To(r.RefTable, r.RefKey),
		sqlgraph.Edge(sqlgraph.M2O, true, r.Table, r.Column),
	)
	return hasNeighbors(step, preds)
}

// HasReferencing matches the rows that at least one row, matching all
// predicates, points to.
//
// MySQL, unlike MariaDB and SQLite, rejects an UPDATE or DELETE whose condition
// reads the same table (error 1093). For a table that references itself, query
// the IDs first.
func HasReferencing[P ~func(*sql.Selector)](r Reference, preds ...P) func(*sql.Selector) {
	step := sqlgraph.NewStep(
		sqlgraph.From(r.RefTable, r.RefKey),
		sqlgraph.To(r.Table, r.Key),
		sqlgraph.Edge(sqlgraph.O2M, false, r.Table, r.Column),
	)
	return hasNeighbors(step, preds)
}

// hasNeighbors always uses HasNeighborsWith: HasNeighbors only tests that the
// column is not NULL, which says nothing without a foreign key.
func hasNeighbors[P ~func(*sql.Selector)](step *sqlgraph.Step, preds []P) func(*sql.Selector) {
	return func(s *sql.Selector) {
		sqlgraph.HasNeighborsWith(s, step, func(matches *sql.Selector) {
			for _, p := range preds {
				p(matches)
			}
			// sqlgraph drops the errors of the inner selector, and with them the
			// condition that failed.
			if err := matches.Err(); err != nil {
				s.AddError(err)
			}
		})
	}
}
