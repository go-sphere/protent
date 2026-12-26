package service

import (
	"context"
	"maps"
	"slices"

	"github.com/go-sphere/protent"
	shopv1 "github.com/go-sphere/protent/examples/shop/api/shop/v1"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db/cartitem"
)

// AddToCart adds to the quantity that is in the cart already.
func (s *Service) AddToCart(ctx context.Context, userID, skuID int64, quantity uint32) error {
	return cartError(s.db.CartItem.Create().
		SetUserId(userID).SetSkuId(skuID).SetQuantity(quantity).
		OnConflictColumns(cartitem.FieldUserId, cartitem.FieldSkuId).
		AddQuantity(int32(quantity)).
		Exec(ctx))
}

// SetCartItem sets the quantity in the cart. 0 removes the item.
func (s *Service) SetCartItem(ctx context.Context, userID, skuID int64, quantity uint32) error {
	if quantity == 0 {
		_, err := s.db.CartItem.Delete().Where(cartitem.UserIdEQ(userID), cartitem.SkuIdEQ(skuID)).Exec(ctx)
		return err
	}
	return cartError(s.db.CartItem.Create().
		SetUserId(userID).SetSkuId(skuID).SetQuantity(quantity).
		OnConflictColumns(cartitem.FieldUserId, cartitem.FieldSkuId).
		UpdateNewValues().
		Exec(ctx))
}

// cartError reads the failure of the foreign key: the SKU does not exist.
func cartError(err error) error {
	if protent.IsConstraintError(err) {
		return ErrUnknownSku
	}
	return err
}

// Cart returns what a user wants to buy, with the present prices. It keeps items that
// are not available, since they may be again.
func (s *Service) Cart(ctx context.Context, userID int64) (*shopv1.Cart, error) {
	items, err := s.db.CartItem.Query().Where(cartitem.UserIdEQ(userID)).Order(cartitem.ById()).All(ctx)
	if err != nil {
		return nil, err
	}
	skus, err := s.db.CartItem.LoadSkuId(ctx, items...)
	if err != nil {
		return nil, err
	}
	products, err := s.db.Sku.LoadProductId(ctx, slices.Collect(maps.Values(skus))...)
	if err != nil {
		return nil, err
	}
	cart := &shopv1.Cart{Items: items}
	for _, item := range items {
		item.Sku = skus[item.SkuId]
		item.Product = products[item.Sku.GetProductId()]
		item.Available = item.Sku.GetEnabled() && item.Sku.GetStock() >= int64(item.Quantity) &&
			item.Product.GetStatus() == shopdb.ProductStatus_PRODUCT_STATUS_ON_SALE && item.Product.GetDeletedAt() == nil
		if item.Available {
			cart.Amount += item.Sku.Price * int64(item.Quantity)
		}
	}
	return cart, nil
}
