package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	categorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/category"
	merchantpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/merchant"
	notificationpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/notification"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/service"
	"google.golang.org/grpc"
)

type mockNotificationClient struct {
	sentRequests []*notificationpb.SendNotificationRequest
	mu           sync.Mutex
}

func (m *mockNotificationClient) SendNotification(ctx context.Context, in *notificationpb.SendNotificationRequest, opts ...grpc.CallOption) (*notificationpb.SendNotificationResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sentRequests = append(m.sentRequests, in)
	return &notificationpb.SendNotificationResponse{
		NotificationId: "notif-123",
		Success:        true,
	}, nil
}

type mockRepo struct {
	counter        int64
	products       map[string]*model.Product
	skus           map[string]*model.Product // key: storeID + ":" + sku
	recentSearches []*model.RecentSearch
	reports        map[string]*model.ProductReport
}

func newMockRepo() *mockRepo {
	return &mockRepo{
		products:       make(map[string]*model.Product),
		skus:           make(map[string]*model.Product),
		recentSearches: make([]*model.RecentSearch, 0),
		reports:        make(map[string]*model.ProductReport),
	}
}

func (m *mockRepo) CreateProduct(ctx context.Context, p *model.Product) error {
	idNum := atomic.AddInt64(&m.counter, 1)
	p.ID = fmt.Sprintf("33333333-3333-3333-3333-%012d", idNum)
	p.CreatedAt = time.Now()
	p.UpdatedAt = time.Now()

	key := p.StoreID + ":" + p.SKU
	if existing, exists := m.skus[key]; exists && existing.Status != model.StatusDiscontinued && existing.DeletedAt == nil {
		return appErrors.AlreadyExists("product SKU already exists in this store")
	}

	m.products[p.ID] = p
	m.skus[key] = p
	return nil
}

func (m *mockRepo) GetProductByID(ctx context.Context, id string) (*model.Product, error) {
	p, ok := m.products[id]
	if !ok || p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
		return nil, appErrors.NotFound("product not found")
	}
	return p, nil
}

func (m *mockRepo) GetProductBySKU(ctx context.Context, storeID, sku string) (*model.Product, error) {
	key := storeID + ":" + sku
	p, ok := m.skus[key]
	if !ok || p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
		return nil, appErrors.NotFound("product not found")
	}
	return p, nil
}

func (m *mockRepo) ListProducts(ctx context.Context, filter dto.ListProductsRequest) ([]*model.Product, int32, error) {
	res := []*model.Product{}
	for _, p := range m.products {
		if p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
			continue
		}
		if filter.StoreID != "" && p.StoreID != filter.StoreID {
			continue
		}
		if filter.CategoryID != "" && p.CategoryID != filter.CategoryID {
			continue
		}
		res = append(res, p)
	}
	return res, int32(len(res)), nil
}

func (m *mockRepo) SearchProducts(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) ([]*model.Product, int32, error) {
	type scoredProduct struct {
		product *model.Product
		score   float64
	}

	queryLower := strings.ToLower(strings.TrimSpace(req.Query))
	catIDMap := make(map[string]bool)
	for _, cid := range matchingCategoryIDs {
		catIDMap[cid] = true
	}

	var scored []*scoredProduct

	for _, p := range m.products {
		if p.DeletedAt != nil {
			continue
		}
		if p.Status == model.StatusUnpublished ||
			p.Status == model.StatusSuspended ||
			p.Status == model.StatusDeleted ||
			p.Status == model.StatusDraft ||
			p.Status == model.StatusPendingReview {
			continue
		}
		if req.StoreID != "" && p.StoreID != req.StoreID {
			continue
		}
		if req.CategoryID != "" && p.CategoryID != req.CategoryID {
			continue
		}

		nameLower := strings.ToLower(p.Name)
		brandLower := strings.ToLower(p.Brand)
		descLower := strings.ToLower(p.Description)

		var score float64
		matched := false

		if nameLower == queryLower {
			score += 100.0
			matched = true
		} else if strings.HasPrefix(nameLower, queryLower) {
			score += 60.0
			matched = true
		} else if strings.Contains(nameLower, queryLower) {
			score += 30.0
			matched = true
		}

		if brandLower != "" {
			if brandLower == queryLower {
				score += 50.0
				matched = true
			} else if strings.Contains(brandLower, queryLower) {
				score += 25.0
				matched = true
			}
		}

		if descLower != "" && strings.Contains(descLower, queryLower) {
			score += 10.0
			matched = true
		}

		if catIDMap[p.CategoryID] {
			score += 15.0
			matched = true
		}

		for _, v := range p.Variants {
			vNameLower := strings.ToLower(v.Name)
			vSKULower := strings.ToLower(v.SKU)
			if strings.Contains(vNameLower, queryLower) || strings.Contains(vSKULower, queryLower) {
				score += 15.0
				matched = true
				break
			}
		}

		if matched {
			score += p.AvgRating * 0.1
			scored = append(scored, &scoredProduct{product: p, score: score})
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].product.CreatedAt.After(scored[j].product.CreatedAt)
	})

	total := int32(len(scored))
	limit := int(req.Limit)
	if limit <= 0 {
		limit = 50
	}
	offset := int(req.Offset)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(scored) {
		return []*model.Product{}, total, nil
	}
	end := offset + limit
	if end > len(scored) {
		end = len(scored)
	}

	res := make([]*model.Product, 0, end-offset)
	for _, sp := range scored[offset:end] {
		res = append(res, sp.product)
	}

	return res, total, nil
}

func (m *mockRepo) UpdateProduct(ctx context.Context, p *model.Product) error {
	if p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
		return appErrors.NotFound("product not found")
	}
	p.UpdatedAt = time.Now()
	m.products[p.ID] = p
	return nil
}

func (m *mockRepo) DeleteProduct(ctx context.Context, id string) error {
	p, ok := m.products[id]
	if !ok || p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
		return appErrors.NotFound("product not found")
	}
	now := time.Now()
	p.Status = model.StatusDiscontinued
	p.DeletedAt = &now
	return nil
}

func (m *mockRepo) DeleteProductVariant(ctx context.Context, productID, variantID string) error {
	p, ok := m.products[productID]
	if !ok {
		return appErrors.NotFound("product not found")
	}
	for i, v := range p.Variants {
		if v.ID == variantID {
			now := time.Now()
			p.Variants[i].Status = model.StatusDiscontinued
			p.Variants[i].DeletedAt = &now
			return nil
		}
	}
	return appErrors.NotFound("product variant not found for this product")
}

func matchSearchOwner(rs *model.RecentSearch, userID, sessionID string) bool {
	if userID != "" {
		return rs.UserID != nil && *rs.UserID == userID
	}
	if sessionID != "" {
		return rs.SessionID != nil && *rs.SessionID == sessionID
	}
	return false
}

func (m *mockRepo) ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error) {
	var matched []*model.RecentSearch
	for _, rs := range m.recentSearches {
		if matchSearchOwner(rs, userID, sessionID) {
			matched = append(matched, rs)
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].SearchedAt.After(matched[j].SearchedAt)
	})
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

func (m *mockRepo) RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error) {
	now := time.Now()
	for _, rs := range m.recentSearches {
		if matchSearchOwner(rs, userID, sessionID) && strings.EqualFold(rs.SearchQuery, query) {
			rs.SearchQuery = query
			rs.SearchedAt = now
			return rs, nil
		}
	}

	idNum := atomic.AddInt64(&m.counter, 1)
	rs := &model.RecentSearch{
		ID:          fmt.Sprintf("44444444-4444-4444-4444-%012d", idNum),
		SearchQuery: query,
		SearchedAt:  now,
	}
	if userID != "" {
		u := userID
		rs.UserID = &u
	} else if sessionID != "" {
		s := sessionID
		rs.SessionID = &s
	}
	m.recentSearches = append(m.recentSearches, rs)
	return rs, nil
}

func (m *mockRepo) DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error) {
	for i, rs := range m.recentSearches {
		if rs.ID == id && matchSearchOwner(rs, userID, sessionID) {
			m.recentSearches = append(m.recentSearches[:i], m.recentSearches[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (m *mockRepo) ClearRecentSearches(ctx context.Context, userID, sessionID string) error {
	filtered := make([]*model.RecentSearch, 0, len(m.recentSearches))
	for _, rs := range m.recentSearches {
		if !matchSearchOwner(rs, userID, sessionID) {
			filtered = append(filtered, rs)
		}
	}
	m.recentSearches = filtered
	return nil
}

func (m *mockRepo) CreateProductReport(ctx context.Context, report *model.ProductReport, outboxEvt ...*outbox.Event) error {
	for _, r := range m.reports {
		if r.ProductID == report.ProductID && r.ReporterID == report.ReporterID {
			return appErrors.Conflict("you have already reported this product")
		}
	}
	idNum := atomic.AddInt64(&m.counter, 1)
	report.ID = fmt.Sprintf("44444444-4444-4444-4444-%012d", idNum)
	report.CreatedAt = time.Now()
	report.UpdatedAt = time.Now()
	m.reports[report.ID] = report
	return nil
}

func (m *mockRepo) GetProductReportByID(ctx context.Context, id string) (*model.ProductReport, error) {
	r, ok := m.reports[id]
	if !ok {
		return nil, appErrors.NotFound("product report not found")
	}
	return r, nil
}

func (m *mockRepo) GetProductReportByUserAndProduct(ctx context.Context, productID, reporterID string) (*model.ProductReport, error) {
	for _, r := range m.reports {
		if r.ProductID == productID && r.ReporterID == reporterID {
			return r, nil
		}
	}
	return nil, nil
}

func (m *mockRepo) EnsureProductReportsTable(ctx context.Context) error {
	return nil
}

func (m *mockRepo) ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error) {
	res := []*model.ProductReport{}
	for _, r := range m.reports {
		if req.ProductID != "" && r.ProductID != req.ProductID {
			continue
		}
		if req.Status != "" && string(r.Status) != req.Status {
			continue
		}
		if len(req.StoreIDs) > 0 {
			prod, ok := m.products[r.ProductID]
			if !ok {
				continue
			}
			matched := false
			for _, sID := range req.StoreIDs {
				if prod.StoreID == sID {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		res = append(res, r)
	}
	return res, int32(len(res)), nil
}

type mockStoreClient struct {
	stores map[string]*storepb.Store
}

func (m *mockStoreClient) GetStore(ctx context.Context, in *storepb.GetStoreRequest, opts ...grpc.CallOption) (*storepb.GetStoreResponse, error) {
	if in.Id != "" {
		st, ok := m.stores[in.Id]
		if !ok {
			return nil, errors.New("store not found")
		}
		return &storepb.GetStoreResponse{Store: st}, nil
	}
	if in.MerchantId != "" {
		for _, st := range m.stores {
			if st.MerchantId == in.MerchantId {
				return &storepb.GetStoreResponse{Store: st}, nil
			}
		}
	}
	return nil, errors.New("store not found")
}

func (m *mockStoreClient) ListStores(ctx context.Context, in *storepb.ListStoresRequest, opts ...grpc.CallOption) (*storepb.ListStoresResponse, error) {
	var matched []*storepb.Store
	for _, s := range m.stores {
		if in.MerchantId == "" || s.MerchantId == in.MerchantId {
			matched = append(matched, s)
		}
	}
	return &storepb.ListStoresResponse{Stores: matched, Total: int32(len(matched))}, nil
}

type mockCategoryClient struct {
	categories map[string]*categorypb.Category
}

func (m *mockCategoryClient) GetCategory(ctx context.Context, in *categorypb.GetCategoryRequest, opts ...grpc.CallOption) (*categorypb.GetCategoryResponse, error) {
	cat, ok := m.categories[in.Id]
	if !ok {
		return nil, errors.New("category not found")
	}
	return &categorypb.GetCategoryResponse{Category: cat}, nil
}

func (m *mockCategoryClient) ListCategories(ctx context.Context, in *categorypb.ListCategoriesRequest, opts ...grpc.CallOption) (*categorypb.ListCategoriesResponse, error) {
	cats := make([]*categorypb.Category, 0, len(m.categories))
	for _, c := range m.categories {
		cats = append(cats, c)
	}
	return &categorypb.ListCategoriesResponse{
		Categories: cats,
		Total:      int32(len(cats)),
	}, nil
}

func TestProductService_CreateProduct(t *testing.T) {
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	merchantID := "merchant-123"

	repo := newMockRepo()
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: merchantID, Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}

	svc := service.NewProductService(repo, storeClient, catClient, nil)

	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: merchantID,
		Role:   auth.RoleMerchant,
	})

	t.Run("successful product creation by store merchant", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:     validStoreID,
			CategoryID:  validCatID,
			SKU:         "IPHONE15-BLK",
			Name:        "iPhone 15",
			Description: "Latest Apple Smartphone",
			Price:       999.00,
			MRP:         1099.00,
			Tax:         5.00,
			Status:      "IN_STOCK",
			Images:      []string{"https://img.com/iphone15.jpg"},
		}

		prod, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if prod.ID == "" {
			t.Errorf("expected product ID to be generated")
		}
		if prod.Name != "iPhone 15" {
			t.Errorf("expected name iPhone 15, got %s", prod.Name)
		}
	})

	t.Run("failure when merchant does not own store", func(t *testing.T) {
		otherMerchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
			UserID: "other-merchant-456",
			Role:   auth.RoleMerchant,
		})

		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "IPHONE15-WHT",
			Name:       "iPhone 15 White",
			Price:      999.00,
			MRP:        1099.00,
		}

		_, err := svc.CreateProduct(otherMerchantCtx, req)
		if err == nil {
			t.Fatalf("expected forbidden error, got nil")
		}
		var appErr *appErrors.AppError
		if errors.As(err, &appErr) && appErr.Code != appErrors.CodeForbidden {
			t.Errorf("expected CodeForbidden, got %s", appErr.Code)
		}
	})

	t.Run("failure when category is invalid", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: "33333333-3333-3333-3333-333333333333",
			SKU:        "IPHONE15-RED",
			Name:       "iPhone 15 Red",
			Price:      999.00,
			MRP:        1099.00,
		}

		_, err := svc.CreateProduct(merchantCtx, req)
		if err == nil {
			t.Fatalf("expected invalid category error, got nil")
		}
	})

	t.Run("failure when price is negative", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "IPHONE15-NEG",
			Name:       "iPhone 15 Negative",
			Price:      -100.00,
			MRP:        1099.00,
		}

		_, err := svc.CreateProduct(merchantCtx, req)
		if err == nil {
			t.Fatalf("expected validation error for negative price, got nil")
		}
	})
}

func TestProductService_UpdateAndDeleteProduct(t *testing.T) {
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	merchantID := "merchant-123"

	repo := newMockRepo()
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: merchantID, Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}

	svc := service.NewProductService(repo, storeClient, catClient, nil)

	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: merchantID,
		Role:   auth.RoleMerchant,
	})

	prod, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCatID,
		SKU:        "MACBOOK-PRO",
		Name:       "MacBook Pro 16",
		Price:      2499.00,
		MRP:        2699.00,
	})
	if err != nil {
		t.Fatalf("failed to create product: %v", err)
	}

	t.Run("merchant can update own product", func(t *testing.T) {
		newName := "MacBook Pro M3 Max"
		newPrice := 2599.00

		updated, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:    prod.ID,
			Name:  &newName,
			Price: &newPrice,
		})
		if err != nil {
			t.Fatalf("expected update success, got %v", err)
		}
		if updated.Name != newName || updated.Price != newPrice {
			t.Errorf("expected updated fields, got name=%s price=%f", updated.Name, updated.Price)
		}
	})

	t.Run("other merchant cannot update product", func(t *testing.T) {
		otherCtx := auth.WithUser(context.Background(), &auth.UserContext{
			UserID: "hacker-merchant",
			Role:   auth.RoleMerchant,
		})
		newName := "Hacked MacBook"

		_, err := svc.UpdateProduct(otherCtx, dto.UpdateProductRequest{
			ID:   prod.ID,
			Name: &newName,
		})
		if err == nil {
			t.Fatalf("expected forbidden error, got nil")
		}
	})

	t.Run("merchant can soft-delete own product", func(t *testing.T) {
		err := svc.DeleteProduct(merchantCtx, prod.ID)
		if err != nil {
			t.Fatalf("expected delete success, got %v", err)
		}

		_, err = svc.GetProduct(merchantCtx, prod.ID)
		if err == nil {
			t.Fatalf("expected product to be not found after deletion")
		}
	})
}

func TestProductService_ProductVariants(t *testing.T) {
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	merchantID := "merchant-123"

	repo := newMockRepo()
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: merchantID, Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Apparel", IsActive: true},
		},
	}

	svc := service.NewProductService(repo, storeClient, catClient, nil)

	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: merchantID,
		Role:   auth.RoleMerchant,
	})

	t.Run("create product with multiple size and color variants", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "TSHIRT-BASE",
			Name:       "T-Shirt",
			Price:      799.00,
			MRP:        999.00,
			Variants: []dto.CreateVariantRequest{
				{
					SKU:            "TS-RED-M",
					Name:           "Red / M",
					Price:          799.00,
					MRP:            999.00,
					Stock:          20,
					AttributesJSON: `{"color":"Red","size":"M"}`,
				},
				{
					SKU:            "TS-RED-L",
					Name:           "Red / L",
					Price:          799.00,
					MRP:            999.00,
					Stock:          15,
					AttributesJSON: `{"color":"Red","size":"L"}`,
				},
				{
					SKU:            "TS-BLU-M",
					Name:           "Blue / M",
					Price:          849.00,
					MRP:            999.00,
					Stock:          10,
					AttributesJSON: `{"color":"Blue","size":"M"}`,
				},
			},
		}

		prod, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("expected creation success, got error: %v", err)
		}

		if len(prod.Variants) != 3 {
			t.Fatalf("expected 3 variants, got %d", len(prod.Variants))
		}

		if prod.Variants[0].SKU != "TS-RED-M" || prod.Variants[0].Price != 799.00 {
			t.Errorf("variant 0 unexpected: %+v", prod.Variants[0])
		}
		if prod.Variants[2].SKU != "TS-BLU-M" || prod.Variants[2].Price != 849.00 {
			t.Errorf("variant 2 unexpected: %+v", prod.Variants[2])
		}
	})

	t.Run("create product with zero variants", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "CAP-SINGLE",
			Name:       "Baseball Cap",
			Price:      299.00,
			MRP:        399.00,
			Variants:   []dto.CreateVariantRequest{},
		}

		prod, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("expected creation success, got error: %v", err)
		}
		if len(prod.Variants) != 0 {
			t.Errorf("expected 0 variants, got %d", len(prod.Variants))
		}
	})

	t.Run("delete product variant", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "PANTS-BASE",
			Name:       "Jeans",
			Price:      1499.00,
			MRP:        1999.00,
			Variants: []dto.CreateVariantRequest{
				{
					SKU:   "PANTS-30",
					Name:  "Size 30",
					Price: 1499.00,
					MRP:   1999.00,
				},
			},
		}

		prod, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("expected creation success, got error: %v", err)
		}

		// Manually assign ID for test
		prod.Variants[0].ID = "var-1111-2222"

		err = svc.DeleteProductVariant(merchantCtx, prod.ID, prod.Variants[0].ID)
		if err != nil {
			t.Fatalf("expected delete variant success, got %v", err)
		}
	})
}

type mockMerchantClient struct {
	merchants map[string]*merchantpb.MerchantResponseData
}

func (m *mockMerchantClient) GetMerchant(ctx context.Context, in *merchantpb.GetMerchantRequest, opts ...grpc.CallOption) (*merchantpb.GetMerchantResponse, error) {
	merch, ok := m.merchants[in.Id]
	if !ok {
		return nil, errors.New("merchant not found")
	}
	return &merchantpb.GetMerchantResponse{Merchant: merch}, nil
}

func TestProductService_PublishingRulesAndPrerequisites(t *testing.T) {
	validStoreID := "11111111-1111-1111-1111-111111111111"
	unapprovedStoreID := "22222222-2222-2222-2222-222222222222"
	activeMerchantID := "33333333-3333-3333-3333-333333333333"
	suspendedMerchantID := "44444444-4444-4444-4444-444444444444"
	validCatID := "55555555-5555-5555-5555-555555555555"

	repo := newMockRepo()
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID:      {Id: validStoreID, MerchantId: activeMerchantID, Name: "Approved Store", ApprovalStatus: "APPROVED"},
			unapprovedStoreID: {Id: unapprovedStoreID, MerchantId: activeMerchantID, Name: "Pending Store", ApprovalStatus: "PENDING_APPROVAL"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	merchClient := &mockMerchantClient{
		merchants: map[string]*merchantpb.MerchantResponseData{
			activeMerchantID:    {Id: activeMerchantID, Status: merchantpb.MerchantStatus_APPROVED},
			suspendedMerchantID: {Id: suspendedMerchantID, Status: merchantpb.MerchantStatus_SUSPENDED},
		},
	}

	svc := service.NewProductServiceWithClients(repo, storeClient, catClient, merchClient, nil)
	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: activeMerchantID,
		Role:   auth.RoleMerchant,
	})

	t.Run("cannot publish product with missing required fields (no image)", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "NO-IMG",
			Name:       "No Image Product",
			Price:      100.0,
			MRP:        120.0,
			Status:     "PUBLISHED",
		}
		_, err := svc.CreateProduct(merchantCtx, req)
		if err == nil {
			t.Fatal("expected error publishing product with no images")
		}
	})

	t.Run("cannot publish product if store is not APPROVED", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    unapprovedStoreID,
			CategoryID: validCatID,
			SKU:        "UNAPP-STORE",
			Name:       "Unapproved Store Product",
			Price:      100.0,
			MRP:        120.0,
			Status:     "PUBLISHED",
			Images:     []string{"https://img.com/p.jpg"},
		}
		_, err := svc.CreateProduct(merchantCtx, req)
		if err == nil {
			t.Fatal("expected error publishing product for unapproved store")
		}
	})

	t.Run("successful publication when prerequisites met", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "VALID-PUB",
			Name:       "Valid Product",
			Price:      100.0,
			MRP:        120.0,
			Status:     "PUBLISHED",
			Images:     []string{"https://img.com/p.jpg"},
		}
		p, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("expected successful publication, got %v", err)
		}
		if p.Status != model.StatusPublished {
			t.Errorf("expected status PUBLISHED, got %s", p.Status)
		}
	})

	t.Run("allow state transition DRAFT -> PUBLISHED directly on update without pending review", func(t *testing.T) {
		// Create DRAFT
		draftReq := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCatID,
			SKU:        "DRAFT-PROD",
			Name:       "Draft Product",
			Price:      100.0,
			MRP:        120.0,
			Status:     "DRAFT",
			Images:     []string{"https://img.com/p.jpg"},
		}
		prod, err := svc.CreateProduct(merchantCtx, draftReq)
		if err != nil {
			t.Fatalf("failed to create draft product: %v", err)
		}

		// Transition DRAFT -> PUBLISHED directly without verification
		pubStatus := "PUBLISHED"
		pub, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:     prod.ID,
			Status: &pubStatus,
		})
		if err != nil {
			t.Fatalf("expected DRAFT -> PUBLISHED to succeed directly without verification, got %v", err)
		}
		if pub.Status != model.StatusPublished {
			t.Errorf("expected status PUBLISHED, got %s", pub.Status)
		}
	})
}

func TestDirectProductPublishingWithoutVerification(t *testing.T) {
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCategoryID := "22222222-2222-2222-2222-222222222222"
	merchantID := "00000000-0000-0000-0000-000000000001"

	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: merchantID, Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCategoryID: {Id: validCategoryID, Name: "Electronics", IsActive: true},
		},
	}
	merchantClient := &mockMerchantClient{
		merchants: map[string]*merchantpb.MerchantResponseData{
			merchantID: {Id: merchantID, Status: merchantpb.MerchantStatus_APPROVED},
		},
	}
	notifClient := &mockNotificationClient{}

	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, merchantClient, notifClient, nil)
	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: merchantID,
		Role:   auth.RoleMerchant,
	})

	t.Run("merchant creates product directly with PUBLISHED status", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCategoryID,
			SKU:        "DIRECT-PUB-SKU",
			Name:       "Direct Published Product",
			Price:      250.0,
			MRP:        300.0,
			Status:     "PUBLISHED",
			Images:     []string{"https://img.com/p1.jpg"},
		}
		prod, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("expected direct publishing during creation to succeed, got %v", err)
		}
		if prod.Status != model.StatusPublished {
			t.Errorf("expected status PUBLISHED, got %s", prod.Status)
		}
	})

	t.Run("merchant transitions DRAFT to PUBLISHED directly", func(t *testing.T) {
		req := dto.CreateProductRequest{
			StoreID:    validStoreID,
			CategoryID: validCategoryID,
			SKU:        "DRAFT-TO-PUB-SKU",
			Name:       "Draft To Published",
			Price:      150.0,
			MRP:        200.0,
			Status:     "DRAFT",
			Images:     []string{"https://img.com/p2.jpg"},
		}
		prod, err := svc.CreateProduct(merchantCtx, req)
		if err != nil {
			t.Fatalf("failed to create draft product: %v", err)
		}
		if prod.Status != model.StatusDraft {
			t.Fatalf("expected DRAFT status, got %s", prod.Status)
		}

		pubStatus := "PUBLISHED"
		updated, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:     prod.ID,
			Status: &pubStatus,
		})
		if err != nil {
			t.Fatalf("expected transition from DRAFT to PUBLISHED without admin verification, got %v", err)
		}
		if updated.Status != model.StatusPublished {
			t.Errorf("expected status PUBLISHED, got %s", updated.Status)
		}
	})
}

func TestProductReporting(t *testing.T) {
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCategoryID := "22222222-2222-2222-2222-222222222222"
	merchantID := "00000000-0000-0000-0000-000000000001"
	customerID := "99999999-9999-9999-9999-999999999999"

	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: merchantID, Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCategoryID: {Id: validCategoryID, Name: "Electronics", IsActive: true},
		},
	}
	merchantClient := &mockMerchantClient{
		merchants: map[string]*merchantpb.MerchantResponseData{
			merchantID: {Id: merchantID, Status: merchantpb.MerchantStatus_APPROVED},
		},
	}
	notifClient := &mockNotificationClient{}

	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, merchantClient, notifClient, nil)
	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: merchantID,
		Role:   auth.RoleMerchant,
	})
	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: customerID,
		Role:   auth.RoleCustomer,
	})

	// Create a published product
	pubReq := dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCategoryID,
		SKU:        "REPORTABLE-PROD-SKU",
		Name:       "Reportable Product",
		Price:      100.0,
		MRP:        150.0,
		Status:     "PUBLISHED",
		Images:     []string{"https://img.com/p.jpg"},
	}
	pubProd, err := svc.CreateProduct(merchantCtx, pubReq)
	if err != nil {
		t.Fatalf("failed to create published product: %v", err)
	}

	// Create a draft product
	draftReq := dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCategoryID,
		SKU:        "DRAFT-PROD-SKU",
		Name:       "Draft Product",
		Price:      100.0,
		MRP:        150.0,
		Status:     "DRAFT",
		Images:     []string{"https://img.com/d.jpg"},
	}
	draftProd, err := svc.CreateProduct(merchantCtx, draftReq)
	if err != nil {
		t.Fatalf("failed to create draft product: %v", err)
	}

	t.Run("successfully report published product", func(t *testing.T) {
		reportReq := dto.ReportProductRequest{
			ProductID:   pubProd.ID,
			ReporterID:  customerID,
			Reason:      "INAPPROPRIATE_CONTENT",
			Description: "This product contains inappropriate imagery",
		}
		rep, err := svc.ReportProduct(customerCtx, reportReq)
		if err != nil {
			t.Fatalf("expected successful report, got %v", err)
		}
		if rep.ID == "" {
			t.Errorf("expected report ID to be generated")
		}
		if rep.ProductID != pubProd.ID {
			t.Errorf("expected product ID %s, got %s", pubProd.ID, rep.ProductID)
		}
		if rep.ReporterID != customerID {
			t.Errorf("expected reporter ID %s, got %s", customerID, rep.ReporterID)
		}
		if rep.Reason != model.ReportReasonInappropriateContent {
			t.Errorf("expected reason INAPPROPRIATE_CONTENT, got %s", rep.Reason)
		}
		if rep.Status != model.ReportStatusPending {
			t.Errorf("expected status PENDING, got %s", rep.Status)
		}

		// Wait briefly for notification goroutine to complete
		time.Sleep(50 * time.Millisecond)
		notifClient.mu.Lock()
		sentCount := len(notifClient.sentRequests)
		notifClient.mu.Unlock()
		if sentCount < 2 {
			t.Errorf("expected at least 2 notifications (merchant + reporter), got %d", sentCount)
		}

		// Verify product is NOT automatically removed or unpublished
		p, err := svc.GetProduct(customerCtx, pubProd.ID)
		if err != nil {
			t.Fatalf("expected product to still exist, got %v", err)
		}
		if p.Status != model.StatusPublished {
			t.Errorf("expected product status to remain PUBLISHED, got %s", p.Status)
		}
	})

	t.Run("prevent duplicate report from same user for same product", func(t *testing.T) {
		reportReq := dto.ReportProductRequest{
			ProductID:   pubProd.ID,
			ReporterID:  customerID,
			Reason:      "MISLEADING_INFORMATION",
			Description: "Duplicate report",
		}
		_, err := svc.ReportProduct(customerCtx, reportReq)
		if err == nil {
			t.Fatal("expected conflict error for duplicate report by same user")
		}
	})

	t.Run("fail reporting non-existent product", func(t *testing.T) {
		reportReq := dto.ReportProductRequest{
			ProductID:   "00000000-0000-0000-0000-000000000999",
			ReporterID:  customerID,
			Reason:      "SPAM_OR_DUPLICATE",
			Description: "Non-existent",
		}
		_, err := svc.ReportProduct(customerCtx, reportReq)
		if err == nil {
			t.Fatal("expected not found error for non-existent product")
		}
	})

	t.Run("fail reporting draft product", func(t *testing.T) {
		reportReq := dto.ReportProductRequest{
			ProductID:   draftProd.ID,
			ReporterID:  customerID,
			Reason:      "PROHIBITED_PRODUCT",
			Description: "Draft cannot be reported",
		}
		_, err := svc.ReportProduct(customerCtx, reportReq)
		if err == nil {
			t.Fatal("expected bad request error for reporting draft product")
		}
	})

	t.Run("fail reporting with invalid reason", func(t *testing.T) {
		reportReq := dto.ReportProductRequest{
			ProductID:   pubProd.ID,
			ReporterID:  "88888888-8888-8888-8888-888888888888",
			Reason:      "I_JUST_DONT_LIKE_IT",
			Description: "Invalid reason",
		}
		_, err := svc.ReportProduct(customerCtx, reportReq)
		if err == nil {
			t.Fatal("expected error for invalid report reason")
		}
	})

	t.Run("list product reports for moderation", func(t *testing.T) {
		reports, total, err := svc.ListProductReports(customerCtx, dto.ListProductReportsRequest{
			ProductID: pubProd.ID,
		})
		if err != nil {
			t.Fatalf("failed to list product reports: %v", err)
		}
		if total < 1 || len(reports) < 1 {
			t.Fatalf("expected at least 1 report, got %d", total)
		}
		if reports[0].ID == "" {
			t.Fatal("expected report ID to be populated, got empty")
		}
		if reports[0].CreatedAt.IsZero() {
			t.Fatal("expected report CreatedAt to be non-zero")
		}
	})

	t.Run("merchant scopes reports to own products without productId", func(t *testing.T) {
		ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{
			UserID: merchantID,
			Role:   auth.RoleMerchant,
		})
		reports, total, err := svc.ListProductReports(ownerCtx, dto.ListProductReportsRequest{})
		if err != nil {
			t.Fatalf("failed to list product reports for merchant: %v", err)
		}
		if total < 1 || len(reports) < 1 {
			t.Fatalf("expected at least 1 report for owner merchant, got %d", total)
		}
	})

	t.Run("merchant cannot access other merchant product reports with productId", func(t *testing.T) {
		otherMerchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
			UserID: "other-merchant-999",
			Role:   auth.RoleMerchant,
		})
		_, _, err := svc.ListProductReports(otherMerchantCtx, dto.ListProductReportsRequest{
			ProductID: pubProd.ID,
		})
		if err == nil {
			t.Fatal("expected forbidden error for other merchant querying product reports")
		}
	})

	t.Run("merchant with no stores receives empty report list", func(t *testing.T) {
		emptyMerchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
			UserID: "storeless-merchant-999",
			Role:   auth.RoleMerchant,
		})
		reports, total, err := svc.ListProductReports(emptyMerchantCtx, dto.ListProductReportsRequest{})
		if err != nil {
			t.Fatalf("expected success for merchant with no stores, got error: %v", err)
		}
		if total != 0 || len(reports) != 0 {
			t.Fatalf("expected 0 reports for merchant with no stores, got %d", total)
		}
	})
}

type mockProductUploader struct {
	failUpload bool
}

func (m *mockProductUploader) Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error) {
	if m.failUpload {
		return "", errors.New("supabase storage upload failed")
	}
	return "https://storage.supabase.co/storage/v1/object/public/products/" + key, nil
}

func (m *mockProductUploader) UploadBytes(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	if m.failUpload {
		return "", errors.New("supabase storage upload failed")
	}
	return "https://storage.supabase.co/storage/v1/object/public/products/" + key, nil
}

func (m *mockProductUploader) Delete(ctx context.Context, key string) error {
	return nil
}

func (m *mockProductUploader) GetPublicURL(key string) string {
	return "https://storage.supabase.co/storage/v1/object/public/products/" + key
}

func (m *mockProductUploader) GenerateKey(prefix, filename string) string {
	return prefix + "/" + filename
}

func (m *mockProductUploader) GetPresignedPutURL(ctx context.Context, key string, contentType string, expiry time.Duration) (string, error) {
	return "", nil
}

func TestProductService_ImageUpload_StorageUnavailable(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	svc := service.NewProductService(repo, storeClient, catClient, nil)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	base64Img := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	_, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCatID,
		SKU:        "SKU-TEST-1",
		Name:       "Test Product",
		Price:      100,
		MRP:        120,
		ImageURL:   base64Img,
	})
	if err == nil {
		t.Fatal("expected error when storage uploader is unavailable, got nil")
	}
	if !strings.Contains(err.Error(), "storage service is not configured or unavailable") {
		t.Fatalf("expected storage unavailable error, got: %v", err)
	}
}

func TestProductService_ImageUpload_UploadFailure(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	failingUploader := &mockProductUploader{failUpload: true}
	svc := service.NewProductService(repo, storeClient, catClient, failingUploader)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	base64Img := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	_, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCatID,
		SKU:        "SKU-TEST-2",
		Name:       "Test Product 2",
		Price:      100,
		MRP:        120,
		ImageURL:   base64Img,
	})
	if err == nil {
		t.Fatal("expected error when storage upload fails, got nil")
	}
	if !strings.Contains(err.Error(), "failed to upload image to storage") {
		t.Fatalf("expected failed to upload image error, got: %v", err)
	}

	// Verify no product was persisted with base64 url
	p, err := repo.GetProductBySKU(ctx, validStoreID, "SKU-TEST-2")
	if err == nil && p != nil {
		t.Fatalf("product should not have been saved on upload failure")
	}
}

func TestProductService_ImageUpload_Success(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	uploader := &mockProductUploader{failUpload: false}
	svc := service.NewProductService(repo, storeClient, catClient, uploader)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	base64Img := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	prod, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCatID,
		SKU:        "SKU-TEST-3",
		Name:       "Test Product 3",
		Price:      100,
		MRP:        120,
		ImageURL:   base64Img,
		Images:     []string{base64Img},
	})
	if err != nil {
		t.Fatalf("expected successful product creation, got: %v", err)
	}
	if strings.HasPrefix(prod.ImageURL, "data:") {
		t.Fatalf("expected Supabase Storage URL, got base64 data URL: %s", prod.ImageURL)
	}
	if !strings.HasPrefix(prod.ImageURL, "https://storage.supabase.co/") {
		t.Fatalf("expected Supabase Storage URL prefix, got: %s", prod.ImageURL)
	}
	if len(prod.Images) > 0 && strings.HasPrefix(prod.Images[0].URL, "data:") {
		t.Fatalf("expected product gallery image to have Supabase Storage URL, got base64: %s", prod.Images[0].URL)
	}
}

func TestProductService_UpdateProduct_ImageUploadFailuresAndSuccess(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	uploader := &mockProductUploader{failUpload: false}
	svc := service.NewProductService(repo, storeClient, catClient, uploader)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	prod, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCatID,
		SKU:        "SKU-UPDATE-1",
		Name:       "Initial Product",
		Price:      100,
		MRP:        120,
		ImageURL:   "https://existing.cdn.com/product.png",
	})
	if err != nil {
		t.Fatalf("failed to create initial product: %v", err)
	}

	base64Img := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	// Test upload failure
	uploader.failUpload = true
	_, err = svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
		ID:       prod.ID,
		ImageURL: &base64Img,
	})
	if err == nil {
		t.Fatal("expected error on update when upload fails, got nil")
	}

	// Verify original URL is preserved and no base64 was saved
	fetched, err := repo.GetProductByID(ctx, prod.ID)
	if err != nil {
		t.Fatalf("failed to get product: %v", err)
	}
	if fetched.ImageURL != "https://existing.cdn.com/product.png" {
		t.Fatalf("expected existing URL preserved, got: %s", fetched.ImageURL)
	}

	// Test upload success
	uploader.failUpload = false
	updated, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
		ID:       prod.ID,
		ImageURL: &base64Img,
	})
	if err != nil {
		t.Fatalf("expected successful update, got: %v", err)
	}
	if strings.HasPrefix(updated.ImageURL, "data:") {
		t.Fatalf("expected storage URL, got base64 data URL: %s", updated.ImageURL)
	}
	if !strings.HasPrefix(updated.ImageURL, "https://storage.supabase.co/") {
		t.Fatalf("expected Supabase Storage URL prefix, got: %s", updated.ImageURL)
	}
}

func TestProductService_ImageUpload_Formats(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	uploader := &mockProductUploader{failUpload: false}
	svc := service.NewProductService(repo, storeClient, catClient, uploader)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	formats := []struct {
		name    string
		dataURL string
	}{
		{"PNG", "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="},
		{"JPEG", "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wgALCAABAAEBAREA/8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPxA="},
		{"WebP", "data:image/webp;base64,UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA="},
	}

	for _, tc := range formats {
		t.Run(tc.name, func(t *testing.T) {
			prod, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
				StoreID:    validStoreID,
				CategoryID: validCatID,
				SKU:        "SKU-FMT-" + tc.name,
				Name:       "Test Product " + tc.name,
				Price:      100,
				MRP:        120,
				ImageURL:   tc.dataURL,
			})
			if err != nil {
				t.Fatalf("expected successful image processing for %s, got: %v", tc.name, err)
			}
			if !strings.HasPrefix(prod.ImageURL, "https://storage.supabase.co/") {
				t.Errorf("expected Supabase storage URL prefix, got: %s", prod.ImageURL)
			}
			if strings.HasPrefix(prod.ImageURL, "data:") {
				t.Errorf("expected image URL to not be data URI, got: %s", prod.ImageURL)
			}
		})
	}
}

func TestProductService_ImageUpload_InvalidData(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	uploader := &mockProductUploader{failUpload: false}
	svc := service.NewProductService(repo, storeClient, catClient, uploader)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	cases := []struct {
		name        string
		dataURL     string
		expectedErr string
	}{
		{"InvalidBase64Encoding", "data:image/png;base64,invalid!not-base64!***", "failed to decode base64 image data"},
		{"UnsupportedGIF", "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7", "unsupported image type"},
		{"MalformedDataURI", "data:image/png,notbase64", "invalid image data URL format"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
				StoreID:    validStoreID,
				CategoryID: validCatID,
				SKU:        "SKU-INV-" + tc.name,
				Name:       "Invalid Product",
				Price:      100,
				MRP:        120,
				ImageURL:   tc.dataURL,
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.expectedErr) {
				t.Errorf("expected error containing '%s', got: %v", tc.expectedErr, err)
			}
		})
	}
}

func TestProductService_ImageUpload_NormalURLPreserved(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	validStoreID := "11111111-1111-1111-1111-111111111111"
	validCatID := "22222222-2222-2222-2222-222222222222"
	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			validStoreID: {Id: validStoreID, MerchantId: "merchant-1", Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			validCatID: {Id: validCatID, Name: "Electronics", IsActive: true},
		},
	}
	// uploader is nil: normal URL should not need uploader
	svc := service.NewProductService(repo, storeClient, catClient, nil)

	merchantCtx := auth.WithUser(ctx, &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	normalURL := "https://cdn.example.com/products/headphones.jpg"
	prod, err := svc.CreateProduct(merchantCtx, dto.CreateProductRequest{
		StoreID:    validStoreID,
		CategoryID: validCatID,
		SKU:        "SKU-NORMAL-URL",
		Name:       "Normal URL Product",
		Price:      100,
		MRP:        120,
		ImageURL:   normalURL,
		Images:     []string{normalURL},
	})
	if err != nil {
		t.Fatalf("expected success with normal URL, got: %v", err)
	}
	if prod.ImageURL != normalURL {
		t.Errorf("expected %s, got: %s", normalURL, prod.ImageURL)
	}
	if len(prod.Images) == 0 || prod.Images[0].URL != normalURL {
		t.Errorf("expected gallery image URL to be preserved, got: %+v", prod.Images)
	}
}

func TestProductService_RecentSearches(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewProductService(repo, &mockStoreClient{}, &mockCategoryClient{}, nil)
	ctx := context.Background()
	userID := "11111111-1111-1111-1111-111111111111"

	t.Run("validation errors on missing identity or empty query", func(t *testing.T) {
		if _, err := svc.RecordRecentSearch(ctx, "", "", "laptop"); err == nil {
			t.Fatal("expected error when both userID and sessionID are empty")
		}
		if _, err := svc.RecordRecentSearch(ctx, userID, "", "   "); err == nil {
			t.Fatal("expected error when query is empty")
		}
		if _, err := svc.ListRecentSearches(ctx, "", "", 5); err == nil {
			t.Fatal("expected error listing without identity")
		}
		if _, err := svc.DeleteRecentSearch(ctx, "", userID, ""); err == nil {
			t.Fatal("expected error deleting without id")
		}
		if err := svc.ClearRecentSearches(ctx, "", ""); err == nil {
			t.Fatal("expected error clearing without identity")
		}
	})

	t.Run("record, deduplicate, list with limit, delete, and clear for user and session", func(t *testing.T) {
		r1, err := svc.RecordRecentSearch(ctx, userID, "", "  laptop  ")
		if err != nil {
			t.Fatalf("unexpected error recording search: %v", err)
		}
		if r1.SearchQuery != "laptop" {
			t.Fatalf("expected trimmed query 'laptop', got %q", r1.SearchQuery)
		}

		time.Sleep(2 * time.Millisecond)
		r2, err := svc.RecordRecentSearch(ctx, userID, "", "headphones")
		if err != nil {
			t.Fatalf("unexpected error recording second search: %v", err)
		}

		time.Sleep(2 * time.Millisecond)
		// Re-recording same query case-insensitively updates timestamp instead of duplicating
		r1Updated, err := svc.RecordRecentSearch(ctx, userID, "", "Laptop")
		if err != nil {
			t.Fatalf("unexpected error re-recording search: %v", err)
		}
		if r1Updated.ID != r1.ID {
			t.Fatalf("expected deduplicated record ID %s, got %s", r1.ID, r1Updated.ID)
		}

		// Guest session isolation
		if _, err := svc.RecordRecentSearch(ctx, "", "sess-1", "mouse"); err != nil {
			t.Fatalf("unexpected error recording guest search: %v", err)
		}

		list, err := svc.ListRecentSearches(ctx, userID, "", 10)
		if err != nil {
			t.Fatalf("unexpected error listing searches: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("expected 2 searches for user, got %d", len(list))
		}
		if list[0].ID != r1.ID || list[1].ID != r2.ID {
			t.Fatalf("expected newest-first order [%s, %s], got [%s, %s]", r1.ID, r2.ID, list[0].ID, list[1].ID)
		}

		limited, err := svc.ListRecentSearches(ctx, userID, "", 1)
		if err != nil || len(limited) != 1 {
			t.Fatalf("expected 1 search with limit=1, got %d (err=%v)", len(limited), err)
		}

		deleted, err := svc.DeleteRecentSearch(ctx, r2.ID, userID, "")
		if err != nil || !deleted {
			t.Fatalf("expected delete to return true, got deleted=%v err=%v", deleted, err)
		}

		deletedAgain, err := svc.DeleteRecentSearch(ctx, r2.ID, userID, "")
		if err != nil || deletedAgain {
			t.Fatalf("expected second delete to return false, got deleted=%v err=%v", deletedAgain, err)
		}

		if err := svc.ClearRecentSearches(ctx, userID, ""); err != nil {
			t.Fatalf("unexpected error clearing user searches: %v", err)
		}

		afterClear, err := svc.ListRecentSearches(ctx, userID, "", 10)
		if err != nil || len(afterClear) != 0 {
			t.Fatalf("expected 0 searches after clear, got %d (err=%v)", len(afterClear), err)
		}

		guestList, err := svc.ListRecentSearches(ctx, "", "sess-1", 10)
		if err != nil || len(guestList) != 1 || guestList[0].SearchQuery != "mouse" {
			t.Fatalf("expected guest session search preserved, got %+v (err=%v)", guestList, err)
		}
	})
}

func TestProductService_SearchProducts(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	storeID := "11111111-1111-1111-1111-111111111111"
	catAudioID := "22222222-2222-2222-2222-222222222222"
	catShoesID := "33333333-3333-3333-3333-333333333333"

	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			catAudioID: {Id: catAudioID, Name: "Audio & Headphones", IsActive: true},
			catShoesID: {Id: catShoesID, Name: "Running Shoes", IsActive: true},
		},
	}
	svc := service.NewProductService(repo, nil, catClient, nil)

	now := time.Now()
	p1 := &model.Product{
		ID:          "p-1",
		StoreID:     storeID,
		CategoryID:  catAudioID,
		SKU:         "SONY-WH1000",
		Name:        "Sony WH-1000XM5 Wireless Headphones",
		Brand:       "Sony",
		Description: "Industry leading noise canceling wireless over-ear headphones",
		Price:       399.99,
		Status:      model.StatusPublished,
		AvgRating:   4.8,
		CreatedAt:   now.Add(-10 * time.Minute),
	}
	p2 := &model.Product{
		ID:          "p-2",
		StoreID:     storeID,
		CategoryID:  catAudioID,
		SKU:         "APPLE-AIRPODS",
		Name:        "Apple AirPods Max",
		Brand:       "Apple",
		Description: "Wireless bluetooth over-ear headphones with active noise cancellation",
		Price:       549.99,
		Status:      model.StatusPublished,
		AvgRating:   4.6,
		CreatedAt:   now.Add(-9 * time.Minute),
	}
	p3 := &model.Product{
		ID:          "p-3",
		StoreID:     storeID,
		CategoryID:  catShoesID,
		SKU:         "NIKE-AIR-ZOOM",
		Name:        "Nike Air Zoom Pegasus",
		Brand:       "Nike",
		Description: "Lightweight running shoes designed for marathon runners",
		Price:       130.00,
		Status:      model.StatusPublished,
		AvgRating:   4.5,
		CreatedAt:   now.Add(-8 * time.Minute),
	}
	p4 := &model.Product{
		ID:          "p-4",
		StoreID:     storeID,
		CategoryID:  catAudioID,
		SKU:         "GENERIC-HEADPHONES",
		Name:        "Headphones",
		Brand:       "GenericAudio",
		Description: "Simple wired headphones",
		Price:       19.99,
		Status:      model.StatusPublished,
		AvgRating:   3.5,
		CreatedAt:   now.Add(-7 * time.Minute),
	}
	pUnpublished := &model.Product{
		ID:          "p-unpub",
		StoreID:     storeID,
		CategoryID:  catAudioID,
		SKU:         "UNPUB-HEADPHONES",
		Name:        "Unpublished Wireless Headphones",
		Brand:       "Sony",
		Description: "Not ready for sale",
		Price:       199.99,
		Status:      model.StatusUnpublished,
		CreatedAt:   now.Add(-6 * time.Minute),
	}
	pSuspended := &model.Product{
		ID:          "p-susp",
		StoreID:     storeID,
		CategoryID:  catAudioID,
		SKU:         "SUSP-HEADPHONES",
		Name:        "Suspended Wireless Headphones",
		Brand:       "Sony",
		Description: "Policy violation",
		Price:       199.99,
		Status:      model.StatusSuspended,
		CreatedAt:   now.Add(-5 * time.Minute),
	}
	pDraft := &model.Product{
		ID:          "p-draft",
		StoreID:     storeID,
		CategoryID:  catAudioID,
		SKU:         "DRAFT-HEADPHONES",
		Name:        "Draft Wireless Headphones",
		Brand:       "Sony",
		Description: "Draft status",
		Price:       199.99,
		Status:      model.StatusDraft,
		CreatedAt:   now.Add(-4 * time.Minute),
	}

	for _, p := range []*model.Product{p1, p2, p3, p4, pUnpublished, pSuspended, pDraft} {
		repo.products[p.ID] = p
	}

	t.Run("Query Validation - Empty or whitespace query fails", func(t *testing.T) {
		_, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: ""})
		if err == nil {
			t.Fatal("expected error for empty query")
		}
		_, _, err = svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "   "})
		if err == nil {
			t.Fatal("expected error for whitespace query")
		}
	})

	t.Run("Query Validation - Overly long query fails", func(t *testing.T) {
		longQ := strings.Repeat("a", 256)
		_, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: longQ})
		if err == nil {
			t.Fatal("expected error for query > 255 chars")
		}
	})

	t.Run("Query Validation - Invalid category UUID fails", func(t *testing.T) {
		_, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "headphones", CategoryID: "not-a-uuid"})
		if err == nil {
			t.Fatal("expected error for invalid category UUID")
		}
	})

	t.Run("Unpublished and suspended products are strictly excluded", func(t *testing.T) {
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "Wireless Headphones"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, p := range prods {
			if p.Status == model.StatusUnpublished || p.Status == model.StatusSuspended || p.Status == model.StatusDraft {
				t.Errorf("product %s with status %s was not excluded", p.ID, p.Status)
			}
		}
		if total < 1 {
			t.Errorf("expected at least 1 published product, got %d", total)
		}
	})

	t.Run("Match against Name, Brand, Description, and Category", func(t *testing.T) {
		byBrand, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "Nike"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(byBrand) == 0 || byBrand[0].ID != "p-3" {
			t.Errorf("expected to find Nike shoe p-3, got %v", byBrand)
		}

		byDesc, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "marathon"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(byDesc) == 0 || byDesc[0].ID != "p-3" {
			t.Errorf("expected to find product matching description 'marathon', got %v", byDesc)
		}

		byCat, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "Audio"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(byCat) == 0 {
			t.Errorf("expected products matching category 'Audio', got 0")
		}
	})

	t.Run("Relevance Ordering - Exact name match ranks highest", func(t *testing.T) {
		prods, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{Query: "Headphones"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(prods) == 0 {
			t.Fatal("expected products, got 0")
		}
		if prods[0].ID != "p-4" {
			t.Errorf("expected exact match p-4 to be first, got %s (%s)", prods[0].ID, prods[0].Name)
		}
	})

	t.Run("Pagination - Limit and Offset", func(t *testing.T) {
		page1, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:  "Headphones",
			Limit:  1,
			Offset: 0,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(page1) != 1 {
			t.Fatalf("expected 1 product on page 1, got %d", len(page1))
		}
		if total <= 1 {
			t.Errorf("expected total > 1, got %d", total)
		}

		page2, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:  "Headphones",
			Limit:  1,
			Offset: 1,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(page2) != 1 {
			t.Fatalf("expected 1 product on page 2, got %d", len(page2))
		}
		if page1[0].ID == page2[0].ID {
			t.Errorf("page 1 and page 2 should have different products")
		}
	})

	t.Run("Scoped Search by CategoryID", func(t *testing.T) {
		prods, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:      "shoes",
			CategoryID: catShoesID,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(prods) == 0 || prods[0].CategoryID != catShoesID {
			t.Errorf("expected products scoped to category %s", catShoesID)
		}
	})

	t.Run("No matching keywords returns empty list without error", func(t *testing.T) {
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query: "nonexistentproductquery123xyz",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 0 || len(prods) != 0 {
			t.Errorf("expected 0 products, got %d", total)
		}
	})
}
