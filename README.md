# orm

An ORM whose schema is proto3. A table is a message with `sphere.orm` options,
and queries return the message `protoc-gen-go` generates, so there is no second
model and no conversion code.

SQL is built and run by the `dialect` packages of
[ent](https://github.com/ent/ent). The API is close to ent's, and predicates
written for its `sql.Selector` work unchanged.

> **Status:** the options and the runtime work. The generator,
> `protoc-gen-sphere-orm`, is not written yet: `internal/example/db` is a
> hand-written model of its output. Nothing is released.

```proto
message Admin {
  option (sphere.orm.table) = {};

  int64 id = 1;
  string username = 2 [(sphere.orm.column) = {unique: true, required: true}];
  string password = 3 [(sphere.orm.column) = {sensitive: true, required: true}];
  repeated string roles = 4;
  int64 created_at = 5 [(sphere.orm.column) = {auto_time: AUTO_TIME_CREATE}];
}
```

```go
client := db.NewClient(drv) // a dialect.Driver of ent
err := client.Migrate(ctx)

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

## Databases

MySQL 8, MariaDB and SQLite.

- MySQL and MariaDB: a table with a `Timestamp` field needs `parseTime=true` in
  the DSN, and `loc` must stay UTC.
- SQLite: `Migrate` needs foreign keys to be on, with `_pragma=foreign_keys(1)`
  for `modernc.org/sqlite`. Changing a column rebuilds the table, so make a
  backup before an upgrade.

## Differences from ent

- Names follow `protoc-gen-go`: `FieldUid` and `.Id`, not `FieldUID` and `.ID`.
- There are no edges. `references` generates predicates such as `HasUidWith`, but
  no foreign key and no index.
- `Limit(0)` and `Or()` match no rows. In ent they match all.
- `Count` ignores `Limit` and `Offset`, so it gives the total of a page.
- `UpdateNewValues` changes only the columns that were set on the builder.
- Sensitive columns are read like the others. Clear them with the generated
  `Redact`, or with `orm.RedactDeep` where responses leave the service.

## Layout

| Path | Content |
|---|---|
| `proto/sphere/orm` | The options |
| `sphere/orm` | Their Go code, package `ormpb` |
| `.` | The runtime |
| `internal/example` | Example tables, their client, and the contract tests |

## Development

```sh
make check           # dependencies, lint, and the tests on SQLite
make test-databases  # the contract tests on MySQL 8.4, MySQL 8.0 and MariaDB; needs Docker
make generate        # Go code of the protos; publishes nothing
```

To run the contract tests on a server of your own, set
`ORM_TEST_MYSQL='user:password@tcp(host:3306)/'`. Every test creates and drops
its own database.
