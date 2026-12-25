package service_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	_ "modernc.org/sqlite"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/auditlog"
	"github.com/go-sphere/protent/examples/shop/internal/db/sku"
	"github.com/go-sphere/protent/examples/shop/internal/service"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

var databases atomic.Int64

// open returns a client on an empty database: SQLite, or the server in
// PROTENT_TEST_MYSQL, such as "root:protent@tcp(127.0.0.1:3306)/".
func open(t *testing.T) *db.Client {
	t.Helper()
	driver, dsn := "sqlite", "file:"+t.TempDir()+"/shop.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	if server := os.Getenv("PROTENT_TEST_MYSQL"); server != "" {
		pool := must[*stdsql.DB](t)(stdsql.Open("mysql", server))
		name := fmt.Sprintf("protent_shop_%d_%d", os.Getpid(), databases.Add(1))
		must[stdsql.Result](t)(pool.Exec("CREATE DATABASE " + name + " CHARACTER SET utf8mb4"))
		t.Cleanup(func() {
			must[stdsql.Result](t)(pool.Exec("DROP DATABASE " + name))
			_ = pool.Close()
		})
		driver, dsn = "mysql", server+name+"?parseTime=true"
	}
	client := must[*db.Client](t)(service.Open(t.Context(), driver, dsn))
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[M proto.Message](t *testing.T, got, want []M) {
	t.Helper()
	if !slices.EqualFunc(got, want, func(a, b M) bool { return proto.Equal(a, b) }) {
		t.Errorf("got\n%v\nwant\n%v", got, want)
	}
}

// shop is a small shop with some history.
type shop struct {
	*service.Service
	db                   *db.Client
	ann, bob, cat        *shopdb.User
	annHome, bobHome     *shopdb.Address
	clothes, shirts      *shopdb.Category
	shirt, mug, orphan   *shopdb.Product // orphan has no category
	red, blue, cup, gift *shopdb.Sku
}

func newShop(t *testing.T) *shop {
	t.Helper()
	ctx := t.Context()
	client := open(t)
	s := &shop{Service: service.New(client), db: client}

	register := func(name string, inviter *shopdb.User) *shopdb.User {
		u := &shopdb.User{Email: name + "@example.com", Password: name + "-password", Role: shopdb.Role_ROLE_ADMIN}
		if inviter != nil {
			u.InviterId = &inviter.Id
		}
		return must[*shopdb.User](t)(s.Register(ctx, u))
	}
	s.ann = register("ann", nil)
	s.bob = register("bob", s.ann)
	s.cat = register("cat", s.bob)
	home := func(u *shopdb.User) *shopdb.Address {
		return must[*shopdb.Address](t)(client.Address.Create().SetUserId(u.Id).SetReceiver(u.Email).SetCity("Rome").SetLatitude(41.9).Save(ctx))
	}
	s.annHome, s.bobHome = home(s.ann), home(s.bob)

	s.clothes = must[*shopdb.Category](t)(client.Category.Create().SetName("Clothes").SetSlug("clothes").Save(ctx))
	s.shirts = must[*shopdb.Category](t)(client.Category.Create().SetName("Shirts").SetSlug("shirts").SetParentId(s.clothes.Id).Save(ctx))
	kitchen := must[*shopdb.Category](t)(client.Category.Create().SetName("Kitchen").SetSlug("kitchen").Save(ctx))

	save := func(p *shopdb.Product) *shopdb.Product {
		p.Status = shopdb.ProductStatus_PRODUCT_STATUS_ON_SALE
		return must[*shopdb.Product](t)(s.SaveProduct(ctx, p))
	}
	s.shirt = save(&shopdb.Product{
		CategoryId: s.shirts.Id, Title: "Linen shirt", Slug: "linen-shirt", Description: "Made in Italy",
		Images:     []string{"front.jpg", "back.jpg"},
		Attributes: map[string]string{"material": "linen", "fit": "slim"},
		Faqs:       []*shopdb.Faq{{Question: "Washable?", Answer: "Yes"}},
		Extra:      must[*structpb.Struct](t)(structpb.NewStruct(map[string]any{"erp": map[string]any{"id": 7.0}})),
		Tags:       []*shopdb.Tag{{Name: "new"}, {Name: "summer"}},
		Skus: []*shopdb.Sku{
			{Code: "shirt-red", Price: 5000, Cost: 2000, Specs: map[string]string{"color": "red"}},
			{Code: "shirt-blue", Price: 4500, Cost: 2000, Specs: map[string]string{"color": "blue"}},
		},
	})
	s.mug = save(&shopdb.Product{
		CategoryId: kitchen.Id, Title: "Mug", Slug: "mug", Attributes: map[string]string{"material": "clay"},
		Tags: []*shopdb.Tag{{Name: "new"}},
		Skus: []*shopdb.Sku{{Code: "mug", Price: 1000}},
	})
	s.orphan = save(&shopdb.Product{Title: "Gift card", Slug: "gift", Skus: []*shopdb.Sku{{Code: "gift", Price: 2000}}})
	s.blue, s.red = s.shirt.Skus[0], s.shirt.Skus[1] // sorted by price
	s.cup, s.gift = s.mug.Skus[0], s.orphan.Skus[0]
	check(t, s.ImportStock(ctx, map[string]int32{"shirt-red": 10, "shirt-blue": 10, "mug": 10, "gift": 10}))
	return s
}

type line = shopv1.PlaceOrderRequest_Line

func (s *shop) order(t *testing.T, a *shopdb.Address, lines ...*line) *shopdb.Order {
	t.Helper()
	return must[*shopdb.Order](t)(s.PlaceOrder(t.Context(), &shopv1.PlaceOrderRequest{UserId: a.UserId, AddressId: a.Id, Lines: lines}))
}

func (s *shop) paid(t *testing.T, a *shopdb.Address, lines ...*line) *shopdb.Order {
	t.Helper()
	o := s.order(t, a, lines...)
	check(t, s.Pay(t.Context(), o.OrderNo, &shopdb.Payment{
		Provider: shopdb.PaymentProvider_PAYMENT_PROVIDER_CARD, TradeNo: o.OrderNo, Amount: o.TotalAmount, Payload: []byte("secret"),
		Events: []*shopdb.PaymentEvent{{Name: "captured", At: timestamppb.New(time.Unix(1, 0))}},
	}))
	return o
}

func (s *shop) stock(t *testing.T, v *shopdb.Sku) int64 {
	t.Helper()
	return must[*shopdb.Sku](t)(s.db.Sku.Get(t.Context(), v.Id)).Stock
}

func TestAccount(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()

	if s.ann.Role != shopdb.Role_ROLE_CUSTOMER || s.ann.Nickname != "guest" || s.ann.Status != shopdb.UserStatus_USER_STATUS_ACTIVE {
		t.Errorf("defaults: %v", s.ann)
	}
	if _, err := s.Register(ctx, &shopdb.User{Email: s.ann.Email, Password: "x"}); !errors.Is(err, service.ErrEmailTaken) {
		t.Errorf("err = %v", err)
	}
	if _, err := s.Register(ctx, &shopdb.User{Password: "x"}); !protent.IsValidationError(err) {
		t.Errorf("no email: %v", err)
	}

	if _, err := s.Login(ctx, s.ann.Email, "wrong", "t", 0); !errors.Is(err, service.ErrLogin) {
		t.Errorf("err = %v", err)
	}
	login := must[*shopdb.Session](t)(s.Login(ctx, s.ann.Email, "ann-password", "token", 1<<31))
	if len(login.Id) != 26 || login.ClientIpv4 != 1<<31 {
		t.Errorf("session: %v", login)
	}
	if u := must[*shopdb.User](t)(s.Authenticate(ctx, "token")); u.Id != s.ann.Id || u.LastLoginAt == nil {
		t.Errorf("user: %v", u)
	}
	check(t, s.Block(ctx, s.bob.Id, s.ann.Id))
	if _, err := s.Authenticate(ctx, "token"); !protent.IsNotFound(err) {
		t.Errorf("a blocked user is let in: %v", err)
	}
	entry := must[*shopdb.AuditLog](t)(s.db.AuditLog.Query().Where(auditlog.ActorIdEQ(s.bob.Id)).Only(ctx))
	if entry.Action != "user.block" || entry.Detail.Fields["sessions"].GetNumberValue() != 1 {
		t.Errorf("audit: %v", entry)
	}

	profile := &shopdb.User_Profile{RealName: "Bob", IdCard: "123", Birthday: timestamppb.New(time.Unix(86400, 0)), Interests: []string{"tea"}}
	u := must[*shopdb.User](t)(s.UpdateUser(ctx, &shopv1.UpdateUserRequest{
		User:       &shopdb.User{Id: s.bob.Id, Nickname: "Bobby", Phone: new("+39"), Profile: profile},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"phone", "profile"}},
	}))
	if u.Nickname != "guest" || u.GetPhone() != "+39" || !proto.Equal(u.Profile, profile) || u.Email != s.bob.Email {
		t.Errorf("updated: %v", u)
	}
	if clean := protent.RedactDeep(u).(*shopdb.User); clean.Password != "" || clean.Profile.IdCard != "" || clean.Profile.RealName != "Bob" {
		t.Errorf("redacted: %v", clean)
	}
	_, err := s.UpdateUser(ctx, &shopv1.UpdateUserRequest{User: u, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"nope"}}})
	if !protent.IsValidationError(err) {
		t.Errorf("unknown path: %v", err)
	}

	second := must[*shopdb.Address](t)(s.db.Address.Create().SetUserId(s.ann.Id).SetReceiver("Ann").Save(ctx))
	check(t, s.SetDefaultAddress(ctx, s.ann.Id, second.Id))
	if u := must[*shopdb.User](t)(s.UserWithAddresses(ctx, s.ann.Id)); len(u.Addresses) != 2 || u.Addresses[0].Id != second.Id {
		t.Errorf("addresses: %v", u.Addresses)
	}
	if err := s.SetDefaultAddress(ctx, s.bob.Id, second.Id); !protent.IsNotFound(err) {
		t.Errorf("address of another user: %v", err)
	}

	names := func(depth int) string {
		var out []string
		for _, u := range must[[]*shopdb.User](t)(s.Invited(ctx, s.ann.Id, depth)) {
			out = append(out, u.Email)
		}
		return strings.Join(out, " ")
	}
	if one, two := names(1), names(9); one != "bob@example.com" || two != "bob@example.com cat@example.com" {
		t.Errorf("invited: %q, %q", one, two)
	}
}

func TestSaveProduct(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	p := s.shirt
	if p.MinPrice != 4500 || p.Category.GetSlug() != "shirts" || len(p.Tags) != 2 || p.Tags[1].Name != "summer" || p.Rating != nil {
		t.Errorf("created: %v", p)
	}
	stored := must[*shopdb.Product](t)(s.db.Product.Get(ctx, p.Id))
	if stored.MinPrice != 4500 || !proto.Equal(stored.Extra, p.Extra) || stored.Faqs[0].Answer != "Yes" || stored.Skus != nil {
		t.Errorf("stored: %v", stored)
	}

	// A form comes back: one price is new, one SKU is added, and one tag is gone.
	form := proto.CloneOf(p)
	form.Title = "Shirt"
	form.MinPrice = 1
	form.Tags = []*shopdb.Tag{{Name: "summer"}, {Name: "sale"}}
	form.Skus = []*shopdb.Sku{
		{Code: "shirt-blue", Price: 4000},
		{Code: "shirt-green", Price: 6000, Specs: map[string]string{"color": "green"}},
	}
	p = must[*shopdb.Product](t)(s.SaveProduct(ctx, form))
	var got []string
	for _, v := range p.Skus {
		got = append(got, fmt.Sprint(v.Code, v.Price, v.Stock, v.Version, v.Specs["color"]))
	}
	want := []string{"shirt-blue4000 10 2blue", "shirt-red5000 10 1red", "shirt-green6000 0 1green"}
	if !slices.Equal(got, want) || p.Title != "Shirt" || p.MinPrice != 4000 || len(p.Tags) != 2 {
		t.Errorf("skus %q, want %q\n%v", got, want, p)
	}

	// Two people edit the same SKU.
	v := p.Skus[0]
	edited := proto.CloneOf(v)
	edited.Price, edited.Weight, edited.Stock = 3000, 0.25, 999
	saved := must[*shopdb.Sku](t)(s.EditSku(ctx, edited))
	if saved.Price != 3000 || saved.Weight != 0.25 || saved.Stock != 10 || saved.Version != v.Version+1 {
		t.Errorf("edited: %v", saved)
	}
	if _, err := s.EditSku(ctx, v); !errors.Is(err, service.ErrChangedElsewhere) {
		t.Errorf("err = %v", err)
	}
	if n := must[int](t)(s.RaisePrices(ctx, s.shirts.Id, 100)); n != 3 || must[*shopdb.Sku](t)(s.db.Sku.Get(ctx, v.Id)).Price != 3100 {
		t.Errorf("raised %d prices", n)
	}
	if err := s.ImportStock(ctx, map[string]int32{"mug": 5, "nope": 1}); !errors.Is(err, service.ErrUnknownSku) || s.stock(t, s.cup) != 10 {
		t.Errorf("err = %v", err)
	}
}

func TestListProducts(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	s.order(t, s.annHome, &line{SkuId: s.cup.Id, Quantity: 10}) // no mugs left
	tags := s.shirt.Tags
	for _, tt := range []struct {
		name string
		req  *shopv1.ListProductsRequest
		want string
	}{
		{"all", &shopv1.ListProductsRequest{}, "linen-shirt mug gift"},
		{"sort", &shopv1.ListProductsRequest{OrderBy: "min_price"}, "mug gift linen-shirt"},
		{"sort by two columns", &shopv1.ListProductsRequest{OrderBy: "status,-title"}, "mug linen-shirt gift"},
		{"category with those below", &shopv1.ListProductsRequest{CategoryId: s.clothes.Id}, "linen-shirt"},
		{"title", &shopv1.ListProductsRequest{Keyword: "LINEN"}, "linen-shirt"},
		{"name of the category", &shopv1.ListProductsRequest{Keyword: "kitch"}, "mug"},
		{"tag", &shopv1.ListProductsRequest{Keyword: "New"}, "linen-shirt mug"},
		{"all tags", &shopv1.ListProductsRequest{TagIds: []uint32{tags[0].Id, tags[1].Id}}, "linen-shirt"},
		{"price", &shopv1.ListProductsRequest{MinPrice: new(int64(1500)), MaxPrice: new(int64(4600))}, "linen-shirt gift"},
		{"stock", &shopv1.ListProductsRequest{InStock: true}, "linen-shirt gift"},
		{"price and stock of one SKU", &shopv1.ListProductsRequest{MaxPrice: new(int64(1500)), InStock: true}, ""},
		{"attributes", &shopv1.ListProductsRequest{Attributes: map[string]string{"material": "linen", "fit": "slim"}}, "linen-shirt"},
		{"page", &shopv1.ListProductsRequest{PageSize: 2, Page: 2}, "gift"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := must[*shopv1.ListProductsResponse](t)(s.ListProducts(ctx, tt.req))
			var slugs []string
			for _, p := range res.Products {
				slugs = append(slugs, p.Slug)
				if len(p.Skus) == 0 || p.CategoryId != p.Category.GetId() {
					t.Errorf("not loaded: %v", p)
				}
			}
			if got := strings.Join(slugs, " "); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if tt.name == "page" && res.Total != 3 {
				t.Errorf("total = %d", res.Total)
			}
		})
	}
	if _, err := s.ListProducts(ctx, &shopv1.ListProductsRequest{OrderBy: "SLEEP(9)"}); !protent.IsValidationError(err) {
		t.Errorf("err = %v", err)
	}
	check(t, s.DeleteProduct(ctx, s.ann.Id, s.mug.Id))
	if res := must[*shopv1.ListProductsResponse](t)(s.ListProducts(ctx, &shopv1.ListProductsRequest{})); res.Total != 2 {
		t.Errorf("total = %d", res.Total)
	}
	if err := s.DeleteProduct(ctx, s.ann.Id, s.mug.Id); !protent.IsNotFound(err) {
		t.Errorf("deleted twice: %v", err)
	}
}

func TestOrder(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	now := time.Now()
	check(t, s.db.Coupon.Create().
		SetCode("TEN").SetKind(shopdb.CouponKind_COUPON_KIND_PERCENT).SetValue(10).SetMinAmount(5000).SetQuota(1).
		SetStartsAt(timestamppb.New(now.Add(-time.Hour))).SetEndsAt(timestamppb.New(now.Add(time.Hour))).
		Exec(ctx))
	check(t, s.ClaimCoupon(ctx, s.ann.Id, "TEN"))
	if err := s.ClaimCoupon(ctx, s.bob.Id, "TEN"); !errors.Is(err, service.ErrCouponInvalid) {
		t.Errorf("the quota is 1: %v", err)
	}

	place := func(coupon string, lines ...*line) (*shopdb.Order, error) {
		return s.PlaceOrder(ctx, &shopv1.PlaceOrderRequest{UserId: s.ann.Id, AddressId: s.annHome.Id, CouponCode: coupon, Lines: lines})
	}
	// The same SKU twice is one item.
	o := must[*shopdb.Order](t)(place("TEN", &line{SkuId: s.cup.Id, Quantity: 1}, &line{SkuId: s.red.Id, Quantity: 1}, &line{SkuId: s.cup.Id, Quantity: 1}))
	if o.GoodsAmount != 7000 || o.Discount != 700 || o.TotalAmount != 6300 || len(o.Items) != 2 || !proto.Equal(o.ShipTo, s.annHome) {
		t.Errorf("order: %v", o)
	}
	if red, cup := s.stock(t, s.red), s.stock(t, s.cup); red != 9 || cup != 8 {
		t.Errorf("stock: %d, %d", red, cup)
	}
	if _, err := place("TEN", &line{SkuId: s.red.Id, Quantity: 2}); !errors.Is(err, service.ErrCouponInvalid) {
		t.Errorf("used coupon: %v", err)
	}
	// The first SKU is available. It must be back in stock after the failure.
	if _, err := place("", &line{SkuId: s.red.Id, Quantity: 1}, &line{SkuId: s.gift.Id, Quantity: 11}); !errors.Is(err, service.ErrOutOfStock) || s.stock(t, s.red) != 9 {
		t.Errorf("err = %v, stock %d", err, s.stock(t, s.red))
	}
	if _, err := place("", &line{SkuId: 1, Quantity: 1}); !errors.Is(err, service.ErrNotOnSale) {
		t.Errorf("err = %v", err)
	}

	// Cancelling returns the goods and the coupon.
	check(t, s.Cancel(ctx, o.Id))
	if s.stock(t, s.cup) != 10 {
		t.Errorf("stock: %d", s.stock(t, s.cup))
	}
	if err := s.Cancel(ctx, o.Id); !protent.IsNotFound(err) {
		t.Errorf("cancelled twice: %v", err)
	}
	o = must[*shopdb.Order](t)(place("TEN", &line{SkuId: s.red.Id, Quantity: 1}))

	pay := &shopdb.Payment{Provider: shopdb.PaymentProvider_PAYMENT_PROVIDER_WECHAT, TradeNo: "T1", Amount: o.TotalAmount, Payload: []byte("<xml/>")}
	wrong := proto.CloneOf(pay)
	wrong.Amount = 1
	if err := s.Pay(ctx, o.OrderNo, wrong); !errors.Is(err, service.ErrOrderNotPending) {
		t.Errorf("wrong amount: %v", err)
	}
	check(t, s.Pay(ctx, o.OrderNo, pay))
	check(t, s.Pay(ctx, o.OrderNo, pay)) // the provider repeats it

	detail := must[*shopv1.OrderDetail](t)(s.OrderDetail(ctx, o.OrderNo))
	if detail.Order.Status != shopdb.OrderStatus_ORDER_STATUS_PAID || detail.Order.PaidAt == nil || len(detail.Payments) != 1 || string(detail.Payments[0].Payload) != "<xml/>" {
		t.Errorf("detail: %v", detail)
	}
	clean := protent.RedactDeep(detail).(*shopv1.OrderDetail)
	if clean.User.Password != "" || clean.Payments[0].Payload != nil || clean.Order.OrderNo != o.OrderNo || detail.User.Password == "" {
		t.Errorf("redacted: %v", clean)
	}

	// The paid order stays, the two others are too old.
	s.order(t, s.bobHome, &line{SkuId: s.cup.Id, Quantity: 3})
	s.order(t, s.bobHome, &line{SkuId: s.cup.Id, Quantity: 4})
	if n := must[int](t)(s.CancelExpired(ctx, now.Add(-time.Hour), 10)); n != 0 {
		t.Errorf("cancelled %d", n)
	}
	if n := must[int](t)(s.CancelExpired(ctx, time.Now().Add(time.Hour), 10)); n != 2 || s.stock(t, s.cup) != 10 {
		t.Errorf("cancelled %d, stock %d", n, s.stock(t, s.cup))
	}
	counts := must[map[shopdb.OrderStatus]int](t)(s.OrdersByStatus(ctx, s.ann.Id))
	if len(counts) != 2 || counts[shopdb.OrderStatus_ORDER_STATUS_PAID] != 1 || counts[shopdb.OrderStatus_ORDER_STATUS_CANCELLED] != 1 {
		t.Errorf("counts: %v", counts)
	}
	equal(t, must[[]*shopv1.StockDifference](t)(s.StockDifferences(ctx)), nil)

	saved := must[*shopdb.Review](t)(s.AddReview(ctx, &shopdb.Review{OrderItemId: detail.Order.Items[0].Id, ProductId: s.shirt.Id, UserId: s.ann.Id, Score: 4, Votes: map[int64]bool{s.bob.Id: true}}))
	must[*shopdb.Review](t)(s.AddReview(ctx, &shopdb.Review{OrderItemId: saved.OrderItemId + 1000, ProductId: s.shirt.Id, UserId: s.bob.Id, Score: 5}))
	if p := must[*shopdb.Product](t)(s.db.Product.Get(ctx, s.shirt.Id)); p.GetRating() != 4.5 || p.ReviewCount != 2 {
		t.Errorf("rating %v of %d", p.GetRating(), p.ReviewCount)
	}
	if _, err := s.AddReview(ctx, saved); !protent.IsConstraintError(err) {
		t.Errorf("reviewed twice: %v", err)
	}
}

// TestConcurrentOrders: twenty customers want the ten mugs.
func TestConcurrentOrders(t *testing.T) {
	s := newShop(t)
	var sold atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, err := s.PlaceOrder(context.WithoutCancel(t.Context()), &shopv1.PlaceOrderRequest{
				UserId: s.ann.Id, AddressId: s.annHome.Id, Lines: []*line{{SkuId: s.cup.Id, Quantity: 1}},
			})
			switch {
			case err == nil:
				sold.Add(1)
			case !errors.Is(err, service.ErrOutOfStock):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if left := s.stock(t, s.cup); sold.Load() != 10 || left != 0 {
		t.Errorf("sold %d, left %d", sold.Load(), left)
	}
	equal(t, must[[]*shopv1.StockDifference](t)(s.StockDifferences(t.Context())), nil)
}

func TestReports(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	start := time.Now().Add(-time.Minute)
	first := s.paid(t, s.annHome, &line{SkuId: s.red.Id, Quantity: 1}, &line{SkuId: s.blue.Id, Quantity: 1}, &line{SkuId: s.cup.Id, Quantity: 2}) // 11500
	second := s.paid(t, s.annHome, &line{SkuId: s.cup.Id, Quantity: 1}, &line{SkuId: s.red.Id, Quantity: 1})                                      // 6000
	third := s.paid(t, s.bobHome, &line{SkuId: s.cup.Id, Quantity: 1})                                                                            // 1000
	s.order(t, s.bobHome, &line{SkuId: s.gift.Id, Quantity: 1})                                                                                   // not paid

	equal(t, must[[]*shopv1.CategorySales](t)(s.SalesByCategory(ctx, start, time.Now().Add(time.Minute))), []*shopv1.CategorySales{
		{CategoryId: s.shirts.Id, CategoryName: "Shirts", Orders: 2, Quantity: 3, Amount: 14500},
		{CategoryId: s.mug.CategoryId, CategoryName: "Kitchen", Orders: 3, Quantity: 4, Amount: 4000},
	})
	if rows := must[[]*shopv1.CategorySales](t)(s.SalesByCategory(ctx, start, start)); rows == nil || len(rows) != 0 {
		t.Errorf("no sales: %v", rows)
	}

	ranks := must[[]*shopv1.CustomerRank](t)(s.TopCustomers(ctx, 0, 10))
	paidAt := func(o *shopdb.Order) *timestamppb.Timestamp {
		return must[*shopdb.Order](t)(s.db.Order.Get(ctx, o.Id)).PaidAt
	}
	active := shopdb.UserStatus_USER_STATUS_ACTIVE
	equal(t, ranks, []*shopv1.CustomerRank{
		{UserId: s.ann.Id, Email: s.ann.Email, Status: active, Orders: 2, Amount: 17500, Rank: 1, LastPaidAt: paidAt(second)},
		{UserId: s.bob.Id, Email: s.bob.Email, Status: active, Orders: 1, Amount: 1000, Rank: 2, LastPaidAt: paidAt(third)},
		{UserId: s.cat.Id, Email: s.cat.Email, Status: active, Rank: 3},
	})
	if rows := must[[]*shopv1.CustomerRank](t)(s.TopCustomers(ctx, 2, 10)); len(rows) != 1 {
		t.Errorf("with two orders: %v", rows)
	}

	equal(t, must[[]*shopv1.ProductPair](t)(s.BoughtTogether(ctx, 2, 10)), []*shopv1.ProductPair{
		{ProductId: s.shirt.Id, Title: "Linen shirt", OtherId: s.mug.Id, OtherTitle: "Mug", Orders: 2},
	})
	slugs := func(products []*shopdb.Product) string {
		var out []string
		for _, p := range products {
			out = append(out, p.Slug)
		}
		return strings.Join(out, " ")
	}
	if got := slugs(must[[]*shopdb.Product](t)(s.NeverSold(ctx))); got != "gift" {
		t.Errorf("never sold: %q", got)
	}
	if got := slugs(must[[]*shopdb.Product](t)(s.BestSellers(ctx, 2))); got != "mug linen-shirt" {
		t.Errorf("best sellers: %q", got)
	}

	var latest []int64
	for _, o := range must[[]*shopdb.Order](t)(s.LatestOrders(ctx, []int64{s.ann.Id, s.bob.Id, s.cat.Id}, 1)) {
		latest = append(latest, o.UserId, o.Id)
	}
	if len(latest) != 4 || latest[0] != s.ann.Id || latest[1] != second.Id || latest[2] != s.bob.Id || latest[3] == third.Id {
		t.Errorf("latest: %v, first is %d", latest, first.Id)
	}

	today := time.Now().UTC()
	check(t, s.RefreshDay(ctx, today))
	check(t, s.RefreshDay(ctx, today))
	check(t, s.db.DailySales.Create().SetDay("2020-01-01").SetProductId(s.mug.Id).SetQuantity(1).SetAmount(500).Exec(ctx))
	equal(t, must[[]*shopv1.DayTrend](t)(s.Trend(ctx, "2020-01-01", "2999-12-31")), []*shopv1.DayTrend{
		{Day: "2020-01-01", Amount: 500, RunningTotal: 500},
		{Day: today.Format(time.DateOnly), Amount: 18500, RunningTotal: 19000},
	})

	equal(t, must[[]*shopv1.StockDifference](t)(s.StockDifferences(ctx)), nil)
	check(t, s.db.Sku.UpdateOneID(s.cup.Id).AddStock(5).Exec(ctx)) // without a log
	equal(t, must[[]*shopv1.StockDifference](t)(s.StockDifferences(ctx)), []*shopv1.StockDifference{
		{SkuId: s.cup.Id, Code: "mug", Stock: 11, Logged: 6},
	})
}

// TestQueryAsTables reads tables with QueryAs. It must give the same messages
// as the client, whatever the types of the columns.
func TestQueryAsTables(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	s.paid(t, s.annHome, &line{SkuId: s.red.Id, Quantity: 1})
	check(t, s.db.Setting.Create().SetId("logo").SetValue([]byte{0, 255}).Exec(ctx))

	all := func(table string) sql.Querier { return sql.Select("*").From(sql.Table(table)).OrderBy("id") }
	equal(t, must[[]*shopdb.User](t)(protent.QueryAs[shopdb.User](ctx, s.db, all("users"))), must[[]*shopdb.User](t)(s.db.User.Query().All(ctx)))
	equal(t, must[[]*shopdb.Product](t)(protent.QueryAs[shopdb.Product](ctx, s.db, all("products"))), must[[]*shopdb.Product](t)(s.db.Product.Query().All(ctx)))
	equal(t, must[[]*shopdb.Sku](t)(protent.QueryAs[shopdb.Sku](ctx, s.db, all("skus"))), must[[]*shopdb.Sku](t)(s.db.Sku.Query().Order(sku.ById()).All(ctx)))
	equal(t, must[[]*shopdb.Order](t)(protent.QueryAs[shopdb.Order](ctx, s.db, all("orders"))), must[[]*shopdb.Order](t)(s.db.Order.Query().All(ctx)))
	equal(t, must[[]*shopdb.Payment](t)(protent.QueryAs[shopdb.Payment](ctx, s.db, all("payments"))), must[[]*shopdb.Payment](t)(s.db.Payment.Query().All(ctx)))
	equal(t, must[[]*shopdb.Setting](t)(protent.QueryAs[shopdb.Setting](ctx, s.db, all("settings"))), must[[]*shopdb.Setting](t)(s.db.Setting.Query().All(ctx)))
}

// TestOptionsAreUsed keeps the example complete: its tables use every option.
func TestOptionsAreUsed(t *testing.T) {
	unused := make(map[protoreflect.FullName]bool)
	for _, m := range []proto.Message{&protentpb.Table{}, &protentpb.Index{}, &protentpb.Column{}} {
		fields := m.ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			unused[fields.Get(i).FullName()] = true
		}
	}
	var use func(m protoreflect.Message)
	use = func(m protoreflect.Message) {
		m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			delete(unused, fd.FullName())
			if fd.IsList() && fd.Message() != nil {
				for i := range v.List().Len() {
					use(v.List().Get(i).Message())
				}
			}
			return true
		})
	}
	for _, file := range []protoreflect.FileDescriptor{
		shopdb.File_shopdb_account_proto, shopdb.File_shopdb_catalog_proto, shopdb.File_shopdb_order_proto, shopdb.File_shopdb_system_proto,
	} {
		for i := range file.Messages().Len() {
			m := file.Messages().Get(i)
			use(proto.GetExtension(m.Options(), protentpb.E_Table).(*protentpb.Table).ProtoReflect())
			for j := range m.Fields().Len() {
				use(proto.GetExtension(m.Fields().Get(j).Options(), protentpb.E_Column).(*protentpb.Column).ProtoReflect())
			}
		}
	}
	for name := range unused {
		t.Errorf("no table uses the option %s", name)
	}
}
