// Package option holds what the options of the root package set. They are made
// there and read in package runtime.
package option

import stdsql "database/sql"

// Set selects the fields to copy from a message.
type Set struct {
	Only, Except, SkipZero []string

	Limited     bool // copy nothing but Only, which may be empty
	SkipAllZero bool
}

// Tx configures a transaction.
type Tx struct {
	SQL     stdsql.TxOptions
	Retries int
}

// Migrate configures Migrate, WriteMigration, PlanMigration, and atlas helpers.
type Migrate struct {
	DropColumns bool
	DropIndexes bool
	WithoutFKs  bool
	SchemaName  string
	SchemaOpts  []any // holds schema.MigrateOption bridged via runtime.WithSchemaOptions
}
