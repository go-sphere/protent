package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/user"
	"github.com/go-sphere/protent/examples/shop/internal/dbtest"
	"github.com/go-sphere/protent/examples/shop/internal/server"
	"github.com/go-sphere/protent/examples/shop/internal/service"
	"github.com/go-sphere/protent/examples/shop/internal/sqltrace"
	"github.com/go-sphere/protent/examples/shop/internal/worker"
)

type api struct {
	*testing.T
	db   *db.Client
	shop *service.Service
	url  string
	log  *bytes.Buffer // of the last request
}

func start(t *testing.T) *api {
	a := &api{T: t, log: new(bytes.Buffer)}
	log := slog.New(slog.NewJSONHandler(a.log, nil))
	a.db = dbtest.Open(t, sqltrace.Interceptor(log, 1<<62))
	a.shop = service.New(a.db)
	srv := httptest.NewServer(server.New(a.shop, log, "secret"))
	t.Cleanup(srv.Close)
	a.url = srv.URL
	return a
}

// call sends a request and fails unless the status is the wanted one. It returns the
// body, which it also reads into res if that is not nil.
func (a *api) call(token, method, path string, req proto.Message, status int, res proto.Message) string {
	a.Helper()
	var body []byte
	if req != nil {
		body = must[[]byte](a)(protojson.Marshal(req))
	}
	r := must[*http.Request](a)(http.NewRequestWithContext(a.Context(), method, a.url+path, bytes.NewReader(body)))
	if token == "secret" {
		r.Header.Set("X-Payment-Secret", token)
	} else if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	a.log.Reset()
	got := must[*http.Response](a)(http.DefaultClient.Do(r))
	defer func() { _ = got.Body.Close() }()
	text := must[[]byte](a)(io.ReadAll(got.Body))
	if got.StatusCode != status {
		a.Fatalf("%s %s: status %d, want %d: %s", method, path, got.StatusCode, status, text)
	}
	if res != nil {
		if err := protojson.Unmarshal(text, res); err != nil {
			a.Fatalf("%s %s: %v: %s", method, path, err, text)
		}
	}
	return string(text)
}

func must[T any](t testing.TB) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func (a *api) login(name string, role shopdb.Role) string {
	a.Helper()
	a.call("", "POST", "/v1/register", &shopdb.User{Email: name + "@example.com", Password: name, Role: shopdb.Role_ROLE_ADMIN}, 200, nil)
	if role != shopdb.Role_ROLE_CUSTOMER {
		if err := a.db.User.Update().Where(user.EmailEQ(name + "@example.com")).SetRole(role).Exec(a.Context()); err != nil {
			a.Fatal(err)
		}
	}
	res := new(shopv1.LoginResponse)
	a.call("", "POST", "/v1/login", &shopv1.LoginRequest{Email: name + "@example.com", Password: name}, 200, res)
	return res.Token
}

func (a *api) addProduct(staff, slug string) *shopdb.Product {
	a.Helper()
	p := new(shopdb.Product)
	a.call(staff, "PUT", "/v1/admin/products", &shopdb.Product{
		Title: slug, Slug: slug, Status: shopdb.ProductStatus_PRODUCT_STATUS_ON_SALE,
		Tags: []*shopdb.Tag{{Name: "new"}},
		Skus: []*shopdb.Sku{{Code: slug + "-1", Price: 1000, Cost: 400}, {Code: slug + "-2", Price: 2000, Cost: 700}},
	}, 200, p)
	if err := a.shop.ImportStock(a.Context(), map[string]int32{slug + "-1": 10, slug + "-2": 10}); err != nil {
		a.Fatal(err)
	}
	return p
}

// TestPurchase goes from the account to the refund, as a browser would.
func TestPurchase(t *testing.T) {
	a := start(t)
	staff, ann, bob := a.login("staff", shopdb.Role_ROLE_STAFF), a.login("ann", shopdb.Role_ROLE_CUSTOMER), a.login("bob", shopdb.Role_ROLE_CUSTOMER)
	p := a.addProduct(staff, "mug")

	home := new(shopdb.Address)
	a.call(ann, "POST", "/v1/addresses", &shopdb.Address{Receiver: "Ann", City: "Rome"}, 200, home)
	cart := new(shopv1.Cart)
	a.call(ann, "PUT", "/v1/cart", &shopv1.SetCartItemRequest{SkuId: p.Skus[0].Id, Quantity: 3}, 200, cart)
	if cart.Amount != 3000 {
		t.Errorf("cart: %v", cart)
	}
	o := new(shopdb.Order)
	a.call(ann, "POST", "/v1/orders", &shopv1.PlaceOrderRequest{AddressId: home.Id, IdempotencyKey: "1"}, 200, o)
	again := new(shopdb.Order)
	a.call(ann, "POST", "/v1/orders", &shopv1.PlaceOrderRequest{AddressId: home.Id, IdempotencyKey: "1"}, 200, again)
	if again.OrderNo != o.OrderNo {
		t.Errorf("a repeated request placed another order")
	}

	path := "/v1/orders/" + o.OrderNo
	notice := &shopv1.PaymentNotice{OrderNo: o.OrderNo, Payment: &shopdb.Payment{Provider: shopdb.PaymentProvider_PAYMENT_PROVIDER_CARD, TradeNo: "t", Amount: o.TotalAmount, Payload: []byte("card number")}}
	a.call(ann, "POST", "/v1/payments", notice, 403, nil)
	a.call("secret", "POST", "/v1/payments", notice, 204, nil)
	a.call("secret", "POST", "/v1/payments", notice, 204, nil)
	a.call(ann, "POST", path+"/cancel", nil, 409, nil)

	parcel := &shopv1.ShipRequest{Carrier: "DHL", TrackingNo: "7"}
	a.call(ann, "POST", "/v1/admin/orders/"+o.OrderNo+"/ship", parcel, 403, nil)
	a.call(staff, "POST", "/v1/admin/orders/"+o.OrderNo+"/ship", parcel, 200, nil)
	a.call(bob, "POST", path+"/confirm", nil, 404, nil)
	a.call(ann, "POST", path+"/confirm", nil, 204, nil)

	r := new(shopdb.Refund)
	a.call(ann, "POST", path+"/refunds", &shopv1.RefundRequest{Lines: []*shopv1.RefundRequest_Line{{OrderItemId: o.Items[0].Id, Quantity: 1}}}, 200, r)
	a.call(staff, "POST", fmt.Sprintf("/v1/admin/refunds/%d/approve", r.Id), nil, 204, nil)

	detail := new(shopv1.OrderDetail)
	text := a.call(ann, "GET", path, nil, 200, detail)
	if detail.Order.Status != shopdb.OrderStatus_ORDER_STATUS_COMPLETED || detail.Order.RefundedAmount != 1000 || detail.User.Balance != 1000 || len(detail.Refunds) != 1 {
		t.Errorf("detail: %v", detail)
	}
	if detail.User.Password != "" || detail.Payments[0].Payload != nil || strings.Contains(text, "password") {
		t.Errorf("a secret left the server: %s", text)
	}
	a.call(bob, "GET", path, nil, 404, nil)
	sales := new(shopv1.SalesReport)
	a.call(staff, "GET", "/v1/admin/sales", nil, 200, sales)
	if len(sales.Categories) != 1 || sales.Categories[0].Amount != 2000 {
		t.Errorf("sales: %v", sales)
	}

	if err := worker.Deliver(t.Context(), a.shop); err != nil {
		t.Fatal(err)
	}
	inbox := new(shopv1.Notifications)
	a.call(ann, "GET", "/v1/notifications", nil, 200, inbox)
	if len(inbox.Notifications) != 4 || inbox.Notifications[0].Text != "You got 10.00 back for order "+o.OrderNo {
		t.Errorf("notifications: %v", inbox)
	}
	a.call(ann, "POST", "/v1/notifications/read", &shopv1.MarkReadRequest{Ids: []int64{inbox.Notifications[0].Id}}, 204, nil)
	a.call(ann, "GET", "/v1/notifications", nil, 200, inbox)
	if len(inbox.Notifications) != 3 {
		t.Errorf("notifications: %v", inbox)
	}
}

func TestErrors(t *testing.T) {
	a := start(t)
	ann := a.login("ann", shopdb.Role_ROLE_CUSTOMER)
	a.call("", "GET", "/v1/cart", nil, 401, nil)
	a.call("wrong", "GET", "/v1/cart", nil, 401, nil)
	a.call("", "POST", "/v1/login", &shopv1.LoginRequest{Email: "ann@example.com", Password: "x"}, 401, nil)
	a.call("", "POST", "/v1/register", &shopdb.User{Email: "ann@example.com", Password: "x"}, 409, nil)
	a.call("", "POST", "/v1/register", &shopdb.User{Email: strings.Repeat("a", 200), Password: "x"}, 400, nil)
	a.call("", "POST", "/v1/register", &shopv1.LoginResponse{Token: "?"}, 400, nil)
	a.call("", "GET", "/v1/products?page=x", nil, 400, nil)
	a.call("", "GET", "/v1/products?order_by=password", nil, 400, nil)
	a.call(ann, "GET", "/v1/orders?page_token=x", nil, 400, nil)
	a.call(ann, "GET", "/v1/orders?status=x", nil, 400, nil)
	a.call(ann, "GET", "/v1/orders/1", nil, 404, nil)
	a.call(ann, "POST", "/v1/orders", &shopv1.PlaceOrderRequest{AddressId: 1}, 400, nil)
	a.call(ann, "PUT", "/v1/cart", &shopv1.SetCartItemRequest{SkuId: 1, Quantity: 1}, 400, nil)

	if _, err := a.db.ExecContext(t.Context(), "DROP TABLE cart_items"); err != nil {
		t.Fatal(err)
	}
	if text := a.call(ann, "GET", "/v1/cart", nil, 500, nil); strings.Contains(text, "cart_items") {
		t.Errorf("the error shows the database: %s", text)
	}
	if !strings.Contains(a.log.String(), "cart_items") {
		t.Errorf("the error is not in the log: %s", a.log)
	}
}

// TestStatements: a longer page takes no more statements.
func TestStatements(t *testing.T) {
	a := start(t)
	staff := a.login("staff", shopdb.Role_ROLE_STAFF)
	home := new(shopdb.Address)
	a.call(staff, "POST", "/v1/addresses", &shopdb.Address{Receiver: "Ann"}, 200, home)
	statements := func(path string) float64 {
		t.Helper()
		a.call(staff, "GET", path, nil, 200, nil)
		var entry struct{ Statements float64 }
		if err := json.Unmarshal(a.log.Bytes(), &entry); err != nil || entry.Statements == 0 {
			t.Fatalf("%s: %v: %s", path, err, a.log)
		}
		return entry.Statements
	}
	grow := func(n int) {
		for i := range n {
			p := a.addProduct(staff, fmt.Sprintf("p%d-%d", n, i))
			a.call(staff, "POST", "/v1/orders", &shopv1.PlaceOrderRequest{AddressId: home.Id, Lines: []*shopv1.PlaceOrderRequest_Line{{SkuId: p.Skus[0].Id, Quantity: 1}}}, 200, nil)
			a.call(staff, "PUT", "/v1/cart", &shopv1.SetCartItemRequest{SkuId: p.Skus[1].Id, Quantity: 1}, 200, nil)
		}
	}
	paths := []string{"/v1/products", "/v1/orders", "/v1/cart"}
	before := make(map[string]float64)
	grow(1)
	for _, path := range paths {
		before[path] = statements(path)
	}
	grow(9)
	for _, path := range paths {
		if n := statements(path); n != before[path] {
			t.Errorf("%s: %v statements for ten rows, %v for one", path, n, before[path])
		}
	}
}
