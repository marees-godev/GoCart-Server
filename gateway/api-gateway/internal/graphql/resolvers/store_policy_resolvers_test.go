package resolvers

import (
	"context"
	"testing"

	"github.com/google/uuid"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type stubPolicyStoreClient struct {
	storepb.StoreServiceClient
	stores          map[string]*storepb.Store
	policies        map[string]*storepb.StorePolicy
	defaultPolicies map[string]*storepb.StorePolicy
}

func (s *stubPolicyStoreClient) GetStore(_ context.Context, in *storepb.GetStoreRequest, _ ...grpc.CallOption) (*storepb.GetStoreResponse, error) {
	st, ok := s.stores[in.Id]
	if !ok {
		return nil, status.Error(codes.NotFound, "store not found")
	}
	return &storepb.GetStoreResponse{Store: st}, nil
}

func (s *stubPolicyStoreClient) CreateStorePolicy(_ context.Context, in *storepb.CreateStorePolicyRequest, _ ...grpc.CallOption) (*storepb.StorePolicyResponse, error) {
	id := uuid.NewString()
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}
	p := &storepb.StorePolicy{
		Id:         id,
		StoreId:    in.StoreId,
		PolicyType: in.PolicyType,
		Content:    in.Content,
		IsDefault:  false,
		IsActive:   isActive,
		CreatedAt:  "2026-12-23T00:00:00Z",
		UpdatedAt:  "2026-12-23T00:00:00Z",
	}
	s.policies[id] = p
	return &storepb.StorePolicyResponse{Policy: p}, nil
}

func (s *stubPolicyStoreClient) UpdateStorePolicy(_ context.Context, in *storepb.UpdateStorePolicyRequest, _ ...grpc.CallOption) (*storepb.StorePolicyResponse, error) {
	p, ok := s.policies[in.Id]
	if !ok {
		return nil, status.Error(codes.NotFound, "store policy not found")
	}
	if in.PolicyType != nil {
		p.PolicyType = *in.PolicyType
	}
	if in.Content != nil {
		p.Content = *in.Content
	}
	return &storepb.StorePolicyResponse{Policy: p}, nil
}

func (s *stubPolicyStoreClient) DeleteStorePolicy(_ context.Context, in *storepb.DeleteStorePolicyRequest, _ ...grpc.CallOption) (*storepb.DeleteStorePolicyResponse, error) {
	if _, ok := s.policies[in.Id]; !ok {
		return nil, status.Error(codes.NotFound, "store policy not found")
	}
	delete(s.policies, in.Id)
	return &storepb.DeleteStorePolicyResponse{Success: true, Message: "Store policy deleted successfully"}, nil
}

func (s *stubPolicyStoreClient) GetStorePolicy(_ context.Context, in *storepb.GetStorePolicyRequest, _ ...grpc.CallOption) (*storepb.StorePolicyResponse, error) {
	if p, ok := s.policies[in.Id]; ok {
		return &storepb.StorePolicyResponse{Policy: p}, nil
	}
	if dp, ok := s.defaultPolicies[in.Id]; ok {
		cp := proto.Clone(dp).(*storepb.StorePolicy)
		cp.StoreId = in.StoreId
		cp.IsDefault = true
		return &storepb.StorePolicyResponse{Policy: cp}, nil
	}
	return nil, status.Error(codes.NotFound, "store policy not found")
}

func (s *stubPolicyStoreClient) ListStorePolicies(_ context.Context, in *storepb.ListStorePoliciesRequest, _ ...grpc.CallOption) (*storepb.ListStorePoliciesResponse, error) {
	var list []*storepb.StorePolicy
	for _, p := range s.policies {
		if p.StoreId == in.StoreId {
			list = append(list, p)
		}
	}
	if len(list) == 0 {
		for _, dp := range s.defaultPolicies {
			cp := proto.Clone(dp).(*storepb.StorePolicy)
			cp.StoreId = in.StoreId
			cp.IsDefault = true
			list = append(list, cp)
		}
	}
	return &storepb.ListStorePoliciesResponse{Policies: list, Total: int32(len(list))}, nil
}

func (s *stubPolicyStoreClient) GetPublicStorePolicies(ctx context.Context, in *storepb.GetPublicStorePoliciesRequest, _ ...grpc.CallOption) (*storepb.ListStorePoliciesResponse, error) {
	return s.ListStorePolicies(ctx, &storepb.ListStorePoliciesRequest{StoreId: in.StoreId})
}

func (s *stubPolicyStoreClient) GetPublicStorePolicyByType(_ context.Context, in *storepb.GetPublicStorePolicyByTypeRequest, _ ...grpc.CallOption) (*storepb.StorePolicyResponse, error) {
	for _, p := range s.policies {
		if p.StoreId == in.StoreId && p.PolicyType == in.PolicyType && p.IsActive {
			return &storepb.StorePolicyResponse{Policy: p}, nil
		}
	}
	for _, dp := range s.defaultPolicies {
		if dp.PolicyType == in.PolicyType && dp.IsActive {
			cp := proto.Clone(dp).(*storepb.StorePolicy)
			cp.StoreId = in.StoreId
			cp.IsDefault = true
			return &storepb.StorePolicyResponse{Policy: cp}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "store policy not found")
}

func (s *stubPolicyStoreClient) CreateDefaultPolicy(_ context.Context, in *storepb.CreateDefaultPolicyRequest, _ ...grpc.CallOption) (*storepb.StorePolicyResponse, error) {
	id := uuid.NewString()
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}
	p := &storepb.StorePolicy{
		Id:         id,
		PolicyType: in.PolicyType,
		Content:    in.Content,
		IsDefault:  true,
		IsActive:   isActive,
		CreatedAt:  "2026-12-23T00:00:00Z",
		UpdatedAt:  "2026-12-23T00:00:00Z",
	}
	s.defaultPolicies[id] = p
	return &storepb.StorePolicyResponse{Policy: p}, nil
}

func (s *stubPolicyStoreClient) UpdateDefaultPolicy(_ context.Context, in *storepb.UpdateDefaultPolicyRequest, _ ...grpc.CallOption) (*storepb.StorePolicyResponse, error) {
	p, ok := s.defaultPolicies[in.Id]
	if !ok {
		return nil, status.Error(codes.NotFound, "default policy not found")
	}
	if in.PolicyType != nil {
		p.PolicyType = *in.PolicyType
	}
	if in.Content != nil {
		p.Content = *in.Content
	}
	return &storepb.StorePolicyResponse{Policy: p}, nil
}

func (s *stubPolicyStoreClient) DeleteDefaultPolicy(_ context.Context, in *storepb.DeleteDefaultPolicyRequest, _ ...grpc.CallOption) (*storepb.DeleteStorePolicyResponse, error) {
	if _, ok := s.defaultPolicies[in.Id]; !ok {
		return nil, status.Error(codes.NotFound, "default policy not found")
	}
	delete(s.defaultPolicies, in.Id)
	return &storepb.DeleteStorePolicyResponse{Success: true, Message: "Default policy deleted successfully"}, nil
}

func (s *stubPolicyStoreClient) ListDefaultPolicies(_ context.Context, _ *storepb.ListDefaultPoliciesRequest, _ ...grpc.CallOption) (*storepb.ListStorePoliciesResponse, error) {
	var list []*storepb.StorePolicy
	for _, p := range s.defaultPolicies {
		list = append(list, p)
	}
	return &storepb.ListStorePoliciesResponse{Policies: list, Total: int32(len(list))}, nil
}

func TestStorePolicyResolvers_CRUDAndOwnership(t *testing.T) {
	storeID := uuid.NewString()
	client := &stubPolicyStoreClient{
		stores: map[string]*storepb.Store{
			storeID: {Id: storeID, MerchantId: "merchant-owner"},
		},
		policies:        make(map[string]*storepb.StorePolicy),
		defaultPolicies: make(map[string]*storepb.StorePolicy),
	}

	resolver := &Resolver{
		Clients: &gatewayGRPC.Clients{
			StoreClient: client,
		},
	}
	mut := &mutationResolver{resolver}
	qry := &queryResolver{resolver}

	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "merchant-owner", Role: auth.RoleMerchant})
	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "merchant-other", Role: auth.RoleMerchant})
	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "admin-1", Role: auth.RoleAdmin})
	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "cust-1", Role: auth.RoleCustomer})

	// Admin creates a default policy; non-admin rejected
	if _, err := mut.CreateDefaultPolicy(ownerCtx, model.CreateDefaultPolicyInput{
		PolicyType: model.StorePolicyTypeReturnPolicy,
		Content:    "Merchant cannot create default",
	}); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Fatalf("expected FORBIDDEN for non-admin CreateDefaultPolicy, got %v", err)
	}
	defPolicy, err := mut.CreateDefaultPolicy(adminCtx, model.CreateDefaultPolicyInput{
		PolicyType: model.StorePolicyTypeReturnPolicy,
		Content:    "Default 7-day return",
	})
	if err != nil || !defPolicy.IsDefault {
		t.Fatalf("CreateDefaultPolicy failed: policy=%+v err=%v", defPolicy, err)
	}

	// Store has no store-specific policies -> guest and customer see default policy fallback via publicStorePolicies and publicStorePolicy
	guestCtx := context.Background()
	pubGuestList, err := qry.PublicStorePolicies(guestCtx, storeID)
	if err != nil || pubGuestList.Total != 1 || !pubGuestList.Policies[0].IsDefault {
		t.Fatalf("expected guest PublicStorePolicies fallback, got=%+v err=%v", pubGuestList, err)
	}
	pubCustByType, err := qry.PublicStorePolicy(customerCtx, storeID, model.StorePolicyTypeReturnPolicy)
	if err != nil || !pubCustByType.IsDefault || pubCustByType.StoreID != storeID {
		t.Fatalf("expected customer PublicStorePolicy fallback, got=%+v err=%v", pubCustByType, err)
	}

	// Store has no store-specific policies -> user sees default policy fallback
	fallbackList, err := qry.StorePolicies(customerCtx, storeID)
	if err != nil || fallbackList.Total != 1 || !fallbackList.Policies[0].IsDefault {
		t.Fatalf("expected fallback default policy for user, got=%+v err=%v", fallbackList, err)
	}
	storeViewFallback, err := qry.Store(customerCtx, storeID)
	if err != nil || len(storeViewFallback.Policies) != 1 || !storeViewFallback.Policies[0].IsDefault {
		t.Fatalf("expected Store.policies fallback default policy, got=%+v err=%v", storeViewFallback, err)
	}

	// Create store-specific policy
	created, err := mut.CreateStorePolicy(ownerCtx, model.CreateStorePolicyInput{
		StoreID:    storeID,
		PolicyType: model.StorePolicyTypeReturnPolicy,
		Content:    "30-day returns",
	})
	if err != nil {
		t.Fatalf("CreateStorePolicy failed: %v", err)
	}
	if created.StoreID != storeID || created.PolicyType != model.StorePolicyTypeReturnPolicy || created.IsDefault {
		t.Fatalf("unexpected created policy: %+v", created)
	}

	// Cross-merchant Create denied
	_, err = mut.CreateStorePolicy(otherCtx, model.CreateStorePolicyInput{
		StoreID:    storeID,
		PolicyType: model.StorePolicyTypeRefundPolicy,
		Content:    "Hacked",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Fatalf("expected FORBIDDEN for non-owner CreateStorePolicy, got %v", err)
	}

	// Unauthenticated Create denied
	_, err = mut.CreateStorePolicy(context.Background(), model.CreateStorePolicyInput{
		StoreID:    storeID,
		PolicyType: model.StorePolicyTypeRefundPolicy,
		Content:    "Anon",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeUnauthorized {
		t.Fatalf("expected UNAUTHORIZED for unauthenticated CreateStorePolicy, got %v", err)
	}

	// Get individual policy (readable by user)
	got, err := qry.StorePolicy(customerCtx, created.ID, &storeID)
	if err != nil || got.ID != created.ID || got.IsDefault {
		t.Fatalf("StorePolicy failed: got=%+v err=%v", got, err)
	}

	// List policies now returns store-specific policy instead of default fallback
	list, err := qry.StorePolicies(customerCtx, storeID)
	if err != nil || list.Total != 1 || len(list.Policies) != 1 || list.Policies[0].IsDefault {
		t.Fatalf("StorePolicies failed: list=%+v err=%v", list, err)
	}

	// Update policy
	newContent := "14-day returns"
	updated, err := mut.UpdateStorePolicy(ownerCtx, model.UpdateStorePolicyInput{
		ID:      created.ID,
		StoreID: &storeID,
		Content: &newContent,
	})
	if err != nil || updated.Content != newContent {
		t.Fatalf("UpdateStorePolicy failed: updated=%+v err=%v", updated, err)
	}
	if _, err := mut.UpdateStorePolicy(otherCtx, model.UpdateStorePolicyInput{
		ID:      created.ID,
		StoreID: &storeID,
		Content: &newContent,
	}); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Fatalf("expected FORBIDDEN for non-owner UpdateStorePolicy, got %v", err)
	}

	// Delete policy
	if _, err := mut.DeleteStorePolicy(otherCtx, created.ID, &storeID); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Fatalf("expected FORBIDDEN for non-owner DeleteStorePolicy, got %v", err)
	}
	delRes, err := mut.DeleteStorePolicy(ownerCtx, created.ID, &storeID)
	if err != nil || !delRes.Success {
		t.Fatalf("DeleteStorePolicy failed: res=%+v err=%v", delRes, err)
	}

	// Admin can list, update, delete default policies
	defList, err := qry.DefaultPolicies(adminCtx)
	if err != nil || defList.Total != 1 {
		t.Fatalf("DefaultPolicies failed: %+v err=%v", defList, err)
	}
	updDefContent := "Updated default return"
	updDef, err := mut.UpdateDefaultPolicy(adminCtx, model.UpdateDefaultPolicyInput{ID: defPolicy.ID, Content: &updDefContent})
	if err != nil || updDef.Content != updDefContent {
		t.Fatalf("UpdateDefaultPolicy failed: %+v err=%v", updDef, err)
	}
	if delDef, err := mut.DeleteDefaultPolicy(adminCtx, defPolicy.ID); err != nil || !delDef.Success {
		t.Fatalf("DeleteDefaultPolicy failed: %+v err=%v", delDef, err)
	}
}
