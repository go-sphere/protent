package runtime

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"strings"

	"ariga.io/atlas/sql/postgres"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/opctx"
)

// sqlState returns the code of an error of PostgreSQL, or nothing. The errors of pgx
// and of lib/pq have the method.
func sqlState(err error) string {
	if e, ok := errors.AsType[interface {
		error
		SQLState() string
	}](err); ok {
		return e.SQLState()
	}
	return ""
}

// migratePostgres runs the migration in one transaction, which holds a lock that other
// migrations of the database wait for.
func migratePostgres(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	opts = append([]schema.MigrateOption{schema.WithDiffHook(keepsConditions)}, opts...)
	if _, ok := drv.(*schema.WriteDriver); ok {
		return createFilled(ctx, drv, tables, opts) // it changes nothing
	}
	return WithTx(ctx, drv, func(ctx context.Context, drv dialect.Driver) error {
		tx := migrationTx{drv.(*Tx).tx}
		// The number is the text "protent". The lock ends with the transaction.
		if err := tx.Exec(ctx, fmt.Sprintf("SELECT pg_advisory_xact_lock(%d)", 0x70726f74656e74), []any{}, nil); err != nil {
			return fmt.Errorf("protent: migrate: wait for another migration: %w", err)
		}
		return createFilled(ctx, tx, tables, opts)
	}, protent.Isolation(stdsql.LevelReadCommitted)) // to see what the other one did
}

// migrationTx is a driver whose statements and transactions are part of one transaction.
// The migration of ent needs the rows of the driver, and not those of Tx.
type migrationTx struct{ dialect.ExecQuerier }

func (t migrationTx) Tx(context.Context) (dialect.Tx, error) { return dialect.NopTx(t), nil }

func (migrationTx) Close() error { return nil }

func (migrationTx) Dialect() string { return dialect.Postgres }

// insertReturning inserts rows whose keys the database generates. PostgreSQL has no
// LastInsertId.
func (t *Table[M, K]) insertReturning(ctx context.Context, conn dialect.ExecQuerier, rows []row[M]) (err error) {
	defer func() { err = wrapError("insert into", t.table, err) }()
	ctx = opctx.With(ctx, opctx.Info{Dialect: dialect.Postgres, Table: t.table, Op: "insert into"})
	query, args, err := t.insertInto(dialect.Postgres, rows, true).Returning(t.key().Name).QueryErr()
	if err != nil {
		return err
	}
	var ids sql.Rows
	if err := conn.Query(ctx, query, args, &ids); err != nil {
		return err
	}
	defer ids.Close() //nolint:errcheck // Err reports a failed read
	for _, r := range rows {
		if !ids.Next() {
			break // Err says why
		}
		var id int64
		if err := ids.Scan(&id); err != nil {
			return err
		}
		t.setID(r.msg, id)
	}
	// Reads to the end: an error can follow the rows.
	for ids.Next() {
	}
	return ids.Err()
}

// fitPostgres changes a copy of a table to what PostgreSQL has.
func fitPostgres(t *schema.Table) {
	for _, c := range t.Columns {
		c.Collation = "" // the name of one of MySQL
		if !fitsPostgres(c) {
			c.Default = nil
		}
		if s, ok := c.Default.(string); ok && c.Type == field.TypeBytes {
			c.Default = fmt.Sprintf(`\x%x`, s) // as the database writes it
		}
	}
	for _, idx := range t.Indexes {
		if idx.Annotation == nil || len(idx.Annotation.PrefixColumns) == 0 {
			continue
		}
		// An index of PostgreSQL has whole values, and refuses a row with a value of
		// more than about 2700 bytes. So it ends before the first long column. A hash
		// index accepts any length, but has one column and finds only equal values.
		for i, c := range idx.Columns {
			if _, long := idx.Annotation.PrefixColumns[c.Name]; !long {
				continue
			}
			ant := *idx.Annotation
			ant.PrefixColumns = nil
			if i == 0 {
				i, ant.Type = 1, "HASH"
				ant.DescColumns = nil
			}
			idx.Columns, idx.Annotation = idx.Columns[:i], &ant
			break
		}
	}
}

// keepsConditions finds out whether the condition of an index changed. PostgreSQL
// stores another text than it was given, so the comment of the index has the original.
func keepsConditions(next schema.Differ) schema.Differ {
	return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		for _, t := range desired.Tables {
			for _, idx := range t.Indexes {
				want := attrOf[*postgres.IndexPredicate](idx.Attrs)
				if want == nil {
					continue
				}
				idx.SetComment("WHERE " + want.P)
				old, ok := current.Table(t.Name)
				if !ok {
					continue
				}
				was, ok := old.Index(idx.Name)
				if !ok {
					continue
				}
				stored, comment := attrOf[*postgres.IndexPredicate](was.Attrs), attrOf[*atlas.Comment](was.Attrs)
				if stored != nil && comment != nil && comment.Text == "WHERE "+want.P {
					stored.P = want.P
				}
			}
		}
		return next.Diff(current, desired)
	})
}

// attrOf returns the attribute of a type, or nil.
func attrOf[T *postgres.IndexPredicate | *atlas.Comment](attrs []atlas.Attr) T {
	for _, a := range attrs {
		if a, ok := a.(T); ok {
			return a
		}
	}
	return nil
}

// fitsPostgres reports whether the default fits into a column with a type of its own.
// Without one, builders still write a value.
func fitsPostgres(c *schema.Column) bool {
	typ := strings.ToLower(c.SchemaType[dialect.Postgres])
	return typ == "" || c.Type != field.TypeString ||
		strings.HasPrefix(typ, "char") || strings.HasPrefix(typ, "varchar") || typ == "text" || typ == "citext"
}
