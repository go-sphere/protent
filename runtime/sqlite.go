package runtime

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"strings"

	"ariga.io/atlas/sql/migrate"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
)

func migrateSQLite(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) (err error) {
	if _, ok := drv.(*schema.WriteDriver); ok {
		return create(ctx, drv, tables, opts) // it changes nothing
	}
	drv, release, err := pin(ctx, drv)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	defer func() { err = errors.Join(err, release()) }()
	return create(ctx, drv, tables, append([]schema.MigrateOption{schema.WithApplyHook(keepsReferences)}, opts...))
}

// pin returns drv with one connection of its pool in place of the pool, and a
// function that gives it back. It is for SQLite, where the migration of ent turns
// foreign keys off with a statement of its own, which only counts on the connection of
// the transaction that follows. A driver without a known pool is returned as it is:
// see keepsReferences.
func pin(ctx context.Context, drv dialect.Driver) (dialect.Driver, func() error, error) {
	switch d := drv.(type) {
	case *sql.Driver:
		pool, ok := d.ExecQuerier.(*stdsql.DB)
		if !ok {
			break
		}
		conn, err := pool.Conn(ctx)
		if err != nil {
			return nil, nil, err
		}
		var on bool
		if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil {
			return nil, nil, errors.Join(err, conn.Close())
		}
		release := func() error {
			var err error
			if on {
				// The migration does not turn them on again if ctx was cancelled.
				_, err = conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys = on")
			}
			return errors.Join(err, conn.Close())
		}
		return pinned{Driver: sql.NewDriver(d.Dialect(), sql.Conn{ExecQuerier: conn}), conn: conn}, release, nil
	case *dialect.DebugDriver:
		inner, release, err := pin(ctx, d.Driver)
		if err != nil {
			return nil, nil, err
		}
		c := *d
		c.Driver = inner
		return &c, release, nil
	case interface {
		Unwrap() dialect.Driver
		Rewrap(drv dialect.Driver) dialect.Driver
	}: // protent.WrapDriver
		inner, release, err := pin(ctx, d.Unwrap())
		if err != nil {
			return nil, nil, err
		}
		return d.Rewrap(inner), release, nil
	}
	return drv, func() error { return nil }, nil
}

// pinned is a driver on one connection.
type pinned struct {
	*sql.Driver
	conn *stdsql.Conn
}

func (p pinned) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := p.conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &sql.Tx{Conn: sql.Conn{ExecQuerier: tx}, Tx: tx}, nil
}

// keepsReferences refuses to drop a table, which is how SQLite rebuilds one, while
// foreign keys are on: that would delete or change the rows that refer to it.
func keepsReferences(next schema.Applier) schema.Applier {
	return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
		drops, refers := false, false
		for _, c := range plan.Changes {
			drops = drops || strings.HasPrefix(c.Cmd, "DROP TABLE")
			refers = refers || strings.Contains(c.Cmd, " REFERENCES ")
		}
		if drops {
			on, err := scanNumber[int](ctx, conn, "", "PRAGMA foreign_keys", []any{})
			if err != nil {
				return err
			}
			if on != 0 && !refers {
				refs, err := scanNumber[int](ctx, conn, "", "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND sql LIKE '%REFERENCES%'", []any{})
				if err != nil {
					return err
				}
				refers = refs > 0
			}
			if on != 0 && refers {
				return errors.New("foreign keys are still on, and rebuilding a table would delete or change the rows that refer to it: use a driver of sql.OpenDB, or a pool with one connection")
			}
		}
		return next.Apply(ctx, conn, plan)
	})
}
