package runtime

import (
	"context"
	"errors"
	"iter"
	"math"
	"slices"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Query builds a SELECT on one table. P is the predicate type of the table, so
// a predicate of another table does not compile; a func(*sql.Selector) literal
// is accepted. A Query is not safe for concurrent use.
type Query[M any, P ~func(*sql.Selector), K Key] struct {
	drv       dialect.Driver
	table     *Table[M, K]
	preds     []P
	order     []func(*sql.Selector)
	modifiers []func(*sql.Selector)
	fields    []string // nil for all columns
	limit     *int
	offset    int
}

// Where adds predicates. All of them must match.
func (q *Query[M, P, K]) Where(preds ...P) *Query[M, P, K] {
	q.preds = append(q.preds, preds...)
	return q
}

// Order adds sort terms, such as the By functions of the generated package.
func (q *Query[M, P, K]) Order(terms ...func(*sql.Selector)) *Query[M, P, K] {
	q.order = append(q.order, terms...)
	return q
}

// Limit sets the maximum number of rows. Zero returns no rows.
func (q *Query[M, P, K]) Limit(n int) *Query[M, P, K] {
	q.limit = &n
	return q
}

// Offset skips the first n rows.
func (q *Query[M, P, K]) Offset(n int) *Query[M, P, K] {
	q.offset = n
	return q
}

// Select reads only the given columns and the primary key. The other fields of
// the returned messages are zero.
func (q *Query[M, P, K]) Select(fields ...string) *Query[M, P, K] {
	q.fields = append([]string{}, fields...)
	return q
}

// Modify changes the statement after the predicates, the order and the limit
// are applied.
func (q *Query[M, P, K]) Modify(modifiers ...func(*sql.Selector)) *Query[M, P, K] {
	q.modifiers = append(q.modifiers, modifiers...)
	return q
}

// ForUpdate locks the rows for writing until the transaction ends. The query
// fails on SQLite, which has no row locks.
func (q *Query[M, P, K]) ForUpdate(opts ...sql.LockOption) *Query[M, P, K] {
	return q.Modify(func(s *sql.Selector) { s.ForUpdate(opts...) })
}

// ForShare locks the rows for reading until the transaction ends. The query
// fails on SQLite, which has no row locks.
func (q *Query[M, P, K]) ForShare() *Query[M, P, K] {
	return q.Modify(func(s *sql.Selector) {
		if s.Dialect() == dialect.Postgres {
			s.ForShare()
			return
		}
		// MariaDB has no FOR SHARE, and MySQL 8 still accepts the older form.
		s.ForShare(sql.WithLockClause("LOCK IN SHARE MODE"))
	})
}

// Clone returns a copy. Later changes to one do not affect the other.
func (q *Query[M, P, K]) Clone() *Query[M, P, K] {
	c := *q
	c.preds = slices.Clone(q.preds)
	c.order = slices.Clone(q.order)
	c.modifiers = slices.Clone(q.modifiers)
	c.fields = slices.Clone(q.fields)
	return &c
}

// All returns the matching rows. The slice is empty, not nil, if there are
// none.
func (q *Query[M, P, K]) All(ctx context.Context) ([]*M, error) {
	query, args, err := q.statement(ctx)
	if err != nil {
		return nil, err
	}
	return q.table.read(ctx, q.drv, query, args)
}

// AllSeq streams the matching rows one by one. Breaking out of the range loop
// closes the underlying rows immediately.
func (q *Query[M, P, K]) AllSeq(ctx context.Context) iter.Seq2[*M, error] {
	return func(yield func(*M, error) bool) {
		query, args, err := q.statement(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		q.table.readSeq(ctx, q.drv, "query", query, args)(yield)
	}
}

func (q *Query[M, P, K]) statement(ctx context.Context) (string, []any, error) {
	if err := q.checkPage(); err != nil {
		return "", nil, err
	}
	columns := q.table.quoted
	if q.fields != nil {
		if err := q.table.known(q.fields...); err != nil {
			return "", nil, err
		}
		columns = q.table.quote(append([]string{q.table.key().Name}, q.fields...)...)
	}
	s := selector(ctx, q.drv, &q.table.columns, columns, q.preds)
	q.page(s)
	return render("query", q.table.table, s)
}

// First returns the first matching row, or a *NotFoundError.
func (q *Query[M, P, K]) First(ctx context.Context) (*M, error) {
	ms, err := q.Clone().Limit(1).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return nil, &protent.NotFoundError{Table: q.table.table}
	}
	return ms[0], nil
}

// Only returns the single matching row. It fails with a *NotFoundError if
// there is none and a *NotSingularError if there are several.
func (q *Query[M, P, K]) Only(ctx context.Context) (*M, error) {
	ms, err := q.Clone().Limit(2).All(ctx)
	if err != nil {
		return nil, err
	}
	switch len(ms) {
	case 0:
		return nil, &protent.NotFoundError{Table: q.table.table}
	case 1:
		return ms[0], nil
	}
	return nil, &protent.NotSingularError{Table: q.table.table}
}

// Count returns the number of rows that match the predicates. Order, Limit,
// Offset and Select have no effect, so it can give the total of a page.
func (q *Query[M, P, K]) Count(ctx context.Context) (int, error) {
	s := selector(ctx, q.drv, &q.table.columns, nil, q.preds)
	q.modify(s)
	s.Count()
	query, args, err := render("query", q.table.table, s)
	if err != nil {
		return 0, err
	}
	return scanNumberOp[int](ctx, q.drv, "query", q.table.table, query, args)
}

// Exist reports whether any row matches.
func (q *Query[M, P, K]) Exist(ctx context.Context) (bool, error) {
	c := q.Clone().Limit(1).Select()
	c.order = nil
	ms, err := c.All(ctx)
	return len(ms) > 0, err
}

// IDs returns the primary keys of the matching rows.
func (q *Query[M, P, K]) IDs(ctx context.Context) ([]K, error) {
	ms, err := q.Clone().Select().All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]K, len(ms))
	for i, m := range ms {
		ids[i] = *q.table.id(m)
	}
	return ids, nil
}

// FirstID is First for the primary key only.
func (q *Query[M, P, K]) FirstID(ctx context.Context) (K, error) {
	return q.idOf(q.Clone().Select().First(ctx))
}

// OnlyID is Only for the primary key only.
func (q *Query[M, P, K]) OnlyID(ctx context.Context) (K, error) {
	return q.idOf(q.Clone().Select().Only(ctx))
}

func (q *Query[M, P, K]) idOf(m *M, err error) (K, error) {
	if err != nil {
		var zero K
		return zero, err
	}
	return *q.table.id(m), nil
}

// checkPage rejects negative numbers: SQLite reads them as no limit.
func (q *Query[M, P, K]) checkPage() error {
	if q.limit != nil && *q.limit < 0 || q.offset < 0 {
		return &protent.ValidationError{Table: q.table.table, Err: errors.New("a limit or an offset is negative")}
	}
	return nil
}

// page applies the order, the limit and the offset, then the modifiers.
func (q *Query[M, P, K]) page(s *sql.Selector) {
	for _, o := range q.order {
		o(s)
	}
	if q.limit != nil {
		s.Limit(*q.limit)
	}
	if q.offset != 0 {
		s.Offset(q.offset)
		if q.limit == nil {
			// MySQL and SQLite have no OFFSET without LIMIT.
			s.Limit(math.MaxInt)
		}
	}
	q.modify(s)
}

func (q *Query[M, P, K]) modify(s *sql.Selector) {
	for _, m := range q.modifiers {
		m(s)
	}
}
