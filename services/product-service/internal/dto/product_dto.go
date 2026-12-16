package dto

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/utils"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
)

type CreateVariantRequest struct {
	SKU            string  `json:"sku"`
	Name           string  `json:"name"`
	Price          float64 `json:"price"`
	MRP            float64 `json:"mrp"`
	Stock          int     `json:"stock"`
	AttributesJSON string  `json:"attributes_json"`
}

type CreateProductRequest struct {
	StoreID             string                 `json:"store_id"`
	CategoryID          string                 `json:"category_id"`
	SKU                 string                 `json:"sku"`
	Name                string                 `json:"name"`
	Description         string                 `json:"description"`
	Price               float64                `json:"price"`
	MRP                 float64                `json:"mrp"`
	Tax                 float64                `json:"tax"`
	Weight              float64                `json:"weight"`
	WeightUnit          string                 `json:"weight_unit"`
	Brand               string                 `json:"brand"`
	Status              string                 `json:"status"`
	ImageURL            string                 `json:"image_url,omitempty"`
	IsExchangeEligible  bool                   `json:"is_exchange_eligible"`
	MaxExchangeDiscount float64                `json:"max_exchange_discount"`
	Images              []string               `json:"images"`
	Variants            []CreateVariantRequest `json:"variants"`
}

func (r *CreateProductRequest) Validate() error {
	r.StoreID = strings.TrimSpace(r.StoreID)
	if r.StoreID == "" {
		return appErrors.InvalidArgument("store_id is required")
	}
	if _, err := uuid.Parse(r.StoreID); err != nil {
		return appErrors.InvalidArgument("store_id must be a valid UUID")
	}

	r.CategoryID = strings.TrimSpace(r.CategoryID)
	if r.CategoryID == "" {
		return appErrors.InvalidArgument("category_id is required")
	}
	if _, err := uuid.Parse(r.CategoryID); err != nil {
		return appErrors.InvalidArgument("category_id must be a valid UUID")
	}

	r.SKU = strings.TrimSpace(r.SKU)
	if r.SKU == "" {
		r.SKU = utils.GenerateSKU()
	}

	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return appErrors.InvalidArgument("product name is required")
	}

	r.Brand = strings.TrimSpace(r.Brand)

	if r.Price < 0 {
		return appErrors.InvalidArgument("price cannot be negative")
	}

	if r.MRP < r.Price {
		return appErrors.InvalidArgument("MRP must be greater than or equal to price")
	}

	if r.Tax < 0 {
		return appErrors.InvalidArgument("tax cannot be negative")
	}

	if r.Weight < 0 {
		return appErrors.InvalidArgument("weight cannot be negative")
	}

	wu, err := model.NormalizeWeightUnit(r.WeightUnit)
	if err != nil {
		return err
	}
	r.WeightUnit = string(wu)

	if r.Status != "" {
		st := model.ProductStatus(strings.ToUpper(strings.TrimSpace(r.Status)))
		if !st.IsValid() {
			return appErrors.InvalidArgument("invalid product status")
		}
		r.Status = string(st)
	} else {
		r.Status = string(model.StatusInStock)
	}

	seenSKUs := make(map[string]bool)
	seenSKUs[r.SKU] = true

	for i, v := range r.Variants {
		v.SKU = strings.TrimSpace(v.SKU)
		v.Name = strings.TrimSpace(v.Name)
		if v.SKU == "" {
			v.SKU = utils.GenerateSKU()
		}
		if v.Name == "" {
			return appErrors.InvalidArgument("variant name is required")
		}
		if seenSKUs[v.SKU] {
			return appErrors.InvalidArgument("duplicate variant SKU in request: " + v.SKU)
		}
		seenSKUs[v.SKU] = true

		if v.Price < 0 {
			return appErrors.InvalidArgument("variant price cannot be negative")
		}
		if v.MRP < v.Price {
			return appErrors.InvalidArgument("variant MRP must be greater than or equal to price")
		}
		if v.Stock < 0 {
			return appErrors.InvalidArgument("variant stock cannot be negative")
		}
		if v.AttributesJSON != "" && !json.Valid([]byte(v.AttributesJSON)) {
			return appErrors.InvalidArgument("invalid variant attributes json")
		}
		r.Variants[i] = v
	}

	return nil
}

type UpdateVariantRequest struct {
	ID             string  `json:"id"`
	SKU            string  `json:"sku"`
	Name           string  `json:"name"`
	Price          float64 `json:"price"`
	MRP            float64 `json:"mrp"`
	Stock          int     `json:"stock"`
	AttributesJSON string  `json:"attributes_json"`
	Status         string  `json:"status"`
}

type UpdateProductRequest struct {
	ID                  string                 `json:"id"`
	Name                *string                `json:"name,omitempty"`
	Description         *string                `json:"description,omitempty"`
	Price               *float64               `json:"price,omitempty"`
	MRP                 *float64               `json:"mrp,omitempty"`
	Tax                 *float64               `json:"tax,omitempty"`
	Weight              *float64               `json:"weight,omitempty"`
	WeightUnit          *string                `json:"weight_unit,omitempty"`
	Brand               *string                `json:"brand,omitempty"`
	Status              *string                `json:"status,omitempty"`
	CategoryID          *string                `json:"category_id,omitempty"`
	ImageURL            *string                `json:"image_url,omitempty"`
	IsExchangeEligible  *bool                  `json:"is_exchange_eligible,omitempty"`
	MaxExchangeDiscount *float64               `json:"max_exchange_discount,omitempty"`
	Images              []string               `json:"images,omitempty"`
	Variants            []UpdateVariantRequest `json:"variants,omitempty"`
}

func (r *UpdateProductRequest) Validate() error {
	r.ID = strings.TrimSpace(r.ID)
	if r.ID == "" {
		return appErrors.InvalidArgument("product id is required")
	}
	if _, err := uuid.Parse(r.ID); err != nil {
		return appErrors.InvalidArgument("product id must be a valid UUID")
	}

	if r.Name != nil {
		n := strings.TrimSpace(*r.Name)
		if n == "" {
			return appErrors.InvalidArgument("product name cannot be empty")
		}
		r.Name = &n
	}

	if r.Brand != nil {
		b := strings.TrimSpace(*r.Brand)
		r.Brand = &b
	}

	if r.CategoryID != nil {
		c := strings.TrimSpace(*r.CategoryID)
		if c == "" {
			return appErrors.InvalidArgument("category_id cannot be empty")
		}
		if _, err := uuid.Parse(c); err != nil {
			return appErrors.InvalidArgument("category_id must be a valid UUID")
		}
		r.CategoryID = &c
	}

	if r.Price != nil && *r.Price < 0 {
		return appErrors.InvalidArgument("price cannot be negative")
	}

	if r.Price != nil && r.MRP != nil && *r.MRP < *r.Price {
		return appErrors.InvalidArgument("MRP must be greater than or equal to price")
	}

	if r.Tax != nil && *r.Tax < 0 {
		return appErrors.InvalidArgument("tax cannot be negative")
	}

	if r.Weight != nil && *r.Weight < 0 {
		return appErrors.InvalidArgument("weight cannot be negative")
	}

	if r.WeightUnit != nil {
		wu, err := model.NormalizeWeightUnit(*r.WeightUnit)
		if err != nil {
			return err
		}
		s := string(wu)
		r.WeightUnit = &s
	}

	if r.Status != nil {
		st := model.ProductStatus(strings.ToUpper(strings.TrimSpace(*r.Status)))
		if !st.IsValid() {
			return appErrors.InvalidArgument("invalid product status")
		}
		sStr := string(st)
		r.Status = &sStr
	}

	seenSKUs := make(map[string]bool)
	for i, v := range r.Variants {
		v.ID = strings.TrimSpace(v.ID)
		if v.ID != "" {
			if _, err := uuid.Parse(v.ID); err != nil {
				return appErrors.InvalidArgument("variant id must be a valid UUID")
			}
		}
		v.SKU = strings.TrimSpace(v.SKU)
		v.Name = strings.TrimSpace(v.Name)
		if v.SKU != "" {
			if seenSKUs[v.SKU] {
				return appErrors.InvalidArgument("duplicate variant SKU in request: " + v.SKU)
			}
			seenSKUs[v.SKU] = true
		}
		if v.Price < 0 {
			return appErrors.InvalidArgument("variant price cannot be negative")
		}
		if v.MRP < v.Price {
			return appErrors.InvalidArgument("variant MRP must be greater than or equal to price")
		}
		if v.Stock < 0 {
			return appErrors.InvalidArgument("variant stock cannot be negative")
		}
		if v.AttributesJSON != "" && !json.Valid([]byte(v.AttributesJSON)) {
			return appErrors.InvalidArgument("invalid variant attributes json")
		}
		if v.Status != "" {
			st := model.ProductStatus(strings.ToUpper(strings.TrimSpace(v.Status)))
			if !st.IsValid() {
				return appErrors.InvalidArgument("invalid variant status")
			}
			v.Status = string(st)
		}
		r.Variants[i] = v
	}

	return nil
}

const (
	AvailabilityInStock    = "IN_STOCK"
	AvailabilityOutOfStock = "OUT_OF_STOCK"
	AvailabilityLowStock   = "LOW_STOCK"

	SortByRelevance   = "RELEVANCE"
	SortByPrice       = "PRICE"
	SortByPriceAsc    = "PRICE_ASC"
	SortByPriceDesc   = "PRICE_DESC"
	SortByRating      = "RATING"
	SortByRatingDesc  = "RATING_DESC"
	SortByNewest      = "NEWEST"
	SortByBestselling = "BESTSELLING"
	SortByPopularity  = "POPULARITY"

	SortOrderAsc  = "ASC"
	SortOrderDesc = "DESC"
)

type AttributeFilter struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type ListProductsRequest struct {
	Limit              int32             `json:"limit"`
	Offset             int32             `json:"offset"`
	CategoryID         string            `json:"category_id"`
	StoreID            string            `json:"store_id"`
	Status             string            `json:"status"`
	Brand              *string           `json:"brand,omitempty"`
	MinPrice           *float64          `json:"min_price,omitempty"`
	MaxPrice           *float64          `json:"max_price,omitempty"`
	MinRating          *float64          `json:"min_rating,omitempty"`
	MinDiscount        *float64          `json:"min_discount,omitempty"`
	Availability       *string           `json:"availability,omitempty"`
	IsExchangeEligible *bool             `json:"is_exchange_eligible,omitempty"`
	Attributes         []AttributeFilter `json:"attributes,omitempty"`
	SortBy             *string           `json:"sort_by,omitempty"`
	SortOrder          *string           `json:"sort_order,omitempty"`
}

type SearchProductsRequest struct {
	Query              string            `json:"query"`
	Limit              int32             `json:"limit"`
	Offset             int32             `json:"offset"`
	CategoryID         string            `json:"category_id"`
	StoreID            string            `json:"store_id"`
	Brand              *string           `json:"brand,omitempty"`
	MinPrice           *float64          `json:"min_price,omitempty"`
	MaxPrice           *float64          `json:"max_price,omitempty"`
	MinRating          *float64          `json:"min_rating,omitempty"`
	MinDiscount        *float64          `json:"min_discount,omitempty"`
	Availability       *string           `json:"availability,omitempty"`
	Status             *string           `json:"status,omitempty"`
	IsExchangeEligible *bool             `json:"is_exchange_eligible,omitempty"`
	Attributes         []AttributeFilter `json:"attributes,omitempty"`
	SortBy             *string           `json:"sort_by,omitempty"`
	SortOrder          *string           `json:"sort_order,omitempty"`
}

type filterValidationParams struct {
	categoryID   *string
	storeID      *string
	brand        **string
	minPrice     *float64
	maxPrice     *float64
	minRating    *float64
	minDiscount  *float64
	availability **string
	attributes   *[]AttributeFilter
	sortBy       **string
	sortOrder    **string
	limit        *int32
	offset       *int32
}

func validateCommonProductFilters(p filterValidationParams) error {
	*p.categoryID = strings.TrimSpace(*p.categoryID)
	if *p.categoryID != "" {
		if _, err := uuid.Parse(*p.categoryID); err != nil {
			return appErrors.InvalidArgument("category_id must be a valid UUID")
		}
	}
	*p.storeID = strings.TrimSpace(*p.storeID)
	if *p.storeID != "" {
		if _, err := uuid.Parse(*p.storeID); err != nil {
			return appErrors.InvalidArgument("store_id must be a valid UUID")
		}
	}
	if *p.brand != nil {
		b := strings.TrimSpace(**p.brand)
		if b == "" {
			return appErrors.InvalidArgument("brand filter cannot be empty")
		}
		if len(b) > 100 {
			return appErrors.InvalidArgument("brand filter cannot exceed 100 characters")
		}
		*p.brand = &b
	}
	if p.minPrice != nil {
		if math.IsNaN(*p.minPrice) || math.IsInf(*p.minPrice, 0) || *p.minPrice < 0 {
			return appErrors.InvalidArgument("min_price must be a non-negative finite number")
		}
	}
	if p.maxPrice != nil {
		if math.IsNaN(*p.maxPrice) || math.IsInf(*p.maxPrice, 0) || *p.maxPrice < 0 {
			return appErrors.InvalidArgument("max_price must be a non-negative finite number")
		}
	}
	if p.minPrice != nil && p.maxPrice != nil && *p.minPrice > *p.maxPrice {
		return appErrors.InvalidArgument("min_price cannot be greater than max_price")
	}
	if p.minRating != nil {
		if math.IsNaN(*p.minRating) || math.IsInf(*p.minRating, 0) || *p.minRating < 0 || *p.minRating > 5 {
			return appErrors.InvalidArgument("min_rating must be between 0 and 5")
		}
	}
	if p.minDiscount != nil {
		if math.IsNaN(*p.minDiscount) || math.IsInf(*p.minDiscount, 0) || *p.minDiscount < 0 || *p.minDiscount > 100 {
			return appErrors.InvalidArgument("min_discount must be between 0 and 100")
		}
	}
	if *p.availability != nil {
		av := strings.ToUpper(strings.TrimSpace(**p.availability))
		switch av {
		case AvailabilityInStock, AvailabilityOutOfStock, AvailabilityLowStock:
			*p.availability = &av
		default:
			return appErrors.InvalidArgument("invalid availability filter: allowed values are IN_STOCK, OUT_OF_STOCK, LOW_STOCK")
		}
	}
	if len(*p.attributes) > 20 {
		return appErrors.InvalidArgument("too many attribute filters (maximum 20)")
	}
	seenKeys := make(map[string]bool, len(*p.attributes))
	for i, attr := range *p.attributes {
		k := strings.TrimSpace(attr.Key)
		v := strings.TrimSpace(attr.Value)
		if k == "" || v == "" {
			return appErrors.InvalidArgument("attribute filter key and value cannot be empty")
		}
		if len(k) > 64 || len(v) > 255 {
			return appErrors.InvalidArgument("attribute filter key or value exceeds maximum length")
		}
		lowerK := strings.ToLower(k)
		if seenKeys[lowerK] {
			return appErrors.InvalidArgument("duplicate attribute filter key: " + k)
		}
		seenKeys[lowerK] = true
		(*p.attributes)[i] = AttributeFilter{Key: k, Value: v}
	}
	if *p.sortBy != nil {
		sb := strings.ToUpper(strings.TrimSpace(**p.sortBy))
		switch sb {
		case SortByRelevance, SortByPrice, SortByPriceAsc, SortByPriceDesc, SortByRating, SortByRatingDesc, SortByNewest, SortByBestselling, SortByPopularity:
			*p.sortBy = &sb
		default:
			return appErrors.InvalidArgument("invalid sort_by: allowed values are RELEVANCE, PRICE, PRICE_ASC, PRICE_DESC, RATING, RATING_DESC, NEWEST, BESTSELLING, POPULARITY")
		}
	}
	if *p.sortOrder != nil {
		so := strings.ToUpper(strings.TrimSpace(**p.sortOrder))
		switch so {
		case SortOrderAsc, SortOrderDesc:
			*p.sortOrder = &so
		default:
			return appErrors.InvalidArgument("invalid sort_order: allowed values are ASC, DESC")
		}
	}
	if *p.limit <= 0 {
		*p.limit = 50
	} else if *p.limit > 100 {
		*p.limit = 100
	}
	if *p.offset < 0 {
		*p.offset = 0
	}
	return nil
}

func (r *ListProductsRequest) Validate() error {
	r.Status = strings.TrimSpace(r.Status)
	if r.Status != "" {
		st := model.ProductStatus(strings.ToUpper(r.Status))
		if !st.IsValid() {
			return appErrors.InvalidArgument("invalid product status")
		}
		r.Status = string(st)
	}
	return validateCommonProductFilters(filterValidationParams{
		categoryID:   &r.CategoryID,
		storeID:      &r.StoreID,
		brand:        &r.Brand,
		minPrice:     r.MinPrice,
		maxPrice:     r.MaxPrice,
		minRating:    r.MinRating,
		minDiscount:  r.MinDiscount,
		availability: &r.Availability,
		attributes:   &r.Attributes,
		sortBy:       &r.SortBy,
		sortOrder:    &r.SortOrder,
		limit:        &r.Limit,
		offset:       &r.Offset,
	})
}

func (r *SearchProductsRequest) Validate() error {
	r.Query = strings.TrimSpace(r.Query)
	if r.Query == "" {
		return appErrors.InvalidArgument("search query cannot be empty")
	}
	if len(r.Query) > 255 {
		return appErrors.InvalidArgument("search query cannot exceed 255 characters")
	}
	if r.Status != nil {
		st := model.ProductStatus(strings.ToUpper(strings.TrimSpace(*r.Status)))
		if !st.IsValid() {
			return appErrors.InvalidArgument("invalid product status")
		}
		switch st {
		case model.StatusDraft, model.StatusPendingReview, model.StatusUnpublished, model.StatusSuspended, model.StatusDeleted:
			return appErrors.InvalidArgument("search status filter cannot include non-public status")
		}
		sStr := string(st)
		r.Status = &sStr
	}
	return validateCommonProductFilters(filterValidationParams{
		categoryID:   &r.CategoryID,
		storeID:      &r.StoreID,
		brand:        &r.Brand,
		minPrice:     r.MinPrice,
		maxPrice:     r.MaxPrice,
		minRating:    r.MinRating,
		minDiscount:  r.MinDiscount,
		availability: &r.Availability,
		attributes:   &r.Attributes,
		sortBy:       &r.SortBy,
		sortOrder:    &r.SortOrder,
		limit:        &r.Limit,
		offset:       &r.Offset,
	})
}

func ToProductPB(p *model.Product) *productpb.Product {
	if p == nil {
		return nil
	}

	images := make([]string, 0, len(p.Images))
	for _, img := range p.Images {
		images = append(images, img.URL)
	}

	variants := make([]*productpb.ProductVariant, 0, len(p.Variants))
	for _, v := range p.Variants {
		variants = append(variants, ToProductVariantPB(&v))
	}

	var deletedAtStr string
	if p.DeletedAt != nil {
		deletedAtStr = p.DeletedAt.Format(time.RFC3339)
	}

	return &productpb.Product{
		Id:                  p.ID,
		StoreId:             p.StoreID,
		CategoryId:          p.CategoryID,
		Sku:                 p.SKU,
		Name:                p.Name,
		Productname:         p.Name,
		Description:         p.Description,
		Price:               p.Price,
		Mrp:                 p.MRP,
		Tax:                 p.Tax,
		Status:              string(p.Status),
		Images:              images,
		Variants:            variants,
		AvgRating:           p.AvgRating,
		CreatedAt:           p.CreatedAt.Format(time.RFC3339),
		UpdatedAt:           p.UpdatedAt.Format(time.RFC3339),
		DeletedAt:           deletedAtStr,
		IsReturnable:        true,
		Weight:              p.Weight,
		WeightUnit:          weightUnitOrDefault(p.WeightUnit),
		Brand:               p.Brand,
		IsExchangeEligible:  p.IsExchangeEligible,
		MaxExchangeDiscount: p.MaxExchangeDiscount,
	}
}

func weightUnitOrDefault(u model.WeightUnit) string {
	if u == "" {
		return string(model.WeightUnitKg)
	}
	return string(u)
}

func ToProductListPB(products []*model.Product) []*productpb.Product {
	res := make([]*productpb.Product, 0, len(products))
	for _, p := range products {
		res = append(res, ToProductPB(p))
	}
	return res
}

func ToProductSearchFacetsPB(f *model.ProductSearchFacets) *productpb.ProductSearchFacets {
	if f == nil {
		return nil
	}

	cats := make([]*productpb.CategoryFacetCount, 0, len(f.Categories))
	for _, c := range f.Categories {
		cats = append(cats, &productpb.CategoryFacetCount{
			CategoryId: c.CategoryID,
			Count:      c.Count,
		})
	}

	brands := make([]*productpb.BrandFacetCount, 0, len(f.Brands))
	for _, b := range f.Brands {
		brands = append(brands, &productpb.BrandFacetCount{
			Brand: b.Brand,
			Count: b.Count,
		})
	}

	ratings := make([]*productpb.RatingFacetCount, 0, len(f.Ratings))
	for _, r := range f.Ratings {
		ratings = append(ratings, &productpb.RatingFacetCount{
			MinRating: r.MinRating,
			Label:     r.Label,
			Count:     r.Count,
		})
	}

	discounts := make([]*productpb.DiscountFacetCount, 0, len(f.Discounts))
	for _, d := range f.Discounts {
		discounts = append(discounts, &productpb.DiscountFacetCount{
			MinDiscount: d.MinDiscount,
			Label:       d.Label,
			Count:       d.Count,
		})
	}

	attrs := make([]*productpb.AttributeFacet, 0, len(f.Attributes))
	for _, a := range f.Attributes {
		vals := make([]*productpb.AttributeValueFacetCount, 0, len(a.Values))
		for _, v := range a.Values {
			vals = append(vals, &productpb.AttributeValueFacetCount{
				Value: v.Value,
				Count: v.Count,
			})
		}
		attrs = append(attrs, &productpb.AttributeFacet{
			Key:    a.Key,
			Values: vals,
		})
	}

	return &productpb.ProductSearchFacets{
		Categories: cats,
		Brands:     brands,
		Ratings:    ratings,
		Discounts:  discounts,
		Availability: &productpb.AvailabilityFacetCounts{
			InStock:    f.Availability.InStock,
			OutOfStock: f.Availability.OutOfStock,
			LowStock:   f.Availability.LowStock,
		},
		ExchangeEligibleCount: f.ExchangeEligibleCount,
		PriceRange: &productpb.PriceRangeFacet{
			MinPrice: f.PriceRange.MinPrice,
			MaxPrice: f.PriceRange.MaxPrice,
		},
		Attributes: attrs,
	}
}

func ToProductVariantPB(v *model.ProductVariant) *productpb.ProductVariant {
	if v == nil {
		return nil
	}
	var deletedAtStr string
	if v.DeletedAt != nil {
		deletedAtStr = v.DeletedAt.Format(time.RFC3339)
	}

	return &productpb.ProductVariant{
		Id:             v.ID,
		ProductId:      v.ProductID,
		Sku:            v.SKU,
		Name:           v.Name,
		Price:          v.Price,
		Mrp:            v.MRP,
		Stock:          int32(v.Stock),
		AttributesJson: v.AttributesJSON,
		Status:         string(v.Status),
		CreatedAt:      v.CreatedAt.Format(time.RFC3339),
		UpdatedAt:      v.UpdatedAt.Format(time.RFC3339),
		DeletedAt:      deletedAtStr,
	}
}

type ReportProductRequest struct {
	ProductID   string `json:"product_id"`
	ReporterID  string `json:"reporter_id"`
	Reason      string `json:"reason"`
	Description string `json:"description"`
}

func (r *ReportProductRequest) Validate() error {
	r.ProductID = strings.TrimSpace(r.ProductID)
	if r.ProductID == "" {
		return appErrors.InvalidArgument("product_id is required")
	}
	if _, err := uuid.Parse(r.ProductID); err != nil {
		return appErrors.InvalidArgument("product_id must be a valid UUID")
	}

	r.ReporterID = strings.TrimSpace(r.ReporterID)
	if r.ReporterID == "" {
		return appErrors.InvalidArgument("reporter_id is required")
	}
	if _, err := uuid.Parse(r.ReporterID); err != nil {
		return appErrors.InvalidArgument("reporter_id must be a valid UUID")
	}

	r.Reason = strings.TrimSpace(r.Reason)
	if r.Reason == "" {
		return appErrors.InvalidArgument("report reason is required")
	}

	r.Description = strings.TrimSpace(r.Description)
	if len(r.Description) > 1000 {
		return appErrors.InvalidArgument("description cannot exceed 1000 characters")
	}

	return nil
}

type ListProductReportsRequest struct {
	ProductID string   `json:"product_id"`
	StoreIDs  []string `json:"store_ids"`
	Limit     int32    `json:"limit"`
	Offset    int32    `json:"offset"`
	Status    string   `json:"status"`
}

type UpdateProductReportStatusRequest struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func (r *UpdateProductReportStatusRequest) Validate() error {
	r.ID = strings.TrimSpace(r.ID)
	if r.ID == "" {
		return appErrors.InvalidArgument("report id is required")
	}
	if _, err := uuid.Parse(r.ID); err != nil {
		return appErrors.InvalidArgument("report id must be a valid UUID")
	}

	r.Status = strings.TrimSpace(r.Status)
	if r.Status == "" {
		return appErrors.InvalidArgument("report status is required")
	}
	st, err := model.NormalizeReportStatus(r.Status)
	if err != nil {
		return err
	}
	r.Status = string(st)

	return nil
}

func ToProductReportPB(r *model.ProductReport) *productpb.ProductReport {
	if r == nil {
		return nil
	}
	return &productpb.ProductReport{
		Id:          r.ID,
		ProductId:   r.ProductID,
		ReporterId:  r.ReporterID,
		Reason:      string(r.Reason),
		Description: r.Description,
		Status:      string(r.Status),
		CreatedAt:   r.CreatedAt.Format(time.RFC3339),
		UpdatedAt:   r.UpdatedAt.Format(time.RFC3339),
	}
}

func ToProductReportListPB(reports []*model.ProductReport) []*productpb.ProductReport {
	res := make([]*productpb.ProductReport, 0, len(reports))
	for _, r := range reports {
		res = append(res, ToProductReportPB(r))
	}
	return res
}
