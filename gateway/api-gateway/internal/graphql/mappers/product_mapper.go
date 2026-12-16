package maps

import (
	"strings"

	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
)

func MapProductVariant(v *productpb.ProductVariant) *model.ProductVariant {
	if v == nil {
		return nil
	}

	var attrJSON *string
	if v.AttributesJson != "" {
		attrJSON = &v.AttributesJson
	}

	var createdAt *string
	if v.CreatedAt != "" {
		createdAt = &v.CreatedAt
	}

	var updatedAt *string
	if v.UpdatedAt != "" {
		updatedAt = &v.UpdatedAt
	}

	var deletedAt *string
	if v.DeletedAt != "" {
		deletedAt = &v.DeletedAt
	}

	availQty := int(v.Stock)
	if availQty < 0 {
		availQty = 0
	}

	return &model.ProductVariant{
		ID:                v.Id,
		ProductID:         v.ProductId,
		Sku:               v.Sku,
		Name:              v.Name,
		Price:             v.Price,
		Mrp:               v.Mrp,
		Stock:             int(v.Stock),
		AvailableQuantity: availQty,
		AttributesJSON:    attrJSON,
		Status:            model.ProductStatus(v.Status),
		CreatedAt:         createdAt,
		UpdatedAt:         updatedAt,
		DeletedAt:         deletedAt,
	}
}

func MapProductVariants(variants []*productpb.ProductVariant) []*model.ProductVariant {
	if variants == nil {
		return []*model.ProductVariant{}
	}
	res := make([]*model.ProductVariant, 0, len(variants))
	for _, v := range variants {
		if v != nil {
			res = append(res, MapProductVariant(v))
		}
	}
	return res
}

func MapProduct(p *productpb.Product) *model.Product {
	if p == nil {
		return nil
	}

	var desc *string
	if p.Description != "" {
		desc = &p.Description
	}

	var createdAt *string
	if p.CreatedAt != "" {
		createdAt = &p.CreatedAt
	}

	var updatedAt *string
	if p.UpdatedAt != "" {
		updatedAt = &p.UpdatedAt
	}

	var deletedAt *string
	if p.DeletedAt != "" {
		deletedAt = &p.DeletedAt
	}

	name := p.Name
	if name == "" && p.Productname != "" {
		name = p.Productname
	}

	var imgURL *string
	if p.ImageUrl != "" {
		imgURL = &p.ImageUrl
	}

	isExchangeEligible := p.IsExchangeEligible
	maxExchangeDiscount := p.MaxExchangeDiscount

	var brand *string
	if p.Brand != "" {
		brand = &p.Brand
	}

	weightUnit := model.WeightUnitKg
	if p.WeightUnit != "" {
		weightUnit = model.WeightUnit(strings.ToUpper(strings.TrimSpace(p.WeightUnit)))
	}

	mappedVariants := MapProductVariants(p.Variants)
	availQty := 0
	for _, mv := range mappedVariants {
		if mv != nil && mv.AvailableQuantity > 0 {
			availQty += mv.AvailableQuantity
		}
	}

	return &model.Product{
		ID:                  p.Id,
		StoreID:             p.StoreId,
		CategoryID:          p.CategoryId,
		Sku:                 p.Sku,
		Name:                name,
		Description:         desc,
		Price:               p.Price,
		Mrp:                 p.Mrp,
		Tax:                 p.Tax,
		Weight:              p.Weight,
		WeightUnit:          weightUnit,
		AvailableQuantity:   availQty,
		Brand:               brand,
		Status:              model.ProductStatus(p.Status),
		ImageURL:            imgURL,
		Images:              p.Images,
		Variants:            mappedVariants,
		AvgRating:           p.AvgRating,
		IsExchangeEligible:  &isExchangeEligible,
		MaxExchangeDiscount: &maxExchangeDiscount,
		CreatedAt:           createdAt,
		UpdatedAt:           updatedAt,
		DeletedAt:           deletedAt,
	}
}

func MapProducts(products []*productpb.Product) []*model.Product {
	if products == nil {
		return []*model.Product{}
	}
	res := make([]*model.Product, 0, len(products))
	for _, p := range products {
		if p != nil {
			res = append(res, MapProduct(p))
		}
	}
	return res
}

func MapProductReport(r *productpb.ProductReport) *model.ProductReport {
	if r == nil {
		return nil
	}
	var desc *string
	if r.Description != "" {
		desc = &r.Description
	}
	var createdAt *string
	if r.CreatedAt != "" {
		createdAt = &r.CreatedAt
	}
	var updatedAt *string
	if r.UpdatedAt != "" {
		updatedAt = &r.UpdatedAt
	}
	return &model.ProductReport{
		ID:          r.Id,
		ProductID:   r.ProductId,
		ReporterID:  r.ReporterId,
		Reason:      model.ProductReportReason(r.Reason),
		Description: desc,
		Status:      model.ProductReportStatus(r.Status),
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
	}
}

func MapProductReports(reports []*productpb.ProductReport) []*model.ProductReport {
	if reports == nil {
		return []*model.ProductReport{}
	}
	res := make([]*model.ProductReport, 0, len(reports))
	for _, r := range reports {
		if r != nil {
			res = append(res, MapProductReport(r))
		}
	}
	return res
}

func MapProductSearchFacets(f *productpb.ProductSearchFacets) *model.ProductSearchFacets {
	if f == nil {
		return nil
	}

	categories := make([]*model.CategoryFacetCount, 0, len(f.GetCategories()))
	for _, c := range f.GetCategories() {
		if c != nil {
			categories = append(categories, &model.CategoryFacetCount{
				CategoryID: c.GetCategoryId(),
				Count:      int(c.GetCount()),
			})
		}
	}

	brands := make([]*model.BrandFacetCount, 0, len(f.GetBrands()))
	for _, b := range f.GetBrands() {
		if b != nil {
			brands = append(brands, &model.BrandFacetCount{
				Brand: b.GetBrand(),
				Count: int(b.GetCount()),
			})
		}
	}

	ratings := make([]*model.RatingFacetCount, 0, len(f.GetRatings()))
	for _, r := range f.GetRatings() {
		if r != nil {
			ratings = append(ratings, &model.RatingFacetCount{
				MinRating: int(r.GetMinRating()),
				Label:     r.GetLabel(),
				Count:     int(r.GetCount()),
			})
		}
	}

	discounts := make([]*model.DiscountFacetCount, 0, len(f.GetDiscounts()))
	for _, d := range f.GetDiscounts() {
		if d != nil {
			discounts = append(discounts, &model.DiscountFacetCount{
				MinDiscount: int(d.GetMinDiscount()),
				Label:       d.GetLabel(),
				Count:       int(d.GetCount()),
			})
		}
	}

	av := &model.AvailabilityFacetCounts{}
	if f.GetAvailability() != nil {
		av.InStock = int(f.GetAvailability().GetInStock())
		av.OutOfStock = int(f.GetAvailability().GetOutOfStock())
		av.LowStock = int(f.GetAvailability().GetLowStock())
	}

	pr := &model.PriceRangeFacet{}
	if f.GetPriceRange() != nil {
		pr.MinPrice = f.GetPriceRange().GetMinPrice()
		pr.MaxPrice = f.GetPriceRange().GetMaxPrice()
	}

	attrs := make([]*model.AttributeFacet, 0, len(f.GetAttributes()))
	for _, a := range f.GetAttributes() {
		if a == nil {
			continue
		}
		vals := make([]*model.AttributeValueFacetCount, 0, len(a.GetValues()))
		for _, v := range a.GetValues() {
			if v != nil {
				vals = append(vals, &model.AttributeValueFacetCount{
					Value: v.GetValue(),
					Count: int(v.GetCount()),
				})
			}
		}
		attrs = append(attrs, &model.AttributeFacet{
			Key:    a.GetKey(),
			Values: vals,
		})
	}

	return &model.ProductSearchFacets{
		Categories:            categories,
		Brands:                brands,
		Ratings:               ratings,
		Discounts:             discounts,
		Availability:          av,
		ExchangeEligibleCount: int(f.GetExchangeEligibleCount()),
		PriceRange:            pr,
		Attributes:            attrs,
	}
}
