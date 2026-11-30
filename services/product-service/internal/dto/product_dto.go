package dto

import (
	"encoding/json"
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

type ListProductsRequest struct {
	Limit      int32  `json:"limit"`
	Offset     int32  `json:"offset"`
	CategoryID string `json:"category_id"`
	StoreID    string `json:"store_id"`
	Status     string `json:"status"`
}

type SearchProductsRequest struct {
	Query      string `json:"query"`
	Limit      int32  `json:"limit"`
	Offset     int32  `json:"offset"`
	CategoryID string `json:"category_id"`
	StoreID    string `json:"store_id"`
}

func (r *SearchProductsRequest) Validate() error {
	r.Query = strings.TrimSpace(r.Query)
	if r.Query == "" {
		return appErrors.InvalidArgument("search query cannot be empty")
	}
	if len(r.Query) > 255 {
		return appErrors.InvalidArgument("search query cannot exceed 255 characters")
	}
	r.CategoryID = strings.TrimSpace(r.CategoryID)
	if r.CategoryID != "" {
		if _, err := uuid.Parse(r.CategoryID); err != nil {
			return appErrors.InvalidArgument("category_id must be a valid UUID")
		}
	}
	r.StoreID = strings.TrimSpace(r.StoreID)
	if r.StoreID != "" {
		if _, err := uuid.Parse(r.StoreID); err != nil {
			return appErrors.InvalidArgument("store_id must be a valid UUID")
		}
	}
	if r.Limit <= 0 {
		r.Limit = 50
	} else if r.Limit > 100 {
		r.Limit = 100
	}
	if r.Offset < 0 {
		r.Offset = 0
	}
	return nil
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
		Brand:               p.Brand,
		IsExchangeEligible:  p.IsExchangeEligible,
		MaxExchangeDiscount: p.MaxExchangeDiscount,
	}
}

func ToProductListPB(products []*model.Product) []*productpb.Product {
	res := make([]*productpb.Product, 0, len(products))
	for _, p := range products {
		res = append(res, ToProductPB(p))
	}
	return res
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
