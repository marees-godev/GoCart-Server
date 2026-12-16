package resolvers

import (
	"context"
	"math"
	"strings"

	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
)

type validatedProductFilters struct {
	brand              *string
	minPrice           *float64
	maxPrice           *float64
	minRating          *float64
	minDiscount        *float64
	availability       *string
	isExchangeEligible *bool
	attributes         []*productpb.ProductAttributeFilter
	sortBy             *string
	sortOrder          *string
}

func validateProductFilterInputs(
	brand *string,
	minPrice *float64,
	maxPrice *float64,
	minRating *float64,
	minDiscount *float64,
	availability *model.ProductAvailabilityFilter,
	isExchangeEligible *bool,
	attributes []*model.ProductAttributeFilterInput,
	sortBy *model.ProductSortBy,
	sortOrder *model.SortOrder,
) (*validatedProductFilters, error) {
	out := &validatedProductFilters{
		isExchangeEligible: isExchangeEligible,
	}

	if brand != nil {
		b := strings.TrimSpace(*brand)
		if b == "" {
			return nil, appErrors.BadRequest("brand filter cannot be empty")
		}
		if len(b) > 100 {
			return nil, appErrors.BadRequest("brand filter cannot exceed 100 characters")
		}
		out.brand = &b
	}
	if minPrice != nil {
		if math.IsNaN(*minPrice) || math.IsInf(*minPrice, 0) || *minPrice < 0 {
			return nil, appErrors.BadRequest("minPrice must be a non-negative finite number")
		}
		out.minPrice = minPrice
	}
	if maxPrice != nil {
		if math.IsNaN(*maxPrice) || math.IsInf(*maxPrice, 0) || *maxPrice < 0 {
			return nil, appErrors.BadRequest("maxPrice must be a non-negative finite number")
		}
		out.maxPrice = maxPrice
	}
	if minPrice != nil && maxPrice != nil && *minPrice > *maxPrice {
		return nil, appErrors.BadRequest("minPrice cannot be greater than maxPrice")
	}
	if minRating != nil {
		if math.IsNaN(*minRating) || math.IsInf(*minRating, 0) || *minRating < 0 || *minRating > 5 {
			return nil, appErrors.BadRequest("minRating must be between 0 and 5")
		}
		out.minRating = minRating
	}
	if minDiscount != nil {
		if math.IsNaN(*minDiscount) || math.IsInf(*minDiscount, 0) || *minDiscount < 0 || *minDiscount > 100 {
			return nil, appErrors.BadRequest("minDiscount must be between 0 and 100")
		}
		out.minDiscount = minDiscount
	}
	if availability != nil {
		if !availability.IsValid() {
			return nil, appErrors.BadRequest("invalid availability filter")
		}
		av := string(*availability)
		out.availability = &av
	}
	if len(attributes) > 0 {
		if len(attributes) > 20 {
			return nil, appErrors.BadRequest("too many attribute filters (maximum 20)")
		}
		seenKeys := make(map[string]bool, len(attributes))
		out.attributes = make([]*productpb.ProductAttributeFilter, 0, len(attributes))
		for _, attr := range attributes {
			if attr == nil {
				return nil, appErrors.BadRequest("attribute filter cannot be null")
			}
			k := strings.TrimSpace(attr.Key)
			v := strings.TrimSpace(attr.Value)
			if k == "" || v == "" {
				return nil, appErrors.BadRequest("attribute filter key and value cannot be empty")
			}
			if len(k) > 64 || len(v) > 255 {
				return nil, appErrors.BadRequest("attribute filter key or value exceeds maximum length")
			}
			lowerK := strings.ToLower(k)
			if seenKeys[lowerK] {
				return nil, appErrors.BadRequest("duplicate attribute filter key: " + k)
			}
			seenKeys[lowerK] = true
			out.attributes = append(out.attributes, &productpb.ProductAttributeFilter{
				Key:   k,
				Value: v,
			})
		}
	}
	if sortBy != nil {
		if !sortBy.IsValid() {
			return nil, appErrors.BadRequest("invalid sortBy value")
		}
		sb := string(*sortBy)
		out.sortBy = &sb
	}
	if sortOrder != nil {
		if !sortOrder.IsValid() {
			return nil, appErrors.BadRequest("invalid sortOrder value")
		}
		so := string(*sortOrder)
		out.sortOrder = &so
	}

	return out, nil
}

func (r *Resolver) getProductClient() (productpb.ProductServiceClient, error) {
	if r.Clients != nil && r.Clients.ProductClient != nil {
		return r.Clients.ProductClient, nil
	}
	if r.ClientMgr != nil && r.ClientMgr.ProductClient != nil {
		return r.ClientMgr.ProductClient, nil
	}
	return nil, appErrors.Internal(nil, "product service client unavailable")
}

func resolveVariantStockStatus(current model.ProductStatus, stock int, lowStockThreshold int) model.ProductStatus {
	switch current {
	case model.ProductStatusPublished, model.ProductStatusInStock, model.ProductStatusLowStock, model.ProductStatusOutOfStock:
	default:
		return current
	}
	if lowStockThreshold <= 0 {
		lowStockThreshold = 5
	}
	if stock <= 0 {
		return model.ProductStatusOutOfStock
	}
	if stock <= lowStockThreshold {
		return model.ProductStatusLowStock
	}
	return model.ProductStatusInStock
}

func (r *Resolver) syncProductStockWithInventory(ctx context.Context, p *model.Product) {
	if p == nil {
		return
	}
	r.syncProductsStockWithInventory(ctx, []*model.Product{p})
}

func (r *Resolver) syncProductsStockWithInventory(ctx context.Context, products []*model.Product) {
	invClient := r.getInventoryClient()
	if invClient == nil || len(products) == 0 {
		return
	}

	var items []*inventorypb.BatchStockQueryItem
	seen := make(map[string]struct{})
	addItem := func(productID, variantID string) {
		key := productID + ":" + variantID
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		items = append(items, &inventorypb.BatchStockQueryItem{
			ProductId: productID,
			VariantId: variantID,
		})
	}

	for _, p := range products {
		if p == nil || strings.TrimSpace(p.ID) == "" {
			continue
		}
		if len(p.Variants) > 0 {
			for _, v := range p.Variants {
				if v != nil && strings.TrimSpace(v.ID) != "" {
					addItem(p.ID, v.ID)
				}
			}
		} else {
			addItem(p.ID, "")
		}
	}

	if len(items) == 0 {
		return
	}

	res, err := invClient.GetBatchStock(ctx, &inventorypb.GetBatchStockRequest{Items: items})
	if err != nil || res == nil || len(res.Stocks) == 0 {
		return
	}

	byVariant := make(map[string]*inventorypb.StockItem, len(res.Stocks))
	byProduct := make(map[string]*inventorypb.StockItem, len(res.Stocks))
	for _, st := range res.Stocks {
		if st == nil || st.ProductId == "" {
			continue
		}
		if st.VariantId != "" {
			byVariant[st.ProductId+":"+st.VariantId] = st
		} else {
			byProduct[st.ProductId] = st
		}
	}

	for _, p := range products {
		if p == nil || strings.TrimSpace(p.ID) == "" {
			continue
		}
		if len(p.Variants) > 0 {
			syncedAny := false
			totalStock := 0
			for _, v := range p.Variants {
				if v == nil || strings.TrimSpace(v.ID) == "" {
					continue
				}
				if st, ok := byVariant[p.ID+":"+v.ID]; ok {
					syncedAny = true
					qty := int(st.AvailableQuantity)
					if qty < 0 {
						qty = 0
					}
					threshold := int(st.LowStockThreshold)
					v.Stock = qty
					v.AvailableQuantity = qty
					v.LowStockThreshold = &threshold
					v.Status = resolveVariantStockStatus(v.Status, v.Stock, threshold)
				} else if v.AvailableQuantity < 0 {
					v.AvailableQuantity = 0
				}
				totalStock += v.AvailableQuantity
			}
			p.AvailableQuantity = totalStock
			if syncedAny {
				if totalStock <= 0 {
					if p.Status == model.ProductStatusPublished || p.Status == model.ProductStatusInStock || p.Status == model.ProductStatusLowStock {
						p.Status = model.ProductStatusOutOfStock
					}
				} else if p.Status == model.ProductStatusOutOfStock {
					p.Status = model.ProductStatusPublished
				}
			}
			continue
		}

		if st, ok := byProduct[p.ID]; ok {
			qty := int(st.AvailableQuantity)
			if qty < 0 {
				qty = 0
			}
			p.AvailableQuantity = qty
			if st.AvailableQuantity <= 0 {
				if p.Status == model.ProductStatusPublished || p.Status == model.ProductStatusInStock || p.Status == model.ProductStatusLowStock {
					p.Status = model.ProductStatusOutOfStock
				}
			} else if p.Status == model.ProductStatusOutOfStock {
				p.Status = model.ProductStatusPublished
			}
		}
	}
}
