// Package server is the HTTP API of the shop. Requests and responses are the JSON form of
// the messages, those of the tables included.
package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/go-sphere/protent"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/service"
	"github.com/go-sphere/protent/examples/shop/internal/sqltrace"
)

const maxBody = 1 << 20

// Server handles the requests.
type Server struct {
	shop          *service.Service
	log           *slog.Logger
	paymentSecret string
}

// New returns the handler of the API. A payment provider sends paymentSecret with its
// notices; without a secret there are none.
func New(shop *service.Service, log *slog.Logger, paymentSecret string) http.Handler {
	s := &Server{shop: shop, log: log, paymentSecret: paymentSecret}
	mux := http.NewServeMux()
	mux.Handle("POST /v1/register", s.public(s.register))
	mux.Handle("POST /v1/login", s.public(s.login))
	mux.Handle("GET /v1/products", s.public(s.listProducts))
	mux.Handle("POST /v1/payments", s.public(s.payment))

	mux.Handle("POST /v1/addresses", s.user(s.addAddress))
	mux.Handle("GET /v1/cart", s.user(s.cart))
	mux.Handle("PUT /v1/cart", s.user(s.setCartItem))
	mux.Handle("GET /v1/orders", s.user(s.listOrders))
	mux.Handle("POST /v1/orders", s.user(s.placeOrder))
	mux.Handle("GET /v1/orders/{no}", s.user(s.orderDetail))
	mux.Handle("POST /v1/orders/{no}/cancel", s.user(s.cancelOrder))
	mux.Handle("POST /v1/orders/{no}/confirm", s.user(s.confirmDelivery))
	mux.Handle("POST /v1/orders/{no}/refunds", s.user(s.requestRefund))
	mux.Handle("GET /v1/notifications", s.user(s.unread))
	mux.Handle("POST /v1/notifications/read", s.user(s.markRead))

	mux.Handle("PUT /v1/admin/products", s.staff(s.saveProduct))
	mux.Handle("POST /v1/admin/orders/{no}/ship", s.staff(s.ship))
	mux.Handle("POST /v1/admin/refunds/{id}/approve", s.staff(s.reviewRefund(true)))
	mux.Handle("POST /v1/admin/refunds/{id}/reject", s.staff(s.reviewRefund(false)))
	mux.Handle("GET /v1/admin/sales", s.staff(s.sales))
	return s.logged(mux)
}

// public handles a request of anyone. A nil message is a response without a body.
func (s *Server) public(fn func(r *http.Request) (proto.Message, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		m, err := fn(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if m == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// The messages come from the tables, so passwords and the like go here.
		body, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(protent.RedactDeep(m))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
}

type userHandler = func(r *http.Request, u *shopdb.User) (proto.Message, error)

// user handles a request with the token of a session.
func (s *Server) user(fn userHandler) http.Handler {
	return s.public(func(r *http.Request) (proto.Message, error) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return nil, errNoToken
		}
		u, err := s.shop.Authenticate(r.Context(), token)
		if protent.IsNotFound(err) {
			return nil, errNoToken
		}
		if err != nil {
			return nil, err
		}
		return fn(r, u)
	})
}

// staff handles a request of an employee.
func (s *Server) staff(fn userHandler) http.Handler {
	return s.user(func(r *http.Request, u *shopdb.User) (proto.Message, error) {
		if u.Role != shopdb.Role_ROLE_STAFF && u.Role != shopdb.Role_ROLE_ADMIN {
			return nil, errForbidden
		}
		return fn(r, u)
	})
}

var (
	errNoToken   = errors.New("log in first")
	errForbidden = errors.New("this is for the staff")
	errRequest   = errors.New("the request is not valid")
)

// statuses has the errors that a client can do something about. The others are only
// logged: their text can have names of tables and values.
var statuses = []struct {
	err    error
	status int
}{
	{errNoToken, http.StatusUnauthorized},
	{service.ErrLogin, http.StatusUnauthorized},
	{errForbidden, http.StatusForbidden},
	{errRequest, http.StatusBadRequest},
	{service.ErrNoPassword, http.StatusBadRequest},
	{service.ErrAttribute, http.StatusBadRequest},
	{service.ErrNoLines, http.StatusBadRequest},
	{service.ErrPageToken, http.StatusBadRequest},
	{service.ErrUnknownSku, http.StatusBadRequest},
	{service.ErrAccountExists, http.StatusConflict},
	{service.ErrSkuTaken, http.StatusConflict},
	{service.ErrNotOnSale, http.StatusConflict},
	{service.ErrOutOfStock, http.StatusConflict},
	{service.ErrCouponInvalid, http.StatusConflict},
	{service.ErrOrderNotPending, http.StatusConflict},
	{service.ErrOrderStatus, http.StatusConflict},
	{service.ErrRefund, http.StatusConflict},
	{service.ErrKeyReused, http.StatusConflict},
	{service.ErrChangedElsewhere, http.StatusConflict},
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, text := http.StatusInternalServerError, "internal error"
	switch {
	case protent.IsNotFound(err):
		status, text = http.StatusNotFound, "not found"
	case protent.IsValidationError(err):
		status, text = http.StatusBadRequest, "a value is missing, too long, or not known"
	case protent.IsConstraintError(err):
		status, text = http.StatusConflict, "this exists already"
	}
	for _, e := range statuses {
		if errors.Is(err, e.err) {
			status, text = e.status, e.err.Error()
			break
		}
	}
	if status == http.StatusInternalServerError {
		s.log.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": text})
}

func decode(r *http.Request, m proto.Message) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return fmt.Errorf("%w: %w", errRequest, err)
	}
	if err := protojson.Unmarshal(body, m); err != nil {
		return fmt.Errorf("%w: %w", errRequest, err)
	}
	return nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// logged writes a line for each request, with the number of its statements. One that
// grows with the size of the page is a query in a loop.
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx, stats := sqltrace.WithStats(r.Context())
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r.WithContext(ctx))
		s.log.InfoContext(ctx, "request",
			"method", r.Method, "path", r.URL.Path, "status", sw.status, "took", time.Since(start),
			"statements", stats.Statements(), "database", stats.Time())
	})
}

func (s *Server) register(r *http.Request) (proto.Message, error) {
	u := new(shopdb.User)
	if err := decode(r, u); err != nil {
		return nil, err
	}
	return s.shop.Register(r.Context(), u)
}

func (s *Server) login(r *http.Request) (proto.Message, error) {
	req := new(shopv1.LoginRequest)
	if err := decode(r, req); err != nil {
		return nil, err
	}
	token := rand.Text()
	session, err := s.shop.Login(r.Context(), req.Email, req.Password, token, ipv4(r.RemoteAddr))
	if err != nil {
		return nil, err
	}
	return &shopv1.LoginResponse{Token: token, Session: session}, nil
}

// ipv4 returns the address of a client, or 0 for IPv6.
func ipv4(remote string) uint32 {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return 0
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Unmap().Is4() {
		return 0
	}
	b := addr.Unmap().As4()
	return binary.BigEndian.Uint32(b[:])
}

func (s *Server) listProducts(r *http.Request) (proto.Message, error) {
	q := r.URL.Query()
	req := &shopv1.ListProductsRequest{Keyword: q.Get("keyword"), OrderBy: q.Get("order_by"), InStock: q.Get("in_stock") == "true"}
	var err error
	number := func(name string) int64 {
		text := q.Get(name)
		if text == "" {
			return 0
		}
		n, perr := strconv.ParseInt(text, 10, 64)
		if perr != nil {
			err = fmt.Errorf("%w: %s", errRequest, name)
		}
		return n
	}
	req.CategoryId = number("category_id")
	req.Page, req.PageSize = int32(number("page")), int32(number("page_size"))
	if err != nil {
		return nil, err
	}
	return s.shop.ListProducts(r.Context(), req)
}

func (s *Server) payment(r *http.Request) (proto.Message, error) {
	given := r.Header.Get("X-Payment-Secret")
	if s.paymentSecret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(s.paymentSecret)) != 1 {
		return nil, errForbidden
	}
	notice := new(shopv1.PaymentNotice)
	if err := decode(r, notice); err != nil {
		return nil, err
	}
	if notice.Payment == nil {
		return nil, errRequest
	}
	return nil, s.shop.Pay(r.Context(), notice.OrderNo, notice.Payment)
}

func (s *Server) addAddress(r *http.Request, u *shopdb.User) (proto.Message, error) {
	a := new(shopdb.Address)
	if err := decode(r, a); err != nil {
		return nil, err
	}
	return s.shop.AddAddress(r.Context(), u.Id, a)
}

func (s *Server) cart(r *http.Request, u *shopdb.User) (proto.Message, error) {
	return s.shop.Cart(r.Context(), u.Id)
}

func (s *Server) setCartItem(r *http.Request, u *shopdb.User) (proto.Message, error) {
	req := new(shopv1.SetCartItemRequest)
	if err := decode(r, req); err != nil {
		return nil, err
	}
	if err := s.shop.SetCartItem(r.Context(), u.Id, req.SkuId, req.Quantity); err != nil {
		return nil, err
	}
	return s.shop.Cart(r.Context(), u.Id)
}

func (s *Server) listOrders(r *http.Request, u *shopdb.User) (proto.Message, error) {
	q := r.URL.Query()
	req := &shopv1.ListOrdersRequest{UserId: u.Id, PageToken: q.Get("page_token")}
	if name := q.Get("status"); name != "" {
		status, ok := shopdb.OrderStatus_value["ORDER_STATUS_"+strings.ToUpper(name)]
		if !ok {
			return nil, errRequest
		}
		req.Status = shopdb.OrderStatus(status)
	}
	if size := q.Get("page_size"); size != "" {
		n, err := strconv.ParseInt(size, 10, 32)
		if err != nil {
			return nil, errRequest
		}
		req.PageSize = int32(n)
	}
	return s.shop.ListOrders(r.Context(), req)
}

func (s *Server) placeOrder(r *http.Request, u *shopdb.User) (proto.Message, error) {
	req := new(shopv1.PlaceOrderRequest)
	if err := decode(r, req); err != nil {
		return nil, err
	}
	req.UserId = u.Id
	return s.shop.PlaceOrder(r.Context(), req)
}

func (s *Server) orderDetail(r *http.Request, u *shopdb.User) (proto.Message, error) {
	detail, err := s.shop.OrderDetail(r.Context(), r.PathValue("no"))
	if err != nil {
		return nil, err
	}
	if detail.Order.UserId != u.Id && u.Role != shopdb.Role_ROLE_STAFF && u.Role != shopdb.Role_ROLE_ADMIN {
		return nil, &protent.NotFoundError{Table: "orders"} // that it exists is not for others
	}
	return detail, nil
}

func (s *Server) cancelOrder(r *http.Request, u *shopdb.User) (proto.Message, error) {
	return nil, s.shop.CancelOrder(r.Context(), u.Id, r.PathValue("no"))
}

func (s *Server) confirmDelivery(r *http.Request, u *shopdb.User) (proto.Message, error) {
	return nil, s.shop.ConfirmDelivery(r.Context(), u.Id, r.PathValue("no"))
}

func (s *Server) requestRefund(r *http.Request, u *shopdb.User) (proto.Message, error) {
	req := new(shopv1.RefundRequest)
	if err := decode(r, req); err != nil {
		return nil, err
	}
	req.UserId, req.OrderNo = u.Id, r.PathValue("no")
	return s.shop.RequestRefund(r.Context(), req)
}

func (s *Server) unread(r *http.Request, u *shopdb.User) (proto.Message, error) {
	ns, err := s.shop.Unread(r.Context(), u.Id)
	return &shopv1.Notifications{Notifications: ns}, err
}

func (s *Server) markRead(r *http.Request, u *shopdb.User) (proto.Message, error) {
	req := new(shopv1.MarkReadRequest)
	if err := decode(r, req); err != nil {
		return nil, err
	}
	return nil, s.shop.MarkRead(r.Context(), u.Id, req.Ids)
}

func (s *Server) saveProduct(r *http.Request, _ *shopdb.User) (proto.Message, error) {
	p := new(shopdb.Product)
	if err := decode(r, p); err != nil {
		return nil, err
	}
	return s.shop.SaveProduct(r.Context(), p)
}

func (s *Server) ship(r *http.Request, u *shopdb.User) (proto.Message, error) {
	req := new(shopv1.ShipRequest)
	if err := decode(r, req); err != nil {
		return nil, err
	}
	req.OrderNo = r.PathValue("no")
	return s.shop.Ship(r.Context(), u.Id, req)
}

func (s *Server) reviewRefund(approve bool) userHandler {
	return func(r *http.Request, u *shopdb.User) (proto.Message, error) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			return nil, errRequest
		}
		return nil, s.shop.ReviewRefund(r.Context(), u.Id, id, approve)
	}
}

func (s *Server) sales(r *http.Request, _ *shopdb.User) (proto.Message, error) {
	now := time.Now()
	rows, err := s.shop.SalesByCategory(r.Context(), now.AddDate(0, -1, 0), now)
	return &shopv1.SalesReport{Categories: rows}, err
}
