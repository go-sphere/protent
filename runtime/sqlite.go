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

func migrateSQLite(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	if _, ok := drv.(*schema.WriteDriver); ok {
		return create(ctx, drv, tables, opts) // it changes nothing
	}
	// Foreign keys can only be turned off outside of a transaction, so none can span the
	// migration and keep others away. It starts again if another one was faster.
	for n := range 10 {
		err := migrateSQLiteOnce(ctx, drv, tables, opts)
		if !errors.Is(err, errSchemaChanged) && !isConflict(err) {
			return err
		}
		if !pause(ctx, n) {
			return err
		}
	}
	return migrateSQLiteOnce(ctx, drv, tables, opts)
}

func migrateSQLiteOnce(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) (err error) {
	// The migration of ent turns foreign keys off with a statement of its own, which only
	// counts on the connection of the transaction that follows. For a driver without a
	// known pool, see keepsReferences.
	drv, conn, err := pin(ctx, drv)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	if conn != nil {
		defer func() { err = errors.Join(err, conn.Close()) }()
		var on bool
		if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil {
			return fmt.Errorf("protent: migrate: %w", err)
		}
		if on {
			defer func() {
				// The migration does not turn them on again if ctx was cancelled.
				_, onErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys = on")
				err = errors.Join(err, onErr)
			}()
		}
	}
	version, err := schemaVersion(ctx, drv)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	hooks := []schema.MigrateOption{schema.WithApplyHook(sameSchema(version), keepsReferences)}
	err = create(ctx, drv, tables, append(hooks, opts...))
	if err != nil && !errors.Is(err, errSchemaChanged) {
		// It reads the tables with several queries, and may have seen half of a change.
		if now, versionErr := schemaVersion(ctx, drv); versionErr == nil && now != version {
			return fmt.Errorf("%w: %w", errSchemaChanged, err)
		}
	}
	return err
}

var errSchemaChanged = errors.New("the tables were changed at the same time")

// sameSchema refuses a plan that was made for other tables than the transaction sees. If
// they change after that, SQLite refuses the first write.
func sameSchema(version int) schema.ApplyHook {
	return func(next schema.Applier) schema.Applier {
		return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
			now, err := schemaVersion(ctx, conn)
			if err != nil {
				return err
			}
			if now != version {
				return errSchemaChanged
			}
			return next.Apply(ctx, conn, plan)
		})
	}
}

// schemaVersion returns a number that every change of a table increments.
func schemaVersion(ctx context.Context, conn dialect.ExecQuerier) (int, error) {
	return scanNumber[int](ctx, conn, "", "PRAGMA schema_version", []any{})
}

// pin returns drv with one connection of its pool in place of the pool. The caller
// closes the connection, which is nil for a driver without a known pool: that is
// returned as it is.
func pin(ctx context.Context, drv dialect.Driver) (dialect.Driver, *stdsql.Conn, error) {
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
		return pinned{Driver: sql.NewDriver(d.Dialect(), sql.Conn{ExecQuerier: conn}), conn: conn}, conn, nil
	case *dialect.DebugDriver:
		inner, conn, err := pin(ctx, d.Driver)
		if err != nil {
			return nil, nil, err
		}
		c := *d
		c.Driver = inner
		return &c, conn, nil
	case interface {
		Unwrap() dialect.Driver
		Rewrap(drv dialect.Driver) dialect.Driver
	}: // protent.WrapDriver
		inner, conn, err := pin(ctx, d.Unwrap())
		if err != nil {
			return nil, nil, err
		}
		return d.Rewrap(inner), conn, nil
	}
	return drv, nil, nil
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
