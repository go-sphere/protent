// Package atlas integrates protent table definitions with Atlas schema
// readers, offline DDL generation, and versioned migration directories.
package atlas

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"ariga.io/atlas/sql/migrate"
	"ariga.io/atlas/sql/mysql"
	"ariga.io/atlas/sql/postgres"
	atlas "ariga.io/atlas/sql/schema"
	"ariga.io/atlas/sql/sqlite"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/internal/option"
	"github.com/go-sphere/protent/runtime"
)

// StateReader returns an Atlas migrate.StateReader describing tables for
// dialectName ("mysql", "postgres", "sqlite3") without requiring a database
// connection.
func StateReader(dialectName string, tables []*schema.Table, opts ...protent.MigrateOption) (migrate.StateReader, error) {
	if !supportedDialect(dialectName) {
		return nil, fmt.Errorf("protent/atlas: unsupported dialect %q", dialectName)
	}
	if _, err := runtime.PrepareMigrateTables(dialectName, tables); err != nil {
		return nil, err
	}
	var o option.Migrate
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	schemaOpts := runtime.ResolveMigrateOptions(opts...)
	return migrate.StateReaderFunc(func(ctx context.Context) (*atlas.Realm, error) {
		prepared, err := runtime.PrepareMigrateTables(dialectName, tables)
		if err != nil {
			return nil, err
		}
		m, err := schema.NewMigrate(&offlineDriver{dialect: dialectName}, schemaOpts...)
		if err != nil {
			return nil, fmt.Errorf("protent/atlas: %w", err)
		}
		realm, err := m.StateReader(prepared...).ReadState(ctx)
		if err != nil {
			return nil, fmt.Errorf("protent/atlas: %w", err)
		}
		hooks := runtime.DialectDiffHooks(dialectName, tables, offlineVersion(dialectName))
		if realm != nil {
			for _, s := range realm.Schemas {
				if o.SchemaName != "" && s.Name == "" {
					s.Name = o.SchemaName
				}
				if o.WithoutFKs {
					for _, t := range s.Tables {
						t.ForeignKeys = nil
					}
				}
				if err := applyDiffHooks(hooks, atlas.New(s.Name), s); err != nil {
					return nil, fmt.Errorf("protent/atlas: %w", err)
				}
			}
		}
		return realm, nil
	}), nil
}

// WriteSQL writes the full desired DDL statements for tables in dialectName to w
// without connecting to a database. It is suitable for Atlas external_schema
// workflows.
func WriteSQL(ctx context.Context, dialectName string, w io.Writer, tables []*schema.Table, opts ...protent.MigrateOption) error {
	if w == nil {
		return errors.New("protent/atlas: nil writer")
	}
	sr, err := StateReader(dialectName, tables, opts...)
	if err != nil {
		return err
	}
	realm, err := sr.ReadState(ctx)
	if err != nil {
		return err
	}
	if realm == nil || len(realm.Schemas) == 0 {
		return nil
	}
	var o option.Migrate
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	for _, desired := range realm.Schemas {
		changes, err := diffOffline(dialectName, atlas.New(desired.Name), desired)
		if err != nil {
			return fmt.Errorf("protent/atlas: %w", err)
		}
		if o.WithoutFKs {
			for _, c := range changes {
				if add, ok := c.(*atlas.AddTable); ok {
					add.T.ForeignKeys = nil
				}
			}
		}
		plan, err := planOffline(ctx, dialectName, "changes", changes, o.SchemaName)
		if err != nil {
			return fmt.Errorf("protent/atlas: %w", err)
		}
		for _, c := range plan.Changes {
			stmt := strings.TrimRight(c.Cmd, ";")
			if _, err := io.WriteString(w, stmt+";\n"); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteVersionedDiff compares the connected database (or replay configuration in
// opts) against tables and writes a named migration file into dir (for example
// migrate.LocalDir, sqltool.GolangMigrateDir, or sqltool.GooseDir).
//
// WriteVersionedDiff emits schema DDL to dir without running online data-backfill
// UPDATEs; PlanMigration and WriteMigration remain authoritative when multi-step
// NOT NULL data backfills are required.
func WriteVersionedDiff(ctx context.Context, drv dialect.Driver, dir migrate.Dir, name string, tables []*schema.Table, opts ...protent.MigrateOption) error {
	if drv == nil {
		return errors.New("protent/atlas: nil driver")
	}
	if dir == nil {
		return errors.New("protent/atlas: nil migration directory")
	}
	if name == "" {
		name = "changes"
	}
	dialectName := drv.Dialect()
	if !supportedDialect(dialectName) {
		return fmt.Errorf("protent/atlas: unsupported dialect %q", dialectName)
	}
	prepared, err := runtime.PrepareMigrateTables(dialectName, tables)
	if err != nil {
		return err
	}
	var version string
	if dialectName == dialect.MySQL {
		version, err = runtime.MySQLVersion(ctx, drv)
		if err != nil {
			return fmt.Errorf("protent/atlas: %w", err)
		}
	}
	diffHooks := runtime.DialectDiffHooks(dialectName, tables, version)
	schemaOpts := make([]schema.MigrateOption, 0, len(diffHooks)+len(opts)+1)
	for _, h := range diffHooks {
		schemaOpts = append(schemaOpts, schema.WithDiffHook(h))
	}
	schemaOpts = append(schemaOpts, schema.WithDir(dir))
	schemaOpts = append(schemaOpts, runtime.ResolveMigrateOptions(opts...)...)
	m, err := schema.NewMigrate(drv, schemaOpts...)
	if err != nil {
		return fmt.Errorf("protent/atlas: %w", err)
	}
	if err := m.NamedDiff(ctx, name, prepared...); err != nil {
		return fmt.Errorf("protent/atlas: %w", err)
	}
	return nil
}

func supportedDialect(name string) bool {
	return name == dialect.MySQL || name == dialect.Postgres || name == dialect.SQLite
}

func offlineVersion(dialectName string) string {
	switch dialectName {
	case dialect.MySQL:
		return "8.4.0"
	case dialect.Postgres:
		return "17.0.0"
	default:
		return ""
	}
}

func applyDiffHooks(hooks []schema.DiffHook, current, desired *atlas.Schema) error {
	var d schema.Differ = schema.DiffFunc(func(_, _ *atlas.Schema) ([]atlas.Change, error) {
		return nil, nil
	})
	for i := len(hooks) - 1; i >= 0; i-- {
		d = hooks[i](d)
	}
	_, err := d.Diff(current, desired)
	return err
}

var noQualifierOpt = func(opts *migrate.PlanOptions) {
	var noQualifier string
	opts.SchemaQualifier = &noQualifier
}

func diffOffline(dialectName string, from, to *atlas.Schema) ([]atlas.Change, error) {
	switch dialectName {
	case dialect.MySQL:
		return mysql.DefaultDiff.SchemaDiff(from, to)
	case dialect.Postgres:
		return postgres.DefaultDiff.SchemaDiff(from, to)
	case dialect.SQLite:
		return sqlite.DefaultDiff.SchemaDiff(from, to)
	default:
		return nil, fmt.Errorf("unsupported dialect %q", dialectName)
	}
}

func planOffline(ctx context.Context, dialectName, name string, changes []atlas.Change, schemaName string) (*migrate.Plan, error) {
	opt := noQualifierOpt
	if schemaName != "" {
		q := schemaName
		opt = func(opts *migrate.PlanOptions) {
			opts.SchemaQualifier = &q
		}
	}
	switch dialectName {
	case dialect.MySQL:
		return mysql.DefaultPlan.PlanChanges(ctx, name, changes, opt)
	case dialect.Postgres:
		return postgres.DefaultPlan.PlanChanges(ctx, name, changes, opt)
	case dialect.SQLite:
		return sqlite.DefaultPlan.PlanChanges(ctx, name, changes, opt)
	default:
		return nil, fmt.Errorf("unsupported dialect %q", dialectName)
	}
}

type offlineDriver struct {
	dialect string
}

func (d *offlineDriver) Dialect() string { return d.dialect }
func (d *offlineDriver) Close() error    { return nil }
func (d *offlineDriver) Exec(context.Context, string, any, any) error {
	return errors.New("protent/atlas: offline driver does not execute statements")
}
func (d *offlineDriver) Tx(context.Context) (dialect.Tx, error) {
	return nil, errors.New("protent/atlas: offline driver does not support transactions")
}

func (d *offlineDriver) Query(_ context.Context, query string, _, v any) error {
	rows, ok := v.(*sql.Rows)
	if !ok {
		return fmt.Errorf("protent/atlas: unexpected query destination %T", v)
	}
	switch {
	case d.dialect == dialect.MySQL && query == "SHOW VARIABLES LIKE 'version'":
		*rows = sql.Rows{ColumnScanner: &memRows{
			cols: []string{"Variable_name", "Value"},
			data: [][]any{{"version", "8.4.0"}},
		}}
		return nil
	case d.dialect == dialect.Postgres && query == "SHOW server_version_num":
		*rows = sql.Rows{ColumnScanner: &memRows{
			cols: []string{"server_version_num"},
			data: [][]any{{"170000"}},
		}}
		return nil
	case d.dialect == dialect.SQLite && query == "PRAGMA foreign_keys":
		*rows = sql.Rows{ColumnScanner: &memRows{
			cols: []string{"foreign_keys"},
			data: [][]any{{int64(1)}},
		}}
		return nil
	default:
		return fmt.Errorf("protent/atlas: offline driver unexpected query %q", query)
	}
}

type memRows struct {
	cols []string
	data [][]any
	idx  int
}

func (r *memRows) Close() error                               { return nil }
func (r *memRows) ColumnTypes() ([]*stdsql.ColumnType, error) { return nil, nil }
func (r *memRows) Columns() ([]string, error)                 { return r.cols, nil }
func (r *memRows) Err() error                                 { return nil }
func (r *memRows) NextResultSet() bool                        { return false }
func (r *memRows) Next() bool {
	if r.idx >= len(r.data) {
		return false
	}
	r.idx++
	return true
}

func (r *memRows) Scan(dest ...any) error {
	row := r.data[r.idx-1]
	if len(dest) != len(row) {
		return fmt.Errorf("protent/atlas: scan %d columns into %d values", len(row), len(dest))
	}
	for i, d := range dest {
		switch p := d.(type) {
		case *string:
			s, ok := row[i].(string)
			if !ok {
				return fmt.Errorf("protent/atlas: column %d is %T, not string", i, row[i])
			}
			*p = s
		case *int64:
			n, ok := row[i].(int64)
			if !ok {
				return fmt.Errorf("protent/atlas: column %d is %T, not int64", i, row[i])
			}
			*p = n
		case *int:
			n, ok := row[i].(int64)
			if !ok {
				return fmt.Errorf("protent/atlas: column %d is %T, not int64", i, row[i])
			}
			*p = int(n)
		default:
			return fmt.Errorf("protent/atlas: unsupported scan target %T", d)
		}
	}
	return nil
}
