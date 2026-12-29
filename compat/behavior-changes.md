# Behaviour Changes

`api-incompatibilities.txt` only sees **signature** changes reported by `apidiff`.
This file records changes where a public signature stays identical (or was
settled before `v0.1.0`) while runtime behaviour changed — the changes a
compiler cannot catch.

Every runtime behaviour change recorded here names the contract test that pins
it on a `Contract test:` line directly under its heading (or `none` when no test
exists yet).

## Unreleased

### `ConstraintError` carries a `ConstraintKind`

Contract test: `TestErrorKinds` (`runtime/errors_test.go`), `TestErrors` (`errors_test.go`).

Database constraint errors are now classified as `ConstraintUnique`,
`ConstraintForeignKey`, `ConstraintCheck`, or `ConstraintUnknown` (including
MariaDB `Error 4025` check violations and PostgreSQL `23505`/`23503`/`23001`/`23514`
SQLSTATEs). `IsConstraintError` remains a strict superset of `IsUniqueError`,
`IsForeignKeyError`, and `IsCheckError`.

### `ObserveTx` and `OpInfoFromContext` attach read-only operation metadata

Contract test: `TestObserveTx`, `TestOpInfoAndOpCtx` (`driver_test.go`).

`ObserveTx` reports `TxBegin`, `TxCommit`, and `TxRollback` events with `TxID`,
`Attempt`, `Dialect`, `Isolation`, `ReadOnly`, `Duration`, and `Err`, emitting at
most one terminal event per transaction. Operation builders and `QueryAs`/`RawAs`
attach read-only `OpInfo` (`Dialect`, `Table`, `Op`, `TxID`, `Attempt`) to
`context.Context` without storing a transaction or client handle in the context.

### `QueryAs` / `RawQuery` reuse resets parameter numbering and fills dialect

Contract test: `TestQueryAsAndRawAsSymmetry` (`queryas_test.go`).

Passing a `*sql.Selector` (or other builder implementing `Dialect`/`SetDialect`/`SetTotal`)
to `QueryAs`, `QueryAsSeq`, `RawQuery`, or `RawQuerySeq` assigns the driver's
dialect when empty and resets `SetTotal(0)` so PostgreSQL `$1` placeholders
number cleanly across repeated calls. `QueryAsSeq` / `RawAsSeq` close rows
immediately when the caller breaks out of the range loop without calling
`rows.Err()`.

### `JSONNEQ` and `JSONNotIn` match only compatible JSON types

Contract test: `TestJSONDialectsSQL` (`json_test.go`).

`JSONNEQ` and `JSONNotIn` guard against JSON type mismatches across MySQL 8,
MariaDB 11.4, PostgreSQL 17, and SQLite JSON1, so missing paths, SQL `NULL`,
JSON `null`, and values of a different JSON type (for example a string when
comparing against a number) do not match.

### `CreateBulk` automatically chunks large batches

Contract test: `CreateBulk` (`runtime/create.go`, `runtime/upsert.go`).

When a `CreateBulk` or bulk `OnConflict` statement exceeds `BatchSize` or the
dialect parameter limit (`32000` on SQLite, `60000` on MySQL and PostgreSQL), it
splits the rows into safe chunks executed atomically inside a transaction instead
of failing with a parameter-limit error.

### `PlanMigration` and offline `atlas` inspection do not mutate the database

Contract test: `TestMigrationPlannerRiskAndRebuild` (`runtime/migrate_test.go`), `TestStateReaderOffline`, `TestWriteSQLOffline` (`atlas/atlas_test.go`).

`PlanMigration` runs migration planning over `schema.WriteDriver` (skipping
locks and DDL execution) across multi-pass `NOT NULL` backfill plans and
classifies changes as `RiskSafe`, `RiskDataCheck`, `RiskTableRebuild`, or
`RiskDestructive`. `atlas.StateReader` and `atlas.WriteSQL` resolve desired
schemas offline without mutating caller-supplied `[]*schema.Table` slices.
