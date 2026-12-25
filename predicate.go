package protent

import "github.com/go-sphere/protent/ent/dialect/sql"

// Or matches the rows that match at least one predicate. As with an empty IN
// list, no predicates match no rows.
func Or[P ~func(*sql.Selector)](preds ...P) P {
	if len(preds) == 0 {
		return func(s *sql.Selector) { s.Where(sql.False()) }
	}
	return P(sql.OrPredicates(preds...))
}
