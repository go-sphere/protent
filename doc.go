// Package protent is an ORM whose schema is proto3: a table is a message with
// sphere.protent options, and queries return the messages protoc-gen-go
// generates.
//
// protoc-gen-protent generates a client with one typed layer per table. This
// package has what a service uses next to that client: options and aggregates for
// its methods, [InTx], [QueryAs] and [QueryAsSeq] for joins and reports, [RawAs]
// and [RawAsSeq] for hand-written SQL, parameterized [JSONEQ] / [JSONHasKey] /
// [JSONContains] predicates, typed constraint errors, [RedactDeep], [WrapDriver],
// [ObserveTx], and [OpInfoFromContext] / [MigrationPlan] inspection. The
// builders behind the client live in package runtime, and optional Atlas
// integration lives in github.com/go-sphere/protent/atlas.
//
// A table and its use:
//
//	message Admin {
//	  option (sphere.protent.table) = {};
//
//	  int64 id = 1;
//	  string username = 2 [(sphere.protent.column) = {unique: true, required: true}];
//	}
//
//	drv, err := sql.Open(dialect.MySQL, dsn) // package ent/dialect/sql of this module
//	client := db.NewClient(drv)
//	err = client.Migrate(ctx, protent.DropIndexes())
//	created, err := client.Admin.Create().SetUsername("bob").Save(ctx) // *dbpb.Admin
//	found, err := client.Admin.Query().Where(admin.UsernameEQ("bob")).Only(ctx)
//	err = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
//		return tx.Admin.UpdateOneID(id).SetUsername("rob").Exec(ctx)
//	})
//
// The README shows how to generate the client, and examples/shop is a whole project.
//
// SQL is built and run by the dialect packages of ent, of which this module has
// a copy in its ent directory. Publicly supported packages for application code
// are ent/dialect, ent/dialect/sql, and ent/dialect/sql/sqljson; the remaining
// ent/ packages (ent/dialect/entsql, ent/dialect/sql/schema,
// ent/dialect/sql/sqlgraph, ent/schema, ent/entql) are kept for generated
// code and runtime internals.
//
// Supported databases are MySQL 8, MariaDB, PostgreSQL and SQLite. A MySQL DSN needs
// parseTime=true, and loc must stay UTC, if a table has Timestamp fields. On
// PostgreSQL, SQL that is written by hand has $1 instead of ?, and any error ends a
// transaction. On SQLite, Migrate of the client needs foreign keys to be on:
// _pragma=foreign_keys(1) with modernc.org/sqlite.
//
// Errors are typed: see [IsNotFound], [IsNotSingular], [IsConstraintError],
// [IsUniqueError], [IsForeignKeyError], [IsCheckError], and [IsValidationError].
// [ObserveTx] and [OpInfoFromContext] expose read-only transaction and operation
// metadata without storing a transaction or client in context.Context. Nothing
// is logged, and only a transaction with [Retry] is retried.
package protent
