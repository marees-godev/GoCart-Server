package resolvers

import (
	"math"
	"strings"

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
