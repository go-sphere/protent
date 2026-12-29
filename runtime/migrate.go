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
	"github.com/go-sphere/protent/internal/opctx"
	"github.com/go-sphere/protent/internal/option"
)

// WithSchemaOptions passes low-level ent schema migration options through
// protent.MigrateOption. It is an escape hatch for callers that need Atlas
// options not surfaced directly on package protent.
func WithSchemaOptions(opts ...schema.MigrateOption) protent.MigrateOption {
	return func(o *option.Migrate) {
		for _, opt := range opts {
			if opt != nil {
				o.SchemaOpts = append(o.SchemaOpts, opt)
			}
		}
	}
}

// ResolveMigrateOptions translates protent.MigrateOption values into ent schema
// migration options.
func ResolveMigrateOptions(opts ...protent.MigrateOption) []schema.MigrateOption {
	var o option.Migrate
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	var out []schema.MigrateOption
	if o.DropColumns {
		out = append(out, schema.WithDropColumn(true))
	}
	if o.DropIndexes {
		out = append(out, schema.WithDropIndex(true))
	}
	if o.WithoutFKs {
		out = append(out, schema.WithForeignKeys(false))
	}
	if o.SchemaName != "" {
		out = append(out, schema.WithSchemaName(o.SchemaName))
	}
	for _, raw := range o.SchemaOpts {
		if so, ok := raw.(schema.MigrateOption); ok {
			out = append(out, so)
		}
	}
	return out
}

// PrepareMigrateTables returns fresh table copies prepared for dialectName
// without mutating tables.
func PrepareMigrateTables(dialectName string, tables []*schema.Table) ([]*schema.Table, error) {
	if dialectName == dialect.MySQL {
		for _, t := range tables {
			for _, idx := range t.Indexes {
				// The migration would leave the condition out, and make all rows unique.
				if idx.Unique && idx.Annotation != nil && idx.Annotation.Where != "" {
					return nil, fmt.Errorf("protent: migrate: MySQL has no unique index with a condition: %s of %s", idx.Name, t.Name)
				}
			}
		}
	}
	copies, err := schema.CopyTables(tables)
	if err != nil {
		return nil, fmt.Errorf("protent: migrate: %w", err)
	}
	for i, t := range tables {
		copies[i].Comment = t.Comment // CopyTables leaves it out
	}
	for _, t := range copies {
		switch dialectName {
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
	return copies, nil
}

// DialectDiffHooks returns protent's dialect-specific schema DiffHooks for
// external Atlas migration tools. tables should be the unmodified tables (before
// fitsMySQL strips long column defaults).
func DialectDiffHooks(dialectName string, tables []*schema.Table, version string) []schema.DiffHook {
	v := conversions{dialect: dialectName, tables: tables}
	switch dialectName {
	case dialect.MySQL:
		return []schema.DiffHook{longDefaults(tables, version), v.diffHook}
	case dialect.Postgres:
		return []schema.DiffHook{keepsConditions, v.diffHook}
	case dialect.SQLite:
		return []schema.DiffHook{keepsColumns, v.diffHook}
	default:
		return []schema.DiffHook{v.diffHook}
	}
}

// MySQLVersion queries the MySQL or MariaDB server version string.
func MySQLVersion(ctx context.Context, conn dialect.ExecQuerier) (string, error) {
	return versionOf(ctx, conn)
}

// Migrate creates the missing tables, columns and indexes, and changes the
// ones that differ. It drops foreign keys that are not in tables, but no table, column
// or index unless protent.DropColumns or protent.DropIndexes is given.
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
func Migrate(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts ...protent.MigrateOption) error {
	if txOf(drv) != nil {
		return fmt.Errorf("protent: migrate: %w", protent.ErrTxStarted)
	}
	ctx = opctx.With(ctx, opctx.Info{Dialect: drv.Dialect(), Op: "migrate"})
	return migrateWithSchemaOpts(ctx, drv, tables, ResolveMigrateOptions(opts...))
}

func migrateWithSchemaOpts(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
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
func WriteMigration(ctx context.Context, drv dialect.Driver, w io.Writer, tables []*schema.Table, opts ...protent.MigrateOption) error {
	if txOf(drv) != nil {
		return fmt.Errorf("protent: migrate: %w", protent.ErrTxStarted)
	}
	ctx = opctx.With(ctx, opctx.Info{Dialect: drv.Dialect(), Op: "migrate"})
	return migrateWithSchemaOpts(ctx, &schema.WriteDriver{Driver: drv, Writer: w}, tables, ResolveMigrateOptions(opts...))
}

// PlanMigration inspects the connected database and returns the structured
// migration plan, SQL statements, and operational risk classification without
// modifying the database.
func PlanMigration(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts ...protent.MigrateOption) (*protent.MigrationPlan, error) {
	if txOf(drv) != nil {
		return nil, fmt.Errorf("protent: plan migration: %w", protent.ErrTxStarted)
	}
	ctx = opctx.With(ctx, opctx.Info{Dialect: drv.Dialect(), Op: "migrate"})
	planner := newMigrationPlanner(drv.Dialect())
	wd := &schema.WriteDriver{Driver: drv, Writer: &planner.writer}
	schemaOpts := ResolveMigrateOptions(opts...)
	schemaOpts = append(schemaOpts,
		schema.WithDiffHook(planner.diffHook),
		schema.WithApplyHook(planner.applyHook),
	)
	if err := migrateWithSchemaOpts(ctx, wd, tables, schemaOpts); err != nil {
		return nil, err
	}
	return planner.finish(), nil
}

type sqlCaptureWriter struct {
	stmts []string
}

func (w *sqlCaptureWriter) Write(p []byte) (int, error) {
	stmt := strings.TrimSpace(string(p))
	if stmt != "" {
		w.stmts = append(w.stmts, stmt)
	}
	return len(p), nil
}

type migrationPlanner struct {
	dialect     string
	writer      sqlCaptureWriter
	changeTable map[atlas.Change]string
	changes     []protent.MigrationChange
}

func newMigrationPlanner(dialectName string) *migrationPlanner {
	return &migrationPlanner{
		dialect:     dialectName,
		changeTable: make(map[atlas.Change]string),
	}
}

func (p *migrationPlanner) diffHook(next schema.Differ) schema.Differ {
	return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		if err != nil {
			return nil, err
		}
		for _, c := range changes {
			if mt, ok := c.(*atlas.ModifyTable); ok {
				for _, sub := range mt.Changes {
					p.changeTable[sub] = mt.T.Name
				}
			}
		}
		return changes, nil
	})
}

func (p *migrationPlanner) applyHook(next schema.Applier) schema.Applier {
	return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, mplan *migrate.Plan) error {
		startIdx := len(p.writer.stmts)
		if err := next.Apply(ctx, conn, mplan); err != nil {
			return err
		}
		stmts := p.writer.stmts[startIdx:]
		p.recordPass(mplan.Changes, stmts)
		return nil
	})
}

func (p *migrationPlanner) recordPass(changes []*migrate.Change, stmts []string) {
	rebuilt := make(map[string]bool)
	rebuiltDiffIndexes := make(map[string]map[string]bool)
	modifySQL := make(map[*atlas.ModifyTable][]string)

	for i, c := range changes {
		stmt := ""
		if i < len(stmts) {
			stmt = stmts[i]
		}
		mt, ok := c.Source.(*atlas.ModifyTable)
		if !ok {
			continue
		}
		if stmt != "" {
			modifySQL[mt] = append(modifySQL[mt], stmt)
		}
		if strings.HasPrefix(c.Cmd, "DROP TABLE") {
			rebuilt[mt.T.Name] = true
		}
		if _, exists := rebuiltDiffIndexes[mt.T.Name]; !exists {
			idxSet := make(map[string]bool)
			for _, sub := range mt.Changes {
				switch ic := sub.(type) {
				case *atlas.AddIndex:
					idxSet[ic.I.Name] = true
				case *atlas.ModifyIndex:
					idxSet[ic.To.Name] = true
				}
			}
			rebuiltDiffIndexes[mt.T.Name] = idxSet
		}
	}

	seenAddTable := make(map[*atlas.AddTable]bool)
	seenModify := make(map[*atlas.ModifyTable]bool)

	for i, c := range changes {
		stmt := ""
		if i < len(stmts) {
			stmt = stmts[i]
		}
		if c.Source == nil {
			p.recordNilSource(c, stmt, rebuilt)
			continue
		}
		switch src := c.Source.(type) {
		case *atlas.AddTable:
			if seenAddTable[src] {
				// Secondary statement (e.g. sqlite_sequence insert) for an AddTable already recorded.
				continue
			}
			seenAddTable[src] = true
			if orig, isStaging := strings.CutPrefix(src.T.Name, "new_"); isStaging && rebuilt[orig] {
				p.changes = append(p.changes, protent.MigrationChange{
					Kind:    "sqlite_rebuild_step",
					Table:   orig,
					SQL:     stmt,
					Comment: c.Comment,
					Risk:    protent.RiskTableRebuild,
				})
				continue
			}
			p.changes = append(p.changes, protent.MigrationChange{
				Kind:    "add_table",
				Table:   src.T.Name,
				SQL:     stmt,
				Comment: c.Comment,
				Risk:    protent.RiskSafe,
			})
		case *atlas.DropTable:
			p.changes = append(p.changes, protent.MigrationChange{
				Kind:    "drop_table",
				Table:   src.T.Name,
				SQL:     stmt,
				Comment: c.Comment,
				Risk:    protent.RiskDestructive,
				Reasons: []string{"drops table and all its rows"},
			})
		case *atlas.ModifyTable:
			if seenModify[src] {
				continue
			}
			seenModify[src] = true
			fullSQL := strings.Join(modifySQL[src], "\n")
			if fullSQL == "" {
				fullSQL = stmt
			}
			if rebuilt[src.T.Name] {
				if len(src.Changes) == 0 {
					p.changes = append(p.changes, protent.MigrationChange{
						Kind:    "table_rebuild",
						Table:   src.T.Name,
						SQL:     fullSQL,
						Comment: c.Comment,
						Risk:    protent.RiskTableRebuild,
						Reasons: []string{"SQLite rebuilds table by copying rows, dropping, and renaming"},
					})
					continue
				}
				for _, sub := range src.Changes {
					mc := classifySubChange(src.T.Name, sub, fullSQL, c.Comment)
					if mc.Risk < protent.RiskTableRebuild {
						mc.Risk = protent.RiskTableRebuild
					}
					mc.Reasons = append(mc.Reasons, "SQLite rebuilds table by copying rows, dropping, and renaming")
					p.changes = append(p.changes, mc)
				}
				continue
			}
			if len(src.Changes) == 0 {
				p.changes = append(p.changes, protent.MigrationChange{
					Kind:    "modify_table",
					Table:   src.T.Name,
					SQL:     fullSQL,
					Comment: c.Comment,
					Risk:    protent.RiskSafe,
				})
				continue
			}
			for _, sub := range src.Changes {
				p.changes = append(p.changes, classifySubChange(src.T.Name, sub, fullSQL, c.Comment))
			}
		case *atlas.AddIndex:
			tbl := ""
			if src.I.Table != nil {
				tbl = src.I.Table.Name
			}
			if tbl == "" {
				tbl = p.changeTable[src]
			}
			if rebuilt[tbl] && !rebuiltDiffIndexes[tbl][src.I.Name] {
				// Recreating an existing index after a SQLite table rebuild.
				continue
			}
			p.changes = append(p.changes, classifySubChange(tbl, src, stmt, c.Comment))
		default:
			tbl := p.changeTable[src]
			if tbl == "" {
				tbl = tableFromComment(c.Comment)
			}
			p.changes = append(p.changes, classifySubChange(tbl, src, stmt, c.Comment))
		}
	}
}

func (p *migrationPlanner) recordNilSource(c *migrate.Change, stmt string, rebuilt map[string]bool) {
	if strings.HasPrefix(c.Comment, "fill ") {
		tbl, col := parseFillComment(c.Comment)
		p.changes = append(p.changes, protent.MigrationChange{
			Kind:    "backfill_column",
			Table:   tbl,
			Column:  col,
			SQL:     stmt,
			Comment: c.Comment,
			Risk:    protent.RiskSafe,
		})
		return
	}
	tbl := tableFromComment(c.Comment)
	if orig, ok := strings.CutPrefix(tbl, "new_"); ok && rebuilt[orig] {
		tbl = orig
	}
	isRebuild := p.dialect == dialect.SQLite && (rebuilt[tbl] || (tbl == "" && len(rebuilt) > 0 && isSQLitePragma(c.Cmd, stmt)))
	kind := "migration_step"
	risk := protent.RiskSafe
	if isRebuild {
		kind = "sqlite_rebuild_step"
		risk = protent.RiskTableRebuild
	}
	p.changes = append(p.changes, protent.MigrationChange{
		Kind:    kind,
		Table:   tbl,
		SQL:     stmt,
		Comment: c.Comment,
		Risk:    risk,
	})
}

func isSQLitePragma(cmd, stmt string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(cmd)), "PRAGMA ") ||
		strings.HasPrefix(strings.ToUpper(strings.TrimSpace(stmt)), "PRAGMA ")
}

func (p *migrationPlanner) finish() *protent.MigrationPlan {
	plan := &protent.MigrationPlan{
		Dialect:  p.dialect,
		Changes:  p.changes,
		SQL:      p.writer.stmts,
		HasDrift: len(p.changes) > 0 || len(p.writer.stmts) > 0,
	}
	var (
		rebuiltTables []string
		seenRebuilt   = make(map[string]bool)
		hasDataCheck  bool
		hasDestruct   bool
	)
	for _, c := range p.changes {
		if c.Risk > plan.MaxRisk {
			plan.MaxRisk = c.Risk
		}
		switch c.Risk {
		case protent.RiskTableRebuild:
			if c.Table != "" && !seenRebuilt[c.Table] {
				seenRebuilt[c.Table] = true
				rebuiltTables = append(rebuiltTables, c.Table)
			}
		case protent.RiskDataCheck:
			hasDataCheck = true
		case protent.RiskDestructive:
			hasDestruct = true
		}
	}
	for _, tbl := range rebuiltTables {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("table %q requires a SQLite table rebuild (copy, drop, rename); back up the database and ensure PRAGMA foreign_keys=1", tbl))
	}
	if hasDataCheck {
		plan.Warnings = append(plan.Warnings, "existing rows must satisfy new NOT NULL, UNIQUE, CHECK, FOREIGN KEY, or column type constraints")
	}
	if hasDestruct {
		plan.Warnings = append(plan.Warnings, "plan includes destructive changes (drop table, column, index, or constraint)")
	}
	return plan
}

func classifySubChange(table string, sub atlas.Change, stmt, comment string) protent.MigrationChange {
	mc := protent.MigrationChange{
		Table:   table,
		SQL:     stmt,
		Comment: comment,
		Risk:    protent.RiskSafe,
	}
	switch c := sub.(type) {
	case *atlas.AddColumn:
		mc.Kind = "add_column"
		mc.Column = c.C.Name
		if !c.C.Type.Null && c.C.Default == nil {
			mc.Risk = protent.RiskDataCheck
			mc.Reasons = []string{"new NOT NULL column without default requires table to be empty or fails"}
		}
	case *atlas.ModifyColumn:
		mc.Kind = "modify_column"
		mc.Column = c.To.Name
		if c.Change.Is(atlas.ChangeNull) && !c.To.Type.Null {
			mc.Risk = protent.RiskDataCheck
			mc.Reasons = append(mc.Reasons, "column changed to NOT NULL; existing NULL values must be backfilled")
		}
		if c.Change.Is(atlas.ChangeType | atlas.ChangeCharset | atlas.ChangeCollate | atlas.ChangeAttr | atlas.ChangeGenerated) {
			mc.Risk = protent.RiskDataCheck
			mc.Reasons = append(mc.Reasons, "column type or attribute change may fail or alter existing data")
		}
	case *atlas.DropColumn:
		mc.Kind = "drop_column"
		mc.Column = c.C.Name
		mc.Risk = protent.RiskDestructive
		mc.Reasons = []string{"drops column and all its data"}
	case *atlas.AddIndex:
		mc.Kind = "add_index"
		mc.Target = c.I.Name
		if c.I.Unique {
			mc.Risk = protent.RiskDataCheck
			mc.Reasons = []string{"new unique index fails if duplicate values exist"}
		}
	case *atlas.ModifyIndex:
		mc.Kind = "modify_index"
		mc.Target = c.To.Name
		if c.To.Unique || c.Change.Is(atlas.ChangeUnique|atlas.ChangeParts) {
			mc.Risk = protent.RiskDataCheck
			mc.Reasons = []string{"index modification may fail uniqueness check"}
		}
	case *atlas.DropIndex:
		mc.Kind = "drop_index"
		mc.Target = c.I.Name
		mc.Risk = protent.RiskDestructive
		mc.Reasons = []string{"drops index"}
	case *atlas.AddForeignKey:
		mc.Kind = "add_foreign_key"
		mc.Target = c.F.Symbol
		mc.Risk = protent.RiskDataCheck
		mc.Reasons = []string{"foreign key constraint requires existing rows to reference valid parent keys"}
	case *atlas.ModifyForeignKey:
		mc.Kind = "modify_foreign_key"
		mc.Target = c.To.Symbol
		mc.Risk = protent.RiskDataCheck
		mc.Reasons = []string{"foreign key modification requires existing rows to satisfy the constraint"}
	case *atlas.DropForeignKey:
		mc.Kind = "drop_foreign_key"
		mc.Target = c.F.Symbol
		mc.Risk = protent.RiskDestructive
		mc.Reasons = []string{"drops foreign key constraint"}
	case *atlas.AddCheck:
		mc.Kind = "add_check"
		mc.Target = c.C.Name
		mc.Risk = protent.RiskDataCheck
		mc.Reasons = []string{"check constraint requires existing rows to satisfy the expression"}
	case *atlas.ModifyCheck:
		mc.Kind = "modify_check"
		mc.Target = c.To.Name
		mc.Risk = protent.RiskDataCheck
		mc.Reasons = []string{"check constraint modification requires existing rows to satisfy the expression"}
	case *atlas.DropCheck:
		mc.Kind = "drop_check"
		mc.Target = c.C.Name
		mc.Risk = protent.RiskDestructive
		mc.Reasons = []string{"drops check constraint"}
	case *atlas.RenameColumn:
		mc.Kind = "rename_column"
		mc.Column = c.To.Name
		mc.Target = c.From.Name
	case *atlas.RenameIndex:
		mc.Kind = "rename_index"
		mc.Target = c.To.Name
	default:
		mc.Kind = fmt.Sprintf("%T", sub)
	}
	return mc
}

func parseFillComment(comment string) (table, column string) {
	rest, ok := strings.CutPrefix(comment, "fill ")
	if !ok {
		return "", ""
	}
	parts := strings.SplitN(rest, ".", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return strings.Trim(parts[0], `"`), strings.Trim(parts[1], `"`)
}

func tableFromComment(comment string) string {
	// Handles comments like `add column "x" to table: "users"`,
	// `create a trigger of "users" again`, `keep the highest key of "users"`.
	if idx := strings.LastIndex(comment, `"`); idx > 0 {
		if start := strings.LastIndex(comment[:idx], `"`); start >= 0 {
			return comment[start+1 : idx]
		}
	}
	return ""
}

func create(ctx context.Context, drv dialect.Driver, tables []*schema.Table, opts []schema.MigrateOption) error {
	v := conversions{dialect: drv.Dialect(), tables: tables}
	hooks := []schema.MigrateOption{schema.WithDiffHook(v.diffHook), schema.WithApplyHook(v.applyHook)}
	m, err := schema.NewMigrate(drv, append(hooks, opts...)...)
	if err != nil {
		return fmt.Errorf("protent: migrate: %w", err)
	}
	prepared, err := PrepareMigrateTables(drv.Dialect(), tables)
	if err != nil {
		return err
	}
	if err := m.Create(ctx, prepared...); err != nil {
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
