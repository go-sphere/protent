package runtime

import (
	"context"
	stdsql "database/sql"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Aggregation is a query that returns groups or aggregates, not messages.
type Aggregation struct {
	drv    dialect.Driver
	table  string
	err    error
	fields []string
	fns    []protent.AggregateFunc
	build  func(ctx context.Context) *sql.Selector
}

// GroupBy groups the matching rows by the given columns. Order, Limit and
// Offset of the query apply to the groups.
func (q *Query[M, P, K]) GroupBy(field string, fields ...string) *Aggregation {
	fields = append([]string{field}, fields...)
	q = q.Clone()
	a := q.aggregation(q.page)
	a.fields, a.err = fields, q.table.known(fields...)
	return a
}

// Aggregate computes aggregates over all matching rows. As with Count, Order,
// Limit and Offset have no effect.
func (q *Query[M, P, K]) Aggregate(fns ...protent.AggregateFunc) *Aggregation {
	q = q.Clone()
	return q.aggregation(q.modify).Aggregate(fns...)
}

func (q *Query[M, P, K]) aggregation(finish func(*sql.Selector)) *Aggregation {
	return &Aggregation{
		drv:   q.drv,
		table: q.table.table,
		build: func(ctx context.Context) *sql.Selector {
			s := selector(ctx, q.drv, &q.table.columns, nil, q.preds)
			finish(s)
			return s
		},
	}
}

// Aggregate adds aggregates to the result.
func (a *Aggregation) Aggregate(fns ...protent.AggregateFunc) *Aggregation {
	a.fns = append(a.fns, fns...)
	return a
}

// Scan reads the result into v, a pointer to a slice. The elements are structs
// whose fields match the result columns by their sql or json tag or name, or
// plain values if there is one column.
func (a *Aggregation) Scan(ctx context.Context, v any) error {
	s, err := a.selector(ctx)
	if err != nil {
		return err
	}
	var rows sql.Rows
	query, args := s.Query()
	if err := a.drv.Query(ctx, query, args, &rows); err != nil {
		return wrapError("aggregate", a.table, err)
	}
	defer rows.Close() //nolint:errcheck // ScanSlice reports a failed read
	return wrapError("aggregate", a.table, sql.ScanSlice(rows, v))
}

// Int returns the result of a single aggregate. An aggregate over no rows,
// which is NULL in SQL, gives 0.
func (a *Aggregation) Int(ctx context.Context) (int, error) {
	return scanAggregate[int](ctx, a)
}

// Float64 is Int for an aggregate that can have a fraction, such as Mean.
func (a *Aggregation) Float64(ctx context.Context) (float64, error) {
	return scanAggregate[float64](ctx, a)
}

func scanAggregate[T int | float64](ctx context.Context, a *Aggregation) (T, error) {
	s, err := a.selector(ctx)
	if err != nil {
		return 0, err
	}
	return scanNumber[T](ctx, a.drv, a.table, s)
}

func (a *Aggregation) selector(ctx context.Context) (*sql.Selector, error) {
	if a.err != nil {
		return nil, a.err
	}
	s := a.build(ctx)
	groups := s.Columns(a.fields...)
	exprs := groups
	for _, fn := range a.fns {
		exprs = append(exprs, fn(s))
	}
	s.Select(exprs...)
	if len(groups) > 0 {
		s.GroupBy(groups...)
	}
	return s, buildError("aggregate", a.table, s)
}

// scanNumber reads the single number a query returns.
func scanNumber[T int | float64](ctx context.Context, conn dialect.ExecQuerier, table string, s *sql.Selector) (T, error) {
	if err := buildError("query", table, s); err != nil {
		return 0, err
	}
	var rows sql.Rows
	query, args := s.Query()
	if err := conn.Query(ctx, query, args, &rows); err != nil {
		return 0, wrapError("query", table, err)
	}
	defer rows.Close() //nolint:errcheck // ScanOne reports a failed read
	var n stdsql.Null[T]
	if err := sql.ScanOne(rows, &n); err != nil {
		return 0, wrapError("query", table, err)
	}
	return n.V, nil
}
