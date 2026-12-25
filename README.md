# protent

*proto + ent*: an ORM whose schema is proto3. A table is a message with
`sphere.protent` options, and queries return the message `protoc-gen-go`
generates, so there is no second model and no conversion code.

SQL is built and run by the `dialect` packages of
[ent](https://github.com/ent/ent). This module has a copy of them in `ent/`, so
it does not depend on ent. The API is close to ent's, and predicates written for
its `sql.Selector` work once `entgo.io/ent` in their imports is changed to
`github.com/go-sphere/protent/ent`.

> **Status:** the options, the generator and the runtime work. Nothing is
> released, and the options are not on buf.build yet.

```proto
message Admin {
  option (sphere.protent.table) = {};

  int64 id = 1;
  string username = 2 [(sphere.protent.column) = {unique: true, required: true}];
  string password = 3 [(sphere.protent.column) = {sensitive: true, required: true}];
  repeated string roles = 4;
  int64 created_at = 5 [(sphere.protent.column) = {auto_time: AUTO_TIME_CREATE}];
}
```

```go
drv, err := sql.Open(dialect.MySQL, dsn) // github.com/go-sphere/protent/ent/dialect/sql
client := db.NewClient(drv)
err = client.Migrate(ctx)

a, err := client.Admin.Create().SetAdmin(req.Admin).Save(ctx) // *dbpb.Admin

admins, err := client.Admin.Query().
	Where(admin.UsernameContainsFold("bob")).
	Order(admin.ById(sql.OrderDesc())).
	Limit(20).
	All(ctx)

err = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
	return tx.Admin.UpdateOneID(id).SetPassword(hash).Exec(ctx)
})

admins, err = client.Admin.Raw(ctx, "SELECT * FROM admins WHERE id % 2 = ?", 0)
```

For joins and reports, `QueryAs` reads the result into any message, a table or
not. The query is built or written by hand:

```go
rows, err := protent.QueryAs[shopv1.CategorySales](ctx, client, sql.Expr(`
	SELECT c.name AS category_name, SUM(i.price * i.quantity) AS amount
	FROM order_items i
	JOIN products p ON p.id = i.product_id
	JOIN categories c ON c.id = p.category_id
	GROUP BY c.name`))
```

[examples/shop](examples/shop) is a project with 17 tables, which shows every
option, common services, and reports with joins.

## Generating the client

```yaml
# buf.gen.yaml
version: v2
plugins:
  - local: protoc-gen-go
    out: api
    opt: paths=source_relative
  - local: protoc-gen-protent
    out: internal/pkg/database/db
    strategy: all
    opt:
      - import_path=example.com/app/internal/pkg/database/db
      - func.snowflake=example.com/app/internal/id;Next
```

- `strategy: all` is required: one client holds the tables of every file.
  Without it, buf warns about a `duplicate generated file name`, and the client
  lacks the tables of all directories but one and does not compile.
- `import_path` is the import path of the `out` directory.
- `func.<name>=import/path;Ident` registers a function for `default_func`. It
  takes no arguments and returns the Go type of the field.

An invalid table fails the generation. The errors name the file, the line and
the field, and all of them are reported at once.

After a table or a proto file is removed, delete the old files of the generated
package, or set `clean: true` if nothing else is in the output directories.

## Databases

MySQL 8, MariaDB and SQLite. The module contains no database driver: import the
one you use, such as `github.com/go-sql-driver/mysql` or `modernc.org/sqlite`.

- MySQL and MariaDB: a table with a `Timestamp` field needs `parseTime=true` in
  the DSN, and `loc` must stay UTC.
- SQLite: `Migrate` needs foreign keys to be on, with `_pragma=foreign_keys(1)`
  for `modernc.org/sqlite`. Changing a column rebuilds the table, so make a
  backup before an upgrade.
- SQLite has no integers from 2^63 on: writing such a `uint64` fails.

`Migrate` also takes over a database that ent created. Rows keep their values,
with these changes:

- NULL in a column that is not `optional` in proto becomes the default, usually
  the zero value.
- Foreign keys are dropped. Their indexes stay.
- On MySQL and MariaDB, an `ENUM` column becomes `varchar(255)` and a
  `timestamp` column becomes `datetime(6)`.

## Transactions

`WithTx` commits when the function returns nil, and rolls back when it returns an
error or panics. `BeginTx` leaves both to the caller.

```go
err = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
	if err := tx.Admin.DeleteOneID(id).Exec(ctx); err != nil {
		return err
	}
	tx.OnCommit(func() { cache.Delete(id) })
	return nil
}, protent.Retry(3))
```

- `protent.Isolation(level)` and `protent.ReadOnly()` set how it starts. SQLite
  does not reject writes in a read-only transaction.
- `protent.Retry(n)` runs the function again, up to n times, after a deadlock, a
  lock wait timeout, a changed snapshot on MariaDB, or a busy SQLite database. It
  is off by default, because everything in the function is repeated.
- `OnCommit` runs a function once the changes are kept, `OnRollback` once they are
  dropped. A function that takes a client can call them without knowing whether
  there is a transaction: without one, `OnCommit` runs at once and `OnRollback`
  never.
- After a deadlock, MySQL and MariaDB have rolled back the whole transaction, and
  would run the next statements outside of it. Here those statements and the
  commit fail, even if the function ignores the error.
- Transactions do not nest: starting one on `tx` returns `protent.ErrTxStarted`.
  Pass `tx` on instead.

## Differences from ent

- Names follow `protoc-gen-go`: `FieldUid` and `.Id`, not `FieldUID` and `.ID`.
- There are no edges. `references` generates predicates such as `HasUidWith`, but
  no foreign key and no index.
- `Limit(0)` and `Or()` match no rows. In ent they match all.
- `Count` ignores `Limit` and `Offset`, so it gives the total of a page.
- `UpdateNewValues` changes only the columns that were set on the builder. This
  also holds for each row of `CreateBulk(...).OnConflictColumns(...)`.
- An upsert does not return the row or its ID. Query it by the unique column.
- `Asc`, `Desc` and the aggregates are in package `protent`, not in the generated
  one: `protent.Desc(admin.FieldCreatedAt)`. As in ent, a column the table does
  not have is an error, so `Asc` and `Desc` can take a name from a request.
  `sql.OrderByField` does not check it.
- There are no hooks and no privacy layer. `protent.WrapDriver` runs code around
  every statement. Rules for values, other than `required` and `size`, belong in
  the validation of the request, such as `buf.validate`.
- There are no methods that panic (`SaveX`), and no `Tx` or client in a context.
- `OnCommit` and `OnRollback` take a `func()` that runs afterwards. They cannot
  stop the commit, as the hooks of ent can. `Retry`, and the failure of a
  transaction that continues after a deadlock, are not in ent.
- Sensitive columns are read like the others. Clear them with the generated
  `Redact`, or with `protent.RedactDeep` where responses leave the service.

## Layout

| Path | Content |
|---|---|
| `proto/sphere/protent` | The options |
| `sphere/protent` | Their Go code, package `protentpb` |
| `cmd/protoc-gen-protent`, `internal/plugin` | The generator |
| `.` | What services use next to the generated client: options, aggregates, sorting by name, `QueryAs`, errors, transactions, `Migrate`, `RedactDeep` |
| `runtime` | The builders behind the generated client. Only generated code should call its functions |
| `ent` | The `dialect` packages of ent, copied by `scripts/sync-ent.sh`; do not edit |
| `internal/example` | Example tables, the client generated from them, and the contract tests. A module of its own, because it needs database drivers and ent |
| `examples/shop` | An example project, also a module of its own |

## Development

```sh
make check           # dependencies, lint, and the tests on SQLite
make test-databases  # the tests of the examples on MySQL 8.4, MySQL 8.0 and MariaDB; needs Docker
make generate        # Go code of the protos and the examples; publishes nothing
make sync-ent ENT_VERSION=latest  # move ent/ to another version of ent
```

The tests of the generator compare its output with `internal/example/db`, and
need `buf`. After a change to the generator, run `make generate` and review the
diff there.

`go test ./...` in the root reports a failed build in `ent/dialect/sql/schema`:
the code of ent does not pass `go vet`, which `go test` runs. `make test` leaves
`ent/` out. After `make sync-ent`, run `make check` and `make test-databases`.
`make check` also fails if `ent/` was edited by hand.

To run the tests of the examples on a server of your own, set
`PROTENT_TEST_MYSQL='user:password@tcp(host:3306)/'`. Every test creates and drops
its own database.
