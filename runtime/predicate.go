package runtime

import (
	"strings"

	"github.com/go-sphere/protent/ent/dialect"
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

// Or matches the rows that match at least one predicate. As with an empty IN
// list, no predicates match no rows.
func Or[P ~func(*sql.Selector)](preds ...P) P {
	return func(s *sql.Selector) {
		if len(preds) == 0 {
			s.Where(sql.False())
			return
		}
		conds := make([]*sql.Predicate, len(preds))
		for i, p := range preds {
			conds[i] = condition(s, p)
		}
		s.Where(sql.Or(conds...))
	}
}

// Not matches the rows that do not match the predicate.
func Not[P ~func(*sql.Selector)](p P) P {
	return func(s *sql.Selector) { s.Where(sql.Not(condition(s, p))) }
}

// condition returns what a predicate adds to s as one condition. The functions
// of ent lose the difference between a predicate that adds nothing, and so
// matches every row, and no predicate, and they join several conditions of one
// predicate with OR.
func condition[P ~func(*sql.Selector)](s *sql.Selector, p P) *sql.Predicate {
	s.CollectPredicates()
	p(s)
	conds := s.CollectedPredicates()
	s.UncollectedPredicates()
	switch len(conds) {
	case 0:
		return sql.Not(sql.False())
	case 1:
		return conds[0]
	}
	return sql.And(conds...)
}

// EqualFold matches the rows whose column equals v without regard to case. SQLite
// folds only ASCII letters, and PostgreSQL those that the locale of the database knows.
func EqualFold(column, v string) func(*sql.Selector) {
	return func(s *sql.Selector) {
		c := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			// The function of ent folds v in Go, which knows other letters than
			// the database, and then not even the same text is equal.
			if b.Dialect() != dialect.MySQL {
				b.WriteString("LOWER(").Ident(c).WriteString(") = LOWER(").Arg(v).WriteByte(')')
				return
			}
			b.Ident(c).WriteString(foldCollation + " = ").Arg(v)
		}))
	}
}

// ContainsFold matches the rows whose column contains v without regard to case.
// SQLite folds only ASCII letters.
func ContainsFold(column, v string) func(*sql.Selector) {
	return func(s *sql.Selector) {
		c := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			pattern := "%" + likeEscaper.Replace(v) + "%"
			switch b.Dialect() {
			case dialect.SQLite:
				b.Join(sql.Contains(c, v)) // LIKE of SQLite folds the same letters
			case dialect.Postgres:
				b.Ident(c).WriteString(" ILIKE ").Arg(pattern)
			default:
				b.Ident(c).WriteString(foldCollation + " LIKE ").Arg(pattern)
			}
		}))
	}
}

// foldCollation makes MySQL and MariaDB ignore case. It is the one ent uses.
const foldCollation = " COLLATE utf8mb4_general_ci"

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// Blob returns the value a bytes column is compared with. The column stores nil
// as an empty value, and nothing is equal to NULL.
func Blob(v []byte) []byte {
	if v == nil {
		return []byte{}
	}
	return v
}

// Blobs is Blob for a list.
func Blobs(vs ...[]byte) [][]byte {
	out := make([][]byte, len(vs))
	for i, v := range vs {
		out[i] = Blob(v)
	}
	return out
}
