package protent

import (
	"fmt"

	"github.com/go-sphere/protent/internal/option"
)

// MigrateOption configures Migrate, WriteMigration, and PlanMigration.
type MigrateOption func(*option.Migrate)

// DropColumns drops columns that are no longer in the schema.
func DropColumns() MigrateOption {
	return func(o *option.Migrate) { o.DropColumns = true }
}

// DropIndexes drops indexes that are no longer in the schema.
func DropIndexes() MigrateOption {
	return func(o *option.Migrate) { o.DropIndexes = true }
}

// WithoutForeignKeys omits foreign key constraints from the migration.
func WithoutForeignKeys() MigrateOption {
	return func(o *option.Migrate) { o.WithoutFKs = true }
}

// SchemaName sets the database schema name for the migration.
func SchemaName(name string) MigrateOption {
	return func(o *option.Migrate) { o.SchemaName = name }
}

// ChangeRisk classifies the operational risk of a planned migration change.
type ChangeRisk uint8

const (
	// RiskSafe covers additive tables, nullable or defaulted columns, non-unique indexes, and comments.
	RiskSafe ChangeRisk = iota
	// RiskDataCheck covers new unique indexes, checks, foreign keys, NOT NULL without default, or column type changes.
	RiskDataCheck
	// RiskTableRebuild covers SQLite table copy-and-drop rebuilds.
	RiskTableRebuild
	// RiskDestructive covers dropping a table, column, index, or foreign key.
	RiskDestructive
)

// String returns the risk level name ("safe", "data_check", "table_rebuild", or "destructive").
func (r ChangeRisk) String() string {
	switch r {
	case RiskSafe:
		return "safe"
	case RiskDataCheck:
		return "data_check"
	case RiskTableRebuild:
		return "table_rebuild"
	case RiskDestructive:
		return "destructive"
	default:
		return fmt.Sprintf("ChangeRisk(%d)", r)
	}
}

// MigrationChange describes one planned schema or data backfill change.
type MigrationChange struct {
	Kind    string
	Table   string
	Column  string
	Target  string
	SQL     string
	Comment string
	Risk    ChangeRisk
	Reasons []string
}

// MigrationPlan summarizes the changes, SQL statements, and risks of a migration without applying it.
type MigrationPlan struct {
	Dialect  string
	HasDrift bool
	MaxRisk  ChangeRisk
	Changes  []MigrationChange
	SQL      []string
	Warnings []string
}
