package resolvers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	categorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/category"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	"google.golang.org/grpc"
)

type stubStoreClientOps struct {
	storepb.StoreServiceClient
	stores map[string]*storepb.Store
}

func (s *stubStoreClientOps) GetStore(ctx context.Context, in *storepb.GetStoreRequest, opts ...grpc.CallOption) (*storepb.GetStoreResponse, error) {
	return &storepb.GetStoreResponse{Store: s.stores[in.Id]}, nil
}

func (s *stubStoreClientOps) CreateCoupon(ctx context.Context, in *storepb.CreateCouponRequest, opts ...grpc.CallOption) (*storepb.CouponResponse, error) {
	return &storepb.CouponResponse{
		Coupon: &storepb.Coupon{
			Id:            uuid.NewString(),
			StoreId:       in.StoreId,
			Code:          in.Code,
			DiscountType:  in.DiscountType,
			DiscountValue: in.DiscountValue,
			IsActive:      in.IsActive,
		},
	}, nil
}

func (s *stubStoreClientOps) ListStoreCoupons(ctx context.Context, in *storepb.ListStoreCouponsRequest, opts ...grpc.CallOption) (*storepb.ListStoreCouponsResponse, error) {
	return &storepb.ListStoreCouponsResponse{
		Coupons: []*storepb.Coupon{{Id: "c-1", StoreId: in.StoreId, Code: "SAVE10", DiscountType: "PERCENTAGE", DiscountValue: 10, IsActive: true}},
		Total:   2,
	}, nil
}

func (s *stubStoreClientOps) GetCoupon(ctx context.Context, in *storepb.GetCouponRequest, opts ...grpc.CallOption) (*storepb.CouponResponse, error) {
	return &storepb.CouponResponse{
		Coupon: &storepb.Coupon{Id: in.Id, StoreId: in.StoreId, Code: "SAVE10", DiscountType: "PERCENTAGE", DiscountValue: 10, IsActive: true},
	}, nil
}

func (s *stubStoreClientOps) UpdateCoupon(ctx context.Context, in *storepb.UpdateCouponRequest, opts ...grpc.CallOption) (*storepb.CouponResponse, error) {
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}
	return &storepb.CouponResponse{
		Coupon: &storepb.Coupon{Id: in.Id, StoreId: in.StoreId, Code: "SAVE10", DiscountType: "PERCENTAGE", DiscountValue: 10, IsActive: isActive},
	}, nil
}

func (s *stubStoreClientOps) DeleteCoupon(ctx context.Context, in *storepb.DeleteCouponRequest, opts ...grpc.CallOption) (*storepb.DeleteCouponResponse, error) {
	return &storepb.DeleteCouponResponse{Success: true, Message: "Coupon deleted successfully"}, nil
}

func (s *stubStoreClientOps) ValidateCoupon(ctx context.Context, in *storepb.ValidateCouponRequest, opts ...grpc.CallOption) (*storepb.ValidateCouponResponse, error) {
	return &storepb.ValidateCouponResponse{
		Valid:          true,
		DiscountAmount: 10,
		Message:        "coupon is valid",
		Coupon:         &storepb.Coupon{Id: "c-1", StoreId: in.StoreId, Code: in.Code, DiscountType: "PERCENTAGE", DiscountValue: 10, IsActive: true},
	}, nil
}

type stubInventoryClientOps struct {
	inventorypb.InventoryServiceClient
}

func (s *stubInventoryClientOps) ListWarehouses(ctx context.Context, in *inventorypb.ListWarehousesRequest, opts ...grpc.CallOption) (*inventorypb.ListWarehousesResponse, error) {
	return &inventorypb.ListWarehousesResponse{
		Warehouses: []*inventorypb.Warehouse{
			{Id: "wh-1", StoreId: in.StoreId, Name: "Store Hub", Code: "SH-01", City: "Austin", State: "TX", IsActive: true},
		},
	}, nil
}

type stubOrderClientOps struct {
	orderpb.OrderServiceClient
	lastAnalyticsReq *orderpb.GetStoreOrderAnalyticsRequest
}

func (s *stubOrderClientOps) ListStoreOrders(ctx context.Context, in *orderpb.ListStoreOrdersRequest, opts ...grpc.CallOption) (*orderpb.ListOrdersResponse, error) {
	return &orderpb.ListOrdersResponse{
		Orders: []*orderpb.Order{{Id: "ord-1", StoreId: in.StoreId, TotalAmount: 199.5, Status: "PAID"}},
		Total:  1,
	}, nil
}

func (s *stubOrderClientOps) GetStoreOrderAnalytics(ctx context.Context, in *orderpb.GetStoreOrderAnalyticsRequest, opts ...grpc.CallOption) (*orderpb.GetStoreOrderAnalyticsResponse, error) {
	s.lastAnalyticsReq = in
	return &orderpb.GetStoreOrderAnalyticsResponse{
		StoreId:           in.StoreId,
		TotalOrders:       10,
		CompletedOrders:   7,
		CancelledOrders:   1,
		PendingOrders:     2,
		TotalRevenue:      1500.0,
		AverageOrderValue: 166.67,
		OrdersByStatus:    []*orderpb.OrderStatusCount{{Status: "DELIVERED", Count: 7}},
		TopProducts:       []*orderpb.TopSellingProduct{{ProductId: "p-1", ProductName: "Widget", TotalQuantity: 6, TotalRevenue: 5932.74}},
		ProductSales: []*orderpb.TopSellingProduct{
			{ProductId: "p-1", ProductName: "boat airpods", TotalQuantity: 6, TotalRevenue: 5932.74},
			{ProductId: "p-2", ProductName: "football", TotalQuantity: 15, TotalRevenue: 360.0},
			{ProductId: "p-3", ProductName: "t-shirt", TotalQuantity: 2, TotalRevenue: 50.72},
		},
		SalesTrends: []*orderpb.SalesTrendPoint{
			{Date: "2026-12-09", Orders: 4, Revenue: 600.0},
			{Date: "2026-12-10", Orders: 6, Revenue: 900.0},
		},
	}, nil
}

type stubProductClientOps struct {
	productpb.ProductServiceClient
	listErr error
}

func (s *stubProductClientOps) ListProducts(ctx context.Context, in *productpb.ListProductsRequest, opts ...grpc.CallOption) (*productpb.ListProductsResponse, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return &productpb.ListProductsResponse{
		Total: 14,
		Products: []*productpb.Product{
			{Id: "p-1", CategoryId: "cat-elec"},
			{Id: "p-2", CategoryId: "cat-sports"},
			{Id: "p-3", CategoryId: "cat-apparel"},
		},
	}, nil
}

type stubCategoryClientOps struct {
	categorypb.CategoryServiceClient
}

func (s *stubCategoryClientOps) ListCategories(ctx context.Context, in *categorypb.ListCategoriesRequest, opts ...grpc.CallOption) (*categorypb.ListCategoriesResponse, error) {
	return &categorypb.ListCategoriesResponse{
		Categories: []*categorypb.Category{
			{Id: "cat-elec", Name: "Electronics"},
			{Id: "cat-sports", Name: "Sports"},
			{Id: "cat-apparel", Name: "Apparel"},
		},
	}, nil
}

func TestMerchantStoreOperations_OwnershipAndDelegation(t *testing.T) {
	storeID := uuid.NewString()
	ownerID := uuid.NewString()
	otherID := uuid.NewString()

	r := NewResolver(&gatewayGRPC.Clients{
		StoreClient:     &stubStoreClientOps{stores: map[string]*storepb.Store{storeID: {Id: storeID, MerchantId: ownerID, AvgStoreRating: 4.8}}},
		InventoryClient: &stubInventoryClientOps{},
		OrderClient:     &stubOrderClientOps{},
		ProductClient:   &stubProductClientOps{},
		CategoryClient:  &stubCategoryClientOps{},
	}, "1.0.0")

	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: ownerID, Role: auth.RoleMerchant})
	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: otherID, Role: auth.RoleMerchant})

	// 1. StoreWarehouses ownership
	if _, err := r.Query().StoreWarehouses(otherCtx, storeID); err == nil {
		t.Fatal("expected forbidden for non-owner StoreWarehouses")
	}
	whs, err := r.Query().StoreWarehouses(ownerCtx, storeID)
	if err != nil || len(whs) != 1 || whs[0].StoreID == nil || *whs[0].StoreID != storeID {
		t.Fatalf("StoreWarehouses failed: whs=%+v err=%v", whs, err)
	}

	// 2. StoreOrders ownership
	if _, err := r.Query().StoreOrders(otherCtx, storeID, nil, nil, nil); err == nil {
		t.Fatal("expected forbidden for non-owner StoreOrders")
	}
	orders, err := r.Query().StoreOrders(ownerCtx, storeID, nil, nil, nil)
	if err != nil || orders.Total != 1 || len(orders.Orders) != 1 {
		t.Fatalf("StoreOrders failed: orders=%+v err=%v", orders, err)
	}

	// 3. CreateCoupon ownership & past-date validation
	exp := "2030-01-01T00:00:00Z"
	pastDate := "2020-01-01T00:00:00Z"
	if _, err := r.Mutation().CreateCoupon(ownerCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "PASTEXP",
		DiscountType:  model.CouponDiscountTypePercentage,
		DiscountValue: 10,
		ExpiresAt:     pastDate,
	}); err == nil {
		t.Fatal("expected error for past expiresAt on CreateCoupon")
	}
	if _, err := r.Mutation().CreateCoupon(ownerCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "PASTSTART",
		DiscountType:  model.CouponDiscountTypePercentage,
		DiscountValue: 10,
		StartsAt:      &pastDate,
		ExpiresAt:     exp,
	}); err == nil {
		t.Fatal("expected error for past startsAt on CreateCoupon")
	}
	if _, err := r.Mutation().CreateCoupon(otherCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "NOPE",
		DiscountType:  model.CouponDiscountTypePercentage,
		DiscountValue: 10,
		ExpiresAt:     exp,
	}); err == nil {
		t.Fatal("expected forbidden for non-owner CreateCoupon")
	}
	coupon, err := r.Mutation().CreateCoupon(ownerCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "SAVE10",
		DiscountType:  model.CouponDiscountTypePercentage,
		DiscountValue: 10,
		ExpiresAt:     exp,
	})
	if err != nil || coupon.Code != "SAVE10" {
		t.Fatalf("CreateCoupon failed: coupon=%+v err=%v", coupon, err)
	}

	// 4. StoreAnalytics ownership, aggregation, salesTrends & date range filtering
	if _, err := r.Query().StoreAnalytics(otherCtx, storeID, nil, nil); err == nil {
		t.Fatal("expected forbidden for non-owner StoreAnalytics")
	}
	startDate := "2026-12-01"
	endDate := "2026-12-10"
	analytics, err := r.Query().StoreAnalytics(ownerCtx, storeID, &startDate, &endDate)
	if err != nil {
		t.Fatalf("StoreAnalytics failed: %v", err)
	}
	if analytics.TotalOrders != 10 || analytics.TotalProducts != 14 || analytics.ActiveCoupons != 2 || analytics.AvgStoreRating != 4.8 {
		t.Fatalf("unexpected analytics aggregation: %+v", analytics)
	}
	if len(analytics.SalesTrends) != 2 || analytics.SalesTrends[0].Date != "2026-12-09" || analytics.SalesTrends[0].Orders != 4 || analytics.SalesTrends[0].Revenue != 600.0 {
		t.Fatalf("unexpected salesTrends in StoreAnalytics: %+v", analytics.SalesTrends)
	}
	if len(analytics.OrdersByStatus) != 1 || len(analytics.TopProducts) != 1 {
		t.Fatalf("expected status breakdown and top products, got status=%+v top=%+v", analytics.OrdersByStatus, analytics.TopProducts)
	}
	if len(analytics.TopCategories) != 3 || analytics.TopCategories[0].CategoryID != "cat-sports" || analytics.TopCategories[0].CategoryName != "Sports" || analytics.TopCategories[0].TotalQuantity != 15 || analytics.TopCategories[1].CategoryName != "Electronics" || analytics.TopCategories[2].CategoryName != "Apparel" {
		t.Fatalf("unexpected TopCategories order: %+v", analytics.TopCategories)
	}

	// 5. StoreAnalytics propagates downstream product service errors
	rErr := NewResolver(&gatewayGRPC.Clients{
		StoreClient:     &stubStoreClientOps{stores: map[string]*storepb.Store{storeID: {Id: storeID, MerchantId: ownerID, AvgStoreRating: 4.8}}},
		InventoryClient: &stubInventoryClientOps{},
		OrderClient:     &stubOrderClientOps{},
		ProductClient:   &stubProductClientOps{listErr: errors.New("product service unavailable")},
	}, "1.0.0")
	if _, err := rErr.Query().StoreAnalytics(ownerCtx, storeID, nil, nil); err == nil {
		t.Fatal("expected error when product service fails in StoreAnalytics")
	}
}

func TestMerchantCouponOperations_CRUDAndOwnership(t *testing.T) {
	storeID := uuid.NewString()
	ownerID := uuid.NewString()
	otherID := uuid.NewString()
	couponID := "c-1"

	r := NewResolver(&gatewayGRPC.Clients{
		StoreClient: &stubStoreClientOps{stores: map[string]*storepb.Store{storeID: {Id: storeID, MerchantId: ownerID}}},
	}, "1.0.0")

	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: ownerID, Role: auth.RoleMerchant})
	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: otherID, Role: auth.RoleMerchant})

	// StoreCoupons ownership & retrieval
	if _, err := r.Query().StoreCoupons(otherCtx, storeID, nil, nil, nil); err == nil {
		t.Fatal("expected forbidden for non-owner StoreCoupons")
	}
	activeOnly := true
	limit := 10
	offset := 0
	list, err := r.Query().StoreCoupons(ownerCtx, storeID, &activeOnly, &limit, &offset)
	if err != nil || list.Total != 2 || len(list.Coupons) != 1 {
		t.Fatalf("StoreCoupons failed: list=%+v err=%v", list, err)
	}

	// Coupon single retrieval & ownership
	if _, err := r.Query().Coupon(otherCtx, couponID, &storeID); err == nil {
		t.Fatal("expected forbidden for non-owner Coupon")
	}
	fetched, err := r.Query().Coupon(ownerCtx, couponID, &storeID)
	if err != nil || fetched.ID != couponID {
		t.Fatalf("Coupon failed: fetched=%+v err=%v", fetched, err)
	}

	// UpdateCoupon (deactivation) & ownership & past-date validation
	inactive := false
	exp := "2030-01-01T00:00:00Z"
	pastDate := "2020-01-01T00:00:00Z"
	if _, err := r.Mutation().UpdateCoupon(ownerCtx, model.UpdateCouponInput{ID: couponID, StoreID: &storeID, ExpiresAt: &pastDate}); err == nil {
		t.Fatal("expected error for past expiresAt on UpdateCoupon")
	}
	if _, err := r.Mutation().UpdateCoupon(ownerCtx, model.UpdateCouponInput{ID: couponID, StoreID: &storeID, StartsAt: &pastDate, ExpiresAt: &exp}); err == nil {
		t.Fatal("expected error for past startsAt on UpdateCoupon")
	}
	if _, err := r.Mutation().UpdateCoupon(otherCtx, model.UpdateCouponInput{ID: couponID, StoreID: &storeID, ExpiresAt: &exp, IsActive: &inactive}); err == nil {
		t.Fatal("expected forbidden for non-owner UpdateCoupon")
	}
	// Partial UpdateCoupon without ExpiresAt succeeds
	updatedPartial, err := r.Mutation().UpdateCoupon(ownerCtx, model.UpdateCouponInput{ID: couponID, StoreID: &storeID, IsActive: &inactive})
	if err != nil || updatedPartial.IsActive {
		t.Fatalf("partial UpdateCoupon without ExpiresAt failed: updated=%+v err=%v", updatedPartial, err)
	}
	// Date-only (YYYY-MM-DD) CreateCoupon and UpdateCoupon pass gateway validation
	todayDate := "2030-05-15"
	if _, err := r.Mutation().CreateCoupon(ownerCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "DATEONLY",
		DiscountType:  model.CouponDiscountTypeFixedAmount,
		DiscountValue: 10,
		StartsAt:      &todayDate,
		ExpiresAt:     todayDate,
	}); err != nil {
		t.Fatalf("CreateCoupon with YYYY-MM-DD failed: %v", err)
	}
	if _, err := r.Mutation().UpdateCoupon(ownerCtx, model.UpdateCouponInput{ID: couponID, StoreID: &storeID, StartsAt: &todayDate, ExpiresAt: &todayDate}); err != nil {
		t.Fatalf("UpdateCoupon with YYYY-MM-DD failed: %v", err)
	}
	updated, err := r.Mutation().UpdateCoupon(ownerCtx, model.UpdateCouponInput{ID: couponID, StoreID: &storeID, ExpiresAt: &exp, IsActive: &inactive})
	if err != nil || updated.IsActive {
		t.Fatalf("UpdateCoupon deactivation failed: updated=%+v err=%v", updated, err)
	}

	// ValidateCoupon
	val, err := r.Query().ValidateCoupon(ownerCtx, storeID, "SAVE10", 100)
	if err != nil || !val.Valid || val.DiscountAmount != 10 {
		t.Fatalf("ValidateCoupon failed: val=%+v err=%v", val, err)
	}

	// DeleteCoupon & ownership
	if _, err := r.Mutation().DeleteCoupon(otherCtx, couponID, &storeID); err == nil {
		t.Fatal("expected forbidden for non-owner DeleteCoupon")
	}
	del, err := r.Mutation().DeleteCoupon(ownerCtx, couponID, &storeID)
	if err != nil || !del.Success {
		t.Fatalf("DeleteCoupon failed: del=%+v err=%v", del, err)
	}
}
