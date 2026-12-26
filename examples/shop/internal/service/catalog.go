package service

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/category"
	"github.com/go-sphere/protent/examples/shop/internal/db/order"
	"github.com/go-sphere/protent/examples/shop/internal/db/orderitem"
	"github.com/go-sphere/protent/examples/shop/internal/db/predicate"
	"github.com/go-sphere/protent/examples/shop/internal/db/product"
	"github.com/go-sphere/protent/examples/shop/internal/db/producttag"
	"github.com/go-sphere/protent/examples/shop/internal/db/review"
	"github.com/go-sphere/protent/examples/shop/internal/db/sku"
	"github.com/go-sphere/protent/examples/shop/internal/db/tag"
)

// SaveProduct creates or updates a product with its SKUs and tags. The SKUs are
// matched by code and the tags by name: those that are missing are created. A zero
// field of a SKU, such as enabled, is one that the form did not fill in: a new SKU
// gets the default and an existing one keeps its value. EditSku can set it to zero.
func (s *Service) SaveProduct(ctx context.Context, p *shopdb.Product) (*shopdb.Product, error) {
	tagIDs, err := s.tagIDs(ctx, p.Tags)
	if err != nil {
		return nil, err
	}
	skus, err := s.inLockOrder(ctx, p.Skus)
	if err != nil {
		return nil, err
	}
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Product, error) {
		id, err := saveProduct(ctx, tx, p)
		if err != nil {
			return nil, err
		}
		if err := saveSkus(ctx, tx, id, skus); err != nil {
			return nil, err
		}
		if err := saveTags(ctx, tx, id, tagIDs); err != nil {
			return nil, err
		}
		if err := updateMinPrice(ctx, tx, product.IdEQ(id)); err != nil {
			return nil, err
		}
		saved, err := tx.Product.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return saved, loadProducts(ctx, tx, saved)
	}, protent.Retry(3))
}

func saveProduct(ctx context.Context, tx *db.Client, p *shopdb.Product) (int64, error) {
	// These come from other tables, so a form must not change them.
	derived := protent.Except(product.FieldRating, product.FieldReviewCount, product.FieldViews, product.FieldMinPrice, product.FieldDeletedAt)
	if p.Id == 0 {
		created, err := tx.Product.Create().SetProduct(p, derived).Save(ctx)
		return created.GetId(), err
	}
	return p.Id, tx.Product.UpdateOneID(p.Id).SetProduct(p, derived).Exec(ctx)
}

// inLockOrder returns the SKUs with those that exist first, by ID: every transaction
// that changes several SKUs does it in this order. It reads before the transaction,
// whose snapshot must not be older than its writes.
func (s *Service) inLockOrder(ctx context.Context, skus []*shopdb.Sku) ([]*shopdb.Sku, error) {
	codes := make([]string, len(skus))
	for i, v := range skus {
		codes[i] = v.Code
	}
	existing, err := s.db.Sku.Query().Where(sku.CodeIn(codes...)).Select(sku.FieldCode).All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]int64, len(existing))
	for _, v := range existing {
		ids[v.Code] = v.Id
	}
	return slices.SortedStableFunc(slices.Values(skus), func(a, b *shopdb.Sku) int {
		return cmp.Compare(cmp.Or(ids[a.Code], math.MaxInt64), cmp.Or(ids[b.Code], math.MaxInt64))
	}), nil
}

func saveSkus(ctx context.Context, tx *db.Client, productID int64, skus []*shopdb.Sku) error {
	codes := make([]string, len(skus))
	builders := make([]*db.SkuCreate, len(skus))
	for i, v := range skus {
		codes[i] = v.Code
		builders[i] = tx.Sku.Create().
			SetSku(v, protent.Except(sku.FieldStock, sku.FieldVersion, sku.FieldSpecHash)). // see ImportStock
			SetProductId(productID)
		if len(v.Specs) > 0 {
			builders[i].SetSpecHash(specHash(v.Specs))
		}
	}
	err := tx.Sku.CreateBulk(builders...).
		OnConflictColumns(sku.FieldCode).
		UpdateNewValues().
		AddVersion(1).
		Exec(ctx)
	if err != nil {
		return err
	}
	// product_id is immutable, so a SKU of another product still belongs to it.
	// Before the upsert, another transaction could still take a code.
	taken, err := tx.Sku.Query().Where(sku.CodeIn(codes...), sku.ProductIdNEQ(productID)).Exist(ctx)
	if err == nil && taken {
		return ErrSkuTaken
	}
	return err
}

// updateMinPrice computes the lowest price of the products again, from the SKUs that
// are for sale. A subquery of
// an UPDATE reads the latest prices, not those in the snapshot of the
// transaction.
func updateMinPrice(ctx context.Context, tx *db.Client, where ...predicate.Product) error {
	return tx.Product.Update().
		Where(where...).
		Modify(func(b *sql.UpdateBuilder) {
			b.Set(product.FieldMinPrice, sql.Expr("(SELECT COALESCE(MIN(skus.price), 0) FROM skus WHERE skus.product_id = products.id AND skus.enabled = TRUE)"))
		}).
		Exec(ctx)
}

// tagIDs returns the IDs of tags in the same order, and creates those that are
// missing. It runs before the transaction of the product: there, it would lock
// tags that others need, and not see those that others create.
func (s *Service) tagIDs(ctx context.Context, tags []*shopdb.Tag) ([]uint32, error) {
	var ids []uint32
	for _, t := range tags {
		if err := s.db.Tag.Create().SetName(t.Name).OnConflictColumns(tag.FieldName).Ignore().Exec(ctx); err != nil {
			return nil, err
		}
		// The database knows which names are equal: MySQL ignores spaces at the end.
		id, err := s.db.Tag.Query().Where(tag.NameEQ(t.Name)).OnlyID(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func saveTags(ctx context.Context, tx *db.Client, productID int64, ids []uint32) error {
	old, err := tx.ProductTag.Query().Where(producttag.ProductIdEQ(productID)).IDs(ctx)
	if err != nil {
		return err
	}
	if len(old) > 0 {
		// By primary key: a delete by product_id that finds no row locks the gap in the
		// index on MySQL, where other new products insert theirs.
		if _, err := tx.ProductTag.Delete().Where(producttag.IdIn(old...)).Exec(ctx); err != nil {
			return err
		}
	}
	joins := make([]*db.ProductTagCreate, len(ids))
	for i, id := range ids {
		joins[i] = tx.ProductTag.Create().SetProductId(productID).SetTagId(id).SetPosition(int32(i))
	}
	return tx.ProductTag.CreateBulk(joins...).Exec(ctx)
}

// ImportStock adds delivered goods to the stock. The keys are codes of SKUs.
func (s *Service) ImportStock(ctx context.Context, delivered map[string]int32) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		skus, err := tx.Sku.Query().
			Where(sku.CodeIn(slices.Collect(maps.Keys(delivered))...)).
			Order(sku.ById()).
			Select(sku.FieldCode).
			All(ctx)
		if err != nil {
			return err
		}
		if len(skus) != len(delivered) {
			return ErrUnknownSku
		}
		logs := make([]*db.StockLogCreate, len(skus))
		for i, v := range skus {
			n, ok := delivered[v.Code]
			if !ok {
				return ErrUnknownSku // MySQL found it for a code with a space at the end
			}
			if err := tx.Sku.UpdateOneID(v.Id).AddStock(int64(n)).Exec(ctx); err != nil {
				return err
			}
			logs[i] = tx.StockLog.Create().SetSkuId(v.Id).SetDelta(n).SetReason(shopdb.StockReason_STOCK_REASON_IMPORT)
		}
		return tx.StockLog.CreateBulk(logs...).Exec(ctx)
	}, protent.Retry(3))
}

// specHash returns 0 without specs, which is what an unset column holds.
func specHash(specs map[string]string) int64 {
	if len(specs) == 0 {
		return 0
	}
	h := fnv.New64a()
	for _, k := range slices.Sorted(maps.Keys(specs)) {
		_, _ = h.Write([]byte(k + "\x00" + specs[k] + "\x00"))
	}
	return int64(h.Sum64())
}

// loadProducts fills in the fields that are not columns, with one query for
// each table and not one for each product.
func loadProducts(ctx context.Context, tx *db.Client, products ...*shopdb.Product) error {
	if len(products) == 0 {
		return nil
	}
	byProduct := make(map[int64]*shopdb.Product, len(products))
	for _, p := range products {
		byProduct[p.Id] = p
	}
	ids := slices.Collect(maps.Keys(byProduct))

	skus, err := tx.Sku.Query().Where(sku.ProductIdIn(ids...)).Order(sku.ByPrice(), sku.ById()).All(ctx)
	if err != nil {
		return err
	}
	for _, v := range skus {
		p := byProduct[v.ProductId]
		p.Skus = append(p.Skus, v)
	}

	joins, err := tx.ProductTag.Query().Where(producttag.ProductIdIn(ids...)).Order(producttag.ByPosition(), producttag.ById()).All(ctx)
	if err != nil {
		return err
	}
	tagIDs := make([]uint32, len(joins))
	for i, j := range joins {
		tagIDs[i] = j.TagId
	}
	tags, err := tx.Tag.GetMany(ctx, tagIDs...)
	if err != nil {
		return err
	}
	for _, j := range joins {
		p := byProduct[j.ProductId]
		p.Tags = append(p.Tags, tags[j.TagId])
	}

	categoryIDs := make([]int64, len(products))
	for i, p := range products {
		categoryIDs[i] = p.CategoryId
	}
	categories, err := tx.Category.GetMany(ctx, categoryIDs...)
	if err != nil {
		return err
	}
	for _, p := range products {
		p.Category = categories[p.CategoryId]
	}
	return nil
}

// ListProducts searches the products on sale.
func (s *Service) ListProducts(ctx context.Context, req *shopv1.ListProductsRequest) (*shopv1.ListProductsResponse, error) {
	where := []predicate.Product{
		product.StatusEQ(shopdb.ProductStatus_PRODUCT_STATUS_ON_SALE),
		product.DeletedAtIsNil(),
	}
	if req.CategoryId != 0 {
		ids, err := s.categoryTree(ctx, req.CategoryId)
		if err != nil {
			return nil, err
		}
		where = append(where, product.CategoryIdIn(ids...))
	}
	if req.Keyword != "" {
		where = append(where, product.Or(
			product.TitleContainsFold(req.Keyword),
			product.DescriptionContainsFold(req.Keyword),
			product.HasCategoryIdWith(category.NameContainsFold(req.Keyword)),
			product.HasProductTagByProductIdWith(producttag.HasTagIdWith(tag.NameEqualFold(req.Keyword))),
		))
	}
	for _, id := range req.TagIds {
		where = append(where, product.HasProductTagByProductIdWith(producttag.TagIdEQ(id)))
	}
	// One SKU must have both a price in the range and stock.
	variant := []predicate.Sku{sku.EnabledEQ(true)}
	if req.MinPrice != nil {
		variant = append(variant, sku.PriceGTE(*req.MinPrice))
	}
	if req.MaxPrice != nil {
		variant = append(variant, sku.PriceLTE(*req.MaxPrice))
	}
	if req.InStock {
		variant = append(variant, sku.StockGT(0))
	}
	where = append(where, product.HasSkuByProductIdWith(variant...))
	for name, value := range req.Attributes {
		if strings.ContainsAny(name, "\"\\") {
			return nil, ErrAttribute
		}
		where = append(where, hasAttribute(name, value))
	}

	q := s.db.Product.Query().Where(where...)
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, err
	}
	size := int(req.PageSize)
	if size <= 0 || size > 100 {
		size = 20
	}
	products, err := q.Order(orderBy(req.OrderBy)...).
		Order(product.ById()). // rows with equal values must not move between pages
		Limit(size).
		Offset(size * max(int(req.Page)-1, 0)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if err := loadProducts(ctx, s.db, products...); err != nil {
		return nil, err
	}
	return &shopv1.ListProductsResponse{Products: products, Total: int32(total)}, nil
}

// hasAttribute compares a value in a JSON column. The path is an argument: package
// sqljson writes it into the text of the statement, so it is not for names from a
// request.
func hasAttribute(name, value string) predicate.Product {
	return func(s *sql.Selector) {
		s.Where(sql.P(func(b *sql.Builder) {
			b.WriteString("JSON_EXTRACT(").Ident(s.C(product.FieldAttributes)).Comma().Arg(`$."` + name + `"`).WriteString(") = ").Arg(value)
		}))
	}
}

// orderBy reads a list of columns such as "min_price,-created_at". A name that
// is not a column makes the query fail with a *protent.ValidationError.
func orderBy(list string) []func(*sql.Selector) {
	var terms []func(*sql.Selector)
	for name := range strings.SplitSeq(list, ",") {
		if name == "" {
			continue
		}
		if name, ok := strings.CutPrefix(name, "-"); ok {
			terms = append(terms, protent.Desc(name))
		} else {
			terms = append(terms, protent.Asc(name))
		}
	}
	return terms
}

// categoryTree returns the ID of a category and of all below it.
func (s *Service) categoryTree(ctx context.Context, root int64) ([]int64, error) {
	rows, err := s.db.Category.Raw(ctx, `
		WITH RECURSIVE tree (id) AS (
			SELECT id FROM categories WHERE id = ?
			UNION ALL
			SELECT c.id FROM categories c JOIN tree ON c.parent_id = tree.id
		)
		SELECT id FROM tree`, root)
	ids := make([]int64, len(rows))
	for i, c := range rows {
		ids[i] = c.Id
	}
	return ids, err
}

// DeleteProduct hides a product. Orders still refer to it.
func (s *Service) DeleteProduct(ctx context.Context, actor, id int64) error {
	return s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		err := tx.Product.UpdateOneID(id).
			Where(product.DeletedAtIsNil()).
			SetDeletedAt(timestamppb.New(time.Now())).
			SetStatus(shopdb.ProductStatus_PRODUCT_STATUS_OFF_SALE).
			Exec(ctx)
		if err != nil {
			return err
		}
		return audit(ctx, tx, &actor, "product.delete", map[string]any{"product_id": fmt.Sprint(id)})
	})
}

// EditSku saves a form that was opened when the SKU had the given version.
func (s *Service) EditSku(ctx context.Context, v *shopdb.Sku) (*shopdb.Sku, error) {
	stored, err := s.db.Sku.Get(ctx, v.Id) // the product of a SKU never changes
	if err != nil {
		return nil, err
	}
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Sku, error) {
		if err := lockProducts(ctx, tx, product.IdEQ(stored.ProductId)); err != nil {
			return nil, err
		}
		saved, err := tx.Sku.UpdateOneID(v.Id).
			Where(sku.VersionEQ(v.Version)).
			SetSku(v, protent.Only(sku.FieldPrice, sku.FieldWeight, sku.FieldEnabled, sku.FieldSpecs)).
			SetSpecHash(specHash(v.Specs)).
			AddVersion(1).
			Save(ctx)
		if protent.IsNotFound(err) {
			return nil, ErrChangedElsewhere
		}
		if err != nil {
			return nil, err
		}
		return saved, updateMinPrice(ctx, tx, product.IdEQ(saved.ProductId))
	}, protent.Retry(3))
}

// lockProducts makes other transactions that change the products wait. It comes
// before a change of their SKUs: two that each hold a SKU and want the product, or
// the SKUs of the other for its lowest price, would be a deadlock. The update has no
// setter, but it writes updated_at.
func lockProducts(ctx context.Context, tx *db.Client, where ...predicate.Product) error {
	return tx.Product.Update().Where(where...).Exec(ctx)
}

// RaisePrices adds an amount to the price of all SKUs of a category, and returns
// how many there are.
func (s *Service) RaisePrices(ctx context.Context, categoryID, cents int64) (int, error) {
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (int, error) {
		inCategory := product.And(product.CategoryIdEQ(categoryID), product.DeletedAtIsNil())
		if err := lockProducts(ctx, tx, inCategory); err != nil {
			return 0, err
		}
		n, err := tx.Sku.Update().
			Where(sku.HasProductIdWith(inCategory)).
			AddPrice(cents).
			AddVersion(1).
			Save(ctx)
		if err != nil {
			return 0, err
		}
		return n, updateMinPrice(ctx, tx, inCategory)
	}, protent.Retry(3))
}

// AddReview stores the review of an item that the user bought, and updates the
// average score of the product.
func (s *Service) AddReview(ctx context.Context, r *shopdb.Review) (*shopdb.Review, error) {
	if r.Score < 1 || r.Score > 5 {
		return nil, ErrScore
	}
	item, err := s.db.OrderItem.Query().
		Where(orderitem.IdEQ(r.OrderItemId), orderitem.HasOrderIdWith(order.UserIdEQ(r.UserId), sold)).
		Only(ctx)
	if protent.IsNotFound(err) {
		return nil, ErrNotBought
	}
	if err != nil {
		return nil, err
	}
	return protent.InTx(ctx, s.db, func(ctx context.Context, tx *db.Client) (*shopdb.Review, error) {
		// The product comes first. This locks it, so that reviews written at the same
		// time wait for each other, and each average has those before it.
		if err := tx.Product.UpdateOneID(item.ProductId).AddReviewCount(1).Exec(ctx); err != nil {
			return nil, err
		}
		// The reply and the votes are not for the author to write.
		saved, err := tx.Review.Create().
			SetReview(r, protent.Only(review.FieldOrderItemId, review.FieldUserId, review.FieldScore, review.FieldContent)).
			SetProductId(item.ProductId).
			Save(ctx)
		if err != nil {
			return nil, err
		}
		rating, err := tx.Review.Query().
			Where(review.ProductIdEQ(item.ProductId)).
			Aggregate(protent.Mean(review.FieldScore)).
			Float64(ctx)
		if err != nil {
			return nil, err
		}
		return saved, tx.Product.UpdateOneID(item.ProductId).SetRating(rating).Exec(ctx)
	}, protent.Retry(3))
}
