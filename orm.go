// Package orm is the runtime of the code that protoc-gen-sphere-orm generates
// from proto3 messages with sphere.orm options.
//
// A table is a proto message: queries return the messages protoc-gen-go
// generates, and builders write them. The generated package holds a client
// with one typed layer per table; everything that does not depend on a table's
// columns is here. SQL is built and run by the dialect packages of ent, of which
// this module has a copy in its ent directory: predicates and modifiers written
// for ent's sql.Selector work once their imports are changed.
//
// Supported databases are MySQL 8, MariaDB and SQLite. A MySQL DSN needs
// parseTime=true, and loc must stay UTC, if a table has Timestamp fields. On
// SQLite, [Migrate] needs foreign keys to be on: _pragma=foreign_keys(1) with
// modernc.org/sqlite.
//
// Errors are typed: see [IsNotFound], [IsNotSingular], [IsConstraintError] and
// [IsValidationError]. The runtime does not retry and does not log.
package orm
