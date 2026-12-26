package runtime

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"ariga.io/atlas/sql/migrate"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
)

func migrateSQLite(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	if _, ok := drv.(*schema.WriteDriver); ok { // it changes nothing
		hooks := []schema.MigrateOption{schema.WithDiffHook(keepsColumns), schema.WithApplyHook(keepsTheRest)}
		return create(ctx, drv, tables, append(hooks, opts...))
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
		// The migration does not set them back if it fails or ctx is cancelled.
		for _, pragma := range []string{"PRAGMA foreign_keys", "PRAGMA legacy_alter_table"} {
			var value int
			if err := conn.QueryRowContext(ctx, pragma).Scan(&value); err != nil {
				return fmt.Errorf("protent: migrate: %w", err)
			}
			defer func() {
				_, setErr := conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("%s = %d", pragma, value))
				err = errors.Join(err, setErr)
			}()
		}
	}
	version, err := schemaVersion(ctx, drv)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	hooks := []schema.MigrateOption{
		schema.WithDiffHook(keepsColumns),
		schema.WithApplyHook(sameSchema(version), keepsReferences, keepsTheRest),
	}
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

// keepsColumns adds the columns and indexes that only the database has to the tables that
// change. A table that SQLite rebuilds has what is in its definition, even if the changes
// do not say that the others are dropped.
func keepsColumns(next schema.Differ) schema.Differ {
	return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		if err != nil {
			return nil, err
		}
		for _, change := range changes {
			m, ok := change.(*atlas.ModifyTable)
			if !ok {
				continue
			}
			old, ok := current.Table(m.T.Name)
			if !ok {
				continue
			}
			dropped := make(map[string]bool)
			for _, change := range m.Changes {
				switch c := change.(type) {
				case *atlas.DropColumn:
					dropped[c.C.Name] = true
				case *atlas.DropIndex:
					dropped[c.I.Name] = true
				}
			}
			for _, c := range old.Columns {
				if _, ok := m.T.Column(c.Name); !ok && !dropped[c.Name] {
					m.T.Columns = append(m.T.Columns, c)
				}
			}
			for _, i := range old.Indexes {
				gone := func(p *atlas.IndexPart) bool { return p.C != nil && dropped[p.C.Name] }
				if _, ok := m.T.Index(i.Name); !ok && !dropped[i.Name] && !slices.ContainsFunc(i.Parts, gone) {
					m.T.Indexes = append(m.T.Indexes, i)
				}
			}
		}
		return changes, nil
	})
}

// keepsTheRest completes the plan for a table that SQLite rebuilds, which is to copy it,
// drop it and rename the copy. That loses the triggers of the table and the highest key it
// ever had, and fails if a view or a trigger of another table mentions it.
func keepsTheRest(next schema.Applier) schema.Applier {
	return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
		var changes, triggers []*migrate.Change
		rebuilds := false
		for _, c := range plan.Changes {
			t, ok := c.Source.(*atlas.ModifyTable)
			if !ok || !strings.HasPrefix(c.Cmd, "DROP TABLE") {
				changes = append(changes, c)
				continue
			}
			rebuilds = true
			stmts, err := queryStrings(ctx, conn, "SELECT sql FROM sqlite_master WHERE type = 'trigger' AND tbl_name = ? ORDER BY rowid", t.T.Name)
			if err != nil {
				return err
			}
			for _, stmt := range stmts {
				triggers = append(triggers, &migrate.Change{Cmd: stmt, Comment: fmt.Sprintf("create a trigger of %q again", t.T.Name)})
			}
			counters, err := queryStrings(ctx, conn, "SELECT name FROM sqlite_master WHERE name = 'sqlite_sequence'")
			if err != nil {
				return err
			}
			if len(counters) > 0 {
				comment := fmt.Sprintf("keep the highest key of %q", t.T.Name)
				changes = append(changes,
					&migrate.Change{
						Cmd:     "DELETE FROM sqlite_sequence WHERE name = ? AND EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = ?)",
						Args:    []any{"new_" + t.T.Name, t.T.Name},
						Comment: comment,
					},
					&migrate.Change{
						Cmd:     "UPDATE sqlite_sequence SET name = ? WHERE name = ?",
						Args:    []any{"new_" + t.T.Name, t.T.Name},
						Comment: comment,
					})
			}
			changes = append(changes, c)
		}
		if !rebuilds {
			return next.Apply(ctx, conn, plan)
		}
		legacy, err := scanNumber[int](ctx, conn, "", "PRAGMA legacy_alter_table", []any{})
		if err != nil {
			return err
		}
		if legacy == 0 {
			// Without it, renaming the copy fails if a view or trigger mentions the table.
			changes = slices.Insert(changes, 0, &migrate.Change{Cmd: "PRAGMA legacy_alter_table = on"})
			changes = append(changes, &migrate.Change{Cmd: "PRAGMA legacy_alter_table = off"})
		}
		plan.Changes = append(changes, triggers...)
		return next.Apply(ctx, conn, plan)
	})
}

func queryStrings(ctx context.Context, conn dialect.ExecQuerier, query string, args ...any) ([]string, error) {
	var rows sql.Rows
	if err := conn.Query(ctx, query, args, &rows); err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // ScanSlice reports a failed read
	var out []string
	err := sql.ScanSlice(rows, &out)
	return out, err
}
