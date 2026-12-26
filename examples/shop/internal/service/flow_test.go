package service_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/go-sphere/protent"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/event"
	"github.com/go-sphere/protent/examples/shop/internal/db/notification"
	"github.com/go-sphere/protent/examples/shop/internal/db/order"
	"github.com/go-sphere/protent/examples/shop/internal/service"
)

// together runs fn n times at once.
func together(n int, fn func()) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(fn)
	}
	wg.Wait()
}

func TestCart(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	check(t, s.AddToCart(ctx, s.ann.Id, s.cup.Id, 1))
	check(t, s.AddToCart(ctx, s.ann.Id, s.cup.Id, 2))
	check(t, s.SetCartItem(ctx, s.ann.Id, s.red.Id, 5))
	check(t, s.SetCartItem(ctx, s.ann.Id, s.red.Id, 1))
	check(t, s.SetCartItem(ctx, s.ann.Id, s.blue.Id, 1))
	check(t, s.SetCartItem(ctx, s.ann.Id, s.blue.Id, 0))
	check(t, s.AddToCart(ctx, s.ann.Id, s.gift.Id, 11)) // 1 more than there are
	check(t, s.AddToCart(ctx, s.bob.Id, s.cup.Id, 1))
	if err := s.AddToCart(ctx, s.ann.Id, 1, 1); !errors.Is(err, service.ErrUnknownSku) {
		t.Errorf("unknown SKU: %v", err)
	}
	cart := must[*shopv1.Cart](t)(s.Cart(ctx, s.ann.Id))
	if len(cart.Items) != 3 || cart.Amount != 3*1000+5000 {
		t.Fatalf("cart: %v", cart)
	}
	if cup, gift := cart.Items[0], cart.Items[2]; cup.Quantity != 3 || !cup.Available || cup.Product.Title != "Mug" || gift.Available {
		t.Errorf("cart: %v", cart)
	}

	fromCart := &shopv1.PlaceOrderRequest{UserId: s.ann.Id, AddressId: s.annHome.Id}
	if _, err := s.PlaceOrder(ctx, fromCart); !errors.Is(err, service.ErrOutOfStock) {
		t.Errorf("an item is not available: %v", err)
	}
	if cart := must[*shopv1.Cart](t)(s.Cart(ctx, s.ann.Id)); len(cart.Items) != 3 {
		t.Errorf("the failed order emptied the cart: %v", cart)
	}
	check(t, s.SetCartItem(ctx, s.ann.Id, s.gift.Id, 0))
	// Two clicks at once are one order.
	var placed atomic.Int64
	together(5, func() {
		switch _, err := s.PlaceOrder(context.WithoutCancel(ctx), fromCart); {
		case err == nil:
			placed.Add(1)
		case !errors.Is(err, service.ErrNoLines) && !errors.Is(err, service.ErrChangedElsewhere):
			t.Error(err)
		}
	})
	if placed.Load() != 1 || s.stock(t, s.cup) != 7 {
		t.Errorf("%d orders, stock %d", placed.Load(), s.stock(t, s.cup))
	}
	if cart := must[*shopv1.Cart](t)(s.Cart(ctx, s.bob.Id)); len(cart.Items) != 1 {
		t.Errorf("the cart of another user: %v", cart)
	}
}

func TestIdempotencyKey(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	req := &shopv1.PlaceOrderRequest{UserId: s.ann.Id, AddressId: s.annHome.Id, IdempotencyKey: "k1", Lines: []*line{{SkuId: s.cup.Id, Quantity: 10}}}
	var mu sync.Mutex
	numbers := make(map[string]int)
	together(8, func() { // the first one takes all there is
		o, err := s.PlaceOrder(context.WithoutCancel(ctx), req)
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		numbers[o.OrderNo]++
		if len(o.Items) != 1 {
			t.Errorf("order: %v", o)
		}
	})
	if len(numbers) != 1 || s.stock(t, s.cup) != 0 {
		t.Errorf("orders %v, stock %d", numbers, s.stock(t, s.cup))
	}
	other := proto.CloneOf(req)
	other.Lines[0].Quantity = 1
	if _, err := s.PlaceOrder(ctx, other); !errors.Is(err, service.ErrKeyReused) {
		t.Errorf("the key with another request: %v", err)
	}
	// A failed request does not use up the key.
	other.IdempotencyKey = "k2"
	if _, err := s.PlaceOrder(ctx, other); !errors.Is(err, service.ErrOutOfStock) {
		t.Errorf("sold out: %v", err)
	}
	check(t, s.ImportStock(ctx, map[string]int32{"mug": 1}))
	if _, err := s.PlaceOrder(ctx, other); err != nil {
		t.Error(err)
	}
	// An order of the cart: the repetition finds it empty.
	check(t, s.AddToCart(ctx, s.bob.Id, s.red.Id, 1))
	cart := &shopv1.PlaceOrderRequest{UserId: s.bob.Id, AddressId: s.bobHome.Id, IdempotencyKey: "k1"}
	first := must[*shopdb.Order](t)(s.PlaceOrder(ctx, cart))
	if second := must[*shopdb.Order](t)(s.PlaceOrder(ctx, cart)); !proto.Equal(first, second) {
		t.Errorf("got\n%v\nwant\n%v", second, first)
	}
}

func TestFulfilment(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	now := time.Now()
	check(t, s.db.Coupon.Create().
		SetCode("TEN").SetKind(shopdb.CouponKind_COUPON_KIND_PERCENT).SetValue(10).SetQuota(1).
		SetStartsAt(timestamppb.New(now.Add(-time.Hour))).SetEndsAt(timestamppb.New(now.Add(time.Hour))).
		Exec(ctx))
	check(t, s.ClaimCoupon(ctx, s.ann.Id, "TEN"))
	o := must[*shopdb.Order](t)(s.PlaceOrder(ctx, &shopv1.PlaceOrderRequest{
		UserId: s.ann.Id, AddressId: s.annHome.Id, CouponCode: "TEN",
		Lines: []*line{{SkuId: s.cup.Id, Quantity: 2}, {SkuId: s.red.Id, Quantity: 1}},
	})) // 7000 less 700
	items := make(map[int64]*shopdb.OrderItem)
	for _, item := range o.Items {
		items[item.SkuId] = item
	}
	parcel := &shopv1.ShipRequest{OrderNo: o.OrderNo, Carrier: "DHL", TrackingNo: "1"}
	refund := func(userID int64, lines ...*shopv1.RefundRequest_Line) (*shopdb.Refund, error) {
		return s.RequestRefund(ctx, &shopv1.RefundRequest{UserId: userID, OrderNo: o.OrderNo, Reason: "too small", Lines: lines})
	}
	cups := func(n uint32) *shopv1.RefundRequest_Line {
		return &shopv1.RefundRequest_Line{OrderItemId: items[s.cup.Id].Id, Quantity: n}
	}
	if _, err := s.Ship(ctx, s.cat.Id, parcel); !errors.Is(err, service.ErrOrderStatus) {
		t.Errorf("shipped before it was paid: %v", err)
	}
	if _, err := refund(s.ann.Id, cups(1)); !errors.Is(err, service.ErrOrderStatus) {
		t.Errorf("refund before it was paid: %v", err)
	}
	check(t, s.Pay(ctx, o.OrderNo, &shopdb.Payment{Provider: shopdb.PaymentProvider_PAYMENT_PROVIDER_CARD, TradeNo: "1", Amount: 6300}))

	if _, err := refund(s.bob.Id, cups(1)); !protent.IsNotFound(err) {
		t.Errorf("the order of another user: %v", err)
	}
	for name, lines := range map[string][]*shopv1.RefundRequest_Line{
		"more than bought":       {cups(2), cups(1)},
		"an item of another one": {cups(1), {OrderItemId: -1, Quantity: 1}},
	} {
		if _, err := refund(s.ann.Id, lines...); !errors.Is(err, service.ErrRefund) {
			t.Errorf("%s: %v", name, err)
		}
	}
	r := must[*shopdb.Refund](t)(refund(s.ann.Id, cups(1)))
	if r.Amount != 900 || len(r.Items) != 1 || r.Status != shopdb.RefundStatus_REFUND_STATUS_REQUESTED {
		t.Errorf("refund: %v", r)
	}
	if _, err := refund(s.ann.Id, cups(1)); !errors.Is(err, service.ErrOrderStatus) {
		t.Errorf("a second open refund: %v", err)
	}
	if _, err := s.Ship(ctx, s.cat.Id, parcel); !errors.Is(err, service.ErrOrderStatus) {
		t.Errorf("shipped with an open refund: %v", err)
	}

	// Several people click at once, and the money goes out once.
	var approved atomic.Int64
	together(5, func() {
		switch err := s.ReviewRefund(context.WithoutCancel(ctx), s.cat.Id, r.Id, true); {
		case err == nil:
			approved.Add(1)
		case !errors.Is(err, service.ErrRefund):
			t.Error(err)
		}
	})
	balance := func() int64 { return must[*shopdb.User](t)(s.db.User.Get(ctx, s.ann.Id)).Balance }
	if approved.Load() != 1 || balance() != 900 || s.stock(t, s.cup) != 9 {
		t.Errorf("approved %d times, balance %d, stock %d", approved.Load(), balance(), s.stock(t, s.cup))
	}

	must[*shopdb.Shipment](t)(s.Ship(ctx, s.cat.Id, parcel))
	r = must[*shopdb.Refund](t)(refund(s.ann.Id, cups(1)))
	check(t, s.ReviewRefund(ctx, s.cat.Id, r.Id, false))
	r = must[*shopdb.Refund](t)(refund(s.ann.Id, cups(1), &shopv1.RefundRequest_Line{OrderItemId: items[s.red.Id].Id, Quantity: 1}))
	check(t, s.ReviewRefund(ctx, s.cat.Id, r.Id, true))
	detail := must[*shopv1.OrderDetail](t)(s.OrderDetail(ctx, o.OrderNo))
	if detail.Order.Status != shopdb.OrderStatus_ORDER_STATUS_REFUNDED || detail.Order.RefundedAmount != 6300 || balance() != 6300 {
		t.Errorf("order %v, balance %d", detail.Order, balance())
	}
	if len(detail.Refunds) != 3 || len(detail.Refunds[2].Items) != 2 || detail.Shipment.GetTrackingNo() != "1" || detail.Refunds[1].Status != shopdb.RefundStatus_REFUND_STATUS_REJECTED {
		t.Errorf("detail: %v", detail)
	}
	if s.stock(t, s.cup) != 9 || s.stock(t, s.red) != 9 {
		t.Error("goods that were shipped are back in stock")
	}
	equal(t, must[[]*shopv1.StockDifference](t)(s.StockDifferences(ctx)), nil)
	for _, c := range must[[]*shopv1.CategorySales](t)(s.SalesByCategory(ctx, now.Add(-time.Hour), now.Add(time.Hour))) {
		if c.Amount != 0 || c.Quantity != 0 {
			t.Errorf("sales after the refund: %v", c)
		}
	}
}

func TestCompleteShipped(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	var numbers []string
	for i := range 3 {
		o := s.paid(t, s.annHome, &line{SkuId: s.cup.Id, Quantity: 1})
		numbers = append(numbers, o.OrderNo)
		must[*shopdb.Shipment](t)(s.Ship(ctx, s.cat.Id, &shopv1.ShipRequest{OrderNo: o.OrderNo, Carrier: "DHL", TrackingNo: string(rune('a' + i))}))
	}
	if err := s.ConfirmDelivery(ctx, s.bob.Id, numbers[0]); !protent.IsNotFound(err) {
		t.Errorf("confirmed by another user: %v", err)
	}
	check(t, s.ConfirmDelivery(ctx, s.ann.Id, numbers[0]))
	if err := s.ConfirmDelivery(ctx, s.ann.Id, numbers[0]); !errors.Is(err, service.ErrOrderStatus) {
		t.Errorf("confirmed twice: %v", err)
	}
	if n := must[int](t)(s.CompleteShipped(ctx, time.Now().Add(-time.Hour), 10)); n != 0 {
		t.Errorf("completed %d", n)
	}
	if n := must[int](t)(s.CompleteShipped(ctx, time.Now().Add(time.Hour), 10)); n != 2 {
		t.Errorf("completed %d", n)
	}
	if n := must[int](t)(s.db.Order.Query().Where(order.StatusEQ(shopdb.OrderStatus_ORDER_STATUS_COMPLETED), order.ClosedAtNotNil()).Count(ctx)); n != 3 {
		t.Errorf("%d orders are complete", n)
	}
}

func TestListOrders(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	var want []int64
	for range 7 {
		want = append(want, s.order(t, s.annHome, &line{SkuId: s.cup.Id, Quantity: 1}).Id)
	}
	s.order(t, s.bobHome, &line{SkuId: s.cup.Id, Quantity: 1})
	// Equal times are common in milliseconds.
	check(t, s.db.Order.Update().SetCreatedAt(5).Where(order.IdIn(want[2:5]...)).Exec(ctx))
	want = slices.Concat([]int64{want[6], want[5], want[1], want[0]}, []int64{want[4], want[3], want[2]})
	var got []int64
	req := &shopv1.ListOrdersRequest{UserId: s.ann.Id, PageSize: 2}
	for pages := 0; ; pages++ {
		res := must[*shopv1.ListOrdersResponse](t)(s.ListOrders(ctx, req))
		for _, o := range res.Orders {
			got = append(got, o.Id)
			if len(o.Items) != 1 || o.Items[0].OrderId != o.Id {
				t.Errorf("items of %d: %v", o.Id, o.Items)
			}
		}
		if res.NextPageToken == "" {
			break
		}
		if req.PageToken = res.NextPageToken; pages > 5 {
			t.Fatal("no end")
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("orders %v, want %v", got, want)
	}
	if _, err := s.ListOrders(ctx, &shopv1.ListOrdersRequest{UserId: s.ann.Id, PageToken: "x"}); !errors.Is(err, service.ErrPageToken) {
		t.Errorf("bad token: %v", err)
	}
	res := must[*shopv1.ListOrdersResponse](t)(s.ListOrders(ctx, &shopv1.ListOrdersRequest{UserId: s.ann.Id, Status: shopdb.OrderStatus_ORDER_STATUS_PAID}))
	if len(res.Orders) != 0 {
		t.Errorf("paid orders: %v", res)
	}
}

func TestEvents(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	o := s.paid(t, s.annHome, &line{SkuId: s.cup.Id, Quantity: 1})

	// A worker that is too slow loses the event, and what it reports later is ignored.
	slow := must[[]*shopdb.Event](t)(s.ClaimEvents(ctx, 10, -time.Second))
	quick := must[[]*shopdb.Event](t)(s.ClaimEvents(ctx, 10, time.Minute))
	if len(slow) != 1 || len(quick) != 1 || quick[0].Attempts != 2 {
		t.Fatalf("claimed %v, then %v", slow, quick)
	}
	if again := must[[]*shopdb.Event](t)(s.ClaimEvents(ctx, 10, time.Minute)); len(again) != 0 {
		t.Errorf("claimed twice: %v", again)
	}
	check(t, s.Notify(ctx, slow[0]))
	check(t, s.FinishEvent(ctx, slow[0], errors.New("too late")))
	check(t, s.Notify(ctx, quick[0]))
	check(t, s.FinishEvent(ctx, quick[0], nil))
	done := must[*shopdb.Event](t)(s.db.Event.Get(ctx, quick[0].Id))
	if done.Status != shopdb.EventStatus_EVENT_STATUS_DONE || done.LastError != "" {
		t.Errorf("event: %v", done)
	}
	unread := must[[]*shopdb.Notification](t)(s.Unread(ctx, s.ann.Id))
	if len(unread) != 1 || unread[0].Text != "Order "+o.OrderNo+" is paid" {
		t.Fatalf("notifications: %v", unread)
	}
	check(t, s.MarkRead(ctx, s.bob.Id, []int64{unread[0].Id}))
	if n := len(must[[]*shopdb.Notification](t)(s.Unread(ctx, s.ann.Id))); n != 1 {
		t.Error("another user marked it")
	}
	check(t, s.MarkRead(ctx, s.ann.Id, []int64{unread[0].Id}))
	if n := len(must[[]*shopdb.Notification](t)(s.Unread(ctx, s.ann.Id))); n != 0 {
		t.Errorf("%d are not read", n)
	}

	// An event that nobody understands fails, later each time, and then stays.
	payload := must[*anypb.Any](t)(anypb.New(wrapperspb.String("?")))
	bad := must[*shopdb.Event](t)(s.db.Event.Create().SetPayload(payload).SetAvailableAt(timestamppb.Now()).Save(ctx))
	var last time.Time
	for attempt := 1; attempt <= 5; attempt++ {
		claimed := must[[]*shopdb.Event](t)(s.ClaimEvents(ctx, 10, time.Minute))
		if len(claimed) != 1 {
			t.Fatalf("attempt %d: %v", attempt, claimed)
		}
		check(t, s.FinishEvent(ctx, claimed[0], s.Notify(ctx, claimed[0])))
		bad = must[*shopdb.Event](t)(s.db.Event.Get(ctx, bad.Id))
		if attempt < 5 && !bad.AvailableAt.AsTime().After(last) {
			t.Errorf("attempt %d: available at %v, before that %v", attempt, bad.AvailableAt.AsTime(), last)
		}
		last = bad.AvailableAt.AsTime()
		check(t, s.db.Event.UpdateOneID(bad.Id).SetAvailableAt(timestamppb.Now()).Exec(ctx))
	}
	if bad.Status != shopdb.EventStatus_EVENT_STATUS_DEAD || bad.LastError == "" {
		t.Errorf("event: %v", bad)
	}
}

func TestPurge(t *testing.T) {
	s := newShop(t)
	ctx := t.Context()
	o := s.paid(t, s.annHome, &line{SkuId: s.cup.Id, Quantity: 1})
	payload := must[*shopdb.Event](t)(s.db.Event.Query().First(ctx)).Payload
	old := timestamppb.New(time.Now().Add(-48 * time.Hour))
	builders := make([]*db.EventCreate, 1200) // more than one batch
	for i := range builders {
		builders[i] = s.db.Event.Create().SetPayload(payload).SetStatus(shopdb.EventStatus_EVENT_STATUS_DONE).SetAvailableAt(old)
	}
	check(t, s.db.Event.CreateBulk(builders...).Exec(ctx))
	check(t, s.db.Session.Create().SetUserId(s.ann.Id).SetTokenHash("a").SetExpiresAt(old).Exec(ctx))
	check(t, s.db.Session.Create().SetUserId(s.ann.Id).SetTokenHash("b").SetExpiresAt(timestamppb.New(time.Now().Add(time.Hour))).Exec(ctx))
	check(t, s.db.IdempotencyKey.Create().SetId("old").SetOrderId(o.Id).SetCreatedAt(old).Exec(ctx))
	check(t, s.db.IdempotencyKey.Create().SetId("new").SetOrderId(o.Id).Exec(ctx))
	if n := must[int](t)(s.Purge(ctx, time.Now().Add(-24*time.Hour))); n != 1202 {
		t.Errorf("deleted %d rows", n)
	}
	if n := must[int](t)(s.db.Event.Query().Where(event.StatusEQ(shopdb.EventStatus_EVENT_STATUS_PENDING)).Count(ctx)); n != 1 {
		t.Errorf("%d pending events are left", n)
	}
	if n := must[int](t)(s.db.Notification.Query().Where(notification.UserIdEQ(s.ann.Id)).Count(ctx)); n != 0 {
		t.Errorf("%d notifications", n)
	}
}
