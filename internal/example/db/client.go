// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package db is the database client.
package db

import (
	"context"
	stdsql "database/sql"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql/schema"

	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/migrate"
	"github.com/go-sphere/orm/internal/example/nextid"
)

var defaultNextid func() int64 = nextid.Next

// Client reads and writes the tables. It is safe for concurrent use; the
// builders it returns are not.
type Client struct {
	drv dialect.Driver

	Admin        *AdminClient
	AdminSession *AdminSessionClient
	Setting      *SettingClient
	Sample       *SampleClient
}

// NewClient returns a client that runs on drv.
func NewClient(drv dialect.Driver) *Client {
	return &Client{
		drv:          drv,
		Admin:        newAdminClient(drv),
		AdminSession: newAdminSessionClient(drv),
		Setting:      newSettingClient(drv),
		Sample:       newSampleClient(drv),
	}
}

// Close closes the driver. On the client of a transaction it does nothing.
func (c *Client) Close() error { return c.drv.Close() }

// Debug returns a client that prints every statement with its arguments, and
// with them passwords and tokens.
func (c *Client) Debug() *Client { return NewClient(dialect.Debug(c.drv)) }

// Migrate brings the database to the schema of the messages. See orm.Migrate.
func (c *Client) Migrate(ctx context.Context, opts ...schema.MigrateOption) error {
	return orm.Migrate(ctx, c.drv, migrate.Tables, opts...)
}

// WithTx runs fn in a transaction. It commits if fn returns nil and rolls back
// if fn returns an error or panics. Only tx takes part in the transaction.
func (c *Client) WithTx(ctx context.Context, fn func(ctx context.Context, tx *Client) error, opts ...orm.TxOption) error {
	return orm.WithTx(ctx, c.drv, func(ctx context.Context, drv dialect.Driver) error {
		return fn(ctx, NewClient(drv))
	}, opts...)
}

// Tx is a client that runs in a transaction. The caller ends it with Commit or
// Rollback.
type Tx struct {
	*Client
	tx *orm.Tx
}

// BeginTx starts a transaction. Nil options mean the defaults of the database.
func (c *Client) BeginTx(ctx context.Context, opts *stdsql.TxOptions) (*Tx, error) {
	tx, err := orm.BeginTx(ctx, c.drv, opts)
	if err != nil {
		return nil, err
	}
	return &Tx{Client: NewClient(tx), tx: tx}, nil
}

// Commit ends the transaction and keeps its changes.
func (t *Tx) Commit() error { return t.tx.Commit() }

// Rollback ends the transaction and drops its changes.
func (t *Tx) Rollback() error { return t.tx.Rollback() }

// ExecContext runs a hand-written statement.
func (c *Client) ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error) {
	return orm.ExecContext(ctx, c.drv, query, args...)
}

// QueryContext runs a hand-written query. The caller closes the rows.
func (c *Client) QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error) {
	return orm.QueryContext(ctx, c.drv, query, args...)
}
