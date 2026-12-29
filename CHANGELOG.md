# Changelog

## Unreleased

### Since v0.1.0-rc.3

- **API freeze & compatibility gate (`DIR-01`):**
  - **Signature change (before `v0.1.0`):** `GetMany` and `Load<Col>` now take a slice and optional query functions instead of variadic IDs/messages, unifying them with `Load<Table>By<Col>`:
    - Before: `GetMany(ctx, ids ...K)` / `Load<Col>(ctx, ms ...*M)`
    - After: `GetMany(ctx, ids []K, opts ...func(*Query))` / `Load<Col>(ctx, ms []*M, opts ...func(*TargetQuery))`
  - **Signature change (before `v0.1.0`):** `Client.Migrate` and `Client.WriteMigration` (and `runtime.Migrate` / `runtime.WriteMigration`) now accept `...protent.MigrateOption` (`protent.DropColumns()`, `protent.DropIndexes()`, `protent.WithoutForeignKeys()`, `protent.SchemaName(name)`) instead of `...schema.MigrateOption`, decoupling service code from `ent/dialect/sql/schema` and `ariga.io/atlas` (`runtime.WithSchemaOptions` remains available as an escape hatch).
  - Documented the `ent/` exposure boundary (`ent/dialect`, `ent/dialect/sql`, `ent/dialect/sql/sqljson` public; remaining `ent/` packages codegen/internal-facing) in `AGENTS.md` and `doc.go`.
  - Added `make api-compat` (`scripts/check-api-compat.sh`), `compat/` baseline policy (`compat/README.md`, `compat/api-incompatibilities.txt`, `compat/behavior-changes.md`), and `internal/compatconsumer` compile-time contract fixture.
- **Parameterized JSON column queries (`DIR-02`):**
  - Added cross-dialect predicates `JSONHasKey`, `JSONIsNull`, `JSONIsNotNull`, `JSONEQ`, `JSONNEQ`, `JSONGT`, `JSONGTE`, `JSONLT`, `JSONLTE`, `JSONIn`, `JSONNotIn`, `JSONContains`, `JSONStringContains`, `JSONStringHasPrefix`, `JSONStringHasSuffix`, `JSONLenEQ`, `JSONLenNEQ`, `JSONLenGT`, `JSONLenGTE`, `JSONLenLT`, `JSONLenLTE`, and `ProtoEnum`.
  - All JSON path segments are bound as SQL parameters across MySQL 8, MariaDB 11.4, PostgreSQL 17, and SQLite JSON1, with `protojson` `int64`/`uint64` string encoding and `enum_string` awareness.
- **Constraint error classification & read-only observability (`DIR-03`):**
  - Added `ConstraintKind` (`ConstraintUnknown`, `ConstraintUnique`, `ConstraintForeignKey`, `ConstraintCheck`) and `IsUniqueError`, `IsForeignKeyError`, `IsCheckError` (with `IsConstraintError` remaining the superset across all dialects, including MariaDB `Error 4025`).
  - Added strictly read-only `ObserveTx`, `TxObserver`, `TxEvent`, `TxPhase`, `OpInfo`, and `OpInfoFromContext` without storing clients or transactions in `context.Context` and without query/mutation interception hooks.
- **Production migration tooling (`DIR-04`):**
  - Added `Client.PlanMigration` / `runtime.PlanMigration` returning `*protent.MigrationPlan` with `HasDrift`, `MaxRisk` (`RiskSafe`, `RiskDataCheck`, `RiskTableRebuild`, `RiskDestructive`), per-change `SQL` and `Reasons`, and `Warnings` across multi-pass `NOT NULL` backfills without modifying the database.
  - Added `github.com/go-sphere/protent/atlas` (`StateReader`, offline `WriteSQL`, and `WriteVersionedDiff`) for Atlas external schema and versioned migration directory workflows.
- **Batching, streaming, and `QueryAs`/`Raw` symmetry (`DIR-05`):**
  - Added `CreateBulk.BatchSize(n)` and automatic chunking inside a transaction to stay within dialect parameter limits (`32000` on SQLite, `60000` on MySQL/PostgreSQL).
  - Added `Delete.Limit(n)` and `Delete.BatchSize(n)` for bounded, keyset-paginated deletes in primary-key order.
  - Added `iter.Seq2` streaming and symmetric `QueryAs`/`Raw` helpers: `Query.AllSeq`, `TableClient.RawSeq`, `TableClient.RawQuery`, `TableClient.RawQuerySeq`, `protent.QueryAsSeq`, `protent.RawAs`, and `protent.RawAsSeq`.
- **`ent2protent` migration loop (`DIR-06`):**
  - Deduplicated enums with identical value sets in `cmd/ent2protent`, added `buf.gen.yaml` snippet output (with optional `-import_path`), replaced the stale `WithForeignKeys(false)` note with `protent.WithoutForeignKeys()`, and added `-check-dsn` (`-check-dialect`, `-proto-root`) for read-only `PlanMigration` / `WriteMigration` pre-checks against existing Ent DB copies.

### Summary of v0.1.0 features

- `sphere.protent` proto options: `table`, `column` and `enum_string`.
- `protoc-gen-protent`: generates the client, the predicates and the schema
  of all table messages.
- Queries, aggregates, creates, bulk creates, updates, deletes, upserts,
  relation predicates, transactions, migration, and `RedactDeep` for sensitive
  fields. Package `runtime` holds what only the generated client needs.
- `Modify` on queries and updates changes the statement, `GetMany` reads rows by
  their keys, and `WriteMigration` writes the statements of a migration without
  running them.
- Upserts of several rows: `CreateBulk(...).OnConflictColumns(...)`.
- Transactions: `Retry` repeats one that lost against another, `ReadOnly`, and
  `OnCommit` and `OnRollback` on the client. Once the database has rolled back a
  transaction, after a deadlock for example, its later statements and its commit
  fail instead of taking effect outside of it. `InTx` is `WithTx` with a result.
- `QueryAs` reads the result of a join, a report, a `GroupBy` or a hand-written query
  into any message, with enums, times and JSON in the form the tables store them.
- `examples/shop`: a project that uses every option.
- `Asc` and `Desc` sort by a column name that is only known at run time. They and
  the aggregates reject a name the table does not have.
- `ent/`: a copy of the `dialect` packages of ent v0.14.6, so that projects do
  not depend on ent. `scripts/ent.patch` fixes the copy: cloned selectors keep their
  comparison operators, and an error in a subquery is reported. Import them from `github.com/go-sphere/protent/ent`.
- `Migrate` takes over a database that ent created, including columns with NULL
  that no longer accept it.

### Since v0.1.0-rc.2

- A `GroupBy` on a column of `enum_string` can be scanned into the enum, also one that is
  NULL into a pointer to it. It failed before. A string still gets the stored text.
- `required` and `default` can be used together. A create without the field gets the
  default, and setting the zero value fails, as with an enum of ent.
- The plugin parameter `dialect` names a database the client is for. Without `mysql` among
  them, the limits of MySQL on indexes, on `size` and on the text of a `default` do not
  apply. Before, they stopped a project that only uses SQLite. Nothing changes without the
  parameter.
- The column of a `required` field that is `optional`, a `Timestamp` or a message is now
  `NOT NULL`. Before, only the client rejected an unset value. `Migrate` changes existing
  columns, and fails if there is a NULL and the field has no `default`: fill those rows
  first. The fields have no `ClearX`, `XIsNil` and `XNotNil` any more. Such a field
  can be zero, but not left out.
- The generator rejects `default: "true"` on a `bool` that is not `optional`. A create with
  `SetX(message)` stored `true` for a message that said `false`. Before:
  `bool enabled = 1 [(sphere.protent.column) = {default: "true"}]`. After:
  `optional bool enabled = 1 [(sphere.protent.column) = {default: "true", required: true}]`,
  which has the same column.
- `cmd/ent2protent` writes an ent schema package as messages with the options of protent, and
  lists what has to be done by hand. See "Converting a schema of ent" in the README.
- The README says why a service that uses ent may not run again on a database that protent
  has written to, that the first `Migrate` on a SQLite database of ent rebuilds its tables,
  and how an upsert differs from one of ent.

### Since v0.1.0-rc.1

- Fixed: on SQLite, `Migrate` could delete rows without an error. It turned foreign keys
  off on one connection and rebuilt tables on another, if the pool had no idle connection
  or was in use. Rebuilding a table then deleted the rows that refer to it with `ON DELETE
  CASCADE`, and cleared the references of `SET NULL`. This affected databases with foreign
  keys, such as those of ent. All of it now runs on one connection.
- `Migrate` returns `ErrTxStarted` in a transaction. It panicked there.
- Fixed: `Migrate` failed in all instances of a service but one if they started at the same
  time. Now one waits for the other, and on SQLite it starts again. On PostgreSQL the whole
  migration is one transaction.
- Fixed: on MySQL, an `INSERT` failed with error 1364 if it came from a version of the
  service that did not know a `repeated`, `map`, `text` or `bytes` column, because the
  column had no default in the database. From MySQL 8.0.13 on it has one. The first
  `Migrate` adds it to existing columns, also to those of ent.
- Fixed: on SQLite, `Migrate` dropped the columns and indexes that no field has any more,
  with their values, whenever it had to rebuild the table for another change. It also dropped
  the triggers of the table, forgot the highest ID, so that the one of a deleted row could be
  used again, and failed if a view mentioned the table. All of these stay now.
- `Migrate` fails if a column has numbers and its enum is now stored as `enum_string`, or, on
  SQLite, if it has text and is now a number. It succeeded before, and then no row could be
  read. The README has the statements that convert an enum. This needs newly generated code.
- Indexes have `desc`, `prefix` and `where`, tables have `checks`, and string columns
  have a `collation`. The README says what each database makes of them.
- `update_func` names a function that gives a column a new value on every update.
- `on_delete` turns `references` into a foreign key. Without it, nothing changes.
- `references` generates methods that load the other side for many messages with one query:
  `client.Post.LoadAuthorId(ctx, posts...)` and `client.Author.LoadPostByAuthorId(ctx, authors)`.
- `GetMany` accepts any number of keys. It failed with more than a statement can have.
- `SetAdmin(msg)` and the like copy the primary key when creating, if it is a string
  without `default_func`. The create failed before, unless `SetId` was called as well.
- The plugin parameter `comments=true` writes proto comments to the tables and columns of
  MySQL and PostgreSQL.
- PostgreSQL is supported, and tested on version 17 with pgx. `sql_type` accepts the key
  `postgres`. The README has what is different there: placeholders, sequences, the sort
  order, and a transaction after an error.
- Names of tables, columns and indexes can have 63 characters, which is the limit of
  PostgreSQL. It was 64.
- `QueryAs` tells a query from `sql.ExprFunc` its database, so that `Arg` writes the
  placeholder that it has.
