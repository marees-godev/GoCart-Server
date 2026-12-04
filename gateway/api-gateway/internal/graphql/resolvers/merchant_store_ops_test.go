package resolvers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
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
}

func (s *stubOrderClientOps) ListStoreOrders(ctx context.Context, in *orderpb.ListStoreOrdersRequest, opts ...grpc.CallOption) (*orderpb.ListOrdersResponse, error) {
	return &orderpb.ListOrdersResponse{
		Orders: []*orderpb.Order{{Id: "ord-1", StoreId: in.StoreId, TotalAmount: 199.5, Status: "PAID"}},
		Total:  1,
	}, nil
}

func (s *stubOrderClientOps) GetStoreOrderAnalytics(ctx context.Context, in *orderpb.GetStoreOrderAnalyticsRequest, opts ...grpc.CallOption) (*orderpb.GetStoreOrderAnalyticsResponse, error) {
	return &orderpb.GetStoreOrderAnalyticsResponse{
		StoreId:           in.StoreId,
		TotalOrders:       10,
		CompletedOrders:   7,
		CancelledOrders:   1,
		PendingOrders:     2,
		TotalRevenue:      1500.0,
		AverageOrderValue: 166.67,
		OrdersByStatus:    []*orderpb.OrderStatusCount{{Status: "DELIVERED", Count: 7}},
		TopProducts:       []*orderpb.TopSellingProduct{{ProductId: "p-1", ProductName: "Widget", TotalQuantity: 15, TotalRevenue: 750.0}},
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
	return &productpb.ListProductsResponse{Total: 14}, nil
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

	// 3. CreateCoupon ownership
	if _, err := r.Mutation().CreateCoupon(otherCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "NOPE",
		DiscountType:  model.CouponDiscountTypePercentage,
		DiscountValue: 10,
	}); err == nil {
		t.Fatal("expected forbidden for non-owner CreateCoupon")
	}
	coupon, err := r.Mutation().CreateCoupon(ownerCtx, model.CreateCouponInput{
		StoreID:       storeID,
		Code:          "SAVE10",
		DiscountType:  model.CouponDiscountTypePercentage,
		DiscountValue: 10,
	})
	if err != nil || coupon.Code != "SAVE10" {
		t.Fatalf("CreateCoupon failed: coupon=%+v err=%v", coupon, err)
	}

	// 4. StoreAnalytics ownership & aggregation
	if _, err := r.Query().StoreAnalytics(otherCtx, storeID, nil, nil); err == nil {
		t.Fatal("expected forbidden for non-owner StoreAnalytics")
	}
	analytics, err := r.Query().StoreAnalytics(ownerCtx, storeID, nil, nil)
	if err != nil {
		t.Fatalf("StoreAnalytics failed: %v", err)
	}
	if analytics.TotalOrders != 10 || analytics.TotalProducts != 14 || analytics.ActiveCoupons != 2 || analytics.AvgStoreRating != 4.8 {
		t.Fatalf("unexpected analytics aggregation: %+v", analytics)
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
