package runtime

import (
	"context"
	"fmt"
	"io"
	"strings"

	"ariga.io/atlas/sql/migrate"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
)

// Migrate creates the missing tables, columns and indexes, and changes the
// ones that differ. It drops foreign keys that are not in tables, but no table, column
// or index unless schema.WithDropColumn or schema.WithDropIndex is given.
//
// A column that no longer accepts NULL gets its default where it was NULL. Without a default,
// which a required optional, Timestamp or message field has only if it says so, Migrate fails
// if there is a NULL, and also if such a column is new in a table with rows. It fails too,
// and changes nothing, if a column gets a type that its values do not fit: numbers in an
// enum that is now stored as strings, for example.
//
// SQLite rebuilds a table to change a column, and MySQL does not undo the
// statements before a failed one: make a backup first. In a transaction, Migrate
// fails with ErrTxStarted.
//
// Several instances of a service can call it at the same time. On MySQL and PostgreSQL
// one waits for the other until ctx ends, on SQLite it starts again. On MySQL this needs
// a driver of sql.OpenDB, also inside of protent.WrapDriver.
func Migrate(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts ...schema.MigrateOption) error {
	if txOf(drv) != nil {
		return fmt.Errorf("protent: migrate: %w", protent.ErrTxStarted)
	}
	switch drv.Dialect() {
	case dialect.MySQL:
		return migrateMySQL(ctx, drv, tables, opts)
	case dialect.Postgres:
		return migratePostgres(ctx, drv, tables, opts)
	case dialect.SQLite:
		return migrateSQLite(ctx, drv, tables, opts)
	}
	return create(ctx, drv, tables, opts)
}

// createFilled is create for the databases that refuse NOT NULL while there are NULLs.
func createFilled(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	f := nullFiller{dialect: drv.Dialect(), tables: tables}
	hooks := []schema.MigrateOption{schema.WithDiffHook(f.fill), schema.WithApplyHook(f.applyHook)}
	if err := create(ctx, drv, tables, append(hooks, opts...)); err != nil || !f.held {
		return err
	}
	hooks = []schema.MigrateOption{schema.WithDiffHook(f.finish)}
	return create(ctx, drv, tables, append(hooks, opts...))
}

// WriteMigration writes the statements that Migrate would run now, and changes
// nothing. Those of SQLite turn foreign keys off for the connection, so run all of
// them on the same one.
func WriteMigration(ctx context.Context, drv dialect.Driver, w io.Writer, tables []*schema.Table, opts ...schema.MigrateOption) error {
	return Migrate(ctx, &schema.WriteDriver{Driver: drv, Writer: w}, tables, opts...)
}

func create(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	v := conversions{dialect: drv.Dialect(), tables: tables}
	hooks := []schema.MigrateOption{schema.WithDiffHook(v.diffHook), schema.WithApplyHook(v.applyHook)}
	m, err := schema.NewMigrate(drv, append(hooks, opts...)...)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	// The migration writes to the tables it is given.
	copies, err := schema.CopyTables(tables)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	for i, t := range tables {
		copies[i].Comment = t.Comment // CopyTables leaves it out
	}
	tables = copies
	for _, t := range tables {
		switch drv.Dialect() {
		case dialect.Postgres:
			fitPostgres(t)
		case dialect.MySQL:
			for _, c := range t.Columns {
				if !fitsMySQL(c) {
					c.Default = nil
				}
			}
		}
	}
	if err := m.Create(ctx, tables...); err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	return nil
}

// fitsMySQL reports whether MySQL accepts the default of a column that has a type of
// its own there, and reports it as it was written. If not, the column has none:
// builders write a value for every column, and nullFiller one for the rows that
// are older than the column.
func fitsMySQL(c *schema.Column) bool {
	typ := strings.ToLower(c.SchemaType[dialect.MySQL])
	if typ == "" {
		return true
	}
	name := strings.FieldsFunc(typ, func(r rune) bool { return r == ' ' || r == '(' })[0]
	switch c.Type {
	case field.TypeBool:
		return typ == "tinyint(1)" || name == "bool" || name == "boolean"
	case field.TypeBytes:
		return name != "binary"
	case field.TypeString:
		if name == "json" || strings.HasSuffix(name, "text") {
			return false
		}
		return c.Default != "" || name == "char" || name == "varchar" || name == "varbinary"
	}
	return true
}

// nullFiller prepares columns for NOT NULL, which MySQL and PostgreSQL refuse while
// there are NULLs. SQLite replaces them when it rebuilds the table.
//
// Its migration makes all changes except NOT NULL and then fills the columns;
// a second one adds NOT NULL. Filling first is not possible: an ENUM does not
// accept every default, and neither does a column with a foreign key.
type nullFiller struct {
	dialect string
	tables  []*schema.Table
	held    bool // a NOT NULL is left for the second migration
	updates []*migrate.Change
}

// fill holds NOT NULL back, and collects the statements that replace NULL.
func (f *nullFiller) fill(next schema.Differ) schema.Differ {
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
				s := f.split(t.T.Name, change)
				if s == nil {
					continue
				}
				t.Changes[i], f.held = s.first, true
				if s.value == nil {
					continue
				}
				query, args := sql.Dialect(f.dialect).Update(t.T.Name).Set(s.column, s.value).Where(sql.IsNull(s.column)).Query()
				f.updates = append(f.updates, &migrate.Change{Cmd: query, Args: args, Comment: fmt.Sprintf("fill %q.%q", t.T.Name, s.column)})
			}
		}
		return changes, nil
	})
}

// finish leaves only the changes that fill held back. There are no others, except
// for WriteMigration, which finds the database as it was.
func (f *nullFiller) finish(next schema.Differ) schema.Differ {
	return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		if err != nil {
			return nil, err
		}
		var out []atlas.Change
		for _, change := range changes {
			t, ok := change.(*atlas.ModifyTable)
			if !ok {
				continue
			}
			var held []atlas.Change
			for _, change := range t.Changes {
				if s := f.split(t.T.Name, change); s != nil {
					held = append(held, s.second)
				}
			}
			if len(held) > 0 {
				t.Changes = held
				out = append(out, t)
			}
		}
		return out, nil
	})
}

// twoSteps is a change that makes a column NOT NULL. Between the steps, the value
// replaces NULL. Without a value, the second step fails if there are rows.
type twoSteps struct {
	first, second atlas.Change
	column        string
	value         any
}

// split returns nil for a change that needs one step.
func (f *nullFiller) split(table string, change atlas.Change) *twoSteps {
	nullable := func(c *atlas.Column) *atlas.Column {
		out, typ := *c, *c.Type
		typ.Null = true
		out.Type = &typ
		return &out
	}
	mysql := f.dialect == dialect.MySQL
	switch c := change.(type) {
	case *atlas.ModifyColumn:
		value := f.defaultOf(table, c.To.Name)
		if !c.From.Type.Null || c.To.Type.Null || value == nil && !mysql {
			return nil
		}
		first := &atlas.ModifyColumn{From: c.From, To: nullable(c.To), Change: c.Change, Extra: c.Extra}
		return &twoSteps{first: first, second: c, column: c.To.Name, value: value}
	case *atlas.AddColumn:
		value := f.defaultOf(table, c.C.Name)
		if c.C.Type.Null || c.C.Default != nil || mysql && !missed(c.C, value) || !mysql && value == nil {
			return nil
		}
		if _, decimal := c.C.Type.Type.(*atlas.DecimalType); decimal && value == "" {
			value = "0" // as MySQL fills it
		}
		first := &atlas.AddColumn{C: nullable(c.C)}
		second := &atlas.ModifyColumn{From: first.C, To: c.C, Change: atlas.ChangeNull}
		return &twoSteps{first: first, second: second, column: c.C.Name, value: value}
	}
	return nil
}

// missed reports whether the existing rows need the default of a new column that has
// none in the database. MySQL gives them the zero value of the type, which is as good
// as an unset field, except for the first value of an ENUM and for a required column that
// has no default: there, the zero value would be made up.
func missed(c *atlas.Column, value any) bool {
	switch value {
	case false, 0, "[]", "{}":
		return false
	case "":
		_, enum := c.Type.Type.(*atlas.EnumType)
		return enum
	}
	return true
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
