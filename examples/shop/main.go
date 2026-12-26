// Command shop fills a database with a small shop, places some orders and
// prints the reports. The code worth reading is in internal/service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	_ "modernc.org/sqlite"

	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/service"
)

func main() {
	driver := flag.String("driver", "sqlite", "sqlite or mysql")
	dsn := flag.String("dsn", "", "an empty database; the default is a temporary SQLite file")
	debug := flag.Bool("debug", false, "print every statement")
	flag.Parse()
	if err := run(context.Background(), *driver, *dsn, *debug); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, driver, dsn string, debug bool) error {
	if dsn == "" {
		if driver != "sqlite" {
			return fmt.Errorf("-dsn is required for %s", driver)
		}
		dir, err := os.MkdirTemp("", "protent-shop")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		dsn = "file:" + filepath.Join(dir, "shop.db") + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"
	}
	client, err := service.Open(ctx, driver, dsn)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	if debug {
		client = client.Debug()
	}
	shop := service.New(client)
	if err := fill(ctx, client, shop); err != nil {
		return err
	}
	return report(ctx, shop)
}

func fill(ctx context.Context, client *db.Client, shop *service.Service) error {
	var skus []*shopdb.Sku
	delivered := make(map[string]int32)
	for _, category := range []string{"Shirts", "Shoes", "Mugs"} {
		c, err := client.Category.Create().SetName(category).SetSlug(category).Save(ctx)
		if err != nil {
			return err
		}
		for n := range 4 {
			slug := fmt.Sprintf("%s-%d", category, n)
			p, err := shop.SaveProduct(ctx, &shopdb.Product{
				CategoryId: c.Id, Title: slug, Slug: slug, Status: shopdb.ProductStatus_PRODUCT_STATUS_ON_SALE,
				Skus: []*shopdb.Sku{
					{Code: slug + "-S", Price: 1000 + rand.Int64N(5000), Specs: map[string]string{"size": "S"}},
					{Code: slug + "-L", Price: 1000 + rand.Int64N(5000), Specs: map[string]string{"size": "L"}},
				},
			})
			if err != nil {
				return err
			}
			for _, v := range p.Skus {
				delivered[v.Code] = 30
			}
			skus = append(skus, p.Skus...)
		}
	}
	if err := shop.ImportStock(ctx, delivered); err != nil {
		return err
	}
	for n := range 10 {
		u, err := shop.Register(ctx, &shopdb.User{Email: fmt.Sprintf("user%d@example.com", n), Password: "secret"})
		if err != nil {
			return err
		}
		home, err := client.Address.Create().SetUserId(u.Id).SetReceiver(u.Email).SetCity("Rome").Save(ctx)
		if err != nil {
			return err
		}
		for range rand.IntN(12) {
			req := &shopv1.PlaceOrderRequest{UserId: u.Id, AddressId: home.Id}
			for range 1 + rand.IntN(3) {
				req.Lines = append(req.Lines, &shopv1.PlaceOrderRequest_Line{SkuId: skus[rand.IntN(len(skus))].Id, Quantity: 1 + rand.Uint32N(3)})
			}
			o, err := shop.PlaceOrder(ctx, req)
			if errors.Is(err, service.ErrOutOfStock) || err == nil && rand.IntN(5) == 0 {
				continue // sold out, or never paid
			}
			if err != nil {
				return err
			}
			err = shop.Pay(ctx, o.OrderNo, &shopdb.Payment{Provider: shopdb.PaymentProvider_PAYMENT_PROVIDER_CARD, TradeNo: o.OrderNo, Amount: o.TotalAmount})
			if err != nil {
				return err
			}
		}
	}
	return shop.RefreshDay(ctx, time.Now())
}

func report(ctx context.Context, shop *service.Service) error {
	categories, err := shop.SalesByCategory(ctx, time.Now().Add(-24*time.Hour), time.Now())
	if err != nil {
		return err
	}
	show("Sales by category", categories)
	customers, err := shop.TopCustomers(ctx, 1, 5)
	if err != nil {
		return err
	}
	show("Best customers", customers)
	pairs, err := shop.BoughtTogether(ctx, 2, 5)
	if err != nil {
		return err
	}
	show("Often bought together", pairs)
	trend, err := shop.Trend(ctx, "2000-01-01", "2999-12-31")
	if err != nil {
		return err
	}
	show("Sales by day", trend)
	differences, err := shop.StockDifferences(ctx)
	if err != nil {
		return err
	}
	show("Stock that does not match its log", differences)
	return nil
}

func show[M proto.Message](title string, rows []M) {
	fmt.Printf("\n%s: %d\n", title, len(rows))
	for _, row := range rows {
		fmt.Println(" ", protojson.MarshalOptions{UseProtoNames: true}.Format(row))
	}
}
