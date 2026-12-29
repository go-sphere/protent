package runtime

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
	"github.com/go-sphere/protent/internal/tablectx"
)

// Key is the type of a primary key.
type Key interface {
	int32 | int64 | uint32 | uint64 | string
}

// Column describes how one field of the message M is stored and checked.
type Column[M any] struct {
	Name  string
	Codec Codec[M]

	Immutable bool
	Sensitive bool
	Required  bool
	AutoTime  bool // never copied from a message
	Size      int  // maximum length, 0 for none

	// OnCreate and OnUpdate fill the field when the caller did not set it. All
	// the columns of one statement get the same now.
	OnCreate func(m *M, now time.Time)
	OnUpdate func(m *M, now time.Time)
}

// check returns the driver value of the column after validating it.
func (c *Column[M]) check(table string, m *M) (any, error) {
	if c.Required && c.Codec.zero(m) {
		return nil, &protent.ValidationError{Table: table, Column: c.Name, Err: errors.New("a value is required")}
	}
	if c.Size > 0 {
		if n := c.Codec.length(m); n > c.Size {
			return nil, &protent.ValidationError{Table: table, Column: c.Name, Err: fmt.Errorf("length %d is more than %d", n, c.Size)}
		}
	}
	v, err := c.Codec.value(m)
	if err != nil {
		return nil, &protent.ValidationError{Table: table, Column: c.Name, Err: err}
	}
	return v, nil
}

// columns is the part of a Table that does not depend on the key type.
type columns[M any] struct {
	table  string
	list   []*Column[M] // list[0] is the primary key
	byName map[string]*Column[M]
	names  []string
	quoted []string // the names for a select list, with the table
	// givenKey is true if only the caller can fill the primary key.
	givenKey bool
}

// quote returns the names for a select list.
func (cs *columns[M]) quote(names ...string) []string { return sql.Table(cs.table).Columns(names...) }

func (cs *columns[M]) known(names ...string) error {
	for _, name := range names {
		if cs.byName[name] == nil {
			return &protent.ValidationError{Table: cs.table, Column: name, Err: errors.New("no such column")}
		}
	}
	return nil
}

// Table maps the message M to a database table. Generated code declares one
// for each table message. It is read-only and safe for concurrent use.
type Table[M any, K Key] struct {
	columns[M]
	id func(*M) *K
}

// NewTable returns the mapping of a table. The first column is the primary
// key, and id returns a pointer to its field.
func NewTable[M any, K Key](name string, id func(*M) *K, list ...*Column[M]) *Table[M, K] {
	t := &Table[M, K]{
		columns: columns[M]{table: name, list: list, byName: make(map[string]*Column[M], len(list))},
		id:      id,
	}
	for _, c := range list {
		t.byName[c.Name] = c
		t.names = append(t.names, c.Name)
	}
	t.quoted = t.quote(t.names...)
	_, text := any(id(new(M))).(*string)
	t.givenKey = text && t.key().OnCreate == nil
	return t
}

func (t *Table[M, K]) key() *Column[M] { return t.list[0] }

// selector returns SELECT <columns> FROM the table with the predicates applied.
// The columns are quoted.
func selector[M any, P ~func(*sql.Selector)](ctx context.Context, drv dialect.Driver, table *columns[M], quoted []string, preds []P) *sql.Selector {
	b := sql.Dialect(drv.Dialect())
	s := b.Select(quoted...).From(b.Table(table.table)).WithContext(tablectx.With(ctx, table.table, table.known))
	for _, p := range preds {
		p(s)
	}
	return s
}

// render returns the statement of s, or the error a predicate or another function
// left on it. The errors of a subquery only appear while it is written.
func render(op, table string, s *sql.Selector) (string, []any, error) {
	s.SetTotal(0) // PostgreSQL numbers the arguments, and a second Query would go on counting
	query, args := s.Query()
	if err := tablectx.Err(s); err != nil {
		return "", nil, err
	}
	if err := s.Err(); err != nil {
		return "", nil, wrapError(op, table, err)
	}
	return query, args, nil
}

// checkMatch returns the error of the predicates of an UPDATE or DELETE, also if
// they did more to s than add conditions. Those are all it takes: it would ignore
// a join or a limit, and change more rows than a query with the same predicates
// returns.
func (cs *columns[M]) checkMatch(op string, s *sql.Selector) error {
	query, _, err := render(op, cs.table, s)
	if err != nil {
		return err
	}
	b := sql.Dialect(s.Dialect())
	plain, _ := b.Select(s.SelectedColumns()...).From(b.Table(cs.table)).SetP(s.P()).Query()
	if query != plain {
		return &protent.ValidationError{Table: cs.table, Err: errors.New("a predicate of an update or delete can only add conditions, not a join, an order or a limit")}
	}
	return nil
}

func dialectOf(conn dialect.ExecQuerier) string {
	if d, ok := conn.(interface{ Dialect() string }); ok {
		return d.Dialect()
	}
	return ""
}

// read runs a query and scans each row into a new message by column name.
// Columns the table does not have are skipped.
func (t *Table[M, K]) read(ctx context.Context, conn dialect.ExecQuerier, query string, args []any) ([]*M, error) {
	return t.readOp(ctx, conn, "query", query, args)
}

func (t *Table[M, K]) readOp(ctx context.Context, conn dialect.ExecQuerier, op, query string, args []any) (_ []*M, err error) {
	defer func() { err = wrapError("query", t.table, err) }()
	ctx = opctx.With(ctx, opctx.Info{
		Dialect: dialectOf(conn),
		Table:   t.table,
		Op:      op,
	})
	var rows sql.Rows
	if err := conn.Query(ctx, query, args, &rows); err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err reports a failed read
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	dests := make([]any, len(names))
	fields := make([]scanField[M], len(names))
	for i, name := range names {
		fields[i].column = t.byName[name]
		dests[i] = &fields[i]
	}
	out := []*M{}
	for rows.Next() {
		m := new(M)
		for i := range fields {
			fields[i].m = m
		}
		if err := rows.Scan(dests...); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (t *Table[M, K]) readSeq(ctx context.Context, conn dialect.ExecQuerier, op, query string, args []any) iter.Seq2[*M, error] {
	return func(yield func(*M, error) bool) {
		ctx = opctx.With(ctx, opctx.Info{
			Dialect: dialectOf(conn),
			Table:   t.table,
			Op:      op,
		})
		var rows sql.Rows
		if err := conn.Query(ctx, query, args, &rows); err != nil {
			yield(nil, wrapError("query", t.table, err))
			return
		}
		defer rows.Close() //nolint:errcheck // closed on early exit or after Rows.Err
		names, err := rows.Columns()
		if err != nil {
			yield(nil, wrapError("query", t.table, err))
			return
		}
		dests := make([]any, len(names))
		fields := make([]scanField[M], len(names))
		for i, name := range names {
			fields[i].column = t.byName[name]
			dests[i] = &fields[i]
		}
		for rows.Next() {
			m := new(M)
			for i := range fields {
				fields[i].m = m
			}
			if err := rows.Scan(dests...); err != nil {
				yield(nil, wrapError("query", t.table, err))
				return
			}
			if !yield(m, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, wrapError("query", t.table, err))
		}
	}
}

// scanField is the scan destination of one column.
type scanField[M any] struct {
	column *Column[M] // nil for a column the table does not have
	m      *M
}

func (f *scanField[M]) Scan(src any) error {
	if f.column == nil {
		return nil
	}
	return f.column.Codec.scan(f.m, src)
}

// exec runs a statement and returns its result.
func exec(ctx context.Context, conn dialect.ExecQuerier, op, table, query string, args []any) (sql.Result, error) {
	ctx = opctx.With(ctx, opctx.Info{
		Dialect: dialectOf(conn),
		Table:   table,
		Op:      op,
	})
	var res sql.Result
	if err := conn.Exec(ctx, query, args, &res); err != nil {
		return nil, wrapError(op, table, err)
	}
	return res, nil
}

func execAffected(ctx context.Context, conn dialect.ExecQuerier, op, table, query string, args []any) (int, error) {
	res, err := exec(ctx, conn, op, table, query, args)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), wrapError(op, table, err)
}
