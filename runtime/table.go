package runtime

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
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
}

func (cs *columns[M]) names() []string {
	names := make([]string, len(cs.list))
	for i, c := range cs.list {
		names[i] = c.Name
	}
	return names
}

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
	}
	return t
}

func (t *Table[M, K]) key() *Column[M] { return t.list[0] }

// selector returns SELECT <names> FROM the table with the predicates applied.
func selector[M any, P ~func(*sql.Selector)](ctx context.Context, drv dialect.Driver, table *columns[M], names []string, preds []P) *sql.Selector {
	b := sql.Dialect(drv.Dialect())
	s := b.Select().From(b.Table(table.table)).WithContext(tablectx.With(ctx, table.table, table.known))
	s.Select(s.Columns(names...)...)
	for _, p := range preds {
		p(s)
	}
	return s
}

// buildError returns the error a predicate or another function left on s.
func buildError(op, table string, s *sql.Selector) error {
	if err := tablectx.Err(s); err != nil {
		return err
	}
	return wrapError(op, table, s.Err())
}

// read runs a query and scans each row into a new message by column name.
// Columns the table does not have are skipped.
func (t *Table[M, K]) read(ctx context.Context, conn dialect.ExecQuerier, query string, args []any) (_ []*M, err error) {
	defer func() { err = wrapError("query", t.table, err) }()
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
	fields := make([]field[M], len(names))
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

// field is the scan destination of one column.
type field[M any] struct {
	column *Column[M] // nil for a column the table does not have
	m      *M
}

func (f *field[M]) Scan(src any) error {
	if f.column == nil {
		return nil
	}
	return f.column.Codec.scan(f.m, src)
}

// inTx runs fn in a transaction, or in the one that drv already is.
func inTx(ctx context.Context, drv dialect.Driver, op, table string, fn func(tx dialect.Tx) error) error {
	tx, err := drv.Tx(ctx)
	if err != nil {
		return wrapError(op, table, err)
	}
	if err := fn(tx); err != nil {
		// A transaction that ended by itself, with its context, is not another
		// error.
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, stdsql.ErrTxDone) {
			err = errors.Join(err, wrapError("roll back", table, rerr))
		}
		return err
	}
	return wrapError(op, table, tx.Commit())
}

// exec runs a statement and returns its result.
func exec(ctx context.Context, conn dialect.ExecQuerier, op, table, query string, args []any) (sql.Result, error) {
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
