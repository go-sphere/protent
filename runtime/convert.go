package runtime

import (
	"context"
	"fmt"

	"ariga.io/atlas/sql/migrate"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
)

// conversions refuses to change the type of a column whose values nothing could read
// afterwards: numbers in an enum that is stored as strings, and, on SQLite, text in a
// column of numbers. The other databases do not accept the latter.
type conversions struct {
	dialect string
	tables  []*schema.Table
	checks  []conversion
}

type conversion struct {
	table, column string
	misfit        *sql.Predicate
	reason        string
}

func (v *conversions) diffHook(next schema.Differ) schema.Differ {
	return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		if err != nil {
			return nil, err
		}
		for _, change := range changes {
			t, ok := change.(*atlas.ModifyTable)
			if !ok {
				continue
			}
			for _, change := range t.Changes {
				if c, ok := change.(*atlas.ModifyColumn); ok {
					v.add(t.T.Name, c)
				}
			}
		}
		return changes, nil
	})
}

func (v *conversions) add(table string, c *atlas.ModifyColumn) {
	name := c.To.Name
	_, fromInt := c.From.Type.Type.(*atlas.IntegerType)
	_, fromText := c.From.Type.Type.(*atlas.StringType)
	_, toInt := c.To.Type.Type.(*atlas.IntegerType)
	switch enums := enumsOf(v.tables, table, name); {
	case fromInt && len(enums) > 0:
		text := "TEXT"
		if v.dialect == dialect.MySQL {
			text = "CHAR"
		}
		v.checks = append(v.checks, conversion{table, name, sql.P(func(b *sql.Builder) {
			b.WriteString("CAST(").Ident(name).WriteString(" AS " + text + ") NOT IN (").Args(enums...).WriteString(")")
		}), "numbers, and the enum is now stored as strings"})
	case fromText && toInt && v.dialect == dialect.SQLite:
		v.checks = append(v.checks, conversion{table, name, sql.P(func(b *sql.Builder) {
			b.WriteString("CAST(CAST(").Ident(name).WriteString(" AS INTEGER) AS TEXT) <> ").Ident(name)
		}), "text that is not a number"})
	}
}

func (v *conversions) applyHook(next schema.Applier) schema.Applier {
	return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
		for _, c := range v.checks {
			query, args := sql.Dialect(v.dialect).Select(sql.Count("*")).From(sql.Table(c.table)).Where(c.misfit).Query()
			n, err := scanNumber[int](ctx, conn, c.table, query, args)
			if err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("column %q of table %q has %s, in %d rows: convert them before the migration", c.column, c.table, c.reason, n)
			}
		}
		return next.Apply(ctx, conn, plan)
	})
}

// enumsOf returns the strings of the enum in a column, or nothing for another column.
func enumsOf(tables []*schema.Table, table, column string) []any {
	var out []any
	for _, t := range tables {
		if t.Name != table {
			continue
		}
		for _, c := range t.Columns {
			if c.Name == column {
				for _, s := range c.Enums {
					out = append(out, s)
				}
			}
		}
	}
	return out
}
