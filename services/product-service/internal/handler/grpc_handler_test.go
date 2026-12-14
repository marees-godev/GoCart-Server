package handler_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
)

type mockProductService struct {
	products       map[string]*model.Product
	recentSearches []*model.RecentSearch
	searchSeq      int
	lastListReq    *dto.ListProductsRequest
	lastSearchReq  *dto.SearchProductsRequest
}

func newMockProductService() *mockProductService {
	return &mockProductService{
		products:       make(map[string]*model.Product),
		recentSearches: make([]*model.RecentSearch, 0),
	}
}

func (m *mockProductService) CreateProduct(ctx context.Context, req dto.CreateProductRequest) (*model.Product, error) {
	if req.Name == "" {
		return nil, appErrors.InvalidArgument("product name is required")
	}
	p := &model.Product{
		ID:          "33333333-3333-3333-3333-333333333333",
		StoreID:     req.StoreID,
		CategoryID:  req.CategoryID,
		SKU:         req.SKU,
		Name:        req.Name,
		Description: req.Description,
		Price:       req.Price,
		MRP:         req.MRP,
		Status:      model.StatusInStock,
	}
	m.products[p.ID] = p
	return p, nil
}

func (m *mockProductService) GetProduct(ctx context.Context, id string) (*model.Product, error) {
	p, ok := m.products[id]
	if !ok {
		return nil, appErrors.NotFound("product not found")
	}
	return p, nil
}

func (m *mockProductService) ListProducts(ctx context.Context, req dto.ListProductsRequest) ([]*model.Product, int32, error) {
	reqCopy := req
	m.lastListReq = &reqCopy
	res := []*model.Product{}
	for _, p := range m.products {
		res = append(res, p)
	}
	return res, int32(len(res)), nil
}

func (m *mockProductService) ListProductsWithFacets(ctx context.Context, req dto.ListProductsRequest) (*model.ProductListResult, error) {
	reqCopy := req
	m.lastListReq = &reqCopy
	if err := req.Validate(); err != nil {
		return nil, err
	}
	res := []*model.Product{}
	for _, p := range m.products {
		res = append(res, p)
	}
	return &model.ProductListResult{
		Products: res,
		Total:    int32(len(res)),
		Facets:   &model.ProductSearchFacets{},
	}, nil
}

func (m *mockProductService) SearchProducts(ctx context.Context, req dto.SearchProductsRequest) ([]*model.Product, int32, error) {
	reqCopy := req
	m.lastSearchReq = &reqCopy
	if err := req.Validate(); err != nil {
		return nil, 0, err
	}
	res := []*model.Product{}
	for _, p := range m.products {
		res = append(res, p)
	}
	return res, int32(len(res)), nil
}

func (m *mockProductService) SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest) (*model.ProductListResult, error) {
	reqCopy := req
	m.lastSearchReq = &reqCopy
	if err := req.Validate(); err != nil {
		return nil, err
	}
	res := []*model.Product{}
	for _, p := range m.products {
		res = append(res, p)
	}
	return &model.ProductListResult{
		Products: res,
		Total:    int32(len(res)),
		Facets: &model.ProductSearchFacets{
			Brands: []model.BrandFacetCount{{Brand: "Nike", Count: 1}},
		},
	}, nil
}

func (m *mockProductService) UpdateProduct(ctx context.Context, req dto.UpdateProductRequest) (*model.Product, error) {
	p, ok := m.products[req.ID]
	if !ok {
		return nil, appErrors.NotFound("product not found")
	}
	if req.Name != nil {
		p.Name = *req.Name
	}
	return p, nil
}

func (m *mockProductService) DeleteProduct(ctx context.Context, id string) error {
	_, ok := m.products[id]
	if !ok {
		return appErrors.NotFound("product not found")
	}
	delete(m.products, id)
	return nil
}

func (m *mockProductService) DeleteProductVariant(ctx context.Context, productID, variantID string) error {
	return nil
}

func matchMockSearchOwner(rs *model.RecentSearch, userID, sessionID string) bool {
	if userID != "" {
		return rs.UserID != nil && *rs.UserID == userID
	}
	if sessionID != "" {
		return rs.SessionID != nil && *rs.SessionID == sessionID
	}
	return false
}

func (m *mockProductService) ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error) {
	if strings.TrimSpace(userID) == "" && strings.TrimSpace(sessionID) == "" {
		return nil, appErrors.InvalidArgument("user_id or session_id is required")
	}
	var out []*model.RecentSearch
	for _, rs := range m.recentSearches {
		if matchMockSearchOwner(rs, userID, sessionID) {
			out = append(out, rs)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *mockProductService) RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error) {
	if strings.TrimSpace(userID) == "" && strings.TrimSpace(sessionID) == "" {
		return nil, appErrors.InvalidArgument("user_id or session_id is required")
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, appErrors.InvalidArgument("search_query is required")
	}
	m.searchSeq++
	rs := &model.RecentSearch{
		ID:          fmt.Sprintf("rs-%d", m.searchSeq),
		SearchQuery: q,
		SearchedAt:  time.Now(),
	}
	if userID != "" {
		u := userID
		rs.UserID = &u
	} else {
		s := sessionID
		rs.SessionID = &s
	}
	m.recentSearches = append(m.recentSearches, rs)
	return rs, nil
}

func (m *mockProductService) DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error) {
	for i, rs := range m.recentSearches {
		if rs.ID == id && matchMockSearchOwner(rs, userID, sessionID) {
			m.recentSearches = append(m.recentSearches[:i], m.recentSearches[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (m *mockProductService) ClearRecentSearches(ctx context.Context, userID, sessionID string) error {
	filtered := make([]*model.RecentSearch, 0, len(m.recentSearches))
	for _, rs := range m.recentSearches {
		if !matchMockSearchOwner(rs, userID, sessionID) {
			filtered = append(filtered, rs)
		}
	}
	m.recentSearches = filtered
	return nil
}

func (m *mockProductService) ReportProduct(ctx context.Context, req dto.ReportProductRequest) (*model.ProductReport, error) {
	if req.ProductID == "" || req.ReporterID == "" {
		return nil, appErrors.InvalidArgument("missing required fields")
	}
	return &model.ProductReport{
		ID:          "44444444-4444-4444-4444-444444444444",
		ProductID:   req.ProductID,
		ReporterID:  req.ReporterID,
		Reason:      model.ReportReasonInappropriateContent,
		Description: req.Description,
		Status:      model.ReportStatusPending,
	}, nil
}

func (m *mockProductService) ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error) {
	reports := []*model.ProductReport{
		{
			ID:         "44444444-4444-4444-4444-444444444444",
			ProductID:  "33333333-3333-3333-3333-333333333333",
			ReporterID: "user-123",
			Reason:     model.ReportReasonInappropriateContent,
			Status:     model.ReportStatusPending,
		},
	}
	return reports, int32(len(reports)), nil
}

func (m *mockProductService) UpdateProductReportStatus(ctx context.Context, req dto.UpdateProductReportStatusRequest) (*model.ProductReport, error) {
	if req.ID == "" || req.Status == "" {
		return nil, appErrors.InvalidArgument("missing required fields")
	}
	return &model.ProductReport{
		ID:         req.ID,
		ProductID:  "33333333-3333-3333-3333-333333333333",
		ReporterID: "user-123",
		Reason:     model.ReportReasonInappropriateContent,
		Status:     model.ReportStatus(req.Status),
	}, nil
}

func (m *mockProductService) SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error {
	return nil
}

func TestProductGRPCHandler(t *testing.T) {
	svc := newMockProductService()
	h := handler.NewProductGRPCHandler(svc)
	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-123",
		Role:   auth.RoleMerchant,
	})

	t.Run("CreateProduct RPC", func(t *testing.T) {
		req := &productpb.CreateProductRequest{
			StoreId:    "11111111-1111-1111-1111-111111111111",
			CategoryId: "22222222-2222-2222-2222-222222222222",
			Sku:        "TEST-SKU",
			Name:       "Test Product",
			Price:      100.0,
			Mrp:        120.0,
		}

		resp, err := h.CreateProduct(ctx, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Product == nil || resp.Product.Id != "33333333-3333-3333-3333-333333333333" {
			t.Errorf("expected product ID 33333333-3333-3333-3333-333333333333, got %v", resp.Product)
		}
	})

	t.Run("GetProduct RPC", func(t *testing.T) {
		resp, err := h.GetProduct(ctx, &productpb.GetProductRequest{Id: "33333333-3333-3333-3333-333333333333"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Product.Name != "Test Product" {
			t.Errorf("expected Test Product, got %s", resp.Product.Name)
		}
	})

	t.Run("DeleteProduct RPC", func(t *testing.T) {
		resp, err := h.DeleteProduct(ctx, &productpb.DeleteProductRequest{Id: "33333333-3333-3333-3333-333333333333"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !resp.Success {
			t.Errorf("expected success true")
		}
	})

	t.Run("DeleteProductVariant RPC", func(t *testing.T) {
		resp, err := h.DeleteProductVariant(ctx, &productpb.DeleteProductVariantRequest{ProductId: "prod-111", Id: "var-111"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !resp.Success {
			t.Errorf("expected success true")
		}
	})

	t.Run("RecentSearches RPCs", func(t *testing.T) {
		recResp, err := h.RecordRecentSearch(ctx, &productpb.RecordRecentSearchRequest{
			UserId:      "user-1",
			SearchQuery: "keyboard",
		})
		if err != nil {
			t.Fatalf("RecordRecentSearch failed: %v", err)
		}
		if recResp.RecentSearch == nil || recResp.RecentSearch.SearchQuery != "keyboard" {
			t.Fatalf("unexpected RecordRecentSearch response: %+v", recResp.RecentSearch)
		}

		listResp, err := h.ListRecentSearches(ctx, &productpb.ListRecentSearchesRequest{
			UserId: "user-1",
			Limit:  5,
		})
		if err != nil {
			t.Fatalf("ListRecentSearches failed: %v", err)
		}
		if len(listResp.RecentSearches) != 1 || listResp.RecentSearches[0].Id != recResp.RecentSearch.Id {
			t.Fatalf("unexpected ListRecentSearches response: %+v", listResp.RecentSearches)
		}

		delResp, err := h.DeleteRecentSearch(ctx, &productpb.DeleteRecentSearchRequest{
			Id:     recResp.RecentSearch.Id,
			UserId: "user-1",
		})
		if err != nil || !delResp.Success {
			t.Fatalf("DeleteRecentSearch failed: resp=%+v err=%v", delResp, err)
		}

		if _, err := h.RecordRecentSearch(ctx, &productpb.RecordRecentSearchRequest{
			SessionId:   "sess-1",
			SearchQuery: "monitor",
		}); err != nil {
			t.Fatalf("RecordRecentSearch guest failed: %v", err)
		}

		clrResp, err := h.ClearRecentSearches(ctx, &productpb.ClearRecentSearchesRequest{
			SessionId: "sess-1",
		})
		if err != nil || !clrResp.Success {
			t.Fatalf("ClearRecentSearches failed: resp=%+v err=%v", clrResp, err)
		}

		afterClr, err := h.ListRecentSearches(ctx, &productpb.ListRecentSearchesRequest{
			SessionId: "sess-1",
		})
		if err != nil || len(afterClr.RecentSearches) != 0 {
			t.Fatalf("expected 0 guest searches after clear, got %+v (err=%v)", afterClr.RecentSearches, err)
		}
	})

	t.Run("ReportProduct RPC", func(t *testing.T) {
		desc := "Violates policy"
		resp, err := h.ReportProduct(ctx, &productpb.ReportProductRequest{
			ProductId:   "33333333-3333-3333-3333-333333333333",
			ReporterId:  "user-123",
			Reason:      "INAPPROPRIATE_CONTENT",
			Description: &desc,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !resp.Success || resp.Report == nil {
			t.Fatalf("expected successful report response, got %v", resp)
		}
		if resp.Report.Reason != "INAPPROPRIATE_CONTENT" {
			t.Errorf("expected reason INAPPROPRIATE_CONTENT, got %s", resp.Report.Reason)
		}
	})

	t.Run("ListProductReports RPC", func(t *testing.T) {
		resp, err := h.ListProductReports(ctx, &productpb.ListProductReportsRequest{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Total != 1 || len(resp.Reports) != 1 {
			t.Errorf("expected 1 report, got %d", resp.Total)
		}
	})

	t.Run("SearchProducts RPC", func(t *testing.T) {
		resp, err := h.SearchProducts(ctx, &productpb.SearchProductsRequest{
			Query: "Test",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp == nil {
			t.Fatalf("expected non-nil response")
		}
	})

	t.Run("SearchProducts RPC invalid empty query", func(t *testing.T) {
		_, err := h.SearchProducts(ctx, &productpb.SearchProductsRequest{
			Query: "",
		})
		if err == nil {
			t.Fatalf("expected error for empty search query")
		}
	})

	t.Run("SearchProducts RPC forwards filters", func(t *testing.T) {
		catID := "22222222-2222-2222-2222-222222222222"
		brand := "Nike"
		minP := 50.0
		maxP := 200.0
		minR := 4.0
		minD := 15.0
		avail := "IN_STOCK"
		st := "PUBLISHED"
		ex := true
		sb := "PRICE_ASC"
		so := "ASC"
		resp, err := h.SearchProducts(ctx, &productpb.SearchProductsRequest{
			Query:              "shoes",
			CategoryId:         &catID,
			Brand:              &brand,
			MinPrice:           &minP,
			MaxPrice:           &maxP,
			MinRating:          &minR,
			MinDiscount:        &minD,
			Availability:       &avail,
			Status:             &st,
			IsExchangeEligible: &ex,
			SortBy:             &sb,
			SortOrder:          &so,
			Attributes: []*productpb.ProductAttributeFilter{
				{Key: "color", Value: "Black"},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Facets == nil || len(resp.Facets.Brands) != 1 {
			t.Fatalf("expected facets in SearchProductsResponse, got %+v", resp.Facets)
		}
		if svc.lastSearchReq == nil {
			t.Fatal("expected lastSearchReq to be captured")
		}
		if svc.lastSearchReq.Brand == nil || *svc.lastSearchReq.Brand != "Nike" {
			t.Errorf("expected brand Nike, got %v", svc.lastSearchReq.Brand)
		}
		if svc.lastSearchReq.MinPrice == nil || *svc.lastSearchReq.MinPrice != 50.0 {
			t.Errorf("expected minPrice 50.0, got %v", svc.lastSearchReq.MinPrice)
		}
		if svc.lastSearchReq.MaxPrice == nil || *svc.lastSearchReq.MaxPrice != 200.0 {
			t.Errorf("expected maxPrice 200.0, got %v", svc.lastSearchReq.MaxPrice)
		}
		if svc.lastSearchReq.MinRating == nil || *svc.lastSearchReq.MinRating != 4.0 {
			t.Errorf("expected minRating 4.0, got %v", svc.lastSearchReq.MinRating)
		}
		if svc.lastSearchReq.MinDiscount == nil || *svc.lastSearchReq.MinDiscount != 15.0 {
			t.Errorf("expected minDiscount 15.0, got %v", svc.lastSearchReq.MinDiscount)
		}
		if svc.lastSearchReq.Status == nil || *svc.lastSearchReq.Status != "PUBLISHED" {
			t.Errorf("expected status PUBLISHED, got %v", svc.lastSearchReq.Status)
		}
		if svc.lastSearchReq.IsExchangeEligible == nil || !*svc.lastSearchReq.IsExchangeEligible {
			t.Errorf("expected IsExchangeEligible true, got %v", svc.lastSearchReq.IsExchangeEligible)
		}
		if svc.lastSearchReq.SortBy == nil || *svc.lastSearchReq.SortBy != "PRICE_ASC" {
			t.Errorf("expected SortBy PRICE_ASC, got %v", svc.lastSearchReq.SortBy)
		}
		if svc.lastSearchReq.Availability == nil || *svc.lastSearchReq.Availability != "IN_STOCK" {
			t.Errorf("expected availability IN_STOCK, got %v", svc.lastSearchReq.Availability)
		}
		if len(svc.lastSearchReq.Attributes) != 1 || svc.lastSearchReq.Attributes[0].Key != "color" || svc.lastSearchReq.Attributes[0].Value != "Black" {
			t.Errorf("expected attributes [{color Black}], got %+v", svc.lastSearchReq.Attributes)
		}
	})

	t.Run("SearchProducts RPC rejects invalid filter", func(t *testing.T) {
		minP := 200.0
		maxP := 100.0
		_, err := h.SearchProducts(ctx, &productpb.SearchProductsRequest{
			Query:    "shoes",
			MinPrice: &minP,
			MaxPrice: &maxP,
		})
		if err == nil {
			t.Fatal("expected error when min_price > max_price")
		}
	})

	t.Run("UpdateProductReportStatus RPC", func(t *testing.T) {
		resp, err := h.UpdateProductReportStatus(ctx, &productpb.UpdateProductReportStatusRequest{
			Id:     "44444444-4444-4444-4444-444444444444",
			Status: "REVIEWED",
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if resp.GetReport() == nil || resp.GetReport().GetStatus() != "REVIEWED" {
			t.Fatalf("expected REVIEWED status, got %+v", resp.GetReport())
		}
	})
}
