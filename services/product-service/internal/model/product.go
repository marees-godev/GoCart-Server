package model

import (
	"strings"
	"time"

	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
)

type WeightUnit string

const (
	WeightUnitKg   WeightUnit = "KG"
	WeightUnitGram WeightUnit = "GRAM"
)

func NormalizeWeightUnit(raw string) (WeightUnit, error) {
	clean := strings.ToUpper(strings.TrimSpace(raw))
	switch clean {
	case "", "KG", "KILOGRAM", "KILOGRAMS":
		return WeightUnitKg, nil
	case "GRAM", "GRAMS", "G":
		return WeightUnitGram, nil
	default:
		return "", appErrors.InvalidArgument("invalid weight_unit: must be KG or GRAM")
	}
}

func ConvertWeight(value float64, from, to WeightUnit) float64 {
	if from == "" {
		from = WeightUnitKg
	}
	if to == "" {
		to = WeightUnitKg
	}
	if from == to {
		return value
	}
	if from == WeightUnitKg && to == WeightUnitGram {
		return value * 1000.0
	}
	if from == WeightUnitGram && to == WeightUnitKg {
		return value / 1000.0
	}
	return value
}

type ProductStatus = productpb.ProductStatus

const (
	StatusDraft         = productpb.StatusDraft
	StatusPendingReview = productpb.StatusPendingReview
	StatusPublished     = productpb.StatusPublished
	StatusUnpublished   = productpb.StatusUnpublished
	StatusSuspended     = productpb.StatusSuspended
	StatusDeleted       = productpb.StatusDeleted

	// Legacy / Inventory compatibility statuses
	StatusInStock      = productpb.StatusInStock
	StatusOutOfStock   = productpb.StatusOutOfStock
	StatusLowStock     = productpb.StatusLowStock
	StatusReserved     = productpb.StatusReserved
	StatusDiscontinued = productpb.StatusDiscontinued
)

type Product struct {
	ID                  string           `json:"id" db:"id"`
	StoreID             string           `json:"store_id" db:"store_id"`
	CategoryID          string           `json:"category_id" db:"category_id"`
	SKU                 string           `json:"sku" db:"sku"`
	Name                string           `json:"name" db:"name"`
	Description         string           `json:"description" db:"description"`
	Price               float64          `json:"price" db:"price"`
	MRP                 float64          `json:"mrp" db:"mrp"`
	Tax                 float64          `json:"tax" db:"tax"`
	Currency            string           `json:"currency" db:"currency"`
	Status              ProductStatus    `json:"status" db:"status"`
	ImageURL            string           `json:"image_url,omitempty" db:"image_url"`
	AvgRating           float64          `json:"avg_rating" db:"avg_rating"`
	SalesCount          int              `json:"sales_count,omitempty" db:"sales_count"`
	Brand               string           `json:"brand" db:"brand"`
	Weight              float64          `json:"weight" db:"weight"`
	WeightUnit          WeightUnit       `json:"weight_unit" db:"weight_unit"`
	IsExchangeEligible  bool             `json:"is_exchange_eligible" db:"is_exchange_eligible"`
	MaxExchangeDiscount float64          `json:"max_exchange_discount" db:"max_exchange_discount"`
	Images              []ProductImage   `json:"images,omitempty"`
	Variants            []ProductVariant `json:"variants,omitempty"`
	CreatedAt           time.Time        `json:"created_at" db:"created_at"`
	UpdatedAt           time.Time        `json:"updated_at" db:"updated_at"`
	DeletedAt           *time.Time       `json:"deleted_at,omitempty" db:"deleted_at"`
}

func (p *Product) WeightInGrams() float64 {
	if p == nil {
		return 0
	}
	switch p.WeightUnit {
	case WeightUnitGram:
		return p.Weight
	case WeightUnitKg:
		return p.Weight * 1000.0
	default:
		if p.Weight > 0 && p.Weight <= 50 {
			return p.Weight * 1000.0
		}
		return p.Weight
	}
}

func (p *Product) ValidateForPublishing() error {
	if p == nil {
		return appErrors.BadRequest("product is nil")
	}
	if p.Name == "" {
		return appErrors.BadRequest("product name is required for publishing")
	}
	if p.Price <= 0 {
		return appErrors.BadRequest("product price must be greater than zero for publishing")
	}
	if p.CategoryID == "" {
		return appErrors.BadRequest("product category is required for publishing")
	}
	if p.ImageURL == "" && len(p.Images) == 0 {
		return appErrors.BadRequest("at least one product image is required for publishing")
	}
	return nil
}

type ProductImage struct {
	ID           string    `json:"id" db:"id"`
	ProductID    string    `json:"product_id" db:"product_id"`
	URL          string    `json:"url" db:"url"`
	AltText      string    `json:"alt_text,omitempty" db:"alt_text"`
	IsPrimary    bool      `json:"is_primary" db:"is_primary"`
	DisplayOrder int       `json:"display_order" db:"display_order"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
}

type ProductVariant struct {
	ID             string        `json:"id" db:"id"`
	ProductID      string        `json:"product_id" db:"product_id"`
	SKU            string        `json:"sku" db:"sku"`
	Name           string        `json:"name" db:"name"`
	Price          float64       `json:"price" db:"price"`
	MRP            float64       `json:"mrp" db:"mrp"`
	Stock          int           `json:"stock" db:"stock"`
	AttributesJSON string        `json:"attributes_json,omitempty" db:"attributes"`
	Status         ProductStatus `json:"status" db:"status"`
	CreatedAt      time.Time     `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at" db:"updated_at"`
	DeletedAt      *time.Time    `json:"deleted_at,omitempty" db:"deleted_at"`
}

type CategoryFacetCount struct {
	CategoryID string `json:"category_id"`
	Count      int32  `json:"count"`
}

type BrandFacetCount struct {
	Brand string `json:"brand"`
	Count int32  `json:"count"`
}

type RatingFacetCount struct {
	MinRating int32  `json:"min_rating"`
	Label     string `json:"label"`
	Count     int32  `json:"count"`
}

type DiscountFacetCount struct {
	MinDiscount int32  `json:"min_discount"`
	Label       string `json:"label"`
	Count       int32  `json:"count"`
}

type AvailabilityFacetCounts struct {
	InStock    int32 `json:"in_stock"`
	OutOfStock int32 `json:"out_of_stock"`
	LowStock   int32 `json:"low_stock"`
}

type PriceRangeFacet struct {
	MinPrice float64 `json:"min_price"`
	MaxPrice float64 `json:"max_price"`
}

type AttributeValueFacetCount struct {
	Value string `json:"value"`
	Count int32  `json:"count"`
}

type AttributeFacet struct {
	Key    string                     `json:"key"`
	Values []AttributeValueFacetCount `json:"values"`
}

type ProductSearchFacets struct {
	Categories            []CategoryFacetCount    `json:"categories"`
	Brands                []BrandFacetCount       `json:"brands"`
	Ratings               []RatingFacetCount      `json:"ratings"`
	Discounts             []DiscountFacetCount    `json:"discounts"`
	Availability          AvailabilityFacetCounts `json:"availability"`
	ExchangeEligibleCount int32                   `json:"exchange_eligible_count"`
	PriceRange            PriceRangeFacet         `json:"price_range"`
	Attributes            []AttributeFacet        `json:"attributes"`
}

type ProductListResult struct {
	Products []*Product           `json:"products"`
	Total    int32                `json:"total"`
	Facets   *ProductSearchFacets `json:"facets,omitempty"`
}
