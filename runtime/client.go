package runtime

import (
	"context"
	"iter"
	"slices"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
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
// there are no keys.
func (c *TableClient[M, P, K]) GetMany(ctx context.Context, ids ...K) (map[K]*M, error) {
	out := make(map[K]*M, len(ids))
	for batch := range batchesOf(ids) {
		ms, err := c.Query().Where(P(sql.FieldIn(c.table.key().Name, batch...))).All(ctx)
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
	return c.table.read(ctx, c.drv, query, args)
}
