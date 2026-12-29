# AGENTS.md

This file provides guidance for AI agents working in `github.com/go-sphere/protent`.

## Repository Overview

`protent` is a Protobuf-first ORM for Go built on a vendored copy of `entgo.io/ent`'s `dialect` packages (`ent/`). Table schemas are defined as proto3 messages annotated with `sphere.protent` options (`proto/sphere/protent`), and `cmd/protoc-gen-protent` generates typed Go database clients that return the `protoc-gen-go` message types directly.

This repository is part of the `go-sphere` organization (`../AGENTS.md`). It is standalone relative to `sphere`: neither `protent` nor `sphere` imports the other.

## Commands

The root `Makefile` exports `GOWORK=off`, so `make` targets build against the versions pinned in `go.mod` rather than any surrounding `go.work`. Prefix ad-hoc `go` commands with `GOWORK=off` when results must match CI.

- `make check` — standard green gate: `tidy-check`, `check-ent`, `buf lint`/`buf build`, `gofmt`/`goimports`, `go vet`, `golangci-lint`, and `go test -race` across `.`, `internal/integration`, and `examples/shop` on SQLite.
- `make api-compat` — compile `internal/compatconsumer` and check public Go API compatibility via `scripts/check-api-compat.sh` (`apidiff` against the latest full release tag, or snapshot verification pre-`v0.1.0`).
- `make generate` — regenerate `sphere/protent/*.pb.go`, `internal/integration/entdb`, `internal/integration/testdata/ent2protent` goldens, and `examples/shop/internal/db` (publishes nothing).
- `make test-databases` — run the integration and example suites on MySQL 8.4, MySQL 8.0, MariaDB 11.4, and PostgreSQL 17 (requires Docker).
- `make sync-ent` — re-sync `ent/` from `entgo.io/ent` (`ENT_VERSION=latest` to upgrade) and apply `scripts/ent.patch`.
- `make check-ent` — fail if `ent/` was edited by hand instead of through `scripts/ent.patch`.
- `make test-ent` — run upstream `ent` tests against the copied `ent/` packages in an isolated temp module.
- `make breaking` — run `buf breaking proto` against the latest git tag.
- `make verify` — run `check`, `api-compat`, `test-ent`, `test-databases`, and `breaking`.

## Architecture and Module Boundaries

### Package Layout

| Path | Role & Boundary |
|---|---|
| `proto/sphere/protent`, `sphere/protent` | Proto3 option definitions (`table`, `column`, `enum_string`, `on_delete`, `checks`) and generated `protentpb`. |
| `.` (`package protent`) | Service-facing primitives used alongside generated clients: `SetOption` (`Only`, `Except`, `SkipZero`), `TxOption` (`Isolation`, `ReadOnly`, `Retry`), `MigrateOption` (`DropColumns`, `DropIndexes`, `WithoutForeignKeys`, `SchemaName`), `MigrationPlan`/`ChangeRisk`, `Asc`/`Desc`, aggregates (`Count`, `Sum`, `Max`, `Min`, `Mean`, `As`), `Time`/`Times`, `InTx`, `QueryAs`/`QueryAsSeq`/`RawAs`/`RawAsSeq`, `JSON*` predicates & `ProtoEnum`, `RedactDeep`, `WrapDriver`, `ObserveTx`/`OpInfoFromContext`, and typed errors (`IsNotFound`, `IsNotSingular`, `IsConstraintError`, `IsUniqueError`, `IsForeignKeyError`, `IsCheckError`, `IsValidationError`). |
| `runtime` | Builders (`Query`, `Create`, `CreateBulk`, `Update`, `UpdateOne`, `Delete`, `Upsert`, `TableClient`), transactions, and migration execution/planning called by generated clients. Imports `protent`; **never** the reverse. |
| `atlas` (`github.com/go-sphere/protent/atlas`) | Optional Atlas integration (`StateReader`, `WriteSQL`, `WriteVersionedDiff`). Kept separate from root `protent` and generated clients so Atlas types and `ariga.io/atlas` remain decoupled from service code. |
| `cmd/protoc-gen-protent`, `internal/plugin` | Code generator for `db` and `db/migrate`. |
| `cmd/ent2protent` | Converts an existing `ent` schema package into `.proto` messages, prints a `buf.gen.yaml` snippet, and runs optional `-check-dsn` migration pre-checks. |
| `internal/opctx`, `internal/option`, `internal/tablectx`, `internal/sqltime` | Internal helpers shared between `protent`, `runtime`, and `atlas`. |
| `internal/integration`, `examples/shop` | Separate Go modules so database drivers (`modernc.org/sqlite`, `go-sql-driver/mysql`, `pgx`) and `entgo.io/ent` stay out of the root `go.mod`. |

**Driver & `entgo.io/ent` isolation invariant (`runtime/deps_test.go`):** `go list -deps -test github.com/go-sphere/protent/...` must never import `entgo.io/`, `modernc.org/`, or `github.com/go-sql-driver/`. This includes all `*_test.go` files in the root module (such as `atlas/atlas_test.go`, `json_test.go`, `driver_test.go`, `queryas_test.go`). Live multi-DB tests belong in `internal/integration/`.

### `ent/` Exposure Boundary

`ent/` is maintained by `scripts/sync-ent.sh` + `scripts/ent.patch`. Never edit files under `ent/` directly (`make check-ent` rejects hand edits).

- **Public supported `ent/` packages** (for user predicates, selectors, drivers, and JSON updates):
  - `github.com/go-sphere/protent/ent/dialect`
  - `github.com/go-sphere/protent/ent/dialect/sql`
  - `github.com/go-sphere/protent/ent/dialect/sql/sqljson`
- **Codegen/internal-facing `ent/` packages** (exported solely because `sync-ent.sh` mirrors `entgo.io/ent` and generated `db/migrate/schema.go` / `runtime` import them; do not import directly in application code):
  - `ent/dialect/entsql`, `ent/dialect/sql/schema`, `ent/dialect/sql/sqlgraph`, `ent/schema/...`, `ent/entql`

### Generated Code & `TestUpgrade` Immutability

- Never hand-edit generated files: `sphere/protent/*.pb.go`, `internal/integration/db/**`, `internal/integration/entdb/**`, `internal/integration/testdata/ent2protent/**`, `examples/shop/internal/db/**`. Change the proto/template/generator and run `make generate`, then inspect the diff.
- **`TestUpgrade` goldens are immutable history:** Never edit or regenerate existing files under `internal/integration/testdata/schema/<version>/`. Before tagging a new release, add its snapshot with `PROTENT_SAVE_SCHEMA=vX.Y.Z make test test-databases`.

## Compatibility Policy (`compat/`)

- `make api-compat` (`scripts/check-api-compat.sh`) compiles `internal/compatconsumer` and diffs the public Go API against the latest full release tag (skipping `v*-*` pre-releases) using `apidiff`. Before `v0.1.0` is tagged, it verifies `internal/compatconsumer` and checks that `apidiff` produces a non-empty snapshot.
- `compat/api-incompatibilities.txt` is the active allowlist of accepted signature breaks against the latest full release tag; stale entries fail the gate. Reset it in the first commit after each full release tag.
- `compat/behavior-changes.md` records runtime behavior changes whose signatures did not change, each naming the contract test (`Contract test:`) that pins it.
- `internal/compatconsumer` is a compile-only fixture exercising the primary public contracts of `protent`, `protent/atlas`, and public `ent/dialect` packages. Update it deliberately when public APIs change.

## Non-Goals (Settled Exclusions)

Do not implement these without explicit project direction:

- View migrations, SQL expression defaults, autoincrement start values, fulltext indexes, composite primary keys, standalone UUID type, or regex/range validation (`MinLen`, `Match` — use request validation such as `buf.validate`).
- `Mixin`, `Hook` / `Interceptor` / `Privacy` layers (runtime query/mutation interception or access-control layers; `WrapDriver` is driver-level only and `ObserveTx`/`OpInfoFromContext` are strictly read-only).
- `SaveX`-style panic methods, storing `Tx` or `Client` in `context.Context`, upsert returning rows or IDs, eliminating the second query in `UpdateOne.Save` via `RETURNING`, or `Set<Message>` automatically preserving nested JSON `sensitive` fields.
- Never run `git push`, `buf push`, `buf push proto`, or create/push/delete tags without explicit user confirmation.
