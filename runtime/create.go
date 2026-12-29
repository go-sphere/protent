package runtime

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
)

// Create builds an INSERT of one row. Generated code embeds it and adds the
// setters. A builder is used for one Save or Exec, by one goroutine.
type Create[M any, K Key] struct {
	drv   dialect.Driver
	table *Table[M, K]
	mu    *Mutation[M]
}

// NewCreate starts an INSERT. The setters write to the mutation.
func NewCreate[M any, K Key](drv dialect.Driver, table *Table[M, K]) (*Create[M, K], *Mutation[M]) {
	mu := newMutation(&table.columns, true)
	return &Create[M, K]{drv: drv, table: table, mu: mu}, mu
}

// Save inserts the row and returns the message as written, with the primary
// key and the defaults filled in. The row is not read back, so changes made by
// a trigger are not visible.
func (c *Create[M, K]) Save(ctx context.Context) (*M, error) {
	r, err := c.row(time.Now())
	if err != nil {
		return nil, err
	}
	if err := c.table.insert(ctx, c.drv, c.drv.Dialect(), []row[M]{r}); err != nil {
		return nil, err
	}
	return r.msg, nil
}

// Exec is Save without the message.
func (c *Create[M, K]) Exec(ctx context.Context) error {
	_, err := c.Save(ctx)
	return err
}

// OnConflict adds conflict options written by hand. They must keep the
// primary key and the immutable columns of the existing row: OnConflictColumns
// takes care of that.
func (c *Create[M, K]) OnConflict(opts ...sql.ConflictOption) *Conflict[M, K] {
	return NewCreateBulk(c.drv, c.table, []*Create[M, K]{c}).OnConflict(opts...)
}

// Conflict is an INSERT with hand-written conflict options.
type Conflict[M any, K Key] struct {
	bulk *CreateBulk[M, K]
	opts []sql.ConflictOption
}

// Exec runs the statement. It does not return the row, because the databases
// disagree on what they report for a row that already exists.
func (c *Conflict[M, K]) Exec(ctx context.Context) error {
	if c.bulk.err != nil {
		return c.bulk.err
	}
	rows, err := c.bulk.rows(time.Now())
	if err != nil || len(rows) == 0 {
		return err
	}
	generated, err := c.bulk.table.generatedKeys(rows)
	if err != nil {
		return err
	}
	chunkSize := c.bulk.chunkSize(generated, 0)
	if len(rows) <= chunkSize {
		return c.bulk.table.upsert(ctx, c.bulk.drv, c.bulk.drv.Dialect(), rows, c.opts)
	}
	return inTx(ctx, c.bulk.drv, func(conn dialect.ExecQuerier) error {
		for chunk := range slices.Chunk(rows, chunkSize) {
			if err := c.bulk.table.upsert(ctx, conn, c.bulk.drv.Dialect(), chunk, c.opts); err != nil {
				return err
			}
		}
		return nil
	})
}

// CreateBulk builds one INSERT of several rows.
type CreateBulk[M any, K Key] struct {
	drv       dialect.Driver
	table     *Table[M, K]
	creates   []*Create[M, K]
	batchSize int
	err       error
}

// NewCreateBulk starts an INSERT of the rows of the given builders.
func NewCreateBulk[M any, K Key](drv dialect.Driver, table *Table[M, K], creates []*Create[M, K]) *CreateBulk[M, K] {
	return &CreateBulk[M, K]{drv: drv, table: table, creates: creates}
}

// BatchSize sets the maximum number of rows per INSERT statement. Values <= 0
// fail with a *protent.ValidationError. When unset or larger than the dialect's
// parameter limit, CreateBulk automatically splits into safe chunks inside a
// transaction.
func (c *CreateBulk[M, K]) BatchSize(n int) *CreateBulk[M, K] {
	if n <= 0 {
		c.err = &protent.ValidationError{Table: c.table.table, Err: errors.New("batch size must be positive")}
		return c
	}
	c.batchSize = n
	return c
}

// BatchSize sets the batch size on a CreateBulk builder. Generated clients call
// this helper to preserve their concrete wrapper return type.
func BatchSize[M any, K Key](c *CreateBulk[M, K], n int) {
	c.BatchSize(n)
}

func maxParamsForDialect(name string) int {
	if name == dialect.SQLite {
		return 32000
	}
	return 60000
}

func (c *CreateBulk[M, K]) chunkSize(generated bool, extraParams int) int {
	cols := len(c.table.names)
	if generated {
		cols--
	}
	avail := max(1, maxParamsForDialect(c.drv.Dialect())-extraParams)
	maxRows := max(1, avail/max(1, cols))
	if c.batchSize > 0 {
		return min(c.batchSize, maxRows)
	}
	return maxRows
}

// Save inserts all rows and returns the messages in the order of the builders.
// When the rows fit within a single statement and BatchSize, they run in one
// statement; otherwise they are chunked atomically inside a transaction.
//
// Except on PostgreSQL, primary keys the database generates are derived from the one
// it reports, on the assumption that they are consecutive. On MySQL and MariaDB that needs
// auto_increment_increment to be 1, its default outside of multi-primary
// clusters.
func (c *CreateBulk[M, K]) Save(ctx context.Context) ([]*M, error) {
	if c.err != nil {
		return nil, c.err
	}
	rows, err := c.rows(time.Now())
	if err != nil {
		return nil, err
	}
	msgs := make([]*M, len(rows))
	for i, r := range rows {
		msgs[i] = r.msg
	}
	if len(rows) == 0 {
		return msgs, nil
	}
	generated, err := c.table.generatedKeys(rows)
	if err != nil {
		return nil, err
	}
	chunkSize := c.chunkSize(generated, 0)
	if len(rows) <= chunkSize {
		if err := c.table.insert(ctx, c.drv, c.drv.Dialect(), rows); err != nil {
			return nil, err
		}
		return msgs, nil
	}
	err = inTx(ctx, c.drv, func(conn dialect.ExecQuerier) error {
		for chunk := range slices.Chunk(rows, chunkSize) {
			if err := c.table.insert(ctx, conn, c.drv.Dialect(), chunk); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return msgs, nil
}

// Exec is Save without the messages.
func (c *CreateBulk[M, K]) Exec(ctx context.Context) error {
	_, err := c.Save(ctx)
	return err
}

// OnConflict adds conflict options written by hand to the statement that
// inserts the rows. See Create.OnConflict.
func (c *CreateBulk[M, K]) OnConflict(opts ...sql.ConflictOption) *Conflict[M, K] {
	return &Conflict[M, K]{bulk: c, opts: opts}
}

func (c *CreateBulk[M, K]) rows(now time.Time) ([]row[M], error) {
	rows := make([]row[M], len(c.creates))
	for i, create := range c.creates {
		var err error
		if rows[i], err = create.row(now); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// row is a validated row: the message and a value for each column.
type row[M any] struct {
	msg    *M
	values []any
}

func (c *Create[M, K]) row(now time.Time) (row[M], error) {
	if c.mu.err != nil {
		return row[M]{}, c.mu.err
	}
	r := row[M]{msg: c.mu.msg, values: make([]any, len(c.table.list))}
	for i, col := range c.table.list {
		if col.OnCreate != nil && !c.mu.set[col.Name] {
			col.OnCreate(r.msg, now)
		}
		v, err := col.check(c.table.table, r.msg)
		if err != nil {
			return row[M]{}, err
		}
		r.values[i] = v
	}
	return r, nil
}

// generated reports whether the database has to generate the primary key.
func (t *Table[M, K]) generated(m *M) bool {
	id := t.id(m)
	if _, ok := any(id).(*string); ok {
		return false
	}
	var zero K
	return *id == zero
}

// generatedKeys reports whether the database has to generate the primary keys
// of the rows of one statement.
func (t *Table[M, K]) generatedKeys(rows []row[M]) (bool, error) {
	generated := t.generated(rows[0].msg)
	for _, r := range rows {
		if t.generated(r.msg) != generated {
			return false, &protent.ValidationError{Table: t.table, Column: t.key().Name, Err: errors.New("set it on every row or on none")}
		}
	}
	return generated, nil
}

func (t *Table[M, K]) insert(ctx context.Context, conn dialect.ExecQuerier, dialectName string, rows []row[M]) error {
	generated, err := t.generatedKeys(rows)
	if err != nil {
		return err
	}
	if generated && dialectName == dialect.Postgres {
		return t.insertReturning(ctx, conn, rows)
	}
	query, args, err := t.insertInto(dialectName, rows, generated).QueryErr()
	if err != nil {
		return wrapError("insert into", t.table, err)
	}
	ctx = opctx.With(ctx, opctx.Info{Dialect: dialectName, Table: t.table, Op: "insert into"})
	res, err := exec(ctx, conn, "insert into", t.table, query, args)
	if err != nil || !generated {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return wrapError("insert into", t.table, err)
	}
	if dialectName == dialect.SQLite {
		// SQLite reports the last row of the statement, MySQL the first.
		id -= int64(len(rows) - 1)
	}
	for i, r := range rows {
		t.setID(r.msg, id+int64(i))
	}
	return nil
}

func (t *Table[M, K]) insertInto(name string, rows []row[M], generated bool) *sql.InsertBuilder {
	skip := 0
	if generated {
		skip = 1
	}
	b := sql.Dialect(name).Insert(t.table).Default().Columns(t.names[skip:]...)
	for _, r := range rows {
		b.Values(r.values[skip:]...)
	}
	return b
}

func (t *Table[M, K]) upsert(ctx context.Context, conn dialect.ExecQuerier, name string, rows []row[M], opts []sql.ConflictOption) error {
	generated, err := t.generatedKeys(rows)
	if err != nil {
		return err
	}
	query, args, err := t.insertInto(name, rows, generated).OnConflict(opts...).QueryErr()
	if err != nil {
		return wrapError("upsert into", t.table, err)
	}
	ctx = opctx.With(ctx, opctx.Info{Dialect: name, Table: t.table, Op: "upsert into"})
	_, err = exec(ctx, conn, "upsert into", t.table, query, args)
	return err
}

func (t *Table[M, K]) setID(m *M, id int64) {
	switch p := any(t.id(m)).(type) {
	case *int32:
		*p = int32(id)
	case *int64:
		*p = id
	case *uint32:
		*p = uint32(id)
	case *uint64:
		*p = uint64(id)
	}
}
