// Package service holds the business logic of the shop. It works on the proto
// messages of the tables: there is no other model.
package service

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/examples/shop/internal/db"
)

// The errors an API would translate to a status code.
var (
	ErrAccountExists    = errors.New("an account has this email or phone number")
	ErrNoPassword       = errors.New("the password is empty")
	ErrLogin            = errors.New("wrong email or password")
	ErrNotEditable      = errors.New("the field cannot be changed")
	ErrAttribute        = errors.New("the name of an attribute has a quote or a backslash")
	ErrUnknownSku       = errors.New("no SKU has this code")
	ErrSkuTaken         = errors.New("another product has a SKU with this code")
	ErrNoLines          = errors.New("the order is empty, or a line of it is")
	ErrNotOnSale        = errors.New("a product is not on sale")
	ErrOutOfStock       = errors.New("not enough stock")
	ErrCouponInvalid    = errors.New("the coupon cannot be used")
	ErrOrderNotPending  = errors.New("the order is not pending")
	ErrOrderStatus      = errors.New("the order does not have the status for this")
	ErrRefund           = errors.New("the items cannot be refunded, or the refund was reviewed already")
	ErrKeyReused        = errors.New("the idempotency key belongs to another request")
	ErrPageToken        = errors.New("the page token is not valid")
	ErrScore            = errors.New("the score is not from 1 to 5")
	ErrNotBought        = errors.New("the user did not buy this item")
	ErrChangedElsewhere = errors.New("the row was changed in the meantime")
)

// Service is the shop. It is safe for concurrent use.
type Service struct {
	db *db.Client
}

// New returns a shop on the given client.
func New(client *db.Client) *Service { return &Service{db: client} }

// Connect returns a client of the database. The driver is "sqlite", "mysql", or "pgx"
// for PostgreSQL, and must be imported by the caller. Every statement passes through
// the interceptors.
func Connect(driver, dsn string, interceptors ...protent.Interceptor) (*db.Client, error) {
	name, ok := map[string]string{"sqlite": dialect.SQLite, "mysql": dialect.MySQL, "pgx": dialect.Postgres}[driver]
	if !ok {
		return nil, fmt.Errorf("unknown driver %q", driver)
	}
	pool, err := stdsql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	var drv dialect.Driver = sql.OpenDB(name, pool)
	for _, fn := range interceptors {
		drv = protent.WrapDriver(drv, fn)
	}
	return db.NewClient(drv), nil
}

// Open is Connect, and brings the tables up to date.
func Open(ctx context.Context, driver, dsn string, interceptors ...protent.Interceptor) (*db.Client, error) {
	client, err := Connect(driver, dsn, interceptors...)
	if err != nil {
		return nil, err
	}
	if err := client.Migrate(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate: %w", err), client.Close())
	}
	return client, nil
}

// audit records what an actor did, in the transaction of the change.
func audit(ctx context.Context, tx *db.Client, actor *int64, action string, detail map[string]any) error {
	fields, err := structpb.NewStruct(detail)
	if err != nil {
		return err
	}
	create := tx.AuditLog.Create().SetAction(action).SetDetail(fields)
	if actor != nil {
		create.SetActorId(*actor)
	}
	return create.Exec(ctx)
}
