package resolvers

import (
	"context"
	"testing"

	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	grpcPkg "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockProductClient struct {
	productpb.ProductServiceClient
	createResp *productpb.CreateProductResponse
	createErr  error
	getResp    *productpb.GetProductResponse
	getErr     error
	listResp   *productpb.ListProductsResponse
	listErr    error
	updateResp *productpb.UpdateProductResponse
	updateErr  error
	deleteResp           *productpb.DeleteProductResponse
	deleteErr            error
	listRecentResp       *productpb.ListRecentSearchesResponse
	listRecentErr        error
	recordRecentResp     *productpb.RecordRecentSearchResponse
	recordRecentErr      error
	deleteRecentResp     *productpb.DeleteRecentSearchResponse
	deleteRecentErr      error
	clearRecentResp      *productpb.ClearRecentSearchesResponse
	clearRecentErr       error
	lastListRecentReq    *productpb.ListRecentSearchesRequest
	lastRecordRecentReq  *productpb.RecordRecentSearchRequest
	lastDeleteRecentReq  *productpb.DeleteRecentSearchRequest
	lastClearRecentReq   *productpb.ClearRecentSearchesRequest
}

func (m *mockProductClient) CreateProduct(ctx context.Context, in *productpb.CreateProductRequest, opts ...grpcPkg.CallOption) (*productpb.CreateProductResponse, error) {
	if m.createErr != nil {
		return nil, m.createErr
	}
	return m.createResp, nil
}

func (m *mockProductClient) GetProduct(ctx context.Context, in *productpb.GetProductRequest, opts ...grpcPkg.CallOption) (*productpb.GetProductResponse, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	return m.getResp, nil
}

func (m *mockProductClient) ListProducts(ctx context.Context, in *productpb.ListProductsRequest, opts ...grpcPkg.CallOption) (*productpb.ListProductsResponse, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.listResp, nil
}

func (m *mockProductClient) UpdateProduct(ctx context.Context, in *productpb.UpdateProductRequest, opts ...grpcPkg.CallOption) (*productpb.UpdateProductResponse, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	return m.updateResp, nil
}

func (m *mockProductClient) DeleteProduct(ctx context.Context, in *productpb.DeleteProductRequest, opts ...grpcPkg.CallOption) (*productpb.DeleteProductResponse, error) {
	if m.deleteErr != nil {
		return nil, m.deleteErr
	}
	return m.deleteResp, nil
}

func (m *mockProductClient) ListRecentSearches(ctx context.Context, in *productpb.ListRecentSearchesRequest, opts ...grpcPkg.CallOption) (*productpb.ListRecentSearchesResponse, error) {
	m.lastListRecentReq = in
	if m.listRecentErr != nil {
		return nil, m.listRecentErr
	}
	if m.listRecentResp != nil {
		return m.listRecentResp, nil
	}
	return &productpb.ListRecentSearchesResponse{}, nil
}

func (m *mockProductClient) RecordRecentSearch(ctx context.Context, in *productpb.RecordRecentSearchRequest, opts ...grpcPkg.CallOption) (*productpb.RecordRecentSearchResponse, error) {
	m.lastRecordRecentReq = in
	if m.recordRecentErr != nil {
		return nil, m.recordRecentErr
	}
	if m.recordRecentResp != nil {
		return m.recordRecentResp, nil
	}
	return &productpb.RecordRecentSearchResponse{
		RecentSearch: &productpb.RecentSearch{
			Id:          "rs-default",
			SearchQuery: in.GetSearchQuery(),
			SearchedAt:  "2026-01-01T00:00:00Z",
		},
	}, nil
}

func (m *mockProductClient) DeleteRecentSearch(ctx context.Context, in *productpb.DeleteRecentSearchRequest, opts ...grpcPkg.CallOption) (*productpb.DeleteRecentSearchResponse, error) {
	m.lastDeleteRecentReq = in
	if m.deleteRecentErr != nil {
		return nil, m.deleteRecentErr
	}
	if m.deleteRecentResp != nil {
		return m.deleteRecentResp, nil
	}
	return &productpb.DeleteRecentSearchResponse{Success: true}, nil
}

func (m *mockProductClient) ClearRecentSearches(ctx context.Context, in *productpb.ClearRecentSearchesRequest, opts ...grpcPkg.CallOption) (*productpb.ClearRecentSearchesResponse, error) {
	m.lastClearRecentReq = in
	if m.clearRecentErr != nil {
		return nil, m.clearRecentErr
	}
	if m.clearRecentResp != nil {
		return m.clearRecentResp, nil
	}
	return &productpb.ClearRecentSearchesResponse{Success: true}, nil
}

func TestProductResolvers_CreateProduct_Success(t *testing.T) {
	mockClient := &mockProductClient{
		createResp: &productpb.CreateProductResponse{
			Product: &productpb.Product{
				Id:          "prod-1",
				StoreId:     "store-1",
				CategoryId:  "cat-1",
				Sku:         "IPHONE-15",
				Name:        "iPhone 15",
				Productname: "iPhone 15",
				Price:       999.0,
				Mrp:         1099.0,
				Status:      "IN_STOCK",
			},
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	res, err := r.CreateProduct(context.Background(), model.CreateProductInput{
		StoreID:    "store-1",
		CategoryID: "cat-1",
		Sku:        "IPHONE-15",
		Name:       "iPhone 15",
		Price:      999.0,
		Mrp:        1099.0,
	})

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.ID != "prod-1" || res.Name != "iPhone 15" {
		t.Errorf("unexpected product result: %+v", res)
	}
}

func TestProductResolvers_GetProduct_NotFound(t *testing.T) {
	mockClient := &mockProductClient{
		getErr: status.Error(codes.NotFound, "product not found"),
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	res, err := r.Product(context.Background(), "non-existent")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if res != nil {
		t.Errorf("expected nil result, got %+v", res)
	}
}

func TestProductResolvers_ListProducts_Success(t *testing.T) {
	mockClient := &mockProductClient{
		listResp: &productpb.ListProductsResponse{
			Products: []*productpb.Product{
				{Id: "prod-1", Name: "iPhone 15", Price: 999.0},
				{Id: "prod-2", Name: "MacBook Pro", Price: 2499.0},
			},
			Total: 2,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	limit := 10
	offset := 0
	res, err := r.Products(context.Background(), &limit, &offset, nil, nil, nil)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Total != 2 || len(res.Products) != 2 {
		t.Errorf("unexpected product list: %+v", res)
	}
}

func TestProductResolvers_UpdateProduct_Success(t *testing.T) {
	mockClient := &mockProductClient{
		updateResp: &productpb.UpdateProductResponse{
			Product: &productpb.Product{
				Id:    "prod-1",
				Name:  "iPhone 15 Pro",
				Price: 1099.0,
			},
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	newName := "iPhone 15 Pro"
	newPrice := 1099.0
	res, err := r.UpdateProduct(context.Background(), "prod-1", model.UpdateProductInput{
		Name:  &newName,
		Price: &newPrice,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Name != "iPhone 15 Pro" || res.Price != 1099.0 {
		t.Errorf("expected updated product, got %+v", res)
	}
}

func TestProductResolvers_DeleteProduct_Success(t *testing.T) {
	mockClient := &mockProductClient{
		deleteResp: &productpb.DeleteProductResponse{
			Success: true,
			Message: "Product deleted successfully",
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	res, err := r.DeleteProduct(context.Background(), "prod-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !res.Success {
		t.Errorf("expected success true, got %v", res.Success)
	}
}

func TestProductResolvers_RecentSearches(t *testing.T) {
	mockClient := &mockProductClient{
		recordRecentResp: &productpb.RecordRecentSearchResponse{
			RecentSearch: &productpb.RecentSearch{
				Id:          "rs-1",
				SearchQuery: "headphones",
				SearchedAt:  "2026-01-01T00:00:00Z",
			},
		},
		listRecentResp: &productpb.ListRecentSearchesResponse{
			RecentSearches: []*productpb.RecentSearch{
				{
					Id:          "rs-1",
					SearchQuery: "headphones",
					SearchedAt:  "2026-01-01T00:00:00Z",
				},
			},
		},
		deleteRecentResp: &productpb.DeleteRecentSearchResponse{Success: true},
		clearRecentResp:  &productpb.ClearRecentSearchesResponse{Success: true},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	baseResolver := &Resolver{Clients: clients}
	mut := &mutationResolver{Resolver: baseResolver}
	qry := &queryResolver{Resolver: baseResolver}

	authCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "user-123",
		Role:   auth.RoleCustomer,
	})
	guestSess := "guest-sess-1"
	lim := 5

	t.Run("authenticated user record, list, delete, and clear", func(t *testing.T) {
		rec, err := mut.RecordRecentSearch(authCtx, "headphones", nil)
		if err != nil {
			t.Fatalf("RecordRecentSearch failed: %v", err)
		}
		if rec.ID != "rs-1" || rec.SearchQuery != "headphones" {
			t.Fatalf("unexpected RecentSearch: %+v", rec)
		}
		if mockClient.lastRecordRecentReq.UserId != "user-123" || mockClient.lastRecordRecentReq.SearchQuery != "headphones" {
			t.Fatalf("unexpected forwarded record request: %+v", mockClient.lastRecordRecentReq)
		}

		items, err := qry.MyRecentSearches(authCtx, nil, &lim)
		if err != nil {
			t.Fatalf("MyRecentSearches failed: %v", err)
		}
		if len(items) != 1 || items[0].ID != "rs-1" {
			t.Fatalf("unexpected MyRecentSearches result: %+v", items)
		}
		if mockClient.lastListRecentReq.UserId != "user-123" || mockClient.lastListRecentReq.Limit != 5 {
			t.Fatalf("unexpected forwarded list request: %+v", mockClient.lastListRecentReq)
		}

		delOK, err := mut.DeleteRecentSearch(authCtx, "rs-1", nil)
		if err != nil || !delOK {
			t.Fatalf("DeleteRecentSearch failed: ok=%v err=%v", delOK, err)
		}
		if mockClient.lastDeleteRecentReq.Id != "rs-1" || mockClient.lastDeleteRecentReq.UserId != "user-123" {
			t.Fatalf("unexpected forwarded delete request: %+v", mockClient.lastDeleteRecentReq)
		}

		clrOK, err := mut.ClearMyRecentSearches(authCtx, nil)
		if err != nil || !clrOK {
			t.Fatalf("ClearMyRecentSearches failed: ok=%v err=%v", clrOK, err)
		}
		if mockClient.lastClearRecentReq.UserId != "user-123" {
			t.Fatalf("unexpected forwarded clear request: %+v", mockClient.lastClearRecentReq)
		}
	})

	t.Run("guest sessionId forwarding", func(t *testing.T) {
		items, err := qry.MyRecentSearches(context.Background(), &guestSess, nil)
		if err != nil || len(items) != 1 {
			t.Fatalf("guest MyRecentSearches failed: items=%+v err=%v", items, err)
		}
		if mockClient.lastListRecentReq.SessionId != guestSess || mockClient.lastListRecentReq.UserId != "" {
			t.Fatalf("unexpected guest list request: %+v", mockClient.lastListRecentReq)
		}
	})
}
