package service_test

import (
	"context"
	"encoding/json"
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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

func (m *mockNotificationClient) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sentRequests)
}

func (m *mockNotificationClient) Snapshot() []*notificationpb.SendNotificationRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*notificationpb.SendNotificationRequest, len(m.sentRequests))
	copy(out, m.sentRequests)
	return out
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

type mockCommonFilterParams struct {
	StoreID            string
	CategoryID         string
	Status             string
	Brand              *string
	MinPrice           *float64
	MaxPrice           *float64
	MinRating          *float64
	MinDiscount        *float64
	Availability       *string
	IsExchangeEligible *bool
	Attributes         []dto.AttributeFilter
}

func mockDiscountPercentage(p *model.Product) float64 {
	if p.MRP <= 0 {
		return 0
	}
	return ((p.MRP - p.Price) / p.MRP) * 100.0
}

func mockMatchesCommonFilters(p *model.Product, f mockCommonFilterParams) bool {
	if f.StoreID != "" && p.StoreID != f.StoreID {
		return false
	}
	if f.CategoryID != "" && p.CategoryID != f.CategoryID {
		return false
	}
	if f.Status != "" && string(p.Status) != f.Status {
		return false
	}
	if f.Brand != nil && strings.TrimSpace(*f.Brand) != "" {
		if !strings.EqualFold(p.Brand, strings.TrimSpace(*f.Brand)) {
			return false
		}
	}
	if f.MinPrice != nil && p.Price < *f.MinPrice {
		return false
	}
	if f.MaxPrice != nil && p.Price > *f.MaxPrice {
		return false
	}
	if f.MinRating != nil && p.AvgRating < *f.MinRating {
		return false
	}
	if f.MinDiscount != nil && mockDiscountPercentage(p) < *f.MinDiscount {
		return false
	}
	if f.IsExchangeEligible != nil && p.IsExchangeEligible != *f.IsExchangeEligible {
		return false
	}
	if !mockMatchesAvailability(p, f.Availability) {
		return false
	}
	if !mockMatchesAttributes(p, f.Attributes, f.Availability) {
		return false
	}
	return true
}

func mockComputeFacets(matched []*model.Product) *model.ProductSearchFacets {
	facets := &model.ProductSearchFacets{
		Categories: []model.CategoryFacetCount{},
		Brands:     []model.BrandFacetCount{},
		Attributes: []model.AttributeFacet{},
	}
	catCounts := map[string]int32{}
	brandCounts := map[string]int32{}
	attrCounts := map[string]map[string]int32{}
	var r4, r3, r2, r1, d10, d20, d30, d50 int32

	inStockStr := dto.AvailabilityInStock
	oosStr := dto.AvailabilityOutOfStock
	lowStr := dto.AvailabilityLowStock

	for i, p := range matched {
		catCounts[p.CategoryID]++
		if b := strings.TrimSpace(p.Brand); b != "" {
			brandCounts[b]++
		}
		if p.AvgRating >= 4.0 {
			r4++
		}
		if p.AvgRating >= 3.0 {
			r3++
		}
		if p.AvgRating >= 2.0 {
			r2++
		}
		if p.AvgRating >= 1.0 {
			r1++
		}
		disc := mockDiscountPercentage(p)
		if disc >= 10.0 {
			d10++
		}
		if disc >= 20.0 {
			d20++
		}
		if disc >= 30.0 {
			d30++
		}
		if disc >= 50.0 {
			d50++
		}
		if p.IsExchangeEligible {
			facets.ExchangeEligibleCount++
		}
		if i == 0 || p.Price < facets.PriceRange.MinPrice {
			facets.PriceRange.MinPrice = p.Price
		}
		if i == 0 || p.Price > facets.PriceRange.MaxPrice {
			facets.PriceRange.MaxPrice = p.Price
		}
		if mockMatchesAvailability(p, &inStockStr) {
			facets.Availability.InStock++
		}
		if mockMatchesAvailability(p, &oosStr) {
			facets.Availability.OutOfStock++
		}
		if mockMatchesAvailability(p, &lowStr) {
			facets.Availability.LowStock++
		}

		seenForProduct := map[string]map[string]bool{}
		for _, v := range p.Variants {
			if v.DeletedAt != nil || v.AttributesJSON == "" {
				continue
			}
			var parsed map[string]any
			if err := json.Unmarshal([]byte(v.AttributesJSON), &parsed); err != nil {
				continue
			}
			for k, val := range parsed {
				valStr := fmt.Sprint(val)
				if seenForProduct[k] == nil {
					seenForProduct[k] = map[string]bool{}
				}
				if seenForProduct[k][valStr] {
					continue
				}
				seenForProduct[k][valStr] = true
				if attrCounts[k] == nil {
					attrCounts[k] = map[string]int32{}
				}
				attrCounts[k][valStr]++
			}
		}
	}

	for cid, cnt := range catCounts {
		facets.Categories = append(facets.Categories, model.CategoryFacetCount{CategoryID: cid, Count: cnt})
	}
	for b, cnt := range brandCounts {
		facets.Brands = append(facets.Brands, model.BrandFacetCount{Brand: b, Count: cnt})
	}
	facets.Ratings = []model.RatingFacetCount{
		{MinRating: 4, Label: "4★ & Up", Count: r4},
		{MinRating: 3, Label: "3★ & Up", Count: r3},
		{MinRating: 2, Label: "2★ & Up", Count: r2},
		{MinRating: 1, Label: "1★ & Up", Count: r1},
	}
	facets.Discounts = []model.DiscountFacetCount{
		{MinDiscount: 10, Label: "10% & Up", Count: d10},
		{MinDiscount: 20, Label: "20% & Up", Count: d20},
		{MinDiscount: 30, Label: "30% & Up", Count: d30},
		{MinDiscount: 50, Label: "50% & Up", Count: d50},
	}
	for k, vals := range attrCounts {
		af := model.AttributeFacet{Key: k}
		for v, cnt := range vals {
			af.Values = append(af.Values, model.AttributeValueFacetCount{Value: v, Count: cnt})
		}
		facets.Attributes = append(facets.Attributes, af)
	}
	return facets
}

type mockScoredProduct struct {
	product *model.Product
	score   float64
}

func mockSortProducts(scored []*mockScoredProduct, sortBy, sortOrder *string, defaultRelevance bool) {
	dir := func(def string) string {
		if sortOrder != nil && *sortOrder != "" {
			return strings.ToUpper(*sortOrder)
		}
		return def
	}
	sb := ""
	if sortBy != nil {
		sb = strings.ToUpper(*sortBy)
	}

	sort.Slice(scored, func(i, j int) bool {
		a, b := scored[i].product, scored[j].product
		switch sb {
		case dto.SortByPriceAsc:
			if a.Price != b.Price {
				return a.Price < b.Price
			}
		case dto.SortByPriceDesc:
			if a.Price != b.Price {
				return a.Price > b.Price
			}
		case dto.SortByPrice:
			if a.Price != b.Price {
				if dir(dto.SortOrderAsc) == dto.SortOrderAsc {
					return a.Price < b.Price
				}
				return a.Price > b.Price
			}
		case dto.SortByRatingDesc:
			if a.AvgRating != b.AvgRating {
				return a.AvgRating > b.AvgRating
			}
		case dto.SortByRating:
			if a.AvgRating != b.AvgRating {
				if dir(dto.SortOrderDesc) == dto.SortOrderDesc {
					return a.AvgRating > b.AvgRating
				}
				return a.AvgRating < b.AvgRating
			}
		case dto.SortByNewest:
			if !a.CreatedAt.Equal(b.CreatedAt) {
				if dir(dto.SortOrderDesc) == dto.SortOrderDesc {
					return a.CreatedAt.After(b.CreatedAt)
				}
				return a.CreatedAt.Before(b.CreatedAt)
			}
		case dto.SortByBestselling:
			if a.SalesCount != b.SalesCount {
				if dir(dto.SortOrderDesc) == dto.SortOrderDesc {
					return a.SalesCount > b.SalesCount
				}
				return a.SalesCount < b.SalesCount
			}
			if a.AvgRating != b.AvgRating {
				return a.AvgRating > b.AvgRating
			}
		case dto.SortByPopularity:
			scoreA := float64(a.SalesCount)*1.0 + a.AvgRating*5.0
			scoreB := float64(b.SalesCount)*1.0 + b.AvgRating*5.0
			if scoreA != scoreB {
				if dir(dto.SortOrderDesc) == dto.SortOrderDesc {
					return scoreA > scoreB
				}
				return scoreA < scoreB
			}
			if a.SalesCount != b.SalesCount {
				return a.SalesCount > b.SalesCount
			}
			if a.AvgRating != b.AvgRating {
				return a.AvgRating > b.AvgRating
			}
		default:
			if defaultRelevance && scored[i].score != scored[j].score {
				if dir(dto.SortOrderDesc) == dto.SortOrderDesc {
					return scored[i].score > scored[j].score
				}
				return scored[i].score < scored[j].score
			}
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID < b.ID
	})
}

func (m *mockRepo) ListProducts(ctx context.Context, filter dto.ListProductsRequest) ([]*model.Product, int32, error) {
	res, err := m.ListProductsWithFacets(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	return res.Products, res.Total, nil
}

func (m *mockRepo) ListProductsWithFacets(ctx context.Context, filter dto.ListProductsRequest) (*model.ProductListResult, error) {
	var scored []*mockScoredProduct
	var allMatched []*model.Product
	for _, p := range m.products {
		if p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
			continue
		}
		if !mockMatchesCommonFilters(p, mockCommonFilterParams{
			StoreID:            filter.StoreID,
			CategoryID:         filter.CategoryID,
			Status:             filter.Status,
			Brand:              filter.Brand,
			MinPrice:           filter.MinPrice,
			MaxPrice:           filter.MaxPrice,
			MinRating:          filter.MinRating,
			MinDiscount:        filter.MinDiscount,
			Availability:       filter.Availability,
			IsExchangeEligible: filter.IsExchangeEligible,
			Attributes:         filter.Attributes,
		}) {
			continue
		}
		allMatched = append(allMatched, p)
		scored = append(scored, &mockScoredProduct{product: p})
	}
	mockSortProducts(scored, filter.SortBy, filter.SortOrder, false)
	out := make([]*model.Product, 0, len(scored))
	for _, s := range scored {
		out = append(out, s.product)
	}
	return &model.ProductListResult{
		Products: out,
		Total:    int32(len(out)),
		Facets:   mockComputeFacets(allMatched),
	}, nil
}

func (m *mockRepo) SearchProducts(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) ([]*model.Product, int32, error) {
	res, err := m.SearchProductsWithFacets(ctx, req, matchingCategoryIDs)
	if err != nil {
		return nil, 0, err
	}
	return res.Products, res.Total, nil
}

func (m *mockRepo) SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest, matchingCategoryIDs []string) (*model.ProductListResult, error) {
	queryLower := strings.ToLower(strings.TrimSpace(req.Query))
	catIDMap := make(map[string]bool)
	for _, cid := range matchingCategoryIDs {
		catIDMap[cid] = true
	}

	statusFilter := ""
	if req.Status != nil {
		statusFilter = *req.Status
	}

	var scored []*mockScoredProduct
	var allMatched []*model.Product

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
		if !mockMatchesCommonFilters(p, mockCommonFilterParams{
			StoreID:            req.StoreID,
			CategoryID:         req.CategoryID,
			Status:             statusFilter,
			Brand:              req.Brand,
			MinPrice:           req.MinPrice,
			MaxPrice:           req.MaxPrice,
			MinRating:          req.MinRating,
			MinDiscount:        req.MinDiscount,
			Availability:       req.Availability,
			IsExchangeEligible: req.IsExchangeEligible,
			Attributes:         req.Attributes,
		}) {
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
			allMatched = append(allMatched, p)
			scored = append(scored, &mockScoredProduct{product: p, score: score})
		}
	}

	mockSortProducts(scored, req.SortBy, req.SortOrder, true)

	total := int32(len(scored))
	facets := mockComputeFacets(allMatched)
	limit := int(req.Limit)
	if limit <= 0 {
		limit = 50
	}
	offset := int(req.Offset)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(scored) {
		return &model.ProductListResult{Products: []*model.Product{}, Total: total, Facets: facets}, nil
	}
	end := offset + limit
	if end > len(scored) {
		end = len(scored)
	}

	res := make([]*model.Product, 0, end-offset)
	for _, sp := range scored[offset:end] {
		res = append(res, sp.product)
	}

	return &model.ProductListResult{Products: res, Total: total, Facets: facets}, nil
}

func mockVariantIsAvailable(v model.ProductVariant, availability string) bool {
	if v.DeletedAt != nil ||
		v.Status == model.StatusOutOfStock ||
		v.Status == model.StatusDiscontinued ||
		v.Status == model.StatusUnpublished ||
		v.Status == model.StatusSuspended ||
		v.Status == model.StatusDeleted {
		return false
	}
	switch availability {
	case dto.AvailabilityInStock:
		return v.Stock > 0
	case dto.AvailabilityLowStock:
		return v.Status == model.StatusLowStock || (v.Stock > 0 && v.Stock <= 5)
	default:
		return true
	}
}

func mockMatchesAvailability(p *model.Product, availability *string) bool {
	if availability == nil {
		return true
	}
	var activeVariants []model.ProductVariant
	for _, v := range p.Variants {
		if v.DeletedAt == nil {
			activeVariants = append(activeVariants, v)
		}
	}
	switch *availability {
	case dto.AvailabilityInStock:
		if p.Status != model.StatusPublished && p.Status != model.StatusInStock && p.Status != model.StatusLowStock {
			return false
		}
		if len(activeVariants) == 0 {
			return true
		}
		for _, v := range activeVariants {
			if mockVariantIsAvailable(v, dto.AvailabilityInStock) {
				return true
			}
		}
		return false
	case dto.AvailabilityOutOfStock:
		if p.Status == model.StatusOutOfStock || p.Status == model.StatusDiscontinued {
			return true
		}
		if len(activeVariants) == 0 {
			return false
		}
		for _, v := range activeVariants {
			if mockVariantIsAvailable(v, dto.AvailabilityInStock) {
				return false
			}
		}
		return true
	case dto.AvailabilityLowStock:
		if p.Status != model.StatusPublished && p.Status != model.StatusInStock && p.Status != model.StatusLowStock {
			return false
		}
		if p.Status == model.StatusLowStock {
			return true
		}
		for _, v := range activeVariants {
			if mockVariantIsAvailable(v, dto.AvailabilityLowStock) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func mockMatchesAttributes(p *model.Product, attrs []dto.AttributeFilter, availability *string) bool {
	if len(attrs) == 0 {
		return true
	}
	for _, v := range p.Variants {
		if v.DeletedAt != nil || v.AttributesJSON == "" {
			continue
		}
		if availability != nil && (*availability == dto.AvailabilityInStock || *availability == dto.AvailabilityLowStock) {
			if !mockVariantIsAvailable(v, *availability) {
				continue
			}
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(v.AttributesJSON), &parsed); err != nil {
			continue
		}
		allMatched := true
		for _, filter := range attrs {
			matchedAttr := false
			for k, val := range parsed {
				if strings.EqualFold(k, filter.Key) && strings.EqualFold(fmt.Sprint(val), filter.Value) {
					matchedAttr = true
					break
				}
			}
			if !matchedAttr {
				allMatched = false
				break
			}
		}
		if allMatched {
			return true
		}
	}
	return false
}

func (m *mockRepo) UpdateProduct(ctx context.Context, p *model.Product) error {
	if p.Status == model.StatusDiscontinued || p.DeletedAt != nil {
		return appErrors.NotFound("product not found")
	}
	p.UpdatedAt = time.Now()
	m.products[p.ID] = p
	return nil
}

func (m *mockRepo) UpdateProductWithReportSync(ctx context.Context, p *model.Product) error {
	if err := m.UpdateProduct(ctx, p); err != nil {
		return err
	}
	for _, r := range m.reports {
		if r.ProductID == p.ID && (r.Status == model.ReportStatusPending || r.Status == model.ReportStatusReviewed) {
			r.Status = model.ReportStatusActionTaken
			r.UpdatedAt = time.Now()
		}
	}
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

func (m *mockRepo) DeleteProductWithReportSync(ctx context.Context, id string) error {
	if err := m.DeleteProduct(ctx, id); err != nil {
		return err
	}
	for _, r := range m.reports {
		if r.ProductID == id && (r.Status == model.ReportStatusPending || r.Status == model.ReportStatusReviewed) {
			r.Status = model.ReportStatusActionTaken
			r.UpdatedAt = time.Now()
		}
	}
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
		matchUser := userID != "" && rs.UserID != nil && *rs.UserID == userID
		matchSess := sessionID != "" && rs.SessionID != nil && *rs.SessionID == sessionID && rs.UserID == nil
		if matchUser || matchSess {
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

func (m *mockRepo) SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error {
	return nil
}

func (m *mockRepo) EnqueueOutboxEvent(ctx context.Context, evt *outbox.Event) error {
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

func (m *mockRepo) UpdateProductReportStatus(ctx context.Context, id string, status model.ReportStatus) (*model.ProductReport, error) {
	r, ok := m.reports[id]
	if !ok {
		return nil, appErrors.NotFound("product report not found")
	}
	if err := model.ValidateReportStatusTransition(r.Status, status); err != nil {
		return nil, err
	}
	if r.Status != status {
		r.Status = status
		r.UpdatedAt = time.Now()
	}
	return r, nil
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

	notifClient := &mockNotificationClient{}
	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, nil, notifClient, nil)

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

	notifClient := &mockNotificationClient{}
	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, nil, notifClient, nil)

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
		Weight:     2.1,
	})
	if err != nil {
		t.Fatalf("failed to create product: %v", err)
	}

	t.Run("merchant can update own product weight and preserve omitted weight", func(t *testing.T) {
		newWeight := 2.4
		updated, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:     prod.ID,
			Weight: &newWeight,
		})
		if err != nil {
			t.Fatalf("expected weight update to succeed, got %v", err)
		}
		if updated.Weight != 2.4 {
			t.Fatalf("expected Weight 2.4, got %v", updated.Weight)
		}

		// Updating another field without Weight preserves 2.4
		desc := "Updated description"
		updated2, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:          prod.ID,
			Description: &desc,
		})
		if err != nil {
			t.Fatalf("expected update without weight to succeed, got %v", err)
		}
		if updated2.Weight != 2.4 {
			t.Fatalf("expected preserved Weight 2.4, got %v", updated2.Weight)
		}

		// Negative weight is rejected
		negWeight := -0.5
		if _, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:     prod.ID,
			Weight: &negWeight,
		}); err == nil {
			t.Fatal("expected negative weight to be rejected")
		}

		// Switching WeightUnit from KG to GRAM converts 2.4 KG -> 2400 GRAM
		gramUnit := "GRAM"
		convertedToGram, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:         prod.ID,
			WeightUnit: &gramUnit,
		})
		if err != nil {
			t.Fatalf("expected unit conversion to GRAM to succeed, got %v", err)
		}
		if convertedToGram.WeightUnit != model.WeightUnitGram || convertedToGram.Weight != 2400.0 || convertedToGram.WeightInGrams() != 2400.0 {
			t.Fatalf("expected 2400 GRAM, got %v %s (grams=%v)", convertedToGram.Weight, convertedToGram.WeightUnit, convertedToGram.WeightInGrams())
		}

		// Updating both Weight and WeightUnit sets both directly
		newKgWeight := 3.5
		kgUnit := "KG"
		updatedBoth, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:         prod.ID,
			Weight:     &newKgWeight,
			WeightUnit: &kgUnit,
		})
		if err != nil {
			t.Fatalf("expected updating both weight and unit to succeed, got %v", err)
		}
		if updatedBoth.WeightUnit != model.WeightUnitKg || updatedBoth.Weight != 3.5 || updatedBoth.WeightInGrams() != 3500.0 {
			t.Fatalf("expected 3.5 KG (3500g), got %v %s (grams=%v)", updatedBoth.Weight, updatedBoth.WeightUnit, updatedBoth.WeightInGrams())
		}

		// Invalid weight unit rejected
		badUnit := "POUNDS"
		if _, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:         prod.ID,
			WeightUnit: &badUnit,
		}); err == nil {
			t.Fatal("expected invalid weight_unit to be rejected")
		}
	})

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

	notifClient := &mockNotificationClient{}
	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, nil, notifClient, nil)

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
		adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
			UserID: "admin-123",
			Role:   auth.RoleAdmin,
		})
		reports, total, err := svc.ListProductReports(adminCtx, dto.ListProductReportsRequest{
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

	t.Run("unauthenticated and customer callers cannot list product reports", func(t *testing.T) {
		if _, _, err := svc.ListProductReports(context.Background(), dto.ListProductReportsRequest{}); err == nil {
			t.Fatal("expected unauthorized error for unauthenticated caller")
		}
		if _, _, err := svc.ListProductReports(customerCtx, dto.ListProductReportsRequest{}); err == nil {
			t.Fatal("expected forbidden error for customer caller")
		}
	})
}

func TestProductReportModerationSyncAndStatusUpdates(t *testing.T) {
	repo := newMockRepo()
	storeID := "11111111-1111-1111-1111-111111111111"
	catID := "22222222-2222-2222-2222-222222222222"
	merchantID := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	adminID := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	reporter1 := "cccccccc-cccc-cccc-cccc-cccccccccccc"
	reporter2 := "dddddddd-dddd-dddd-dddd-dddddddddddd"
	reporter3 := "eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee"

	storeClient := &mockStoreClient{
		stores: map[string]*storepb.Store{
			storeID: {Id: storeID, MerchantId: merchantID, Name: "Test Store", ApprovalStatus: "APPROVED"},
		},
	}
	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			catID: {Id: catID, IsActive: true},
		},
	}

	notifClient := &mockNotificationClient{}
	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, nil, notifClient, nil)

	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: adminID, Role: auth.RoleAdmin})
	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: merchantID, Role: auth.RoleMerchant})
	customerCtx1 := auth.WithUser(context.Background(), &auth.UserContext{UserID: reporter1, Role: auth.RoleCustomer})
	customerCtx2 := auth.WithUser(context.Background(), &auth.UserContext{UserID: reporter2, Role: auth.RoleCustomer})
	customerCtx3 := auth.WithUser(context.Background(), &auth.UserContext{UserID: reporter3, Role: auth.RoleCustomer})

	createPublishedProduct := func(sku string) *model.Product {
		p, err := svc.CreateProduct(adminCtx, dto.CreateProductRequest{
			StoreID:     storeID,
			CategoryID:  catID,
			SKU:         sku,
			Name:        "Moderation Test Product " + sku,
			Description: "Description",
			Price:       25.0,
			MRP:         30.0,
			Status:      string(model.StatusPublished),
			ImageURL:    "https://example.com/img.png",
		})
		if err != nil {
			t.Fatalf("failed to create product %s: %v", sku, err)
		}
		return p
	}

	t.Run("Suspending reported product transitions PENDING and REVIEWED reports to ACTION_TAKEN and preserves DISMISSED and other products", func(t *testing.T) {
		p1 := createPublishedProduct("MOD-SUSP-1")
		p2 := createPublishedProduct("MOD-SUSP-2")

		repPending, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  p1.ID,
			ReporterID: reporter1,
			Reason:     "COUNTERFEIT",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}
		repReviewed, err := svc.ReportProduct(customerCtx2, dto.ReportProductRequest{
			ProductID:  p1.ID,
			ReporterID: reporter2,
			Reason:     "SPAM",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}
		repDismissed, err := svc.ReportProduct(customerCtx3, dto.ReportProductRequest{
			ProductID:  p1.ID,
			ReporterID: reporter3,
			Reason:     "OTHER",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}
		repOtherProduct, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  p2.ID,
			ReporterID: reporter1,
			Reason:     "PROHIBITED",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}

		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     repReviewed.ID,
			Status: string(model.ReportStatusReviewed),
		}); err != nil {
			t.Fatalf("UpdateProductReportStatus REVIEWED failed: %v", err)
		}
		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     repDismissed.ID,
			Status: string(model.ReportStatusDismissed),
		}); err != nil {
			t.Fatalf("UpdateProductReportStatus DISMISSED failed: %v", err)
		}

		suspStatus := string(model.StatusSuspended)
		updated, err := svc.UpdateProduct(adminCtx, dto.UpdateProductRequest{
			ID:     p1.ID,
			Status: &suspStatus,
		})
		if err != nil {
			t.Fatalf("UpdateProduct SUSPENDED failed: %v", err)
		}
		if updated.Status != model.StatusSuspended {
			t.Fatalf("expected SUSPENDED, got %s", updated.Status)
		}

		// Retry should be idempotent
		if _, err := svc.UpdateProduct(adminCtx, dto.UpdateProductRequest{
			ID:     p1.ID,
			Status: &suspStatus,
		}); err != nil {
			t.Fatalf("retry UpdateProduct SUSPENDED failed: %v", err)
		}

		if got := repo.reports[repPending.ID].Status; got != model.ReportStatusActionTaken {
			t.Errorf("expected PENDING report to become ACTION_TAKEN, got %s", got)
		}
		if got := repo.reports[repReviewed.ID].Status; got != model.ReportStatusActionTaken {
			t.Errorf("expected REVIEWED report to become ACTION_TAKEN, got %s", got)
		}
		if got := repo.reports[repDismissed.ID].Status; got != model.ReportStatusDismissed {
			t.Errorf("expected DISMISSED report to stay DISMISSED, got %s", got)
		}
		if got := repo.reports[repOtherProduct.ID].Status; got != model.ReportStatusPending {
			t.Errorf("expected unrelated product report to stay PENDING, got %s", got)
		}
	})

	t.Run("Admin unpublishing reported product updates reports to ACTION_TAKEN while merchant unpublish does not", func(t *testing.T) {
		pAdmin := createPublishedProduct("MOD-UNPUB-ADMIN")
		pMerchant := createPublishedProduct("MOD-UNPUB-MERCH")

		repAdmin, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  pAdmin.ID,
			ReporterID: reporter1,
			Reason:     "INAPPROPRIATE",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}
		repMerchant, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  pMerchant.ID,
			ReporterID: reporter1,
			Reason:     "INAPPROPRIATE",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}

		unpubStatus := string(model.StatusUnpublished)
		if _, err := svc.UpdateProduct(adminCtx, dto.UpdateProductRequest{
			ID:     pAdmin.ID,
			Status: &unpubStatus,
		}); err != nil {
			t.Fatalf("admin UpdateProduct UNPUBLISHED failed: %v", err)
		}
		if _, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:     pMerchant.ID,
			Status: &unpubStatus,
		}); err != nil {
			t.Fatalf("merchant UpdateProduct UNPUBLISHED failed: %v", err)
		}

		if got := repo.reports[repAdmin.ID].Status; got != model.ReportStatusActionTaken {
			t.Errorf("expected admin unpublish report to become ACTION_TAKEN, got %s", got)
		}
		if got := repo.reports[repMerchant.ID].Status; got != model.ReportStatusPending {
			t.Errorf("expected merchant unpublish report to remain PENDING, got %s", got)
		}
	})

	t.Run("Admin deleting reported product updates reports to ACTION_TAKEN while merchant delete does not", func(t *testing.T) {
		pAdminDel := createPublishedProduct("MOD-DEL-ADMIN")
		pMerchDel := createPublishedProduct("MOD-DEL-MERCH")

		repAdmin, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  pAdminDel.ID,
			ReporterID: reporter1,
			Reason:     "PROHIBITED",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}
		repMerchant, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  pMerchDel.ID,
			ReporterID: reporter1,
			Reason:     "PROHIBITED",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}

		if err := svc.DeleteProduct(adminCtx, pAdminDel.ID); err != nil {
			t.Fatalf("admin DeleteProduct failed: %v", err)
		}
		if err := svc.DeleteProduct(merchantCtx, pMerchDel.ID); err != nil {
			t.Fatalf("merchant DeleteProduct failed: %v", err)
		}

		if got := repo.reports[repAdmin.ID].Status; got != model.ReportStatusActionTaken {
			t.Errorf("expected admin delete report to become ACTION_TAKEN, got %s", got)
		}
		if got := repo.reports[repMerchant.ID].Status; got != model.ReportStatusPending {
			t.Errorf("expected merchant delete report to remain PENDING, got %s", got)
		}
	})

	t.Run("Manual UpdateProductReportStatus authorization, validation, and transitions", func(t *testing.T) {
		p := createPublishedProduct("MOD-MANUAL-1")
		rep, err := svc.ReportProduct(customerCtx1, dto.ReportProductRequest{
			ProductID:  p.ID,
			ReporterID: reporter1,
			Reason:     "MISLEADING",
		})
		if err != nil {
			t.Fatalf("ReportProduct failed: %v", err)
		}

		// Unauthenticated rejected
		if _, err := svc.UpdateProductReportStatus(context.Background(), dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusReviewed),
		}); err == nil {
			t.Fatal("expected unauthorized error for unauthenticated caller")
		}

		// Customer and Merchant rejected
		if _, err := svc.UpdateProductReportStatus(customerCtx1, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusReviewed),
		}); err == nil {
			t.Fatal("expected forbidden error for customer")
		}
		if _, err := svc.UpdateProductReportStatus(merchantCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusReviewed),
		}); err == nil {
			t.Fatal("expected forbidden error for merchant")
		}

		// Invalid ID or status rejected
		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     "not-a-uuid",
			Status: string(model.ReportStatusReviewed),
		}); err == nil {
			t.Fatal("expected error for invalid report UUID")
		}
		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: "INVALID_STATUS",
		}); err == nil {
			t.Fatal("expected error for invalid report status")
		}
		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     "99999999-9999-9999-9999-999999999999",
			Status: string(model.ReportStatusReviewed),
		}); err == nil {
			t.Fatal("expected not found error for missing report")
		}

		// Valid: PENDING -> REVIEWED
		updated, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusReviewed),
		})
		if err != nil || updated.Status != model.ReportStatusReviewed {
			t.Fatalf("expected PENDING -> REVIEWED to succeed, got %v (status %v)", err, updated)
		}

		// Invalid: REVIEWED -> PENDING
		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusPending),
		}); err == nil {
			t.Fatal("expected error for invalid transition REVIEWED -> PENDING")
		}

		// Idempotent: REVIEWED -> REVIEWED
		updated, err = svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusReviewed),
		})
		if err != nil || updated.Status != model.ReportStatusReviewed {
			t.Fatalf("expected idempotent REVIEWED -> REVIEWED to succeed, got %v", err)
		}

		// Valid: REVIEWED -> ACTION_TAKEN
		updated, err = svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusActionTaken),
		})
		if err != nil || updated.Status != model.ReportStatusActionTaken {
			t.Fatalf("expected REVIEWED -> ACTION_TAKEN to succeed, got %v", err)
		}

		// Invalid: ACTION_TAKEN -> DISMISSED
		if _, err := svc.UpdateProductReportStatus(adminCtx, dto.UpdateProductReportStatusRequest{
			ID:     rep.ID,
			Status: string(model.ReportStatusDismissed),
		}); err == nil {
			t.Fatal("expected error for invalid transition ACTION_TAKEN -> DISMISSED")
		}
	})

	t.Run("Moderation suspend and delete notify merchant", func(t *testing.T) {
		beforeCount := notifClient.Count()
		pSusp := createPublishedProduct("MOD-NOTIF-SUSP")
		suspStatus := string(model.StatusSuspended)
		if _, err := svc.UpdateProduct(adminCtx, dto.UpdateProductRequest{
			ID:     pSusp.ID,
			Status: &suspStatus,
		}); err != nil {
			t.Fatalf("UpdateProduct SUSPENDED failed: %v", err)
		}

		pDel := createPublishedProduct("MOD-NOTIF-DEL")
		if err := svc.DeleteProduct(adminCtx, pDel.ID); err != nil {
			t.Fatalf("DeleteProduct failed: %v", err)
		}

		var sawSuspended, sawDeleted bool
		deadline := time.Now().Add(1 * time.Second)
		for time.Now().Before(deadline) {
			snapshot := notifClient.Snapshot()
			if len(snapshot) > beforeCount {
				sawSuspended = false
				sawDeleted = false
				for _, n := range snapshot[beforeCount:] {
					if n.UserId == merchantID && strings.Contains(n.Subject, "Product Suspended") {
						sawSuspended = true
					}
					if n.UserId == merchantID && strings.Contains(n.Subject, "Product Deleted") {
						sawDeleted = true
					}
				}
				if sawSuspended && sawDeleted {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
		}

		if !sawSuspended || !sawDeleted {
			t.Fatalf("expected both suspended (%v) and deleted (%v) merchant notifications", sawSuspended, sawDeleted)
		}
	})

	t.Run("Merchant cannot update, delete, or delete variant of a SUSPENDED product; admin can", func(t *testing.T) {
		p := createPublishedProduct("MOD-BLOCK-SUSP")
		p.Variants = []model.ProductVariant{{ID: "var-block-1", ProductID: p.ID, SKU: "SKU-VAR-BLOCK", Name: "Default", Price: 25.0, Stock: 5, Status: model.StatusInStock}}
		_ = repo.UpdateProduct(adminCtx, p)

		suspStatus := string(model.StatusSuspended)
		if _, err := svc.UpdateProduct(adminCtx, dto.UpdateProductRequest{
			ID:     p.ID,
			Status: &suspStatus,
		}); err != nil {
			t.Fatalf("admin suspend failed: %v", err)
		}

		newName := "Attempted Merchant Edit"
		if _, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:   p.ID,
			Name: &newName,
		}); err == nil {
			t.Fatal("expected merchant UpdateProduct on suspended product to be blocked")
		}

		pubStatus := string(model.StatusPublished)
		if _, err := svc.UpdateProduct(merchantCtx, dto.UpdateProductRequest{
			ID:     p.ID,
			Status: &pubStatus,
		}); err == nil {
			t.Fatal("expected merchant status change on suspended product to be blocked")
		}

		if err := svc.DeleteProduct(merchantCtx, p.ID); err == nil {
			t.Fatal("expected merchant DeleteProduct on suspended product to be blocked")
		}

		if err := svc.DeleteProductVariant(merchantCtx, p.ID, "var-block-1"); err == nil {
			t.Fatal("expected merchant DeleteProductVariant on suspended product to be blocked")
		}

		// Admin can still update/unsuspend
		if updated, err := svc.UpdateProduct(adminCtx, dto.UpdateProductRequest{
			ID:     p.ID,
			Status: &pubStatus,
		}); err != nil || updated.Status != model.StatusPublished {
			t.Fatalf("expected admin to be able to update suspended product, got err=%v", err)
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
	notifClient := &mockNotificationClient{}
	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, nil, notifClient, nil)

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
	notifClient := &mockNotificationClient{}
	svc := service.NewProductServiceWithAllClients(repo, storeClient, catClient, nil, notifClient, nil)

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

	t.Run("list combines userId and sessionId", func(t *testing.T) {
		otherUserID := "22222222-2222-2222-2222-222222222222"
		if _, err := svc.RecordRecentSearch(ctx, userID, "", "laptop"); err != nil {
			t.Fatalf("unexpected error recording user search: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
		if _, err := svc.RecordRecentSearch(ctx, userID, "", "phone"); err != nil {
			t.Fatalf("unexpected error recording user search: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
		if _, err := svc.RecordRecentSearch(ctx, "", "sess-combo", "keyboard"); err != nil {
			t.Fatalf("unexpected error recording guest search: %v", err)
		}
		if _, err := svc.RecordRecentSearch(ctx, otherUserID, "", "secret-user"); err != nil {
			t.Fatalf("unexpected error recording other user search: %v", err)
		}
		if _, err := svc.RecordRecentSearch(ctx, "", "sess-other", "secret-sess"); err != nil {
			t.Fatalf("unexpected error recording other session search: %v", err)
		}

		combined, err := svc.ListRecentSearches(ctx, userID, "sess-combo", 10)
		if err != nil {
			t.Fatalf("unexpected error listing combined searches: %v", err)
		}
		if len(combined) != 3 {
			t.Fatalf("expected 3 searches, got %d", len(combined))
		}
		if combined[0].SearchQuery != "keyboard" || combined[1].SearchQuery != "phone" || combined[2].SearchQuery != "laptop" {
			t.Fatalf("unexpected order result: [%s, %s, %s]", combined[0].SearchQuery, combined[1].SearchQuery, combined[2].SearchQuery)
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

func TestProductService_SearchProducts_Filters(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	storeID := "11111111-1111-1111-1111-111111111111"
	catShoesID := "33333333-3333-3333-3333-333333333333"
	catApparelID := "44444444-4444-4444-4444-444444444444"

	catClient := &mockCategoryClient{
		categories: map[string]*categorypb.Category{
			catShoesID:   {Id: catShoesID, Name: "Running Shoes", IsActive: true},
			catApparelID: {Id: catApparelID, Name: "Running Apparel", IsActive: true},
		},
	}
	svc := service.NewProductService(repo, nil, catClient, nil)
	now := time.Now()

	pNikeInStock := &model.Product{
		ID:          "p-nike-in",
		StoreID:     storeID,
		CategoryID:  catShoesID,
		SKU:         "NIKE-RUN-01",
		Name:        "Nike Running Shoes Pro",
		Brand:       "Nike",
		Description: "Lightweight running shoes",
		Price:       150.00,
		Status:      model.StatusPublished,
		AvgRating:   4.8,
		CreatedAt:   now.Add(-10 * time.Minute),
		Variants: []model.ProductVariant{
			{ID: "v-1", Stock: 12, Status: model.StatusInStock, AttributesJSON: `{"color":"Black","size":"10"}`},
			{ID: "v-2", Stock: 0, Status: model.StatusOutOfStock, AttributesJSON: `{"color":"White","size":"10"}`},
		},
	}
	pNikeLowStock := &model.Product{
		ID:          "p-nike-low",
		StoreID:     storeID,
		CategoryID:  catShoesID,
		SKU:         "NIKE-RUN-02",
		Name:        "Nike Running Shoes Lite",
		Brand:       "Nike",
		Description: "Breathable running shoes",
		Price:       90.00,
		Status:      model.StatusPublished,
		AvgRating:   4.4,
		CreatedAt:   now.Add(-9 * time.Minute),
		Variants: []model.ProductVariant{
			{ID: "v-3", Stock: 3, Status: model.StatusLowStock, AttributesJSON: `{"color":"Blue","size":"9"}`},
		},
	}
	pAdidasOOS := &model.Product{
		ID:          "p-adidas-oos",
		StoreID:     storeID,
		CategoryID:  catShoesID,
		SKU:         "ADIDAS-RUN-01",
		Name:        "Adidas Running Shoes Boost",
		Brand:       "Adidas",
		Description: "Cushioned running shoes",
		Price:       180.00,
		Status:      model.StatusOutOfStock,
		AvgRating:   4.7,
		CreatedAt:   now.Add(-8 * time.Minute),
		Variants: []model.ProductVariant{
			{ID: "v-4", Stock: 0, Status: model.StatusOutOfStock, AttributesJSON: `{"color":"Black","size":"10"}`},
		},
	}
	pNikeJacket := &model.Product{
		ID:          "p-nike-jacket",
		StoreID:     storeID,
		CategoryID:  catApparelID,
		SKU:         "NIKE-JKT-01",
		Name:        "Nike Running Jacket",
		Brand:       "Nike",
		Description: "Windproof running layer",
		Price:       120.00,
		Status:      model.StatusPublished,
		AvgRating:   4.5,
		CreatedAt:   now.Add(-7 * time.Minute),
		Variants: []model.ProductVariant{
			{ID: "v-5", Stock: 8, Status: model.StatusInStock, AttributesJSON: `{"color":"Black","size":"M"}`},
		},
	}
	pUnpublished := &model.Product{
		ID:          "p-unpub",
		StoreID:     storeID,
		CategoryID:  catShoesID,
		SKU:         "NIKE-UNPUB",
		Name:        "Nike Running Prototype",
		Brand:       "Nike",
		Description: "Unpublished running shoes",
		Price:       150.00,
		Status:      model.StatusUnpublished,
		CreatedAt:   now.Add(-6 * time.Minute),
		Variants: []model.ProductVariant{
			{ID: "v-6", Stock: 20, Status: model.StatusInStock, AttributesJSON: `{"color":"Black","size":"10"}`},
		},
	}

	for _, p := range []*model.Product{pNikeInStock, pNikeLowStock, pAdidasOOS, pNikeJacket, pUnpublished} {
		repo.products[p.ID] = p
	}

	t.Run("Filter by Brand case-insensitively", func(t *testing.T) {
		brand := "nike"
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query: "running",
			Brand: &brand,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 3 {
			t.Fatalf("expected 3 visible Nike products, got %d", total)
		}
		for _, p := range prods {
			if p.Brand != "Nike" || p.Status == model.StatusUnpublished {
				t.Errorf("unexpected product returned: %+v", p)
			}
		}
	})

	t.Run("Filter by Category", func(t *testing.T) {
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:      "running",
			CategoryID: catApparelID,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1 || prods[0].ID != pNikeJacket.ID {
			t.Fatalf("expected only p-nike-jacket, got %+v", prods)
		}
	})

	t.Run("Filter by Price Range (minPrice and maxPrice)", func(t *testing.T) {
		minP, maxP := 100.0, 160.0
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:    "running",
			MinPrice: &minP,
			MaxPrice: &maxP,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 2 {
			t.Fatalf("expected 2 products in [100,160], got %d", total)
		}
		for _, p := range prods {
			if p.Price < 100.0 || p.Price > 160.0 {
				t.Errorf("product price %.2f out of range", p.Price)
			}
		}
	})

	t.Run("Filter by Availability (IN_STOCK, OUT_OF_STOCK, LOW_STOCK)", func(t *testing.T) {
		inStock := dto.AvailabilityInStock
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:        "running",
			Availability: &inStock,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 3 {
			t.Fatalf("expected 3 in-stock products (excluding unpublished & OOS), got %d", total)
		}
		for _, p := range prods {
			if p.ID == pAdidasOOS.ID || p.ID == pUnpublished.ID {
				t.Errorf("unexpected non-available product: %s", p.ID)
			}
		}

		oos := dto.AvailabilityOutOfStock
		oosProds, oosTotal, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:        "running",
			Availability: &oos,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if oosTotal != 1 || oosProds[0].ID != pAdidasOOS.ID {
			t.Fatalf("expected only p-adidas-oos for OUT_OF_STOCK, got %+v", oosProds)
		}

		low := dto.AvailabilityLowStock
		lowProds, lowTotal, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:        "running",
			Availability: &low,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if lowTotal != 1 || lowProds[0].ID != pNikeLowStock.ID {
			t.Fatalf("expected only p-nike-low for LOW_STOCK, got %+v", lowProds)
		}
	})

	t.Run("Filter by Product Attributes", func(t *testing.T) {
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query: "running",
			Attributes: []dto.AttributeFilter{
				{Key: "color", Value: "black"},
				{Key: "size", Value: "10"},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// Matches pNikeInStock and pAdidasOOS; excludes pUnpublished (visibility rule) and pNikeJacket (size M)
		if total != 2 {
			t.Fatalf("expected 2 visible products matching black+size 10, got %d (%+v)", total, prods)
		}
	})

	t.Run("Combine all filters simultaneously", func(t *testing.T) {
		brand := "Nike"
		minP := 100.0
		maxP := 200.0
		inStock := dto.AvailabilityInStock
		prods, total, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:        "running",
			CategoryID:   catShoesID,
			Brand:        &brand,
			MinPrice:     &minP,
			MaxPrice:     &maxP,
			Availability: &inStock,
			Attributes: []dto.AttributeFilter{
				{Key: "color", Value: "Black"},
				{Key: "size", Value: "10"},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1 || prods[0].ID != pNikeInStock.ID {
			t.Fatalf("expected only p-nike-in when combining all filters, got %+v", prods)
		}

		// White size 10 on pNikeInStock has stock 0, so combining with IN_STOCK must exclude it
		noneProds, noneTotal, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:        "running",
			CategoryID:   catShoesID,
			Brand:        &brand,
			Availability: &inStock,
			Attributes: []dto.AttributeFilter{
				{Key: "color", Value: "White"},
				{Key: "size", Value: "10"},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if noneTotal != 0 || len(noneProds) != 0 {
			t.Fatalf("expected 0 results when matching variant is out of stock, got %d", noneTotal)
		}
	})

	t.Run("Invalid filter values rejected at service layer", func(t *testing.T) {
		minP, maxP := 300.0, 100.0
		if _, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:    "running",
			MinPrice: &minP,
			MaxPrice: &maxP,
		}); err == nil {
			t.Fatal("expected validation error when minPrice > maxPrice")
		}

		badAvail := "INVALID_STATE"
		if _, _, err := svc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:        "running",
			Availability: &badAvail,
		}); err == nil {
			t.Fatal("expected validation error for invalid availability filter")
		}
	})

	t.Run("Service visibility rules exclude inactive categories and unapproved stores", func(t *testing.T) {
		inactiveCatID := "55555555-5555-5555-5555-555555555555"
		unapprovedStoreID := "66666666-6666-6666-6666-666666666666"
		missingCatID := "77777777-7777-7777-7777-777777777777"

		repo.products["p-inactive-cat"] = &model.Product{
			ID:         "p-inactive-cat",
			StoreID:    storeID,
			CategoryID: inactiveCatID,
			Name:       "Nike Hidden Category Shoe",
			Brand:      "Nike",
			Price:      110,
			Status:     model.StatusPublished,
		}
		repo.products["p-unapproved-store"] = &model.Product{
			ID:         "p-unapproved-store",
			StoreID:    unapprovedStoreID,
			CategoryID: catShoesID,
			Name:       "Nike Pending Store Shoe",
			Brand:      "Nike",
			Price:      110,
			Status:     model.StatusPublished,
		}

		visCatClient := &mockCategoryClientWithStatus{
			categories: map[string]*categorypb.Category{
				catShoesID:    {Id: catShoesID, Name: "Running Shoes", IsActive: true},
				inactiveCatID: {Id: inactiveCatID, Name: "Archived Shoes", IsActive: false},
			},
		}
		visStoreClient := &mockStoreClient{
			stores: map[string]*storepb.Store{
				storeID:           {Id: storeID, Name: "Approved Store", ApprovalStatus: "APPROVED"},
				unapprovedStoreID: {Id: unapprovedStoreID, Name: "Pending Store", ApprovalStatus: "PENDING_APPROVAL"},
			},
		}
		visSvc := service.NewProductService(repo, visStoreClient, visCatClient, nil)

		prods, total, err := visSvc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:      "Nike",
			CategoryID: inactiveCatID,
		})
		if err != nil {
			t.Fatalf("unexpected error for inactive category: %v", err)
		}
		if total != 0 || len(prods) != 0 {
			t.Fatalf("expected 0 results for inactive category, got %d", total)
		}

		prods, total, err = visSvc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:   "Nike",
			StoreID: unapprovedStoreID,
		})
		if err != nil {
			t.Fatalf("unexpected error for unapproved store: %v", err)
		}
		if total != 0 || len(prods) != 0 {
			t.Fatalf("expected 0 results for unapproved store, got %d", total)
		}

		if _, _, err := visSvc.SearchProducts(ctx, dto.SearchProductsRequest{
			Query:      "Nike",
			CategoryID: missingCatID,
		}); err == nil {
			t.Fatal("expected error for non-existent category_id")
		}
	})
}

type mockCategoryClientWithStatus struct {
	categories map[string]*categorypb.Category
}

func (m *mockCategoryClientWithStatus) GetCategory(ctx context.Context, in *categorypb.GetCategoryRequest, opts ...grpc.CallOption) (*categorypb.GetCategoryResponse, error) {
	cat, ok := m.categories[in.Id]
	if !ok {
		return nil, status.Error(codes.NotFound, "category not found")
	}
	return &categorypb.GetCategoryResponse{Category: cat}, nil
}

func (m *mockCategoryClientWithStatus) ListCategories(ctx context.Context, in *categorypb.ListCategoriesRequest, opts ...grpc.CallOption) (*categorypb.ListCategoriesResponse, error) {
	cats := make([]*categorypb.Category, 0, len(m.categories))
	for _, c := range m.categories {
		cats = append(cats, c)
	}
	return &categorypb.ListCategoriesResponse{Categories: cats, Total: int32(len(cats))}, nil
}

func TestProductService_SearchAndList_RatingDiscountExchangeSortAndFacets(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	storeID := "11111111-1111-1111-1111-111111111111"
	catElecID := "22222222-2222-2222-2222-222222222222"
	catAccID := "33333333-3333-3333-3333-333333333333"

	svc := service.NewProductService(repo, nil, nil, nil)
	now := time.Now()

	p1 := &model.Product{
		ID:                 "p-1",
		StoreID:            storeID,
		CategoryID:         catElecID,
		Name:               "Galaxy Ultra Phone",
		Brand:              "Samsung",
		Price:              800.0,
		MRP:                1000.0, // 20% discount
		AvgRating:          4.8,
		SalesCount:         150,
		Status:             model.StatusPublished,
		IsExchangeEligible: true,
		CreatedAt:          now.Add(-3 * time.Hour),
		Variants: []model.ProductVariant{
			{ID: "v-1", Stock: 10, Status: model.StatusInStock, AttributesJSON: `{"RAM":"12GB","Storage":"256GB"}`},
		},
	}
	p2 := &model.Product{
		ID:                 "p-2",
		StoreID:            storeID,
		CategoryID:         catElecID,
		Name:               "Pixel Value Phone",
		Brand:              "Google",
		Price:              350.0,
		MRP:                700.0, // 50% discount
		AvgRating:          4.2,
		SalesCount:         300,
		Status:             model.StatusInStock,
		IsExchangeEligible: false,
		CreatedAt:          now.Add(-1 * time.Hour),
		Variants: []model.ProductVariant{
			{ID: "v-2", Stock: 4, Status: model.StatusLowStock, AttributesJSON: `{"RAM":"8GB","Storage":"128GB"}`},
		},
	}
	p3 := &model.Product{
		ID:                 "p-3",
		StoreID:            storeID,
		CategoryID:         catAccID,
		Name:               "Budget Phone Case",
		Brand:              "Generic",
		Price:              95.0,
		MRP:                100.0, // 5% discount
		AvgRating:          3.2,
		SalesCount:         50,
		Status:             model.StatusOutOfStock,
		IsExchangeEligible: false,
		CreatedAt:          now.Add(-2 * time.Hour),
		Variants: []model.ProductVariant{
			{ID: "v-3", Stock: 0, Status: model.StatusOutOfStock, AttributesJSON: `{"Color":"Black"}`},
		},
	}
	for _, p := range []*model.Product{p1, p2, p3} {
		repo.products[p.ID] = p
	}

	t.Run("Filter by minRating", func(t *testing.T) {
		minR := 4.0
		res, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", MinRating: &minR})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Total != 2 {
			t.Fatalf("expected 2 products with avgRating >= 4.0, got %d", res.Total)
		}
	})

	t.Run("Filter by minDiscount", func(t *testing.T) {
		minD := 30.0
		res, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", MinDiscount: &minD})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Total != 1 || res.Products[0].ID != p2.ID {
			t.Fatalf("expected only p-2 (50%% discount), got %+v", res.Products)
		}
	})

	t.Run("Filter by isExchangeEligible", func(t *testing.T) {
		ex := true
		res, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", IsExchangeEligible: &ex})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Total != 1 || res.Products[0].ID != p1.ID {
			t.Fatalf("expected only exchange-eligible p-1, got %+v", res.Products)
		}
	})

	t.Run("Filter searchProducts by public Status", func(t *testing.T) {
		st := "IN_STOCK"
		res, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", Status: &st})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Total != 1 || res.Products[0].ID != p2.ID {
			t.Fatalf("expected only IN_STOCK product p-2, got %+v", res.Products)
		}
	})

	t.Run("Sorting modes on SearchProducts and ListProducts", func(t *testing.T) {
		priceAsc := dto.SortByPriceAsc
		res, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", SortBy: &priceAsc})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Products[0].ID != p3.ID || res.Products[2].ID != p1.ID {
			t.Errorf("expected PRICE_ASC order p-3..p-1, got %s..%s", res.Products[0].ID, res.Products[2].ID)
		}

		priceDesc := dto.SortByPriceDesc
		resDesc, err := svc.ListProductsWithFacets(ctx, dto.ListProductsRequest{SortBy: &priceDesc})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resDesc.Products[0].ID != p1.ID || resDesc.Products[2].ID != p3.ID {
			t.Errorf("expected ListProducts PRICE_DESC order p-1..p-3, got %s..%s", resDesc.Products[0].ID, resDesc.Products[2].ID)
		}

		ratingDesc := dto.SortByRatingDesc
		resRating, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", SortBy: &ratingDesc})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resRating.Products[0].ID != p1.ID {
			t.Errorf("expected RATING_DESC top product p-1, got %s", resRating.Products[0].ID)
		}

		newest := dto.SortByNewest
		resNewest, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", SortBy: &newest})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resNewest.Products[0].ID != p2.ID {
			t.Errorf("expected NEWEST top product p-2, got %s", resNewest.Products[0].ID)
		}

		bestselling := dto.SortByBestselling
		resBest, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", SortBy: &bestselling})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resBest.Products[0].ID != p2.ID {
			t.Errorf("expected BESTSELLING top product p-2, got %s", resBest.Products[0].ID)
		}

		popularity := dto.SortByPopularity
		resPop, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone", SortBy: &popularity})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resPop.Products[0].ID != p2.ID {
			t.Errorf("expected POPULARITY top product p-2, got %s", resPop.Products[0].ID)
		}

		// Paginate with active filter & sorting and verify no duplicates across pages
		minP := 100.0
		page1, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{
			Query:    "phone",
			MinPrice: &minP,
			SortBy:   &priceAsc,
			Limit:    2,
			Offset:   0,
		})
		if err != nil {
			t.Fatalf("page 1 failed: %v", err)
		}
		page2, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{
			Query:    "phone",
			MinPrice: &minP,
			SortBy:   &priceAsc,
			Limit:    2,
			Offset:   2,
		})
		if err != nil {
			t.Fatalf("page 2 failed: %v", err)
		}
		seen := make(map[string]bool)
		for _, item := range append(page1.Products, page2.Products...) {
			if seen[item.ID] {
				t.Fatalf("duplicate product %s returned across paginated search results", item.ID)
			}
			seen[item.ID] = true
		}
		if int32(len(seen)) != page1.Total {
			t.Fatalf("expected %d unique products across pages, got %d", page1.Total, len(seen))
		}
	})

	t.Run("Facet counts returned accurately", func(t *testing.T) {
		res, err := svc.SearchProductsWithFacets(ctx, dto.SearchProductsRequest{Query: "phone"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Facets == nil {
			t.Fatal("expected facets to be populated")
		}
		if len(res.Facets.Categories) != 2 || len(res.Facets.Brands) != 3 {
			t.Errorf("unexpected category/brand facets: cats=%d brands=%d", len(res.Facets.Categories), len(res.Facets.Brands))
		}
		if res.Facets.ExchangeEligibleCount != 1 {
			t.Errorf("expected exchangeEligibleCount=1, got %d", res.Facets.ExchangeEligibleCount)
		}
		if res.Facets.PriceRange.MinPrice != 95.0 || res.Facets.PriceRange.MaxPrice != 800.0 {
			t.Errorf("expected priceRange 95..800, got %+v", res.Facets.PriceRange)
		}
		if res.Facets.Availability.InStock != 2 || res.Facets.Availability.OutOfStock != 1 || res.Facets.Availability.LowStock != 1 {
			t.Errorf("unexpected availability facet counts: %+v", res.Facets.Availability)
		}
		if len(res.Facets.Ratings) == 0 || res.Facets.Ratings[0].Label != "4★ & Up" || res.Facets.Ratings[0].Count != 2 {
			t.Errorf("unexpected 4-star rating facet: %+v", res.Facets.Ratings)
		}
		if len(res.Facets.Discounts) < 2 || res.Facets.Discounts[1].MinDiscount != 20 || res.Facets.Discounts[1].Count != 2 {
			t.Errorf("unexpected discount facets: %+v", res.Facets.Discounts)
		}
		if len(res.Facets.Attributes) < 2 {
			t.Errorf("expected variant attribute facets, got %+v", res.Facets.Attributes)
		}
	})
}

type paginatedCategoryClient struct {
	pages  [][]*categorypb.Category
	total  int32
	calls  int
}

func (p *paginatedCategoryClient) GetCategory(ctx context.Context, in *categorypb.GetCategoryRequest, opts ...grpc.CallOption) (*categorypb.GetCategoryResponse, error) {
	return &categorypb.GetCategoryResponse{}, nil
}

func (p *paginatedCategoryClient) ListCategories(ctx context.Context, in *categorypb.ListCategoriesRequest, opts ...grpc.CallOption) (*categorypb.ListCategoriesResponse, error) {
	p.calls++
	idx := int(in.Offset / 100)
	if idx >= len(p.pages) {
		return &categorypb.ListCategoriesResponse{Total: p.total}, nil
	}
	return &categorypb.ListCategoriesResponse{
		Categories: p.pages[idx],
		Total:      p.total,
	}, nil
}

func TestProductService_SearchProducts_PaginatesCategoriesBeyond100(t *testing.T) {
	page1 := make([]*categorypb.Category, 100)
	for i := 0; i < 100; i++ {
		page1[i] = &categorypb.Category{Id: fmt.Sprintf("cat-%d", i), Name: fmt.Sprintf("Other-%d", i), IsActive: true}
	}
	page2 := []*categorypb.Category{
		{Id: "cat-101", Name: "Books", IsActive: true},
		{Id: "cat-target", Name: "Smartphones", IsActive: true},
	}

	catClient := &paginatedCategoryClient{
		pages: [][]*categorypb.Category{page1, page2},
		total: 102,
	}

	repo := newMockRepo()
	_ = repo.CreateProduct(context.Background(), &model.Product{
		ID:         "prod-cat-target",
		StoreID:    "11111111-1111-1111-1111-111111111111",
		CategoryID: "cat-target",
		Name:       "Alpha Device",
		Status:     "PUBLISHED",
		Price:      199.0,
		MRP:        249.0,
	})

	svc := service.NewProductService(repo, nil, catClient, nil)
	prods, _, err := svc.SearchProducts(context.Background(), dto.SearchProductsRequest{Query: "smartphones"})
	if err != nil {
		t.Fatalf("SearchProducts failed: %v", err)
	}
	if catClient.calls != 2 {
		t.Fatalf("expected 2 paginated ListCategories calls, got %d", catClient.calls)
	}
	if len(prods) != 1 || prods[0].CategoryID != "cat-target" {
		t.Fatalf("expected product with CategoryID cat-target matched via page 2 category, got %+v", prods)
	}
}
