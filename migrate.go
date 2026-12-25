package protent

import (
	"context"
	"fmt"

	"ariga.io/atlas/sql/migrate"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
)

// Migrate creates the missing tables, columns and indexes, and changes the
// ones that differ. It drops foreign keys, but no table, column or index unless
// schema.WithDropColumn or schema.WithDropIndex is given.
//
// A column that no longer accepts NULL gets its default where it was NULL.
//
// SQLite rebuilds a table to change a column, and MySQL does not undo the
// statements before a failed one: make a backup first.
func Migrate(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts ...schema.MigrateOption) error {
	if drv.Dialect() == dialect.MySQL {
		f := nullFiller{tables: tables}
		hooks := []schema.MigrateOption{schema.WithDiffHook(f.diffHook), schema.WithApplyHook(f.applyHook)}
		if err := create(ctx, drv, tables, append(hooks, opts...)); err != nil {
			return err
		}
		if len(f.updates) == 0 {
			return nil
		}
	}
	return create(ctx, drv, tables, opts)
}

func create(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	m, err := schema.NewMigrate(drv, opts...)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	// The migration writes to the tables it is given.
	tables, err = schema.CopyTables(tables)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	if err := m.Create(ctx, tables...); err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	return nil
}

// nullFiller prepares columns for NOT NULL, which MySQL refuses while there
// are NULLs. SQLite replaces them when it rebuilds the table.
//
// Its migration makes all changes except NOT NULL and then fills the columns;
// a second one adds NOT NULL. Filling first is not possible: an ENUM does not
// accept every default, and neither does a column with a foreign key.
type nullFiller struct {
	tables  []*schema.Table
	updates []*migrate.Change
}

func (f *nullFiller) diffHook(next schema.Differ) schema.Differ {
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
			for i, change := range t.Changes {
				c, ok := change.(*atlas.ModifyColumn)
				if !ok || !c.From.Type.Null || c.To.Type.Null {
					continue
				}
				value := f.defaultOf(t.T.Name, c.To.Name)
				if value == nil {
					continue
				}
				to, typ := *c.To, *c.To.Type
				typ.Null = true
				to.Type = &typ
				t.Changes[i] = &atlas.ModifyColumn{From: c.From, To: &to, Change: c.Change, Extra: c.Extra}

				query, args := sql.Dialect(dialect.MySQL).Update(t.T.Name).Set(c.To.Name, value).Where(sql.IsNull(c.To.Name)).Query()
				f.updates = append(f.updates, &migrate.Change{Cmd: query, Args: args, Comment: fmt.Sprintf("fill %q.%q", t.T.Name, c.To.Name)})
			}
		}
		return changes, nil
	})
}

func (f *nullFiller) applyHook(next schema.Applier) schema.Applier {
	return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
		plan.Changes = append(plan.Changes, f.updates...)
		return next.Apply(ctx, conn, plan)
	})
}

// defaultOf reads the definition of the table, because a change has no default
// for the types that cannot have one in MySQL.
func (f *nullFiller) defaultOf(table, column string) any {
	for _, t := range f.tables {
		if t.Name != table {
			continue
		}
		for _, c := range t.Columns {
			if c.Name == column {
				return c.Default
			}
		}
	}
	return nil
}
