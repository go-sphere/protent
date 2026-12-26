# shop

An online shop: 25 tables, an HTTP API, jobs in the background, and reports with joins.
It is laid out as a project of its own would be, with a `replace` that points to this
checkout.

```sh
go run .                       # fills a temporary SQLite database and prints reports
go run . -debug                # also prints the SQL
go run . serve                 # the API on 127.0.0.1:8080, on a temporary database
go test ./...
buf generate                   # after a change in proto/
```

With a database that stays, the schema is a step of its own, as in a deployment. `serve`
refuses to start if it is missing:

```sh
DB='-driver mysql -dsn user:password@tcp(host:3306)/shop?parseTime=true'
go run . $DB -dry-run migrate  # prints the statements, for a review
go run . $DB migrate
SHOP_PAYMENT_SECRET=... go run . $DB serve
```

PostgreSQL has `DB='-driver pgx -dsn postgres://user:password@host:5432/shop'`.

| Path | Content |
|---|---|
| `proto/shopdb` | The tables. They use every option of `sphere.protent` |
| `proto/shop/v1` | Requests, responses, events and the rows of the reports |
| `api`, `internal/db` | Generated from them |
| `internal/id` | The functions that `default_func` names |
| `internal/service` | The logic. It has no model besides the messages |
| `internal/server` | The HTTP API: login, roles, errors, and no secrets in a response |
| `internal/worker` | The jobs |
| `internal/sqltrace` | Counts the statements of a request and logs slow ones |

## Where to find what

| Topic | Code |
|---|---|
| Fields of a table that are filled from other tables (`ignore`), with one query for each table | `loadProducts` |
| JSON columns: `map`, `repeated`, a message, `Struct`, a copy of another table | `Product`, `Order.ship_to` |
| A partial update from a `FieldMask`, with a list of what users may change | `UpdateUser` |
| Clearing sensitive fields, also inside of JSON | `TestAccount`, `TestOrder` |
| Keeping a sensitive field inside of JSON when a cleared message comes back | `UpdateUser` |
| Columns that accept NULL (`optional`): unique, a value apart from zero, a reference | `User.phone`, `Product.rating`, `UserCoupon.order_id` |
| Finding rows with NULL (`OrderIdIsNil`) and setting it again (`ClearOrderId`) | `PlaceOrder`, `Cancel` |
| Search with optional conditions, relations and a sort order from the request | `ListProducts` |
| Sorting and filtering by a name from the request, safely | `orderBy`, `hasAttribute` |
| Relations of many rows with one query: `LoadCategoryId` and `LoadSkuByProductId`, and `LoadProductTagByProductId` with `LoadTagId` for many-to-many | `loadProducts` |
| Many-to-many, and an upsert of several rows | `tagIDs`, `saveTags`, `saveSkus` |
| Proto comments in the database (`comments=true`) | `buf.gen.yaml` |
| A column that is computed from another table | `updateMinPrice`, with `Modify` |
| A value that every concurrent write must count | `AddReview`, `TestConcurrentReviews` |
| Rows that are locked in the same order everywhere | `lockProducts`, `inLockOrder`, `TestConcurrentEdits`, `TestConcurrentImports` |
| Stock without overselling | `PlaceOrder`, `TestConcurrentOrders` |
| A transaction that runs again after a deadlock | `PlaceOrder` |
| A notification that arrives twice | `Pay` |
| A request that is sent twice, also at the same time | `PlaceOrder` with an idempotency key, `TestIdempotencyKey` |
| Optimistic lock | `EditSku` |
| An upsert that adds to a value | `AddToCart` |
| A status that only moves forward, and changes of one row that wait for each other | `moveOrder`, `RequestRefund`, `ReviewRefund` |
| Events that are written with the change and delivered later (outbox), and a column with `Any` | `publish`, `ClaimEvents`, `FinishEvent`, `worker.Deliver` |
| Pages that start after the last row of the one before | `ListOrders` |
| Deleting many rows a few at a time | `Purge` |
| A guard against a query in a loop | `sqltrace`, `TestStatements` |
| Indexes with a descending column (`desc`) and with the start of a text (`prefix`) | `Product` |
| An index on some of the rows (`where`) | `Order` |
| A unique column without regard to case (`collation`, on MySQL and MariaDB only) | `User.email` |
| A value that changes with every update (`update_func`) | `Product.revision` |
| Conditions the database keeps, whatever the services do (`checks`) | `Sku` |
| Foreign keys, one of each kind | `Session`, `Order.user_id`, `AuditLog` |
| Tree with a recursive query | `Invited`, `categoryTree` |
| Groups without a join | `OrdersByStatus` |
| Join of four tables with groups | `SalesByCategory` |
| Left join, `HAVING` and `RANK()` | `TopCustomers` |
| A table joined with itself | `BoughtTogether` |
| Rows without a match | `NeverSold` |
| Join with a subquery | `BestSellers`, `StockDifferences` |
| `ROW_NUMBER()`: the latest rows of each group | `LatestOrders` |
| Hand-written SQL that runs on every database, here with a running total | `Trend` |

## Worth knowing

- Give every table of a hand-built join a name with `As`. Without one, `Join`
  picks `t1`, `t2`, and columns named before that point to a table that is not in
  the query.
- Predicates such as `order.StatusIn(...)` are functions of a `*sql.Selector`.
  They also work in a hand-built query, on its first table.
- In a left join, conditions on the right table belong into `OnP`. In `Where` they
  drop the rows without a match.
- SQLite has one writer. With `_txlock=immediate` a transaction waits for its turn
  at the start; without it, one that reads first can fail with `SQLITE_BUSY`.
