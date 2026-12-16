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
	reportResp           *productpb.ReportProductResponse
	reportErr            error
	listRepResp          *productpb.ListProductReportsResponse
	listRepErr           error
	updateRepStatusResp  *productpb.UpdateProductReportStatusResponse
	updateRepStatusErr   error
	searchResp           *productpb.SearchProductsResponse
	searchErr            error
	lastSearchReq        *productpb.SearchProductsRequest
	lastCreateReq        *productpb.CreateProductRequest
	lastUpdateReq        *productpb.UpdateProductRequest
}

func (m *mockProductClient) CreateProduct(ctx context.Context, in *productpb.CreateProductRequest, opts ...grpcPkg.CallOption) (*productpb.CreateProductResponse, error) {
	m.lastCreateReq = in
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

func (m *mockProductClient) SearchProducts(ctx context.Context, in *productpb.SearchProductsRequest, opts ...grpcPkg.CallOption) (*productpb.SearchProductsResponse, error) {
	m.lastSearchReq = in
	if m.searchErr != nil {
		return nil, m.searchErr
	}
	return m.searchResp, nil
}

func (m *mockProductClient) UpdateProduct(ctx context.Context, in *productpb.UpdateProductRequest, opts ...grpcPkg.CallOption) (*productpb.UpdateProductResponse, error) {
	m.lastUpdateReq = in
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

func (m *mockProductClient) ReportProduct(ctx context.Context, in *productpb.ReportProductRequest, opts ...grpcPkg.CallOption) (*productpb.ReportProductResponse, error) {
	if m.reportErr != nil {
		return nil, m.reportErr
	}
	return m.reportResp, nil
}

func (m *mockProductClient) ListProductReports(ctx context.Context, in *productpb.ListProductReportsRequest, opts ...grpcPkg.CallOption) (*productpb.ListProductReportsResponse, error) {
	if m.listRepErr != nil {
		return nil, m.listRepErr
	}
	return m.listRepResp, nil
}

func (m *mockProductClient) UpdateProductReportStatus(ctx context.Context, in *productpb.UpdateProductReportStatusRequest, opts ...grpcPkg.CallOption) (*productpb.UpdateProductReportStatusResponse, error) {
	if m.updateRepStatusErr != nil {
		return nil, m.updateRepStatusErr
	}
	return m.updateRepStatusResp, nil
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
	res, err := r.Products(context.Background(), &model.ProductFilterInput{
		Limit:  &limit,
		Offset: &offset,
	})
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

	t.Run("authenticated user with sessionId forwards both", func(t *testing.T) {
		items, err := qry.MyRecentSearches(authCtx, &guestSess, &lim)
		if err != nil || len(items) != 1 {
			t.Fatalf("authenticated MyRecentSearches with sessionId failed: items=%+v err=%v", items, err)
		}
		if mockClient.lastListRecentReq.UserId != "user-123" || mockClient.lastListRecentReq.SessionId != guestSess || mockClient.lastListRecentReq.Limit != 5 {
			t.Fatalf("unexpected combined list request: %+v", mockClient.lastListRecentReq)
		}
	})
}

func TestProductResolvers_PublishWithoutVerification(t *testing.T) {
	mockClient := &mockProductClient{
		createResp: &productpb.CreateProductResponse{
			Product: &productpb.Product{
				Id:     "prod-pub-1",
				Name:   "Direct Published",
				Price:  100.0,
				Status: "PUBLISHED",
			},
		},
		updateResp: &productpb.UpdateProductResponse{
			Product: &productpb.Product{
				Id:     "prod-pub-1",
				Name:   "Direct Published",
				Price:  100.0,
				Status: "PUBLISHED",
			},
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	pubStatus := model.ProductStatusPublished
	createRes, err := r.CreateProduct(context.Background(), model.CreateProductInput{
		StoreID:    "store-1",
		CategoryID: "cat-1",
		Sku:        "DIRECT-PUB",
		Name:       "Direct Published",
		Price:      100.0,
		Mrp:        120.0,
		Status:     &pubStatus,
	})
	if err != nil {
		t.Fatalf("expected direct publishing during creation without verification, got %v", err)
	}
	if createRes.Status != model.ProductStatusPublished {
		t.Errorf("expected PUBLISHED status, got %s", createRes.Status)
	}

	updateRes, err := r.UpdateProduct(context.Background(), "prod-pub-1", model.UpdateProductInput{
		Status: &pubStatus,
	})
	if err != nil {
		t.Fatalf("expected direct update to PUBLISHED without verification, got %v", err)
	}
	if updateRes.Status != model.ProductStatusPublished {
		t.Errorf("expected PUBLISHED status, got %s", updateRes.Status)
	}
}

func TestProductResolvers_ReportProduct_Success(t *testing.T) {
	mockClient := &mockProductClient{
		reportResp: &productpb.ReportProductResponse{
			Success: true,
			Message: "Product reported successfully",
			Report: &productpb.ProductReport{
				Id:          "rep-1",
				ProductId:   "prod-1",
				ReporterId:  "user-123",
				Reason:      "INAPPROPRIATE_CONTENT",
				Description: "Inappropriate image",
				Status:      "PENDING",
			},
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "user-123",
		Role:   auth.RoleCustomer,
	})

	desc := "Inappropriate image"
	res, err := r.ReportProduct(ctx, model.ReportProductInput{
		ProductID:   "prod-1",
		Reason:      model.ProductReportReasonInappropriateContent,
		Description: &desc,
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !res.Success || res.Report == nil {
		t.Fatalf("expected report response, got %+v", res)
	}
	if res.Report.ID != "rep-1" || res.Report.Reason != model.ProductReportReasonInappropriateContent {
		t.Errorf("unexpected report details: %+v", res.Report)
	}
}

func TestProductResolvers_ReportProduct_Unauthenticated(t *testing.T) {
	clients := &grpc.Clients{ProductClient: &mockProductClient{}}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	_, err := r.ReportProduct(context.Background(), model.ReportProductInput{
		ProductID: "prod-1",
		Reason:    model.ProductReportReasonInappropriateContent,
	})
	if err == nil {
		t.Fatal("expected unauthorized error for unauthenticated user, got nil")
	}
}

func TestProductResolvers_ProductReports_Success(t *testing.T) {
	mockClient := &mockProductClient{
		listRepResp: &productpb.ListProductReportsResponse{
			Reports: []*productpb.ProductReport{
				{
					Id:         "rep-1",
					ProductId:  "prod-1",
					ReporterId: "user-123",
					Reason:     "INAPPROPRIATE_CONTENT",
					Status:     "PENDING",
				},
			},
			Total: 1,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	prodID := "prod-1"
	limit := 10
	offset := 0
	res, err := r.ProductReports(context.Background(), &prodID, &limit, &offset, nil)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if res.Total != 1 || len(res.Reports) != 1 {
		t.Errorf("unexpected reports count: %d", res.Total)
	}
	if res.Reports[0].ID != "rep-1" {
		t.Errorf("expected report ID rep-1, got %s", res.Reports[0].ID)
	}
}

func TestProductResolvers_ProductReports_MerchantRole(t *testing.T) {
	mockClient := &mockProductClient{
		listRepResp: &productpb.ListProductReportsResponse{
			Reports: []*productpb.ProductReport{
				{
					Id:         "rep-merchant-1",
					ProductId:  "prod-100",
					ReporterId: "customer-1",
					Reason:     "MISLEADING_INFORMATION",
					Status:     "PENDING",
				},
			},
			Total: 1,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-123",
		Role:   auth.RoleMerchant,
	})

	prodID := "prod-100"
	limit := 10
	offset := 0
	res, err := r.ProductReports(ctx, &prodID, &limit, &offset, nil)
	if err != nil {
		t.Fatalf("expected success for merchant role, got %v", err)
	}
	if res.Total != 1 || len(res.Reports) != 1 {
		t.Errorf("unexpected reports count: %d", res.Total)
	}
	if res.Reports[0].ID != "rep-merchant-1" {
		t.Errorf("expected report ID rep-merchant-1, got %s", res.Reports[0].ID)
	}
}

func TestProductResolvers_ProductReports_OmittedProductID(t *testing.T) {
	mockClient := &mockProductClient{
		listRepResp: &productpb.ListProductReportsResponse{
			Reports: []*productpb.ProductReport{
				{
					Id:         "rep-all-1",
					ProductId:  "prod-all-1",
					ReporterId: "customer-1",
					Reason:     "INAPPROPRIATE_CONTENT",
					Status:     "PENDING",
				},
			},
			Total: 1,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-123",
		Role:   auth.RoleMerchant,
	})

	limit := 10
	offset := 0
	res, err := r.ProductReports(ctx, nil, &limit, &offset, nil)
	if err != nil {
		t.Fatalf("expected success with omitted productId, got %v", err)
	}
	if res.Total != 1 || len(res.Reports) != 1 {
		t.Errorf("unexpected reports count: %d", res.Total)
	}
}

func TestProductResolvers_UpdateProductReportStatus_AdminSuccess(t *testing.T) {
	mockClient := &mockProductClient{
		updateRepStatusResp: &productpb.UpdateProductReportStatusResponse{
			Report: &productpb.ProductReport{
				Id:         "rep-1",
				ProductId:  "prod-1",
				ReporterId: "cust-1",
				Reason:     "COUNTERFEIT_OR_FRAUDULENT",
				Status:     "ACTION_TAKEN",
			},
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "admin-1",
		Role:   auth.RoleAdmin,
	})

	res, err := r.UpdateProductReportStatus(adminCtx, "rep-1", model.ProductReportStatusActionTaken)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res == nil || res.Status != model.ProductReportStatusActionTaken {
		t.Fatalf("expected ACTION_TAKEN status, got %+v", res)
	}
}

func TestProductResolvers_UpdateProductReportStatus_UnauthorizedAndForbidden(t *testing.T) {
	mockClient := &mockProductClient{}
	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	if _, err := r.UpdateProductReportStatus(context.Background(), "rep-1", model.ProductReportStatusReviewed); err == nil {
		t.Fatal("expected error for unauthenticated caller")
	}

	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})
	if _, err := r.UpdateProductReportStatus(merchantCtx, "rep-1", model.ProductReportStatusReviewed); err == nil {
		t.Fatal("expected forbidden error for merchant caller")
	}

	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "customer-1",
		Role:   auth.RoleCustomer,
	})
	if _, err := r.UpdateProductReportStatus(customerCtx, "rep-1", model.ProductReportStatusReviewed); err == nil {
		t.Fatal("expected forbidden error for customer caller")
	}
}

func TestProductResolvers_SearchProducts_Success(t *testing.T) {
	mockClient := &mockProductClient{
		searchResp: &productpb.SearchProductsResponse{
			Products: []*productpb.Product{
				{
					Id:          "prod-search-1",
					Name:        "Wireless Noise Cancelling Headphones",
					Brand:       "Sony",
					Description: "Premium wireless headphones",
					Price:       299.99,
					Status:      "PUBLISHED",
				},
				{
					Id:          "prod-search-2",
					Name:        "Wireless Earbuds",
					Brand:       "Apple",
					Description: "Compact wireless audio",
					Price:       199.99,
					Status:      "PUBLISHED",
				},
			},
			Total: 2,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	limit := 10
	offset := 0
	catID := "cat-audio"
	res, err := r.SearchProducts(context.Background(), "wireless", &model.ProductFilterInput{
		Limit:      &limit,
		Offset:     &offset,
		CategoryID: &catID,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Total != 2 || len(res.Products) != 2 {
		t.Fatalf("expected 2 products, got total %d, len %d", res.Total, len(res.Products))
	}
	if res.Products[0].Name != "Wireless Noise Cancelling Headphones" {
		t.Errorf("expected first product to be Wireless Noise Cancelling Headphones, got %s", res.Products[0].Name)
	}
	if res.Products[0].Brand == nil || *res.Products[0].Brand != "Sony" {
		t.Errorf("expected brand Sony, got %v", res.Products[0].Brand)
	}
}

func TestProductResolvers_SearchProducts_EmptyQueryValidation(t *testing.T) {
	mockClient := &mockProductClient{}
	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	_, err := r.SearchProducts(context.Background(), "   ", nil)
	if err == nil {
		t.Fatalf("expected error for empty search query, got nil")
	}
}

func TestProductResolvers_SearchProducts_ExceedsMaxLength(t *testing.T) {
	mockClient := &mockProductClient{}
	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	longQuery := ""
	for i := 0; i < 300; i++ {
		longQuery += "a"
	}

	_, err := r.SearchProducts(context.Background(), longQuery, nil)
	if err == nil {
		t.Fatalf("expected error for overly long query, got nil")
	}
}

func TestProductResolvers_SearchProducts_WithAllFilters(t *testing.T) {
	mockClient := &mockProductClient{
		searchResp: &productpb.SearchProductsResponse{
			Products: []*productpb.Product{
				{
					Id:                 "prod-filtered-1",
					Name:               "Nike Air Zoom",
					Brand:              "Nike",
					Price:              120.0,
					AvgRating:          4.6,
					Status:             "IN_STOCK",
					IsExchangeEligible: true,
				},
			},
			Total: 1,
			Facets: &productpb.ProductSearchFacets{
				Categories: []*productpb.CategoryFacetCount{{CategoryId: "33333333-3333-3333-3333-333333333333", Count: 1}},
				Brands:     []*productpb.BrandFacetCount{{Brand: "Nike", Count: 1}},
				Ratings:    []*productpb.RatingFacetCount{{MinRating: 4, Label: "4★ & Up", Count: 1}},
				Discounts:  []*productpb.DiscountFacetCount{{MinDiscount: 20, Label: "20% & Up", Count: 1}},
				Availability: &productpb.AvailabilityFacetCounts{
					InStock: 1,
				},
				ExchangeEligibleCount: 1,
				PriceRange:            &productpb.PriceRangeFacet{MinPrice: 120.0, MaxPrice: 120.0},
				Attributes: []*productpb.AttributeFacet{
					{Key: "color", Values: []*productpb.AttributeValueFacetCount{{Value: "Black", Count: 1}}},
				},
			},
		},
	}
	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	catID := "33333333-3333-3333-3333-333333333333"
	brand := " Nike "
	minPrice := 50.0
	maxPrice := 200.0
	minRating := 4.0
	minDiscount := 20.0
	avail := model.ProductAvailabilityFilterInStock
	st := model.ProductStatusInStock
	exchange := true
	sortBy := model.ProductSortByPriceAsc
	sortOrder := model.SortOrderAsc
	attrs := []*model.ProductAttributeFilterInput{
		{Key: "color", Value: "Black"},
		{Key: "size", Value: "10"},
	}

	res, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{
		CategoryID:         &catID,
		Brand:              &brand,
		MinPrice:           &minPrice,
		MaxPrice:           &maxPrice,
		MinRating:          &minRating,
		MinDiscount:        &minDiscount,
		Availability:       &avail,
		Status:             &st,
		IsExchangeEligible: &exchange,
		Attributes:         attrs,
		SortBy:             &sortBy,
		SortOrder:          &sortOrder,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Total != 1 || len(res.Products) != 1 {
		t.Fatalf("expected 1 product, got total %d", res.Total)
	}
	if res.Facets == nil || len(res.Facets.Categories) != 1 || res.Facets.ExchangeEligibleCount != 1 {
		t.Fatalf("expected facets to be mapped, got %+v", res.Facets)
	}
	req := mockClient.lastSearchReq
	if req == nil {
		t.Fatal("expected SearchProducts gRPC request to be captured")
	}
	if req.GetCategoryId() != catID {
		t.Errorf("expected category_id %s, got %s", catID, req.GetCategoryId())
	}
	if req.GetBrand() != "Nike" {
		t.Errorf("expected trimmed brand Nike, got %q", req.GetBrand())
	}
	if req.GetMinPrice() != 50.0 || req.GetMaxPrice() != 200.0 {
		t.Errorf("expected price range 50..200, got %v..%v", req.GetMinPrice(), req.GetMaxPrice())
	}
	if req.GetMinRating() != 4.0 || req.GetMinDiscount() != 20.0 {
		t.Errorf("expected minRating 4.0 and minDiscount 20.0, got %v, %v", req.GetMinRating(), req.GetMinDiscount())
	}
	if req.GetAvailability() != "IN_STOCK" || req.GetStatus() != "IN_STOCK" || !req.GetIsExchangeEligible() {
		t.Errorf("unexpected availability/status/exchange filters: %q, %q, %v", req.GetAvailability(), req.GetStatus(), req.GetIsExchangeEligible())
	}
	if req.GetSortBy() != "PRICE_ASC" || req.GetSortOrder() != "ASC" {
		t.Errorf("expected PRICE_ASC/ASC sort, got %q/%q", req.GetSortBy(), req.GetSortOrder())
	}
	if len(req.Attributes) != 2 || req.Attributes[0].Key != "color" || req.Attributes[0].Value != "Black" {
		t.Errorf("unexpected attributes forwarded: %+v", req.Attributes)
	}
}

func TestProductResolvers_SearchProducts_InvalidFilters(t *testing.T) {
	mockClient := &mockProductClient{}
	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	emptyBrand := "   "
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{Brand: &emptyBrand}); err == nil {
		t.Error("expected error for whitespace-only brand")
	}

	negPrice := -5.0
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{MinPrice: &negPrice}); err == nil {
		t.Error("expected error for negative minPrice")
	}
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{MaxPrice: &negPrice}); err == nil {
		t.Error("expected error for negative maxPrice")
	}

	minP, maxP := 200.0, 100.0
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{MinPrice: &minP, MaxPrice: &maxP}); err == nil {
		t.Error("expected error when minPrice > maxPrice")
	}

	badRating := 6.0
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{MinRating: &badRating}); err == nil {
		t.Error("expected error for minRating > 5")
	}

	badDiscount := 110.0
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{MinDiscount: &badDiscount}); err == nil {
		t.Error("expected error for minDiscount > 100")
	}

	invalidAvail := model.ProductAvailabilityFilter("UNKNOWN")
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{Availability: &invalidAvail}); err == nil {
		t.Error("expected error for invalid availability enum")
	}

	draftStatus := model.ProductStatusDraft
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{Status: &draftStatus}); err == nil {
		t.Error("expected error for non-public status in searchProducts")
	}

	badSort := model.ProductSortBy("INVALID")
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{SortBy: &badSort}); err == nil {
		t.Error("expected error for invalid sortBy")
	}

	emptyAttr := []*model.ProductAttributeFilterInput{{Key: "", Value: "red"}}
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{Attributes: emptyAttr}); err == nil {
		t.Error("expected error for empty attribute key")
	}

	dupAttr := []*model.ProductAttributeFilterInput{
		{Key: "color", Value: "red"},
		{Key: "Color", Value: "blue"},
	}
	if _, err := r.SearchProducts(context.Background(), "shoes", &model.ProductFilterInput{Attributes: dupAttr}); err == nil {
		t.Error("expected error for duplicate attribute key")
	}
}

func TestProductResolvers_Products_WithSearchParameter(t *testing.T) {
	mockClient := &mockProductClient{
		searchResp: &productpb.SearchProductsResponse{
			Products: []*productpb.Product{
				{
					Id:     "prod-search-3",
					Name:   "Running Shoes",
					Brand:  "Nike",
					Price:  120.00,
					Status: "PUBLISHED",
				},
			},
			Total: 1,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	searchQuery := "shoes"
	sortBy := model.ProductSortByBestselling
	res, err := r.Products(context.Background(), &model.ProductFilterInput{
		Search: &searchQuery,
		SortBy: &sortBy,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Total != 1 || len(res.Products) != 1 {
		t.Fatalf("expected 1 product via search parameter, got total %d", res.Total)
	}
	if res.Products[0].Name != "Running Shoes" {
		t.Errorf("expected Running Shoes, got %s", res.Products[0].Name)
	}
	if mockClient.lastSearchReq == nil || mockClient.lastSearchReq.GetSortBy() != "BESTSELLING" {
		t.Errorf("expected sortBy BESTSELLING forwarded via Products search delegation")
	}
}

func TestProductResolvers_CreateAndUpdateProduct_WeightMapping(t *testing.T) {
	mockClient := &mockProductClient{
		createResp: &productpb.CreateProductResponse{
			Product: &productpb.Product{
				Id:     "prod-w-1",
				Name:   "Weighted Item",
				Weight: 1.25,
				Status: "DRAFT",
			},
		},
		updateResp: &productpb.UpdateProductResponse{
			Product: &productpb.Product{
				Id:     "prod-w-1",
				Name:   "Weighted Item",
				Weight: 2.5,
				Status: "DRAFT",
			},
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &mutationResolver{Resolver: &Resolver{Clients: clients}}

	created, err := r.CreateProduct(context.Background(), model.CreateProductInput{
		StoreID:    "store-1",
		CategoryID: "cat-1",
		Sku:        "SKU-W-1",
		Name:       "Weighted Item",
		Price:      10.0,
		Mrp:        12.0,
		Weight:     1.25,
	})
	if err != nil {
		t.Fatalf("CreateProduct failed: %v", err)
	}
	if mockClient.lastCreateReq == nil || mockClient.lastCreateReq.Weight == nil || *mockClient.lastCreateReq.Weight != 1.25 {
		t.Fatalf("expected CreateProductRequest.Weight = 1.25, got %v", mockClient.lastCreateReq.Weight)
	}
	if created.Weight != 1.25 {
		t.Fatalf("expected created Weight 1.25, got %v", created.Weight)
	}

	newWeight := 2.5
	updated, err := r.UpdateProduct(context.Background(), "prod-w-1", model.UpdateProductInput{
		Weight: &newWeight,
	})
	if err != nil {
		t.Fatalf("UpdateProduct with weight failed: %v", err)
	}
	if mockClient.lastUpdateReq == nil || mockClient.lastUpdateReq.Weight == nil || *mockClient.lastUpdateReq.Weight != 2.5 {
		t.Fatalf("expected UpdateProductRequest.Weight = 2.5, got %v", mockClient.lastUpdateReq.Weight)
	}
	if updated.Weight != 2.5 {
		t.Fatalf("expected updated Weight 2.5, got %v", updated.Weight)
	}

	// Omitted weight should leave req.Weight nil
	newName := "Renamed Item"
	if _, err := r.UpdateProduct(context.Background(), "prod-w-1", model.UpdateProductInput{
		Name: &newName,
	}); err != nil {
		t.Fatalf("UpdateProduct without weight failed: %v", err)
	}
	if mockClient.lastUpdateReq.Weight != nil {
		t.Fatalf("expected nil UpdateProductRequest.Weight when omitted, got %v", *mockClient.lastUpdateReq.Weight)
	}

	// Explicit GRAM weightUnit forwarding
	gramUnit := model.WeightUnitGram
	gramWeight := 350.0
	mockClient.updateResp.Product.Weight = 350.0
	mockClient.updateResp.Product.WeightUnit = "GRAM"
	updatedGram, err := r.UpdateProduct(context.Background(), "prod-w-1", model.UpdateProductInput{
		Weight:     &gramWeight,
		WeightUnit: &gramUnit,
	})
	if err != nil {
		t.Fatalf("UpdateProduct with GRAM weightUnit failed: %v", err)
	}
	if mockClient.lastUpdateReq.GetWeightUnit() != "GRAM" || updatedGram.WeightUnit != model.WeightUnitGram {
		t.Fatalf("expected GRAM weightUnit forwarded and mapped, got req=%q resp=%q", mockClient.lastUpdateReq.GetWeightUnit(), updatedGram.WeightUnit)
	}
}

func TestProductResolvers_SearchProducts_SortingAndPagination(t *testing.T) {
	mockClient := &mockProductClient{
		searchResp: &productpb.SearchProductsResponse{
			Products: []*productpb.Product{
				{Id: "p-1", Name: "Shoe", Price: 50, Status: "PUBLISHED"},
			},
			Total: 1,
		},
	}

	clients := &grpc.Clients{ProductClient: mockClient}
	r := &queryResolver{Resolver: &Resolver{Clients: clients}}

	pop := model.ProductSortByPopularity
	limit := 10
	offset := 20
	if _, err := r.SearchProducts(context.Background(), "shoe", &model.ProductFilterInput{
		SortBy: &pop,
		Limit:  &limit,
		Offset: &offset,
	}); err != nil {
		t.Fatalf("SearchProducts POPULARITY failed: %v", err)
	}
	if mockClient.lastSearchReq == nil || mockClient.lastSearchReq.GetSortBy() != "POPULARITY" || mockClient.lastSearchReq.GetLimit() != 10 || mockClient.lastSearchReq.GetOffset() != 20 {
		t.Fatalf("unexpected search request forwarded: %+v", mockClient.lastSearchReq)
	}

	invalidSort := model.ProductSortBy("INVALID_SORT")
	if _, err := r.SearchProducts(context.Background(), "shoe", &model.ProductFilterInput{
		SortBy: &invalidSort,
	}); err == nil {
		t.Fatal("expected error for invalid sortBy value")
	}
}
