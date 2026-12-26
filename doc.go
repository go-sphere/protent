// Package protent is an ORM whose schema is proto3: a table is a message with
// sphere.protent options, and queries return the messages protoc-gen-go
// generates.
//
// protoc-gen-protent generates a client with one typed layer per table. This
// package has what a service uses next to that client: options and aggregates for
// its methods, [InTx], [QueryAs] for joins and reports, errors, [RedactDeep] and
// [WrapDriver]. The builders behind the client are in package runtime.
//
// SQL is built and run by the dialect packages of ent, of which this module has
// a copy in its ent directory: predicates and modifiers written for ent's
// sql.Selector work once their imports are changed.
//
// Supported databases are MySQL 8, MariaDB and SQLite. A MySQL DSN needs
// parseTime=true, and loc must stay UTC, if a table has Timestamp fields. On
// SQLite, Migrate of the client needs foreign keys to be on:
// _pragma=foreign_keys(1) with modernc.org/sqlite.
//
// Errors are typed: see [IsNotFound], [IsNotSingular], [IsConstraintError] and
// [IsValidationError]. Nothing is logged, and only a transaction with
// [Retry] is retried.
package protent
