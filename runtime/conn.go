package runtime

import (
	"context"
	stdsql "database/sql"
	"fmt"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
)

// Conn holds the methods of a generated client that do not depend on its
// tables. It is safe for concurrent use.
type Conn struct {
	drv dialect.Driver
}

// NewConn returns a Conn that runs on drv.
func NewConn(drv dialect.Driver) *Conn { return &Conn{drv: drv} }

// Driver returns the driver of the client, or its transaction. It is for code
// that needs more than the client offers, such as package sqlgraph, and tells the
// database apart with Dialect.
func (c *Conn) Driver() dialect.Driver { return c.drv }

// Close closes the driver. On the client of a transaction it does nothing.
func (c *Conn) Close() error { return c.drv.Close() }

// ExecContext runs a hand-written statement.
func (c *Conn) ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error) {
	ctx = opctx.With(ctx, opctx.Info{Dialect: c.drv.Dialect(), Op: "raw"})
	return execContext(ctx, c.drv, query, args...)
}

// QueryContext runs a hand-written query. The caller closes the rows.
func (c *Conn) QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error) {
	ctx = opctx.With(ctx, opctx.Info{Dialect: c.drv.Dialect(), Op: "raw"})
	return queryContext(ctx, c.drv, query, args...)
}

// OnCommit runs fn after the transaction of the client is committed, in the
// order of the calls, and never if it fails. Without a transaction, fn runs at
// once.
func (c *Conn) OnCommit(fn func()) {
	if tx := txOf(c.drv); tx != nil {
		tx.after(true, fn)
		return
	}
	fn()
}

// OnRollback runs fn after the transaction of the client is rolled back or its
// commit fails, in the order of the calls. Without a transaction, fn never runs.
func (c *Conn) OnRollback(fn func()) {
	if tx := txOf(c.drv); tx != nil {
		tx.after(false, fn)
	}
}

// The drivers of ent implement sql.ExecQuerier, but dialect.Driver does not
// require it.
func execContext(ctx context.Context, conn dialect.ExecQuerier, query string, args ...any) (stdsql.Result, error) {
	c, ok := conn.(sql.ExecQuerier)
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support ExecContext", conn)
	}
	return c.ExecContext(ctx, query, args...)
}

func queryContext(ctx context.Context, conn dialect.ExecQuerier, query string, args ...any) (*stdsql.Rows, error) {
	c, ok := conn.(sql.ExecQuerier)
	if !ok {
		return nil, fmt.Errorf("protent: %T does not support QueryContext", conn)
	}
	return c.QueryContext(ctx, query, args...)
}
