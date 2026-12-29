package runtime

import (
	"cmp"
	"context"
	stdsql "database/sql"
	"slices"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
)

// Aggregation is a query that returns groups or aggregates, not messages.
type Aggregation struct {
	drv    dialect.Driver
	table  string
	err    error
	fields []string
	dests  []func(dst any) any // for each of fields, see Codec
	fns    []protent.AggregateFunc
	build  func(ctx context.Context) *sql.Selector
}

// GroupBy groups the matching rows by the given columns. Order, Limit and
// Offset of the query apply to the groups.
func (q *Query[M, P, K]) GroupBy(field string, fields ...string) *Aggregation {
	fields = append([]string{field}, fields...)
	q = q.Clone()
	a := q.aggregation(q.page)
	a.fields, a.err = fields, cmp.Or(q.table.known(fields...), q.checkPage())
	if a.err == nil {
		for _, name := range fields {
			a.dests = append(a.dests, q.table.byName[name].Codec.dest)
		}
	}
	return a
}

// groupRows are the rows of groups. The columns of dests come first.
type groupRows struct {
	sql.ColumnScanner
	dests []func(dst any) any
}

func (r groupRows) Scan(dst ...any) error {
	dst = slices.Clone(dst) // ScanSlice reads its own afterwards
	for i, dest := range r.dests {
		if dest != nil {
			dst[i] = dest(dst[i])
		}
	}
	return r.ColumnScanner.Scan(dst...)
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
// plain values if there is one column. A group by a column of enum_string can be
// read as the enum or, with a string, as the stored text. protent.QueryAs reads
// groups into messages.
func (a *Aggregation) Scan(ctx context.Context, v any) error {
	query, args, err := a.statement(ctx)
	if err != nil {
		return err
	}
	ctx = opctx.With(ctx, opctx.Info{
		Dialect: a.drv.Dialect(),
		Table:   a.table,
		Op:      "aggregate",
	})
	var rows sql.Rows
	if err := a.drv.Query(ctx, query, args, &rows); err != nil {
		return wrapError("aggregate", a.table, err)
	}
	defer rows.Close() //nolint:errcheck // ScanSlice reports a failed read
	return wrapError("aggregate", a.table, sql.ScanSlice(groupRows{rows, a.dests}, v))
}

// Query returns the statement and its arguments, for protent.QueryAs. Err reports
// what is wrong with it.
func (a *Aggregation) Query() (string, []any) {
	query, args, _ := a.statement(context.Background())
	return query, args
}

// Err returns the reason why the statement cannot run, such as a column that the
// table does not have.
func (a *Aggregation) Err() error {
	_, _, err := a.statement(context.Background())
	return err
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
	query, args, err := a.statement(ctx)
	if err != nil {
		return 0, err
	}
	return scanNumberOp[T](ctx, a.drv, "aggregate", a.table, query, args)
}

func (a *Aggregation) statement(ctx context.Context) (string, []any, error) {
	if a.err != nil {
		return "", nil, a.err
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
	return render("aggregate", a.table, s)
}

// scanNumber reads the single number a query returns.
func scanNumber[T int | float64](ctx context.Context, conn dialect.ExecQuerier, table, query string, args []any) (T, error) {
	return scanNumberOp[T](ctx, conn, "", table, query, args)
}

func scanNumberOp[T int | float64](ctx context.Context, conn dialect.ExecQuerier, op, table, query string, args []any) (T, error) {
	ctx = opctx.With(ctx, opctx.Info{
		Dialect: dialectOf(conn),
		Table:   table,
		Op:      op,
	})
	var rows sql.Rows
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
