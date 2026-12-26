package runtime

import (
	"context"
	"errors"
	"slices"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Refs returns the values that ref points to, without nil and zero.
func Refs[M any, K Key](ms []*M, ref func(*M) *K) []K {
	var zero K
	var out []K
	for _, m := range ms {
		if v := ref(m); v != nil && *v != zero {
			out = append(out, *v)
		}
	}
	return out
}

// LoadReferencing returns the rows of c whose column has one of the values, grouped by
// that value. ref returns the field of the column. It runs one query for every 10000
// values.
//
// A string must be equal in Go: a reference that differs from the key in case has a
// group of its own, although MySQL finds it.
func LoadReferencing[M any, P ~func(*sql.Selector), K, V Key](
	ctx context.Context, c *TableClient[M, P, K], column string, ref func(*M) *V, values []V, opts []func(*Query[M, P, K]),
) (map[V][]*M, error) {
	q := c.Query()
	for _, opt := range opts {
		opt(q)
	}
	if q.limit != nil || q.offset != 0 {
		return nil, &protent.ValidationError{Table: q.table.table, Err: errors.New("a limit or an offset would count the rows of all groups together")}
	}
	if q.fields != nil && !slices.Contains(q.fields, column) {
		q.fields = append(q.fields, column)
	}
	out := make(map[V][]*M, len(values))
	for batch := range batchesOf(values) { // which has all rows of a group
		ms, err := q.Clone().Where(P(sql.FieldIn(column, batch...))).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			v := *ref(m)
			out[v] = append(out[v], m)
		}
	}
	return out, nil
}
