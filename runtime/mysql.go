package runtime

import (
	"context"
	stdsql "database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
)

func migrateMySQL(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) (err error) {
	for _, t := range tables {
		for _, idx := range t.Indexes {
			// The migration would leave the condition out, and make all rows unique.
			if idx.Unique && idx.Annotation != nil && idx.Annotation.Where != "" {
				return fmt.Errorf("protent: migrate: MySQL has no unique index with a condition: %s of %s", idx.Name, t.Name)
			}
		}
	}
	if _, ok := drv.(*schema.WriteDriver); !ok { // which changes nothing
		var conn *stdsql.Conn
		if drv, conn, err = pin(ctx, drv); err != nil {
			return fmt.Errorf("protent: migrate: %w", err)
		}
		if conn != nil {
			defer func() { err = errors.Join(err, conn.Close()) }()
			if err := lockMySQL(ctx, conn); err != nil {
				return fmt.Errorf("protent: migrate: wait for another migration: %w", err)
			}
			defer unlockMySQL(ctx, conn)
		}
	}
	version, err := versionOf(ctx, drv)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	opts = append([]schema.MigrateOption{schema.WithDiffHook(longDefaults(tables, version))}, opts...)
	return createFilled(ctx, drv, tables, opts)
}

func versionOf(ctx context.Context, conn dialect.ExecQuerier) (string, error) {
	var rows sql.Rows
	if err := conn.Query(ctx, "SELECT VERSION()", []any{}, &rows); err != nil {
		return "", err
	}
	defer rows.Close() //nolint:errcheck // ScanOne reports a failed read
	return sql.ScanString(rows)
}

// migrationLock is the name of the lock. The server has one set of names for all of its
// databases.
const migrationLock = "CONCAT('protent.', MD5(DATABASE()))"

// lockMySQL waits until no other migration of the database runs. A transaction cannot
// keep them apart: every statement that changes a table commits it.
func lockMySQL(ctx context.Context, conn *stdsql.Conn) error {
	for {
		// One second at a time, which is less than a readTimeout in the DSN.
		var got stdsql.NullBool
		if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK("+migrationLock+", 1)").Scan(&got); err != nil {
			return err
		}
		if !got.Valid {
			return errors.New("GET_LOCK failed")
		}
		if got.Bool {
			return nil
		}
	}
}

func unlockMySQL(ctx context.Context, conn *stdsql.Conn) {
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "DO RELEASE_LOCK("+migrationLock+")"); err != nil {
		// The lock ends with the connection: do not give it back to the pool.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

// longDefaults gives the default of its definition to each TEXT, BLOB and JSON column
// that ent creates without one. Builders write a value for every column, but another
// version of the service does not know all of them, and its INSERT would fail.
//
// MySQL accepts such a default since 8.0.13, as an expression.
func longDefaults(tables []*schema.Table, version string) schema.DiffHook {
	var v [3]int
	_, _ = fmt.Sscanf(version, "%d.%d.%d", &v[0], &v[1], &v[2])
	maria := strings.Contains(version, "MariaDB")
	return func(next schema.Differ) schema.Differ {
		if !maria && slices.Compare(v[:], []int{8, 0, 13}) < 0 {
			return next
		}
		return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
			for _, t := range tables {
				to, ok := desired.Table(t.Name)
				if !ok {
					continue
				}
				for _, c := range t.Columns {
					value, ok := c.Default.(string)
					if !ok {
						continue
					}
					if c, ok := to.Column(c.Name); ok && c.Default == nil && acceptsText(c.Type.Type, value) {
						c.Default = textDefault(value, maria)
					}
				}
			}
			return next.Diff(current, desired)
		})
	}
}

// acceptsText reports whether a column is of a long type and can hold the value.
func acceptsText(typ atlas.Type, value string) bool {
	switch t := typ.(type) {
	case *atlas.StringType:
		return strings.HasSuffix(t.T, "text")
	case *atlas.BinaryType:
		return strings.HasSuffix(t.T, "blob")
	case *atlas.JSONType:
		return json.Valid([]byte(value)) && plain(value)
	}
	return false
}

// textDefault writes a default as the database reports it, or each migration would find
// a change.
func textDefault(value string, maria bool) atlas.Expr {
	switch {
	case maria:
		return &atlas.RawExpr{X: "'" + strings.ReplaceAll(value, "'", "''") + "'"}
	case plain(value):
		return &atlas.RawExpr{X: "(_utf8mb4'" + value + "')"}
	}
	// MySQL garbles other letters in its report, and escapes some.
	return &atlas.RawExpr{X: fmt.Sprintf("(0x%x)", value)}
}

// plain reports whether the value is printable ASCII without quotes and backslashes.
func plain(value string) bool {
	return !strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r > '~' || r == '\'' || r == '\\' })
}
