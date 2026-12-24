package service_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/service"
)

type mockPolicyRepo struct {
	mu              sync.Mutex
	policies        map[string]*model.StorePolicy
	defaultPolicies map[string]*model.StorePolicy
}

func newMockPolicyRepo() *mockPolicyRepo {
	return &mockPolicyRepo{
		policies:        make(map[string]*model.StorePolicy),
		defaultPolicies: make(map[string]*model.StorePolicy),
	}
}

func (m *mockPolicyRepo) CreatePolicy(_ context.Context, policy *model.StorePolicy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.policies {
		if existing.StoreID == policy.StoreID && existing.PolicyType == policy.PolicyType {
			return appErrors.Conflict("policy of this type already exists for this store")
		}
	}
	cp := *policy
	m.policies[policy.ID] = &cp
	return nil
}

func (m *mockPolicyRepo) UpdatePolicy(_ context.Context, policy *model.StorePolicy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.policies[policy.ID]
	if !ok || existing.StoreID != policy.StoreID {
		return appErrors.NotFound("store policy not found")
	}
	for id, other := range m.policies {
		if id != policy.ID && other.StoreID == policy.StoreID && other.PolicyType == policy.PolicyType {
			return appErrors.Conflict("policy of this type already exists for this store")
		}
	}
	cp := *policy
	m.policies[policy.ID] = &cp
	return nil
}

func (m *mockPolicyRepo) DeletePolicy(_ context.Context, id, storeID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.policies[id]
	if !ok || existing.StoreID != storeID {
		return appErrors.NotFound("store policy not found")
	}
	delete(m.policies, id)
	return nil
}

func (m *mockPolicyRepo) GetPolicyByID(_ context.Context, id string) (*model.StorePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.policies[id]
	if !ok {
		return nil, nil
	}
	cp := *p
	return &cp, nil
}

func (m *mockPolicyRepo) ListPoliciesByStoreID(_ context.Context, storeID string) ([]*model.StorePolicy, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var list []*model.StorePolicy
	for _, p := range m.policies {
		if p.StoreID == storeID {
			cp := *p
			list = append(list, &cp)
		}
	}
	return list, len(list), nil
}

func (m *mockPolicyRepo) CreateDefaultPolicy(_ context.Context, policy *model.StorePolicy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.defaultPolicies {
		if existing.PolicyType == policy.PolicyType {
			return appErrors.Conflict("default policy of this type already exists")
		}
	}
	cp := *policy
	cp.IsDefault = true
	m.defaultPolicies[policy.ID] = &cp
	return nil
}

func (m *mockPolicyRepo) UpdateDefaultPolicy(_ context.Context, policy *model.StorePolicy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.defaultPolicies[policy.ID]; !ok {
		return appErrors.NotFound("default policy not found")
	}
	for id, other := range m.defaultPolicies {
		if id != policy.ID && other.PolicyType == policy.PolicyType {
			return appErrors.Conflict("default policy of this type already exists")
		}
	}
	cp := *policy
	cp.IsDefault = true
	m.defaultPolicies[policy.ID] = &cp
	return nil
}

func (m *mockPolicyRepo) DeleteDefaultPolicy(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.defaultPolicies[id]; !ok {
		return appErrors.NotFound("default policy not found")
	}
	delete(m.defaultPolicies, id)
	return nil
}

func (m *mockPolicyRepo) GetPolicyByStoreAndType(_ context.Context, storeID string, policyType model.PolicyType) (*model.StorePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.policies {
		if p.StoreID == storeID && p.PolicyType == policyType {
			cp := *p
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *mockPolicyRepo) GetDefaultPolicyByID(_ context.Context, id string) (*model.StorePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.defaultPolicies[id]
	if !ok {
		return nil, nil
	}
	cp := *p
	cp.IsDefault = true
	return &cp, nil
}

func (m *mockPolicyRepo) GetDefaultPolicyByType(_ context.Context, policyType model.PolicyType) (*model.StorePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.defaultPolicies {
		if p.PolicyType == policyType {
			cp := *p
			cp.IsDefault = true
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *mockPolicyRepo) ListDefaultPolicies(_ context.Context) ([]*model.StorePolicy, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var list []*model.StorePolicy
	for _, p := range m.defaultPolicies {
		cp := *p
		cp.IsDefault = true
		list = append(list, &cp)
	}
	return list, len(list), nil
}

func setupPolicyTest(t *testing.T) (service.PolicyService, string, string, context.Context, context.Context) {
	t.Helper()
	storeRepo := &stubStoreRepoForCoupon{stores: make(map[string]*model.Store)}
	policyRepo := newMockPolicyRepo()

	storeA := uuid.NewString()
	storeB := uuid.NewString()
	merchantA := "merchant-a"
	merchantB := "merchant-b"

	storeRepo.stores[storeA] = &model.Store{ID: storeA, MerchantID: merchantA, Name: "Store A", IsPublished: true, ApprovalStatus: model.StoreStatusApproved}
	storeRepo.stores[storeB] = &model.Store{ID: storeB, MerchantID: merchantB, Name: "Store B", IsPublished: true, ApprovalStatus: model.StoreStatusApproved}

	svc := service.NewPolicyService(policyRepo, storeRepo, nil)
	ctxA := auth.WithUser(context.Background(), &auth.UserContext{UserID: merchantA, Role: auth.RoleMerchant})
	ctxB := auth.WithUser(context.Background(), &auth.UserContext{UserID: merchantB, Role: auth.RoleMerchant})

	return svc, storeA, storeB, ctxA, ctxB
}

func TestPolicyService_CRUDAllTypes(t *testing.T) {
	svc, storeA, _, ctxA, _ := setupPolicyTest(t)

	allTypes := []model.PolicyType{
		model.PolicyTypeReturn,
		model.PolicyTypeRefund,
		model.PolicyTypeCancellation,
		model.PolicyTypeShipping,
		model.PolicyTypePrivacy,
		model.PolicyTypeTermsAndConditions,
	}

	createdIDs := make(map[model.PolicyType]string)
	for _, pt := range allTypes {
		created, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
			StoreID:    storeA,
			MerchantID: "merchant-a",
			PolicyType: string(pt),
			Content:    "  Initial content for " + string(pt) + "  ",
		})
		if err != nil {
			t.Fatalf("failed to create policy %s: %v", pt, err)
		}
		if created.StoreID != storeA {
			t.Errorf("expected store_id %s, got %s", storeA, created.StoreID)
		}
		if created.PolicyType != pt {
			t.Errorf("expected policy_type %s, got %s", pt, created.PolicyType)
		}
		if created.Content != "Initial content for "+string(pt) {
			t.Errorf("expected trimmed content, got %q", created.Content)
		}
		createdIDs[pt] = created.ID
	}

	// List all policies for storeA
	list, total, err := svc.ListStorePolicies(ctxA, storeA, "merchant-a")
	if err != nil {
		t.Fatalf("ListStorePolicies failed: %v", err)
	}
	if total != len(allTypes) || len(list) != len(allTypes) {
		t.Fatalf("expected %d policies, got total=%d len=%d", len(allTypes), total, len(list))
	}

	// Retrieve individual policy
	retID := createdIDs[model.PolicyTypeReturn]
	got, err := svc.GetPolicy(ctxA, retID, storeA, "merchant-a")
	if err != nil {
		t.Fatalf("GetPolicy failed: %v", err)
	}
	if got.ID != retID || got.PolicyType != model.PolicyTypeReturn {
		t.Errorf("unexpected policy returned: %+v", got)
	}

	// Update policy content
	newContent := "Updated 30-day return policy."
	updated, err := svc.UpdatePolicy(ctxA, dto.UpdateStorePolicyRequest{
		ID:         retID,
		StoreID:    storeA,
		MerchantID: "merchant-a",
		Content:    &newContent,
	})
	if err != nil {
		t.Fatalf("UpdatePolicy failed: %v", err)
	}
	if updated.Content != newContent {
		t.Errorf("expected updated content %q, got %q", newContent, updated.Content)
	}

	// Delete policy
	if err := svc.DeletePolicy(ctxA, retID, storeA, "merchant-a"); err != nil {
		t.Fatalf("DeletePolicy failed: %v", err)
	}

	// Subsequent GetPolicy returns NotFound
	_, err = svc.GetPolicy(ctxA, retID, storeA, "merchant-a")
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Fatalf("expected NOT_FOUND after deletion, got %v", err)
	}
}

func TestPolicyService_ValidationAndConflicts(t *testing.T) {
	svc, storeA, _, ctxA, _ := setupPolicyTest(t)

	// Invalid policy type
	_, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: "WARRANTY_POLICY",
		Content:    "Some content",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeBadRequest {
		t.Errorf("expected BAD_REQUEST for invalid policy_type, got %v", err)
	}

	// Empty content
	_, err = svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "   ",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeBadRequest {
		t.Errorf("expected BAD_REQUEST for empty content, got %v", err)
	}

	// Too long content
	_, err = svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypeReturn),
		Content:    strings.Repeat("a", 50001),
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeBadRequest {
		t.Errorf("expected BAD_REQUEST for oversized content, got %v", err)
	}

	// Create valid policy, then duplicate policy type
	created, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "30-day return",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "Duplicate return policy",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeConflict {
		t.Errorf("expected CONFLICT for duplicate policy_type, got %v", err)
	}

	// Update with no fields
	_, err = svc.UpdatePolicy(ctxA, dto.UpdateStorePolicyRequest{
		ID:      created.ID,
		StoreID: storeA,
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeBadRequest {
		t.Errorf("expected BAD_REQUEST when no update fields provided, got %v", err)
	}

	// Non-existent policy
	missingID := uuid.NewString()
	if _, err := svc.GetPolicy(ctxA, missingID, storeA, ""); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Errorf("expected NOT_FOUND on GetPolicy, got %v", err)
	}
	newBody := "Updated"
	if _, err := svc.UpdatePolicy(ctxA, dto.UpdateStorePolicyRequest{ID: missingID, StoreID: storeA, Content: &newBody}); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Errorf("expected NOT_FOUND on UpdatePolicy, got %v", err)
	}
	if err := svc.DeletePolicy(ctxA, missingID, storeA, ""); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Errorf("expected NOT_FOUND on DeletePolicy, got %v", err)
	}
}

func TestPolicyService_OwnershipAuthorization(t *testing.T) {
	svc, storeA, storeB, ctxA, ctxB := setupPolicyTest(t)

	policyA, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypeShipping),
		Content:    "Ships within 2 business days.",
	})
	if err != nil {
		t.Fatalf("failed to create policyA: %v", err)
	}

	// Merchant B tries to create on Store A (even if req.MerchantID is spoofed as store A's owner)
	_, err = svc.CreatePolicy(ctxB, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		MerchantID: "merchant-a",
		PolicyType: string(model.PolicyTypePrivacy),
		Content:    "Hacked privacy",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN on cross-merchant CreatePolicy, got %v", err)
	}

	// Non-merchant role (CUSTOMER) tries to create on Store A
	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "merchant-a", Role: auth.RoleCustomer})
	_, err = svc.CreatePolicy(customerCtx, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypePrivacy),
		Content:    "Customer attempt",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN for non-merchant role CreatePolicy, got %v", err)
	}

	// Unauthenticated / missing merchantID tries to create on Store A
	_, err = svc.CreatePolicy(context.Background(), dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypePrivacy),
		Content:    "Anon attempt",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN for unauthenticated CreatePolicy, got %v", err)
	}

	// Merchant B tries to update policyA
	hacked := "Hacked content"
	_, err = svc.UpdatePolicy(ctxB, dto.UpdateStorePolicyRequest{
		ID:      policyA.ID,
		Content: &hacked,
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN on cross-merchant UpdatePolicy, got %v", err)
	}

	// Merchant B tries to delete policyA
	err = svc.DeletePolicy(ctxB, policyA.ID, "", "")
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN on cross-merchant DeletePolicy, got %v", err)
	}

	// Passing wrong storeID for policyA returns NotFound
	_, err = svc.GetPolicy(ctxA, policyA.ID, storeB, "")
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Errorf("expected NOT_FOUND when policy store_id mismatches, got %v", err)
	}
}

func TestPolicyService_DefaultPolicyFallback(t *testing.T) {
	svc, storeA, storeB, ctxA, _ := setupPolicyTest(t)
	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: uuid.NewString(), Role: auth.RoleAdmin})
	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "customer-1", Role: auth.RoleCustomer})

	// Non-admin cannot create default policy
	_, err := svc.CreateDefaultPolicy(ctxA, dto.CreateDefaultPolicyRequest{
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "Merchant trying to create default",
	})
	if err == nil || appErrors.AsAppError(err).Code != appErrors.CodeForbidden {
		t.Fatalf("expected FORBIDDEN for non-admin CreateDefaultPolicy, got %v", err)
	}

	// Admin creates default policies for RETURN_POLICY and SHIPPING_POLICY
	defReturn, err := svc.CreateDefaultPolicy(adminCtx, dto.CreateDefaultPolicyRequest{
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "Platform default 7-day return policy.",
	})
	if err != nil {
		t.Fatalf("CreateDefaultPolicy failed: %v", err)
	}
	if !defReturn.IsDefault {
		t.Errorf("expected IsDefault=true on created default policy")
	}
	defShipping, err := svc.CreateDefaultPolicy(adminCtx, dto.CreateDefaultPolicyRequest{
		PolicyType: string(model.PolicyTypeShipping),
		Content:    "Platform default shipping policy.",
	})
	if err != nil {
		t.Fatalf("CreateDefaultPolicy failed: %v", err)
	}

	// StoreA has no store-specific policies -> user sees all admin default policies
	listA, totalA, err := svc.ListStorePolicies(customerCtx, storeA, "")
	if err != nil {
		t.Fatalf("ListStorePolicies fallback failed: %v", err)
	}
	if totalA != 2 || len(listA) != 2 {
		t.Fatalf("expected 2 default fallback policies, got %d", totalA)
	}
	for _, p := range listA {
		if !p.IsDefault || p.StoreID != storeA {
			t.Errorf("unexpected fallback policy: %+v", p)
		}
	}

	// GetPolicy by default policy ID also resolves for user
	gotDef, err := svc.GetPolicy(customerCtx, defReturn.ID, storeA, "")
	if err != nil || !gotDef.IsDefault || gotDef.StoreID != storeA {
		t.Fatalf("expected default policy from GetPolicy, got=%+v err=%v", gotDef, err)
	}

	// Merchant A creates a store-specific SHIPPING_POLICY on StoreA -> StoreA merges custom SHIPPING_POLICY + default RETURN_POLICY
	storePolicy, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    storeA,
		PolicyType: string(model.PolicyTypeShipping),
		Content:    "Store A custom shipping policy.",
	})
	if err != nil {
		t.Fatalf("CreatePolicy failed: %v", err)
	}

	listAfter, totalAfter, err := svc.ListStorePolicies(customerCtx, storeA, "")
	if err != nil {
		t.Fatalf("ListStorePolicies failed: %v", err)
	}
	if totalAfter != 2 || len(listAfter) != 2 {
		t.Fatalf("expected 2 merged policies (1 custom + 1 default), got %d", totalAfter)
	}
	byType := make(map[model.PolicyType]*model.StorePolicy, len(listAfter))
	for _, p := range listAfter {
		byType[p.PolicyType] = p
	}
	if ship := byType[model.PolicyTypeShipping]; ship == nil || ship.IsDefault || ship.ID != storePolicy.ID {
		t.Errorf("expected custom SHIPPING_POLICY override, got %+v", ship)
	}
	if ret := byType[model.PolicyTypeReturn]; ret == nil || !ret.IsDefault || ret.ID != defReturn.ID || ret.StoreID != storeA {
		t.Errorf("expected default RETURN_POLICY fallback, got %+v", ret)
	}

	// StoreB still has no store-specific policies -> StoreB falls back to both default policies
	listB, totalB, err := svc.ListStorePolicies(customerCtx, storeB, "")
	if err != nil || totalB != 2 || len(listB) != 2 {
		t.Fatalf("expected StoreB fallback to 2 default policies, got total=%d len=%d err=%v", totalB, len(listB), err)
	}
	_ = defShipping

	// Admin updates and deletes default policy
	updatedContent := "Updated platform default return policy."
	updatedDef, err := svc.UpdateDefaultPolicy(adminCtx, dto.UpdateDefaultPolicyRequest{
		ID:      defReturn.ID,
		Content: &updatedContent,
	})
	if err != nil || updatedDef.Content != updatedContent {
		t.Fatalf("UpdateDefaultPolicy failed: updated=%+v err=%v", updatedDef, err)
	}
	if err := svc.DeleteDefaultPolicy(adminCtx, defReturn.ID, ""); err != nil {
		t.Fatalf("DeleteDefaultPolicy failed: %v", err)
	}
}

func TestPolicyService_PublicAccessAndIsolation(t *testing.T) {
	storeRepo := &stubStoreRepoForCoupon{stores: make(map[string]*model.Store)}
	policyRepo := newMockPolicyRepo()

	publishedStoreA := uuid.NewString()
	publishedStoreB := uuid.NewString()
	unpublishedStore := uuid.NewString()

	storeRepo.stores[publishedStoreA] = &model.Store{
		ID: publishedStoreA, MerchantID: "merchant-a", Name: "Published Store A",
		IsPublished: true, ApprovalStatus: model.StoreStatusApproved,
	}
	storeRepo.stores[publishedStoreB] = &model.Store{
		ID: publishedStoreB, MerchantID: "merchant-b", Name: "Published Store B",
		IsPublished: true, ApprovalStatus: model.StoreStatusApproved,
	}
	storeRepo.stores[unpublishedStore] = &model.Store{
		ID: unpublishedStore, MerchantID: "merchant-c", Name: "Draft Store C",
		IsPublished: false, ApprovalStatus: model.StoreStatusDraft,
	}

	svc := service.NewPolicyService(policyRepo, storeRepo, nil)
	ctxA := auth.WithUser(context.Background(), &auth.UserContext{UserID: "merchant-a", Role: auth.RoleMerchant})
	ctxB := auth.WithUser(context.Background(), &auth.UserContext{UserID: "merchant-b", Role: auth.RoleMerchant})
	ctxC := auth.WithUser(context.Background(), &auth.UserContext{UserID: "merchant-c", Role: auth.RoleMerchant})
	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: uuid.NewString(), Role: auth.RoleAdmin})
	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "customer-1", Role: auth.RoleCustomer})
	guestCtx := context.Background()

	// Admin creates an active default PRIVACY_POLICY and an active default CANCELLATION_POLICY
	_, err := svc.CreateDefaultPolicy(adminCtx, dto.CreateDefaultPolicyRequest{
		PolicyType: string(model.PolicyTypePrivacy),
		Content:    "Platform default privacy policy.",
	})
	if err != nil {
		t.Fatalf("CreateDefaultPolicy failed: %v", err)
	}
	defCancel, err := svc.CreateDefaultPolicy(adminCtx, dto.CreateDefaultPolicyRequest{
		PolicyType: string(model.PolicyTypeCancellation),
		Content:    "Platform default cancellation policy.",
	})
	if err != nil {
		t.Fatalf("CreateDefaultPolicy cancellation failed: %v", err)
	}
	inactiveFlag := false
	inactiveDefTerms, err := svc.CreateDefaultPolicy(adminCtx, dto.CreateDefaultPolicyRequest{
		PolicyType: string(model.PolicyTypeTermsAndConditions),
		Content:    "Inactive platform default terms.",
		IsActive:   &inactiveFlag,
	})
	if err != nil {
		t.Fatalf("CreateDefaultPolicy inactive terms failed: %v", err)
	}

	// Merchant A creates an active RETURN_POLICY and an inactive REFUND_POLICY
	activeA, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    publishedStoreA,
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "Store A 30-day return.",
	})
	if err != nil {
		t.Fatalf("CreatePolicy activeA failed: %v", err)
	}
	inactiveA, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    publishedStoreA,
		PolicyType: string(model.PolicyTypeRefund),
		Content:    "Store A internal draft refund policy.",
		IsActive:   &inactiveFlag,
	})
	if err != nil {
		t.Fatalf("CreatePolicy inactiveA failed: %v", err)
	}
	inactiveCancelA, err := svc.CreatePolicy(ctxA, dto.CreateStorePolicyRequest{
		StoreID:    publishedStoreA,
		PolicyType: string(model.PolicyTypeCancellation),
		Content:    "Store A internal draft cancellation policy.",
		IsActive:   &inactiveFlag,
	})
	if err != nil {
		t.Fatalf("CreatePolicy inactiveCancelA failed: %v", err)
	}

	// Merchant C creates an active policy on an unpublished store
	if _, err := svc.CreatePolicy(ctxC, dto.CreateStorePolicyRequest{
		StoreID:    unpublishedStore,
		PolicyType: string(model.PolicyTypeReturn),
		Content:    "Draft store return policy.",
	}); err != nil {
		t.Fatalf("CreatePolicy unpublishedStore failed: %v", err)
	}

	// 1. Guest and Customer can retrieve active public policies for publishedStoreA (active custom + active default; inactive excluded)
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"guest", guestCtx},
		{"customer", customerCtx},
	} {
		list, total, err := svc.GetPublicStorePolicies(tc.ctx, publishedStoreA)
		if err != nil {
			t.Fatalf("%s GetPublicStorePolicies failed: %v", tc.name, err)
		}
		if total != 3 || len(list) != 3 {
			t.Fatalf("%s expected 3 public policies (1 active custom + 2 active defaults), got %d", tc.name, total)
		}
		for _, p := range list {
			if !p.IsActive || p.ID == inactiveA.ID || p.ID == inactiveCancelA.ID || p.ID == inactiveDefTerms.ID {
				t.Errorf("%s leaked inactive policy: %+v", tc.name, p)
			}
			if p.StoreID != publishedStoreA {
				t.Errorf("%s store isolation mismatch: got %s", tc.name, p.StoreID)
			}
		}

		// Inactive default TERMS_AND_CONDITIONS is excluded by type and by ID
		if _, err := svc.GetPublicStorePolicyByType(tc.ctx, publishedStoreA, string(model.PolicyTypeTermsAndConditions)); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
			t.Fatalf("%s expected NOT_FOUND for inactive default policy type, got %v", tc.name, err)
		}
		if _, err := svc.GetPolicy(tc.ctx, inactiveDefTerms.ID, publishedStoreA, ""); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
			t.Fatalf("%s expected NOT_FOUND for inactive default policy by ID, got %v", tc.name, err)
		}

		// Inactive custom CANCELLATION_POLICY falls back to active default CANCELLATION_POLICY
		byTypeCancel, err := svc.GetPublicStorePolicyByType(tc.ctx, publishedStoreA, string(model.PolicyTypeCancellation))
		if err != nil || !byTypeCancel.IsDefault || byTypeCancel.ID != defCancel.ID || byTypeCancel.StoreID != publishedStoreA {
			t.Fatalf("%s expected fallback to active default CANCELLATION_POLICY, got=%+v err=%v", tc.name, byTypeCancel, err)
		}

		// Retrieve by type: active custom RETURN_POLICY
		byTypeRet, err := svc.GetPublicStorePolicyByType(tc.ctx, publishedStoreA, string(model.PolicyTypeReturn))
		if err != nil || byTypeRet.ID != activeA.ID || byTypeRet.IsDefault {
			t.Fatalf("%s GetPublicStorePolicyByType(RETURN_POLICY) failed: got=%+v err=%v", tc.name, byTypeRet, err)
		}

		// Retrieve by type: active default PRIVACY_POLICY
		byTypePriv, err := svc.GetPublicStorePolicyByType(tc.ctx, publishedStoreA, string(model.PolicyTypePrivacy))
		if err != nil || !byTypePriv.IsDefault || byTypePriv.StoreID != publishedStoreA {
			t.Fatalf("%s GetPublicStorePolicyByType(PRIVACY_POLICY) failed: got=%+v err=%v", tc.name, byTypePriv, err)
		}

		// Retrieve by type: inactive REFUND_POLICY -> NotFound
		if _, err := svc.GetPublicStorePolicyByType(tc.ctx, publishedStoreA, string(model.PolicyTypeRefund)); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
			t.Fatalf("%s expected NOT_FOUND for inactive policy type, got %v", tc.name, err)
		}

		// Retrieve by type: unconfigured SHIPPING_POLICY -> NotFound
		if _, err := svc.GetPublicStorePolicyByType(tc.ctx, publishedStoreA, string(model.PolicyTypeShipping)); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
			t.Fatalf("%s expected NOT_FOUND for unavailable policy type, got %v", tc.name, err)
		}
	}

	// 2. Unpublished store policies are NOT publicly accessible
	if _, _, err := svc.GetPublicStorePolicies(guestCtx, unpublishedStore); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Fatalf("expected NOT_FOUND for unpublished store policies, got %v", err)
	}
	if _, err := svc.GetPublicStorePolicyByType(customerCtx, unpublishedStore, string(model.PolicyTypeReturn)); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Fatalf("expected NOT_FOUND for unpublished store policy by type, got %v", err)
	}

	// 3. Store-level isolation: Store B does not see Store A's RETURN_POLICY; Merchant B cannot read Merchant A's inactive policy via GetPolicy
	if _, err := svc.GetPublicStorePolicyByType(guestCtx, publishedStoreB, string(model.PolicyTypeReturn)); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Fatalf("expected NOT_FOUND for Store B when only Store A has RETURN_POLICY, got %v", err)
	}
	if _, err := svc.GetPolicy(ctxB, inactiveA.ID, publishedStoreA, ""); err == nil || appErrors.AsAppError(err).Code != appErrors.CodeNotFound {
		t.Fatalf("expected NOT_FOUND when Merchant B reads Merchant A's inactive policy, got %v", err)
	}

	// 4. Owning merchant (Merchant A) CAN still view their own inactive policies, while inactive defaults remain excluded
	ownInactive, err := svc.GetPolicy(ctxA, inactiveA.ID, publishedStoreA, "")
	if err != nil || ownInactive.ID != inactiveA.ID || ownInactive.IsActive {
		t.Fatalf("expected owner Merchant A to retrieve own inactive policy, got=%+v err=%v", ownInactive, err)
	}
	ownerList, ownerTotal, err := svc.ListStorePolicies(ctxA, publishedStoreA, "")
	if err != nil || ownerTotal != 4 {
		t.Fatalf("expected owner to see 4 policies (1 active custom, 2 inactive custom, 1 active default), got total=%d err=%v", ownerTotal, err)
	}
	for _, p := range ownerList {
		if p.ID == inactiveDefTerms.ID {
			t.Errorf("owner ListStorePolicies leaked inactive default policy: %+v", p)
		}
	}
}
