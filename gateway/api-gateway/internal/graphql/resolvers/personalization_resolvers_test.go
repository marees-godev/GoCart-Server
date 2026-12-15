package resolvers

import (
	"context"
	"testing"

	categorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/category"
	personalizationpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/personalization"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/client"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	grpcPkg "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockPersonalizationClient struct {
	personalizationpb.PersonalizationServiceClient

	activitiesResp *personalizationpb.GetCustomerActivitiesResponse
	activitiesErr  error
	lastActReq     *personalizationpb.GetCustomerActivitiesRequest

	viewedResp    *personalizationpb.GetRecentlyViewedProductsResponse
	viewedErr     error
	lastViewedReq *personalizationpb.GetRecentlyViewedProductsRequest

	prefsResp    *personalizationpb.GetCategoryPreferenceResponse
	prefsErr     error
	lastPrefsReq *personalizationpb.GetCategoryPreferenceRequest

	purchasedResp    *personalizationpb.GetPurchasedProductsResponse
	purchasedErr     error
	lastPurchasedReq *personalizationpb.GetPurchaseProductsRequest

	popularResp    *personalizationpb.GetPopularProductsResponse
	popularErr     error
	lastPopularReq *personalizationpb.GetPopularProductsRequest
}

func (m *mockPersonalizationClient) GetCustomerActivities(ctx context.Context, in *personalizationpb.GetCustomerActivitiesRequest, opts ...grpcPkg.CallOption) (*personalizationpb.GetCustomerActivitiesResponse, error) {
	m.lastActReq = in
	if m.activitiesErr != nil {
		return nil, m.activitiesErr
	}
	return m.activitiesResp, nil
}

func (m *mockPersonalizationClient) GetRecentlyViewedProducts(ctx context.Context, in *personalizationpb.GetRecentlyViewedProductsRequest, opts ...grpcPkg.CallOption) (*personalizationpb.GetRecentlyViewedProductsResponse, error) {
	m.lastViewedReq = in
	if m.viewedErr != nil {
		return nil, m.viewedErr
	}
	return m.viewedResp, nil
}

func (m *mockPersonalizationClient) GetCategoryPreferences(ctx context.Context, in *personalizationpb.GetCategoryPreferenceRequest, opts ...grpcPkg.CallOption) (*personalizationpb.GetCategoryPreferenceResponse, error) {
	m.lastPrefsReq = in
	if m.prefsErr != nil {
		return nil, m.prefsErr
	}
	return m.prefsResp, nil
}

func (m *mockPersonalizationClient) GetPurchasedProducts(ctx context.Context, in *personalizationpb.GetPurchaseProductsRequest, opts ...grpcPkg.CallOption) (*personalizationpb.GetPurchasedProductsResponse, error) {
	m.lastPurchasedReq = in
	if m.purchasedErr != nil {
		return nil, m.purchasedErr
	}
	return m.purchasedResp, nil
}

func (m *mockPersonalizationClient) GetPopularProducts(ctx context.Context, in *personalizationpb.GetPopularProductsRequest, opts ...grpcPkg.CallOption) (*personalizationpb.GetPopularProductsResponse, error) {
	m.lastPopularReq = in
	if m.popularErr != nil {
		return nil, m.popularErr
	}
	return m.popularResp, nil
}

func TestPersonalizationResolvers_CustomerActivities(t *testing.T) {
	mockCli := &mockPersonalizationClient{
		activitiesResp: &personalizationpb.GetCustomerActivitiesResponse{
			Activities: []*personalizationpb.CustomerActivity{
				{
					Id:         "act-1",
					UserId:     "user-1",
					EventType:  personalizationpb.ActivityEventType_ACTIVITY_EVENT_TYPE_PRODUCT_VIEWED,
					ProductId:  "prod-1",
					CategoryId: "cat-1",
					CreatedAt:  "2026-12-01T10:00:00Z",
				},
			},
			Total: 1,
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{PersonalizationClient: mockCli}}}
	ctx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "user-1", Role: auth.RoleCustomer})
	lim, off := 15, 5

	res, err := r.CustomerActivities(ctx, nil, &lim, &off)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 1 || res[0].ID != "act-1" || res[0].EventType != model.ActivityEventTypeProductViewed {
		t.Fatalf("unexpected activities response: %+v", res)
	}
	if mockCli.lastActReq.GetUserId() != "user-1" || mockCli.lastActReq.GetLimit() != 15 || mockCli.lastActReq.GetOffset() != 5 {
		t.Fatalf("unexpected gRPC request: %+v", mockCli.lastActReq)
	}
}

func TestPersonalizationResolvers_RecentlyViewedProducts(t *testing.T) {
	mockCli := &mockPersonalizationClient{
		viewedResp: &personalizationpb.GetRecentlyViewedProductsResponse{
			Products: []*personalizationpb.RecentlyViewedProduct{
				{ProductId: "prod-1", LastViewedAt: "2026-12-01T10:00:00Z"},
			},
			Total: 1,
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{PersonalizationClient: mockCli}}}
	sess := "sess-123"
	lim, off := 10, 0

	res, err := r.RecentlyViewedProducts(context.Background(), &sess, &lim, &off)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Total != 1 || len(res.Products) != 1 || res.Products[0].ProductID != "prod-1" {
		t.Fatalf("unexpected recently viewed response: %+v", res)
	}
	if mockCli.lastViewedReq.GetSessionId() != "sess-123" {
		t.Fatalf("expected session_id sess-123, got %s", mockCli.lastViewedReq.GetSessionId())
	}
}

func TestPersonalizationResolvers_CategoryPreferences(t *testing.T) {
	mockCli := &mockPersonalizationClient{
		prefsResp: &personalizationpb.GetCategoryPreferenceResponse{
			Preferences: []*personalizationpb.CategoryPreference{
				{CategoryId: "cat-1", Score: 12.5},
			},
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{PersonalizationClient: mockCli}}}
	ctx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "user-1", Role: auth.RoleCustomer})

	res, err := r.CategoryPreferences(ctx, nil, nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 1 || res[0].CategoryID != "cat-1" || res[0].Score != 12.5 {
		t.Fatalf("unexpected category preferences: %+v", res)
	}
}

func TestPersonalizationResolvers_PurchasedProducts(t *testing.T) {
	mockCli := &mockPersonalizationClient{
		purchasedResp: &personalizationpb.GetPurchasedProductsResponse{
			Products: []*personalizationpb.PurchasedProduct{
				{ProductId: "prod-99", LastPurchasedAt: "2026-12-01T12:00:00Z", PurchaseCount: 3},
			},
			Total: 1,
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{PersonalizationClient: mockCli}}}
	ctx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "user-1", Role: auth.RoleCustomer})
	lim, off := 20, 2

	res, err := r.PurchasedProducts(ctx, nil, &lim, &off)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Total != 1 || len(res.Products) != 1 || res.Products[0].ProductID != "prod-99" || res.Products[0].PurchaseCount != 3 {
		t.Fatalf("unexpected purchased products: %+v", res)
	}
	if mockCli.lastPurchasedReq.GetUserId() != "user-1" || mockCli.lastPurchasedReq.GetLimit() != 20 || mockCli.lastPurchasedReq.GetOffset() != 2 {
		t.Fatalf("unexpected gRPC request: %+v", mockCli.lastPurchasedReq)
	}

	// Client unavailable check
	unavailR := &queryResolver{Resolver: &Resolver{}}
	if _, err := unavailR.PurchasedProducts(ctx, nil, nil, nil); err == nil {
		t.Fatal("expected error when personalization client is unavailable")
	}
}

func TestPersonalizationResolvers_PopularProducts(t *testing.T) {
	mockCli := &mockPersonalizationClient{
		popularResp: &personalizationpb.GetPopularProductsResponse{
			Products: []*personalizationpb.PopularProduct{
				{ProductId: "prod-top", PopularityScore: 42.0},
			},
			Total: 1,
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{PersonalizationClient: mockCli}}}
	lim, off := 10, 0

	res, err := r.PopularProducts(context.Background(), &lim, &off)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Total != 1 || len(res.Products) != 1 || res.Products[0].ProductID != "prod-top" || res.Products[0].PopularityScore != 42.0 {
		t.Fatalf("unexpected popular products: %+v", res)
	}
	if mockCli.lastPopularReq.GetLimit() != 10 || mockCli.lastPopularReq.GetOffset() != 0 {
		t.Fatalf("unexpected gRPC request: %+v", mockCli.lastPopularReq)
	}

	// gRPC error propagation check
	mockCli.popularErr = status.Error(codes.Unavailable, "service down")
	if _, err := r.PopularProducts(context.Background(), &lim, &off); err == nil {
		t.Fatal("expected error when gRPC returns Unavailable")
	}
}

type recMockProductClient struct {
	productpb.ProductServiceClient
	getFunc  func(ctx context.Context, in *productpb.GetProductRequest) (*productpb.GetProductResponse, error)
	listFunc func(ctx context.Context, in *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error)
}

func (m *recMockProductClient) GetProduct(ctx context.Context, in *productpb.GetProductRequest, _ ...grpcPkg.CallOption) (*productpb.GetProductResponse, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, in)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func (m *recMockProductClient) ListProducts(ctx context.Context, in *productpb.ListProductsRequest, _ ...grpcPkg.CallOption) (*productpb.ListProductsResponse, error) {
	if m.listFunc != nil {
		return m.listFunc(ctx, in)
	}
	return &productpb.ListProductsResponse{}, nil
}

func TestPersonalizationResolvers_RecommendedForYou(t *testing.T) {
	prodClient := &recMockProductClient{
		listFunc: func(_ context.Context, in *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error) {
			if in.GetCategoryId() == "cat-1" {
				return &productpb.ListProductsResponse{
					Products: []*productpb.Product{
						{Id: "prod-purchased", CategoryId: "cat-1", Status: "PUBLISHED"},
						{Id: "prod-pref-1", CategoryId: "cat-1", Status: "PUBLISHED"},
						{Id: "prod-draft", CategoryId: "cat-1", Status: "DRAFT"},
					},
				}, nil
			}
			return &productpb.ListProductsResponse{}, nil
		},
		getFunc: func(_ context.Context, in *productpb.GetProductRequest) (*productpb.GetProductResponse, error) {
			return &productpb.GetProductResponse{
				Product: &productpb.Product{Id: in.GetId(), CategoryId: "cat-2", Status: "PUBLISHED"},
			}, nil
		},
	}

	persClient := &mockPersonalizationClient{
		purchasedResp: &personalizationpb.GetPurchasedProductsResponse{
			Products: []*personalizationpb.PurchasedProduct{{ProductId: "prod-purchased"}},
		},
		prefsResp: &personalizationpb.GetCategoryPreferenceResponse{
			Preferences: []*personalizationpb.CategoryPreference{{CategoryId: "cat-1", Score: 10.0}},
		},
		popularResp: &personalizationpb.GetPopularProductsResponse{
			Products: []*personalizationpb.PopularProduct{{ProductId: "prod-trending-1", PopularityScore: 50}},
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{
		ProductClient:         prodClient,
		PersonalizationClient: persClient,
	}}}

	ctx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "user-1", Role: auth.RoleCustomer})
	limit := 5
	res, err := r.RecommendedForYou(ctx, nil, &limit)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 2 || res[0].ID != "prod-pref-1" || res[1].ID != "prod-trending-1" {
		t.Fatalf("unexpected recommended products: %+v", res)
	}
}

func TestPersonalizationResolvers_RecommendedForYou_NewUserFallback(t *testing.T) {
	prodClient := &recMockProductClient{
		listFunc: func(_ context.Context, _ *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error) {
			return &productpb.ListProductsResponse{
				Products: []*productpb.Product{
					{Id: "prod-best-1", Status: "IN_STOCK"},
				},
			}, nil
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{
		ProductClient: prodClient,
	}}}

	res, err := r.RecommendedForYou(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 1 || res[0].ID != "prod-best-1" {
		t.Fatalf("expected trending fallback product, got %+v", res)
	}
}

func TestPersonalizationResolvers_SimilarProducts(t *testing.T) {
	prodClient := &recMockProductClient{
		getFunc: func(_ context.Context, in *productpb.GetProductRequest) (*productpb.GetProductResponse, error) {
			return &productpb.GetProductResponse{
				Product: &productpb.Product{Id: in.GetId(), CategoryId: "cat-shoes", Brand: "Nike", Status: "PUBLISHED"},
			}, nil
		},
		listFunc: func(_ context.Context, in *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error) {
			if in.GetBrand() == "Nike" {
				return &productpb.ListProductsResponse{
					Products: []*productpb.Product{
						{Id: "prod-self", CategoryId: "cat-shoes", Brand: "Nike", Status: "PUBLISHED"},
						{Id: "prod-nike-2", CategoryId: "cat-shoes", Brand: "Nike", Status: "PUBLISHED"},
					},
				}, nil
			}
			return &productpb.ListProductsResponse{
				Products: []*productpb.Product{
					{Id: "prod-adidas-1", CategoryId: "cat-shoes", Brand: "Adidas", Status: "PUBLISHED"},
				},
			}, nil
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{ProductClient: prodClient}}}
	limit := 2
	res, err := r.SimilarProducts(context.Background(), "prod-self", &limit)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 2 || res[0].ID != "prod-nike-2" || res[1].ID != "prod-adidas-1" {
		t.Fatalf("unexpected similar products: %+v", res)
	}
}

func TestPersonalizationResolvers_SimilarProducts_NotFoundGraceful(t *testing.T) {
	prodClient := &recMockProductClient{}
	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{ProductClient: prodClient}}}

	res, err := r.SimilarProducts(context.Background(), "missing-id", nil)
	if err != nil {
		t.Fatalf("expected graceful empty slice, got err: %v", err)
	}
	if len(res) != 0 {
		t.Fatalf("expected 0 products, got %d", len(res))
	}
}

type recMockCategoryClient struct {
	categorypb.CategoryServiceClient
	getFunc      func(ctx context.Context, in *categorypb.GetCategoryRequest) (*categorypb.GetCategoryResponse, error)
	getChildFunc func(ctx context.Context, in *categorypb.GetChildCategoriesRequest) (*categorypb.GetChildCategoriesResponse, error)
	listFunc     func(ctx context.Context, in *categorypb.ListCategoriesRequest) (*categorypb.ListCategoriesResponse, error)
}

func (m *recMockCategoryClient) GetCategory(ctx context.Context, in *categorypb.GetCategoryRequest, _ ...grpcPkg.CallOption) (*categorypb.GetCategoryResponse, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, in)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func (m *recMockCategoryClient) GetChildCategories(ctx context.Context, in *categorypb.GetChildCategoriesRequest, _ ...grpcPkg.CallOption) (*categorypb.GetChildCategoriesResponse, error) {
	if m.getChildFunc != nil {
		return m.getChildFunc(ctx, in)
	}
	return &categorypb.GetChildCategoriesResponse{}, nil
}

func (m *recMockCategoryClient) ListCategories(ctx context.Context, in *categorypb.ListCategoriesRequest, _ ...grpcPkg.CallOption) (*categorypb.ListCategoriesResponse, error) {
	if m.listFunc != nil {
		return m.listFunc(ctx, in)
	}
	return &categorypb.ListCategoriesResponse{}, nil
}

func TestPersonalizationResolvers_FrequentlyBoughtTogether(t *testing.T) {
	prodClient := &recMockProductClient{
		getFunc: func(_ context.Context, in *productpb.GetProductRequest) (*productpb.GetProductResponse, error) {
			return &productpb.GetProductResponse{
				Product: &productpb.Product{Id: in.GetId(), CategoryId: "cat-mobile", Status: "PUBLISHED"},
			}, nil
		},
		listFunc: func(_ context.Context, in *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error) {
			if in.GetCategoryId() == "cat-charger" {
				return &productpb.ListProductsResponse{
					Products: []*productpb.Product{
						{Id: "prod-charger-1", CategoryId: "cat-charger", Status: "PUBLISHED"},
						{Id: "prod-charger-2", CategoryId: "cat-charger", Status: "PUBLISHED"},
					},
				}, nil
			}
			return &productpb.ListProductsResponse{}, nil
		},
	}

	catClient := &recMockCategoryClient{
		getFunc: func(_ context.Context, in *categorypb.GetCategoryRequest) (*categorypb.GetCategoryResponse, error) {
			return &categorypb.GetCategoryResponse{
				Category: &categorypb.Category{Id: in.GetId(), ParentCategoryId: "cat-electronics", IsActive: true},
			}, nil
		},
		getChildFunc: func(_ context.Context, in *categorypb.GetChildCategoriesRequest) (*categorypb.GetChildCategoriesResponse, error) {
			if in.GetParentCategoryId() == "cat-electronics" {
				return &categorypb.GetChildCategoriesResponse{
					Categories: []*categorypb.Category{
						{Id: "cat-mobile", IsActive: true},
						{Id: "cat-charger", IsActive: true},
					},
				}, nil
			}
			return &categorypb.GetChildCategoriesResponse{}, nil
		},
	}

	r := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{
		ProductClient:  prodClient,
		CategoryClient: catClient,
	}}}

	limit := 2
	res, err := r.FrequentlyBoughtTogether(context.Background(), "prod-mobile-1", &limit)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) != 2 || res[0].ID != "prod-charger-1" || res[1].ID != "prod-charger-2" {
		t.Fatalf("expected 2 related category products, got %+v", res)
	}

	// No siblings -> falls back to source category itself (excluding target product)
	noSibProdClient := &recMockProductClient{
		getFunc: func(_ context.Context, in *productpb.GetProductRequest) (*productpb.GetProductResponse, error) {
			return &productpb.GetProductResponse{
				Product: &productpb.Product{Id: in.GetId(), CategoryId: "cat-mobile", Status: "PUBLISHED"},
			}, nil
		},
		listFunc: func(_ context.Context, in *productpb.ListProductsRequest) (*productpb.ListProductsResponse, error) {
			if in.GetCategoryId() == "cat-mobile" {
				return &productpb.ListProductsResponse{
					Products: []*productpb.Product{
						{Id: "prod-mobile-1", CategoryId: "cat-mobile", Status: "PUBLISHED"},
						{Id: "prod-mobile-2", CategoryId: "cat-mobile", Status: "PUBLISHED"},
					},
				}, nil
			}
			return &productpb.ListProductsResponse{}, nil
		},
	}
	rNoSib := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{
		ProductClient: noSibProdClient,
	}}}
	noSibRes, err := rNoSib.FrequentlyBoughtTogether(context.Background(), "prod-mobile-1", nil)
	if err != nil || len(noSibRes) != 1 || noSibRes[0].ID != "prod-mobile-2" {
		t.Fatalf("expected same-category fallback product (prod-mobile-2), got %+v err=%v", noSibRes, err)
	}

	// Non-visible source product should return empty slice
	draftProdClient := &recMockProductClient{
		getFunc: func(_ context.Context, in *productpb.GetProductRequest) (*productpb.GetProductResponse, error) {
			return &productpb.GetProductResponse{
				Product: &productpb.Product{Id: in.GetId(), CategoryId: "cat-mobile", Status: "DRAFT"},
			}, nil
		},
	}
	rDraft := &queryResolver{Resolver: &Resolver{ClientMgr: &client.ClientManager{
		ProductClient:  draftProdClient,
		CategoryClient: catClient,
	}}}
	draftRes, err := rDraft.FrequentlyBoughtTogether(context.Background(), "prod-draft", nil)
	if err != nil || len(draftRes) != 0 {
		t.Fatalf("expected empty slice for draft source product, got len=%d err=%v", len(draftRes), err)
	}
}
