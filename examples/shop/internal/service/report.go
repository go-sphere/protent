package service

import (
	"context"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/category"
	"github.com/go-sphere/protent/examples/shop/internal/db/coupon"
	"github.com/go-sphere/protent/examples/shop/internal/db/dailysales"
	"github.com/go-sphere/protent/examples/shop/internal/db/order"
	"github.com/go-sphere/protent/examples/shop/internal/db/orderitem"
	"github.com/go-sphere/protent/examples/shop/internal/db/product"
	"github.com/go-sphere/protent/examples/shop/internal/db/sku"
	"github.com/go-sphere/protent/examples/shop/internal/db/stocklog"
	"github.com/go-sphere/protent/examples/shop/internal/db/user"
)

// sold matches the orders that count as sales. A predicate is a function of the
// selector, so it also works in a query that is built by hand.
var sold = order.StatusIn(
	shopdb.OrderStatus_ORDER_STATUS_PAID,
	shopdb.OrderStatus_ORDER_STATUS_SHIPPED,
	shopdb.OrderStatus_ORDER_STATUS_COMPLETED,
	shopdb.OrderStatus_ORDER_STATUS_REFUNDED, // with nothing left: see quantity
)

// belowQuota compares two columns of the same row.
func belowQuota(s *sql.Selector) {
	s.Where(sql.ColumnsLT(s.C(coupon.FieldClaimed), s.C(coupon.FieldQuota)))
}

// quantity is what the user kept of an order item.
func quantity(item *sql.SelectTable) string {
	return "(" + item.C(orderitem.FieldQuantity) + " - " + item.C(orderitem.FieldRefunded) + ")"
}

// amount is the price of an order item times its quantity.
func amount(item *sql.SelectTable) string {
	return "SUM(" + item.C(orderitem.FieldPrice) + " * " + quantity(item) + ")"
}

// SalesByCategory joins four tables. Products without a category count as
// category 0.
func (s *Service) SalesByCategory(ctx context.Context, from, to time.Time) ([]*shopv1.CategorySales, error) {
	o, i := sql.Table(order.Table).As("o"), sql.Table(orderitem.Table).As("i")
	p, c := sql.Table(product.Table).As("p"), sql.Table(category.Table).As("c")
	q := sql.Select(
		sql.As("COALESCE("+c.C(category.FieldId)+", 0)", "category_id"),
		sql.As("COALESCE("+c.C(category.FieldName)+", '')", "category_name"),
		sql.As(sql.Count(sql.Distinct(o.C(order.FieldId))), "orders"),
		sql.As("SUM("+quantity(i)+")", "quantity"),
		sql.As(amount(i), "amount"),
	).
		From(o).
		Join(i).On(i.C(orderitem.FieldOrderId), o.C(order.FieldId)).
		Join(p).On(p.C(product.FieldId), i.C(orderitem.FieldProductId)).
		LeftJoin(c).On(c.C(category.FieldId), p.C(product.FieldCategoryId)).
		GroupBy(c.C(category.FieldId), c.C(category.FieldName)).
		OrderBy(sql.Desc("amount"), "category_id")
	order.And(sold, order.CreatedAtGTE(from.UnixMilli()), order.CreatedAtLT(to.UnixMilli()))(q)
	return protent.QueryAs[shopv1.CategorySales](ctx, s.db, q)
}

// TopCustomers ranks the users by what they paid. Users without an order are
// in the list as well, unless minOrders leaves them out.
func (s *Service) TopCustomers(ctx context.Context, minOrders, limit int) ([]*shopv1.CustomerRank, error) {
	u, o := sql.Table(user.Table).As("u"), sql.Table(order.Table).As("o")
	paid := "COALESCE(SUM(" + o.C(order.FieldTotalAmount) + " - " + o.C(order.FieldRefundedAmount) + "), 0)"
	// The condition on the orders belongs to the join: in WHERE it would drop
	// the users without one.
	paidOrders := sql.Select().From(o)
	sold(paidOrders)
	q := sql.Select(
		sql.As(u.C(user.FieldId), "user_id"),
		u.C(user.FieldEmail),
		u.C(user.FieldStatus),
		sql.As(sql.Count(o.C(order.FieldId)), "orders"),
		sql.As(paid, "amount"),
		sql.As("RANK() OVER (ORDER BY "+paid+" DESC)", "rank"),
		sql.As(sql.Max(o.C(order.FieldPaidAt)), "last_paid_at"),
	).
		From(u).
		LeftJoin(o).OnP(sql.And(sql.ColumnsEQ(o.C(order.FieldUserId), u.C(user.FieldId)), paidOrders.P())).
		GroupBy(u.C(user.FieldId), u.C(user.FieldEmail), u.C(user.FieldStatus)).
		Having(sql.GTE(sql.Count(o.C(order.FieldId)), minOrders)).
		OrderBy(sql.Desc("amount"), "user_id").
		Limit(limit)
	return protent.QueryAs[shopv1.CustomerRank](ctx, s.db, q)
}

// BoughtTogether finds pairs of products in the same order: the order items are
// joined with themselves, and each side with its product.
func (s *Service) BoughtTogether(ctx context.Context, minOrders, limit int) ([]*shopv1.ProductPair, error) {
	a, b := sql.Table(orderitem.Table).As("a"), sql.Table(orderitem.Table).As("b")
	pa, pb := sql.Table(product.Table).As("pa"), sql.Table(product.Table).As("pb")
	q := sql.Select(
		a.C(orderitem.FieldProductId),
		pa.C(product.FieldTitle),
		sql.As(b.C(orderitem.FieldProductId), "other_id"),
		sql.As(pb.C(product.FieldTitle), "other_title"),
		sql.As(sql.Count(sql.Distinct(a.C(orderitem.FieldOrderId))), "orders"),
	).
		From(a).
		Join(b).OnP(sql.And(
		sql.ColumnsEQ(a.C(orderitem.FieldOrderId), b.C(orderitem.FieldOrderId)),
		sql.ColumnsLT(a.C(orderitem.FieldProductId), b.C(orderitem.FieldProductId)),
	)).
		Join(pa).On(pa.C(product.FieldId), a.C(orderitem.FieldProductId)).
		Join(pb).On(pb.C(product.FieldId), b.C(orderitem.FieldProductId)).
		GroupBy(a.C(orderitem.FieldProductId), pa.C(product.FieldTitle), b.C(orderitem.FieldProductId), pb.C(product.FieldTitle)).
		Having(sql.GTE(sql.Count(sql.Distinct(a.C(orderitem.FieldOrderId))), minOrders)).
		OrderBy(sql.Desc("orders"), a.C(orderitem.FieldProductId), "other_id").
		Limit(limit)
	return protent.QueryAs[shopv1.ProductPair](ctx, s.db, q)
}

// NeverSold returns the products that no paid order has: relations nest.
func (s *Service) NeverSold(ctx context.Context) ([]*shopdb.Product, error) {
	return s.db.Product.Query().
		Where(
			product.DeletedAtIsNil(),
			product.Not(product.HasOrderItemByProductIdWith(orderitem.HasOrderIdWith(sold))),
		).
		Order(product.ById()).
		All(ctx)
}

// BestSellers returns products with a join in the query of the client: the
// rows are products, sorted by a value from another table.
func (s *Service) BestSellers(ctx context.Context, limit int) ([]*shopdb.Product, error) {
	return s.db.Product.Query().
		Where(product.DeletedAtIsNil()).
		Limit(limit).
		Modify(func(s *sql.Selector) {
			o, i := sql.Table(order.Table).As("o"), sql.Table(orderitem.Table).As("i")
			totals := sql.Select(i.C(orderitem.FieldProductId), sql.As("SUM("+quantity(i)+")", "sold")).
				From(o).
				Join(i).On(i.C(orderitem.FieldOrderId), o.C(order.FieldId)).
				GroupBy(i.C(orderitem.FieldProductId))
			sold(totals)
			totals.As("totals")
			s.Join(totals).On(totals.C(orderitem.FieldProductId), s.C(product.FieldId)).
				OrderBy(sql.Desc(totals.C("sold")), s.C(product.FieldId))
		}).
		All(ctx)
}

// LatestOrders returns the last n orders of each user, with a window function
// in a subquery. Only QueryAs tells a query its database: one that is rendered here has
// to know it from the start.
func (s *Service) LatestOrders(ctx context.Context, userIDs []int64, n int) ([]*shopdb.Order, error) {
	b := sql.Dialect(s.db.Driver().Dialect())
	o := b.Table(order.Table)
	numbered := b.Select(o.C("*")).
		AppendSelectExprAs(sql.RowNumber().
			PartitionBy(o.C(order.FieldUserId)).
			OrderBy(sql.Desc(o.C(order.FieldCreatedAt)), sql.Desc(o.C(order.FieldId))), "n").
		From(o)
	order.UserIdIn(userIDs...)(numbered)
	numbered.As("numbered")
	query, args := b.Select("*").
		From(numbered).
		Where(sql.LTE("n", n)).
		OrderBy(order.FieldUserId, "n").
		Query()
	return s.db.Order.Raw(ctx, query, args...)
}

// RefreshDay computes the sales of one day again. It can run any number of
// times.
func (s *Service) RefreshDay(ctx context.Context, day time.Time) error {
	from := day.UTC().Truncate(24 * time.Hour)
	i, o := sql.Table(orderitem.Table).As("i"), sql.Table(order.Table).As("o")
	q := sql.Select(
		i.C(orderitem.FieldProductId),
		sql.As("SUM("+quantity(i)+")", dailysales.FieldQuantity),
		sql.As(amount(i), dailysales.FieldAmount),
	).
		From(o).
		Join(i).On(i.C(orderitem.FieldOrderId), o.C(order.FieldId)).
		GroupBy(i.C(orderitem.FieldProductId))
	order.And(sold, order.CreatedAtGTE(from.UnixMilli()), order.CreatedAtLT(from.Add(24*time.Hour).UnixMilli()))(q)
	rows, err := protent.QueryAs[shopdb.DailySales](ctx, s.db, q)
	if err != nil {
		return err
	}
	builders := make([]*db.DailySalesCreate, len(rows))
	for i, row := range rows {
		builders[i] = s.db.DailySales.Create().SetDailySales(row).SetDay(from.Format(time.DateOnly))
	}
	return s.db.DailySales.CreateBulk(builders...).
		OnConflictColumns(dailysales.FieldDay, dailysales.FieldProductId).
		UpdateNewValues().
		Exec(ctx)
}

// Trend returns the sales of each day with a running total. The SQL is written
// by hand. Arg writes the placeholder that the database has.
func (s *Service) Trend(ctx context.Context, from, to string) ([]*shopv1.DayTrend, error) {
	return protent.QueryAs[shopv1.DayTrend](ctx, s.db, sql.ExprFunc(func(b *sql.Builder) {
		b.WriteString(`
			SELECT day, SUM(amount) AS amount, SUM(SUM(amount)) OVER (ORDER BY day) AS running_total
			FROM daily_sales
			WHERE day BETWEEN `).Arg(from).WriteString(" AND ").Arg(to).WriteString(`
			GROUP BY day
			ORDER BY day`)
	}))
}

// StockDifferences compares the stock of each SKU with the sum of its log. An
// empty result means that the books are right. ExprP takes text as it is, so the names in
// it need the quotes of the database.
func (s *Service) StockDifferences(ctx context.Context) ([]*shopv1.StockDifference, error) {
	b := sql.Dialect(s.db.Driver().Dialect())
	l := b.Table(stocklog.Table)
	logged := b.Select(l.C(stocklog.FieldSkuId), sql.As(sql.Sum(l.C(stocklog.FieldDelta)), "logged")).
		From(l).
		GroupBy(l.C(stocklog.FieldSkuId)).
		As("logs")
	k := b.Table(sku.Table).As("k")
	total := "COALESCE(" + logged.C("logged") + ", 0)"
	q := b.Select(
		sql.As(k.C(sku.FieldId), "sku_id"),
		sql.As(k.C(sku.FieldCode), "code"),
		k.C(sku.FieldStock),
		sql.As(total, "logged"),
	).
		From(k).
		LeftJoin(logged).On(logged.C(stocklog.FieldSkuId), k.C(sku.FieldId)).
		Where(sql.ExprP(k.C(sku.FieldStock) + " <> " + total)).
		OrderBy("sku_id")
	return protent.QueryAs[shopv1.StockDifference](ctx, s.db, q)
}

// OrdersByStatus groups with the builder of the client, which needs no join.
func (s *Service) OrdersByStatus(ctx context.Context, userID int64) ([]*shopv1.OrderCount, error) {
	q := s.db.Order.Query().
		Where(order.UserIdEQ(userID)).
		Order(order.ByStatus()).
		GroupBy(order.FieldStatus).
		Aggregate(protent.As(protent.Count(), "orders"))
	return protent.QueryAs[shopv1.OrderCount](ctx, s.db, q)
}
