package runtime

import (
	"context"
	"errors"
	"iter"
	"slices"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/tablectx"
)

// TableClient holds the operations of a table that do not depend on its
// columns. Generated clients embed it. It is safe for concurrent use; the
// builders it returns are not.
type TableClient[M any, P ~func(*sql.Selector), K Key] struct {
	drv   dialect.Driver
	table *Table[M, K]
}

// NewTableClient returns a client of the table that runs on drv.
func NewTableClient[M any, P ~func(*sql.Selector), K Key](drv dialect.Driver, table *Table[M, K]) *TableClient[M, P, K] {
	return &TableClient[M, P, K]{drv: drv, table: table}
}

// Get returns the row with the given primary key, or a *NotFoundError.
func (c *TableClient[M, P, K]) Get(ctx context.Context, id K) (*M, error) {
	return c.Query().Where(P(sql.FieldEQ(c.table.key().Name, id))).First(ctx)
}

// GetMany returns the rows with the given primary keys, by key. It leaves out
// the ones that do not exist. It runs one query for every 10000 keys, and none if
// there are no keys. The options can filter, sort and select, but not limit or
// offset: that would cut off rows across keys.
func (c *TableClient[M, P, K]) GetMany(ctx context.Context, ids []K, opts ...func(q *Query[M, P, K])) (map[K]*M, error) {
	q := c.Query()
	for _, opt := range opts {
		opt(q)
	}
	if q.limit != nil || q.offset != 0 {
		return nil, &protent.ValidationError{Table: q.table.table, Err: errors.New("a limit or an offset would cut off rows across keys")}
	}
	out := make(map[K]*M, len(ids))
	for batch := range batchesOf(ids) {
		ms, err := q.Clone().Where(P(sql.FieldIn(c.table.key().Name, batch...))).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			out[*c.table.id(m)] = m
		}
	}
	return out, nil
}

// maxKeys is how many keys a query looks for. The databases limit the parameters of a
// statement, SQLite to 32766, and the predicates of the caller need some as well.
const maxKeys = 10000

// batchesOf returns the distinct keys in groups of at most maxKeys.
func batchesOf[K Key](keys []K) iter.Seq[[]K] {
	return slices.Chunk(slices.Compact(slices.Sorted(slices.Values(keys))), maxKeys)
}

// Query starts a query.
func (c *TableClient[M, P, K]) Query() *Query[M, P, K] {
	return &Query[M, P, K]{drv: c.drv, table: c.table}
}

// Delete starts a delete of every row that matches. Without Where it deletes
// all rows.
func (c *TableClient[M, P, K]) Delete() *Delete[M, P, K] {
	return &Delete[M, P, K]{drv: c.drv, table: c.table}
}

// DeleteOneID starts a delete of the row with the given primary key.
func (c *TableClient[M, P, K]) DeleteOneID(id K) *DeleteOne[M, P, K] {
	return &DeleteOne[M, P, K]{del: c.Delete().Where(P(sql.FieldEQ(c.table.key().Name, id)))}
}

// Raw runs a query written by hand and scans the rows by column name. Columns
// the table does not have are ignored, and fields without a column stay zero.
// Placeholders are those of the database.
func (c *TableClient[M, P, K]) Raw(ctx context.Context, query string, args ...any) ([]*M, error) {
	return c.table.readOp(ctx, c.drv, "raw", query, args)
}

// RawSeq streams the rows of a hand-written query by column name. Columns the
// table does not have are ignored, and fields without a column stay zero.
// Placeholders are those of the database. Breaking out of the range loop closes
// the underlying rows immediately.
func (c *TableClient[M, P, K]) RawSeq(ctx context.Context, query string, args ...any) iter.Seq2[*M, error] {
	return c.table.readSeq(ctx, c.drv, "raw", query, args)
}

// RawQuery runs a sql.Querier (such as a *sql.Selector or *runtime.Aggregation)
// and scans the rows into table messages by column name. Columns the table does
// not have are ignored, and fields without a column stay zero.
func (c *TableClient[M, P, K]) RawQuery(ctx context.Context, query sql.Querier) ([]*M, error) {
	text, args, err := c.prepareQuery(query)
	if err != nil {
		return nil, err
	}
	return c.table.readOp(ctx, c.drv, "raw", text, args)
}

// RawQuerySeq streams the rows of a sql.Querier into table messages by column
// name. Breaking out of the range loop closes the underlying rows immediately.
func (c *TableClient[M, P, K]) RawQuerySeq(ctx context.Context, query sql.Querier) iter.Seq2[*M, error] {
	return func(yield func(*M, error) bool) {
		text, args, err := c.prepareQuery(query)
		if err != nil {
			yield(nil, err)
			return
		}
		c.table.readSeq(ctx, c.drv, "raw", text, args)(yield)
	}
}

func (c *TableClient[M, P, K]) prepareQuery(query sql.Querier) (string, []any, error) {
	if query == nil {
		return "", nil, &protent.ValidationError{Table: c.table.table, Err: errors.New("nil query")}
	}
	if b, ok := query.(interface {
		Dialect() string
		SetDialect(name string)
		SetTotal(n int)
	}); ok {
		if b.Dialect() == "" {
			b.SetDialect(c.drv.Dialect())
		}
		b.SetTotal(0)
	}
	text, args := query.Query()
	if s, ok := query.(*sql.Selector); ok {
		if err := tablectx.Err(s); err != nil {
			return "", nil, err
		}
	}
	if q, ok := query.(interface{ Err() error }); ok && q.Err() != nil {
		return "", nil, wrapError("query", c.table.table, q.Err())
	}
	return text, args, nil
}
