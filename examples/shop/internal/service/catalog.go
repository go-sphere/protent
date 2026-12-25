package service

import (
	"context"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/sqljson"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/db/category"
	"github.com/go-sphere/protent/examples/shop/internal/db/predicate"
	"github.com/go-sphere/protent/examples/shop/internal/db/product"
	"github.com/go-sphere/protent/examples/shop/internal/db/producttag"
	"github.com/go-sphere/protent/examples/shop/internal/db/review"
	"github.com/go-sphere/protent/examples/shop/internal/db/sku"
	"github.com/go-sphere/protent/examples/shop/internal/db/tag"
)

// SaveProduct creates or updates a product with its SKUs and tags. The SKUs are
// matched by code and the tags by name: those that are missing are created.
func (s *Service) SaveProduct(ctx context.Context, p *shopdb.Product) (*shopdb.Product, error) {
	var saved *shopdb.Product
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		var err error
		if saved, err = saveProduct(ctx, tx, p); err != nil {
			return err
		}
		if err := saveSkus(ctx, tx, saved.Id, p.Skus); err != nil {
			return err
		}
		if err := saveTags(ctx, tx, saved.Id, p.Tags); err != nil {
			return err
		}
		if err := loadProducts(ctx, tx, saved); err != nil {
			return err
		}
		if len(saved.Skus) > 0 {
			saved.MinPrice = saved.Skus[0].Price // sorted by price
		}
		return tx.Product.UpdateOneID(saved.Id).SetMinPrice(saved.MinPrice).Exec(ctx)
	})
	return saved, err
}

func saveProduct(ctx context.Context, tx *db.Client, p *shopdb.Product) (*shopdb.Product, error) {
	// These come from other tables, so a form must not change them.
	derived := protent.Except(product.FieldRating, product.FieldReviewCount, product.FieldViews, product.FieldMinPrice, product.FieldDeletedAt)
	if p.Id == 0 {
		return tx.Product.Create().SetProduct(p, derived).Save(ctx)
	}
	return tx.Product.UpdateOneID(p.Id).SetProduct(p, derived).Save(ctx)
}

func saveSkus(ctx context.Context, tx *db.Client, productID int64, skus []*shopdb.Sku) error {
	builders := make([]*db.SkuCreate, len(skus))
	for i, v := range skus {
		builders[i] = tx.Sku.Create().
			SetSku(v, protent.Except(sku.FieldStock, sku.FieldVersion)). // see ImportStock
			SetProductId(productID).
			SetSpecHash(specHash(v.Specs))
	}
	return tx.Sku.CreateBulk(builders...).
		OnConflictColumns(sku.FieldCode).
		UpdateNewValues().
		AddVersion(1).
		Exec(ctx)
}

func saveTags(ctx context.Context, tx *db.Client, productID int64, tags []*shopdb.Tag) error {
	if _, err := tx.ProductTag.Delete().Where(producttag.ProductIdEQ(productID)).Exec(ctx); err != nil {
		return err
	}
	names := make([]string, len(tags))
	creates := make([]*db.TagCreate, len(tags))
	for i, t := range tags {
		names[i] = t.Name
		creates[i] = tx.Tag.Create().SetName(t.Name)
	}
	if err := tx.Tag.CreateBulk(creates...).OnConflictColumns(tag.FieldName).Ignore().Exec(ctx); err != nil {
		return err
	}
	ids, err := tx.Tag.Query().Where(tag.NameIn(names...)).IDs(ctx)
	if err != nil {
		return err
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
			n := delivered[v.Code]
			if err := tx.Sku.UpdateOneID(v.Id).AddStock(int64(n)).Exec(ctx); err != nil {
				return err
			}
			logs[i] = tx.StockLog.Create().SetSkuId(v.Id).SetDelta(n).SetReason(shopdb.StockReason_STOCK_REASON_IMPORT)
		}
		return tx.StockLog.CreateBulk(logs...).Exec(ctx)
	})
}

func specHash(specs map[string]string) int64 {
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
	byProduct := byID(products, (*shopdb.Product).GetId)
	ids := slices.Collect(maps.Keys(byProduct))

	skus, err := tx.Sku.Query().Where(sku.ProductIdIn(ids...)).Order(sku.ByPrice(), sku.ById()).All(ctx)
	if err != nil {
		return err
	}
	for _, v := range skus {
		p := byProduct[v.ProductId]
		p.Skus = append(p.Skus, v)
	}

	categories, err := tx.Category.Query().Where(category.HasProductByCategoryIdWith(product.IdIn(ids...))).All(ctx)
	if err != nil {
		return err
	}
	byCategory := byID(categories, (*shopdb.Category).GetId)
	for _, p := range products {
		p.Category = byCategory[p.CategoryId]
	}

	joins, err := tx.ProductTag.Query().Where(producttag.ProductIdIn(ids...)).Order(producttag.ByPosition(), producttag.ById()).All(ctx)
	if err != nil {
		return err
	}
	tags, err := tx.Tag.Query().Where(tag.HasProductTagByTagIdWith(producttag.ProductIdIn(ids...))).All(ctx)
	if err != nil {
		return err
	}
	byTag := byID(tags, (*shopdb.Tag).GetId)
	for _, j := range joins {
		p := byProduct[j.ProductId]
		p.Tags = append(p.Tags, byTag[j.TagId])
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
		where = append(where, func(s *sql.Selector) {
			s.Where(sqljson.ValueEQ(s.C(product.FieldAttributes), value, sqljson.Path(name)))
		})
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
		return audit(ctx, tx, &actor, "product.delete", map[string]any{"product_id": id})
	})
}

// EditSku saves a form that was opened when the SKU had the given version.
func (s *Service) EditSku(ctx context.Context, v *shopdb.Sku) (*shopdb.Sku, error) {
	saved, err := s.db.Sku.UpdateOneID(v.Id).
		Where(sku.VersionEQ(v.Version)).
		SetSku(v, protent.Only(sku.FieldPrice, sku.FieldWeight, sku.FieldEnabled, sku.FieldSpecs)).
		AddVersion(1).
		Save(ctx)
	if protent.IsNotFound(err) {
		return nil, ErrChangedElsewhere
	}
	return saved, err
}

// RaisePrices adds an amount to the price of all SKUs of a category.
func (s *Service) RaisePrices(ctx context.Context, categoryID, cents int64) (int, error) {
	return s.db.Sku.Update().
		Where(sku.HasProductIdWith(product.CategoryIdEQ(categoryID), product.DeletedAtIsNil())).
		AddPrice(cents).
		AddVersion(1).
		Save(ctx)
}

// AddReview stores a review and updates the average score of the product.
func (s *Service) AddReview(ctx context.Context, r *shopdb.Review) (*shopdb.Review, error) {
	var saved *shopdb.Review
	err := s.db.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		var err error
		if saved, err = tx.Review.Create().SetReview(r).Save(ctx); err != nil {
			return err
		}
		q := tx.Review.Query().Where(review.ProductIdEQ(r.ProductId))
		count, err := q.Clone().Count(ctx)
		if err != nil {
			return err
		}
		rating, err := q.Aggregate(protent.Mean(review.FieldScore)).Float64(ctx)
		if err != nil {
			return err
		}
		return tx.Product.UpdateOneID(r.ProductId).SetRating(rating).SetReviewCount(uint32(count)).Exec(ctx)
	})
	return saved, err
}
