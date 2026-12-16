package dto_test

import (
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
)

func TestCreateProductRequest_AutoGenerateSKU(t *testing.T) {
	req := dto.CreateProductRequest{
		StoreID:    uuid.New().String(),
		CategoryID: uuid.New().String(),
		Name:       "Test Product",
		Price:      100.0,
		MRP:        120.0,
		SKU:        "", // Empty SKU should be auto-generated
		Variants: []dto.CreateVariantRequest{
			{
				Name:  "Variant 1",
				Price: 100.0,
				MRP:   120.0,
				SKU:   "", // Empty Variant SKU should be auto-generated
			},
		},
	}

	if err := req.Validate(); err != nil {
		t.Fatalf("expected valid request, got error: %v", err)
	}

	if req.SKU == "" || !strings.HasPrefix(req.SKU, "SKU-") {
		t.Errorf("expected product SKU to be generated with prefix SKU-, got %s", req.SKU)
	}

	if req.Variants[0].SKU == "" || !strings.HasPrefix(req.Variants[0].SKU, "SKU-") {
		t.Errorf("expected variant SKU to be generated with prefix SKU-, got %s", req.Variants[0].SKU)
	}
}

func TestCreateProductRequest_VariantValidation(t *testing.T) {
	storeID := uuid.New().String()
	catID := uuid.New().String()

	t.Run("valid product with multiple variants", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    storeID,
			CategoryID: catID,
			Name:       "T-Shirt",
			Price:      799.0,
			MRP:        999.0,
			Variants: []dto.CreateVariantRequest{
				{
					SKU:            "TS-RED-M",
					Name:           "Red / M",
					Price:          799.0,
					MRP:            999.0,
					Stock:          10,
					AttributesJSON: `{"color":"Red","size":"M"}`,
				},
				{
					SKU:            "TS-RED-L",
					Name:           "Red / L",
					Price:          799.0,
					MRP:            999.0,
					Stock:          15,
					AttributesJSON: `{"color":"Red","size":"L"}`,
				},
				{
					SKU:            "TS-BLU-M",
					Name:           "Blue / M",
					Price:          849.0,
					MRP:            999.0,
					Stock:          5,
					AttributesJSON: `{"color":"Blue","size":"M"}`,
				},
			},
		}

		if err := req.Validate(); err != nil {
			t.Fatalf("expected valid request, got %v", err)
		}
	})

	t.Run("reject duplicate variant SKU in request", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    storeID,
			CategoryID: catID,
			Name:       "T-Shirt",
			Price:      799.0,
			MRP:        999.0,
			Variants: []dto.CreateVariantRequest{
				{SKU: "TS-RED-M", Name: "Red / M", Price: 799.0, MRP: 999.0},
				{SKU: "TS-RED-M", Name: "Red / M Duplicate", Price: 799.0, MRP: 999.0},
			},
		}

		err := req.Validate()
		if err == nil || !strings.Contains(err.Error(), "duplicate variant SKU") {
			t.Fatalf("expected duplicate variant SKU error, got %v", err)
		}
	})

	t.Run("reject negative variant price", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    storeID,
			CategoryID: catID,
			Name:       "T-Shirt",
			Price:      799.0,
			MRP:        999.0,
			Variants: []dto.CreateVariantRequest{
				{SKU: "TS-RED-M", Name: "Red / M", Price: -10.0, MRP: 999.0},
			},
		}

		err := req.Validate()
		if err == nil || !strings.Contains(err.Error(), "variant price cannot be negative") {
			t.Fatalf("expected negative price error, got %v", err)
		}
	})

	t.Run("reject MRP less than price for variant", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    storeID,
			CategoryID: catID,
			Name:       "T-Shirt",
			Price:      799.0,
			MRP:        999.0,
			Variants: []dto.CreateVariantRequest{
				{SKU: "TS-RED-M", Name: "Red / M", Price: 799.0, MRP: 500.0},
			},
		}

		err := req.Validate()
		if err == nil || !strings.Contains(err.Error(), "variant MRP must be greater than or equal to price") {
			t.Fatalf("expected MRP error, got %v", err)
		}
	})

	t.Run("reject invalid variant attributes json", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    storeID,
			CategoryID: catID,
			Name:       "T-Shirt",
			Price:      799.0,
			MRP:        999.0,
			Variants: []dto.CreateVariantRequest{
				{SKU: "TS-RED-M", Name: "Red / M", Price: 799.0, MRP: 999.0, AttributesJSON: "{bad_json"},
			},
		}

		err := req.Validate()
		if err == nil || !strings.Contains(err.Error(), "invalid variant attributes json") {
			t.Fatalf("expected invalid attributes json error, got %v", err)
		}
	})
}

func TestSearchProductsRequest_Validation(t *testing.T) {
	t.Run("valid search request", func(t *testing.T) {
		req := dto.SearchProductsRequest{
			Query: "wireless headphones",
			Limit: 20,
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("expected valid search request, got error: %v", err)
		}
		if req.Limit != 20 {
			t.Errorf("expected limit 20, got %d", req.Limit)
		}
	})

	t.Run("empty and whitespace queries rejected", func(t *testing.T) {
		for _, q := range []string{"", "   ", "\t\n"} {
			req := dto.SearchProductsRequest{Query: q}
			if err := req.Validate(); err == nil {
				t.Fatalf("expected error for empty query %q, got nil", q)
			}
		}
	})

	t.Run("query exceeding 255 chars rejected", func(t *testing.T) {
		req := dto.SearchProductsRequest{Query: strings.Repeat("x", 256)}
		if err := req.Validate(); err == nil {
			t.Fatal("expected error for query > 255 chars, got nil")
		}
	})

	t.Run("invalid category_id rejected", func(t *testing.T) {
		req := dto.SearchProductsRequest{
			Query:      "shoes",
			CategoryID: "invalid-uuid",
		}
		if err := req.Validate(); err == nil {
			t.Fatal("expected error for invalid category UUID, got nil")
		}
	})

	t.Run("invalid store_id rejected", func(t *testing.T) {
		req := dto.SearchProductsRequest{
			Query:   "shoes",
			StoreID: "invalid-uuid",
		}
		if err := req.Validate(); err == nil {
			t.Fatal("expected error for invalid store UUID, got nil")
		}
	})

	t.Run("limit and offset normalization", func(t *testing.T) {
		req := dto.SearchProductsRequest{
			Query:  "shoes",
			Limit:  -5,
			Offset: -10,
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if req.Limit != 50 {
			t.Errorf("expected default limit 50, got %d", req.Limit)
		}
		if req.Offset != 0 {
			t.Errorf("expected offset 0, got %d", req.Offset)
		}

		// Cap max limit at 100
		req.Limit = 500
		if err := req.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if req.Limit != 100 {
			t.Errorf("expected capped limit 100, got %d", req.Limit)
		}
	})

	t.Run("valid combined filters accepted and normalized", func(t *testing.T) {
		brand := " Nike "
		minP := 25.0
		maxP := 250.0
		avail := " in_stock "
		req := dto.SearchProductsRequest{
			Query:        "shoes",
			CategoryID:   "33333333-3333-3333-3333-333333333333",
			Brand:        &brand,
			MinPrice:     &minP,
			MaxPrice:     &maxP,
			Availability: &avail,
			Attributes: []dto.AttributeFilter{
				{Key: " color ", Value: " Black "},
				{Key: "size", Value: "10"},
			},
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("expected valid combined filters, got error: %v", err)
		}
		if *req.Brand != "Nike" {
			t.Errorf("expected trimmed brand Nike, got %q", *req.Brand)
		}
		if *req.Availability != dto.AvailabilityInStock {
			t.Errorf("expected normalized availability IN_STOCK, got %q", *req.Availability)
		}
		if req.Attributes[0].Key != "color" || req.Attributes[0].Value != "Black" {
			t.Errorf("expected trimmed attribute, got %+v", req.Attributes[0])
		}
	})

	t.Run("invalid filter values rejected", func(t *testing.T) {
		emptyBrand := "   "
		if err := (&dto.SearchProductsRequest{Query: "shoes", Brand: &emptyBrand}).Validate(); err == nil {
			t.Error("expected error for whitespace-only brand")
		}

		longBrand := strings.Repeat("b", 101)
		if err := (&dto.SearchProductsRequest{Query: "shoes", Brand: &longBrand}).Validate(); err == nil {
			t.Error("expected error for brand > 100 chars")
		}

		neg := -1.0
		if err := (&dto.SearchProductsRequest{Query: "shoes", MinPrice: &neg}).Validate(); err == nil {
			t.Error("expected error for negative min_price")
		}
		if err := (&dto.SearchProductsRequest{Query: "shoes", MaxPrice: &neg}).Validate(); err == nil {
			t.Error("expected error for negative max_price")
		}

		nanVal := math.NaN()
		if err := (&dto.SearchProductsRequest{Query: "shoes", MinPrice: &nanVal}).Validate(); err == nil {
			t.Error("expected error for NaN min_price")
		}
		infVal := math.Inf(1)
		if err := (&dto.SearchProductsRequest{Query: "shoes", MaxPrice: &infVal}).Validate(); err == nil {
			t.Error("expected error for Inf max_price")
		}

		minP, maxP := 200.0, 100.0
		if err := (&dto.SearchProductsRequest{Query: "shoes", MinPrice: &minP, MaxPrice: &maxP}).Validate(); err == nil {
			t.Error("expected error when min_price > max_price")
		}

		badAvail := "AVAILABLE_SOON"
		if err := (&dto.SearchProductsRequest{Query: "shoes", Availability: &badAvail}).Validate(); err == nil {
			t.Error("expected error for invalid availability value")
		}

		if err := (&dto.SearchProductsRequest{
			Query:      "shoes",
			Attributes: []dto.AttributeFilter{{Key: "", Value: "Black"}},
		}).Validate(); err == nil {
			t.Error("expected error for empty attribute key")
		}

		if err := (&dto.SearchProductsRequest{
			Query:      "shoes",
			Attributes: []dto.AttributeFilter{{Key: "color", Value: "   "}},
		}).Validate(); err == nil {
			t.Error("expected error for empty attribute value")
		}

		if err := (&dto.SearchProductsRequest{
			Query: "shoes",
			Attributes: []dto.AttributeFilter{
				{Key: "color", Value: "Black"},
				{Key: "Color", Value: "White"},
			},
		}).Validate(); err == nil {
			t.Error("expected error for duplicate attribute key")
		}

		badRating := 5.5
		if err := (&dto.SearchProductsRequest{Query: "shoes", MinRating: &badRating}).Validate(); err == nil {
			t.Error("expected error for min_rating > 5")
		}
		negRating := -0.5
		if err := (&dto.SearchProductsRequest{Query: "shoes", MinRating: &negRating}).Validate(); err == nil {
			t.Error("expected error for negative min_rating")
		}

		badDiscount := 105.0
		if err := (&dto.SearchProductsRequest{Query: "shoes", MinDiscount: &badDiscount}).Validate(); err == nil {
			t.Error("expected error for min_discount > 100")
		}

		draftStatus := "DRAFT"
		if err := (&dto.SearchProductsRequest{Query: "shoes", Status: &draftStatus}).Validate(); err == nil {
			t.Error("expected error for non-public status in search")
		}

		badSort := "UNKNOWN_SORT"
		if err := (&dto.SearchProductsRequest{Query: "shoes", SortBy: &badSort}).Validate(); err == nil {
			t.Error("expected error for invalid sort_by")
		}

		popSort := "popularity"
		reqPop := &dto.SearchProductsRequest{Query: "shoes", SortBy: &popSort}
		if err := reqPop.Validate(); err != nil {
			t.Errorf("expected POPULARITY sort_by to be valid, got %v", err)
		} else if reqPop.SortBy == nil || *reqPop.SortBy != dto.SortByPopularity {
			t.Errorf("expected normalized POPULARITY, got %v", reqPop.SortBy)
		}

		badOrder := "UP"
		if err := (&dto.SearchProductsRequest{Query: "shoes", SortOrder: &badOrder}).Validate(); err == nil {
			t.Error("expected error for invalid sort_order")
		}
	})

	t.Run("search status, rating, discount, exchange, and sort normalization", func(t *testing.T) {
		minR := 4.0
		minD := 25.0
		st := " in_stock "
		ex := true
		sb := " price_asc "
		so := " asc "
		req := dto.SearchProductsRequest{
			Query:              "shoes",
			MinRating:          &minR,
			MinDiscount:        &minD,
			Status:             &st,
			IsExchangeEligible: &ex,
			SortBy:             &sb,
			SortOrder:          &so,
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if *req.Status != "IN_STOCK" || *req.SortBy != "PRICE_ASC" || *req.SortOrder != "ASC" {
			t.Errorf("expected normalized status/sort, got %v / %v / %v", *req.Status, *req.SortBy, *req.SortOrder)
		}
	})
}

