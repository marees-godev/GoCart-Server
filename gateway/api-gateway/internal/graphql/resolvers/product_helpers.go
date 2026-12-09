package resolvers

import (
	"context"
	"math"
	"strings"
	"sync"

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

func (r *Resolver) syncProductStockWithInventory(ctx context.Context, p *model.Product) {
	invClient := r.getInventoryClient()
	if invClient == nil || p == nil || strings.TrimSpace(p.ID) == "" {
		return
	}

	if len(p.Variants) > 0 {
		syncedAny := false
		totalStock := 0
		for _, v := range p.Variants {
			if v == nil || strings.TrimSpace(v.ID) == "" {
				continue
			}
			res, err := invClient.GetStock(ctx, &inventorypb.GetStockRequest{
				ProductId: p.ID,
				VariantId: v.ID,
			})
			if err == nil && res != nil && res.Stock != nil {
				syncedAny = true
				v.Stock = int(res.Stock.AvailableQuantity)
				if v.Stock <= 0 {
					if v.Status == model.ProductStatusPublished || v.Status == model.ProductStatusInStock || v.Status == model.ProductStatusLowStock {
						v.Status = model.ProductStatusOutOfStock
					}
				} else if v.Status == model.ProductStatusOutOfStock {
					v.Status = model.ProductStatusInStock
				}
			}
			totalStock += v.Stock
		}
		if syncedAny {
			if totalStock <= 0 {
				if p.Status == model.ProductStatusPublished || p.Status == model.ProductStatusInStock || p.Status == model.ProductStatusLowStock {
					p.Status = model.ProductStatusOutOfStock
				}
			} else if p.Status == model.ProductStatusOutOfStock {
				p.Status = model.ProductStatusPublished
			}
		}
		return
	}

	res, err := invClient.GetStock(ctx, &inventorypb.GetStockRequest{
		ProductId: p.ID,
	})
	if err == nil && res != nil && res.Stock != nil {
		if res.Stock.AvailableQuantity <= 0 {
			if p.Status == model.ProductStatusPublished || p.Status == model.ProductStatusInStock || p.Status == model.ProductStatusLowStock {
				p.Status = model.ProductStatusOutOfStock
			}
		} else if p.Status == model.ProductStatusOutOfStock {
			p.Status = model.ProductStatusPublished
		}
	}
}

func (r *Resolver) syncProductsStockWithInventory(ctx context.Context, products []*model.Product) {
	if r.getInventoryClient() == nil || len(products) == 0 {
		return
	}
	if len(products) == 1 {
		r.syncProductStockWithInventory(ctx, products[0])
		return
	}

	const maxWorkers = 10
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	for _, p := range products {
		if p == nil {
			continue
		}
		wg.Add(1)
		go func(prod *model.Product) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r.syncProductStockWithInventory(ctx, prod)
		}(p)
	}
	wg.Wait()
}
