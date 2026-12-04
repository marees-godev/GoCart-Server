package service_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/service"
)

type mockCouponRepo struct {
	mu          sync.Mutex
	coupons     map[string]*model.Coupon
	getByCodeFn func(ctx context.Context, storeID, code string) (*model.Coupon, error)
}

func newMockCouponRepo() *mockCouponRepo {
	return &mockCouponRepo{coupons: make(map[string]*model.Coupon)}
}

func (m *mockCouponRepo) CreateCoupon(ctx context.Context, coupon *model.Coupon) error {
	for _, existing := range m.coupons {
		if existing.StoreID == coupon.StoreID && strings.EqualFold(existing.Code, coupon.Code) {
			return appErrors.Conflict("coupon code already exists for this store")
		}
	}
	cp := *coupon
	m.coupons[coupon.ID] = &cp
	return nil
}

func (m *mockCouponRepo) UpdateCoupon(ctx context.Context, coupon *model.Coupon) error {
	if _, ok := m.coupons[coupon.ID]; !ok {
		return appErrors.NotFound("coupon not found")
	}
	cp := *coupon
	m.coupons[coupon.ID] = &cp
	return nil
}

func (m *mockCouponRepo) DeleteCoupon(ctx context.Context, id, storeID string) error {
	c, ok := m.coupons[id]
	if !ok || c.StoreID != storeID {
		return appErrors.NotFound("coupon not found")
	}
	delete(m.coupons, id)
	return nil
}

func (m *mockCouponRepo) GetCouponByID(ctx context.Context, id string) (*model.Coupon, error) {
	c, ok := m.coupons[id]
	if !ok {
		return nil, appErrors.NotFound("coupon not found")
	}
	cp := *c
	return &cp, nil
}

func (m *mockCouponRepo) GetCouponByCode(ctx context.Context, storeID, code string) (*model.Coupon, error) {
	if m.getByCodeFn != nil {
		return m.getByCodeFn(ctx, storeID, code)
	}
	for _, c := range m.coupons {
		if c.StoreID == storeID && strings.EqualFold(c.Code, code) {
			cp := *c
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("coupon not found")
}

func (m *mockCouponRepo) ListCouponsByStoreID(ctx context.Context, storeID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res []*model.Coupon
	for _, c := range m.coupons {
		if c.StoreID == storeID && (!activeOnly || c.IsActive) {
			cp := *c
			res = append(res, &cp)
		}
	}
	return res, len(res), nil
}

func (m *mockCouponRepo) RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*model.Coupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for _, c := range m.coupons {
		if c.StoreID == storeID && strings.EqualFold(c.Code, code) {
			if !c.IsActive ||
				(c.StartsAt != nil && now.Before(*c.StartsAt)) ||
				(c.ExpiresAt != nil && now.After(*c.ExpiresAt)) ||
				(c.UsageLimit != nil && c.UsedCount >= *c.UsageLimit) ||
				orderAmount < c.MinOrderAmount {
				return nil, appErrors.NotFound("coupon cannot be redeemed")
			}
			c.UsedCount++
			c.UpdatedAt = now
			cp := *c
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("coupon cannot be redeemed")
}

type stubStoreRepoForCoupon struct {
	stores map[string]*model.Store
}

func (s *stubStoreRepoForCoupon) Create(ctx context.Context, store *model.Store) error { return nil }
func (s *stubStoreRepoForCoupon) GetByID(ctx context.Context, id string) (*model.Store, error) {
	st, ok := s.stores[id]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	return st, nil
}
func (s *stubStoreRepoForCoupon) GetByMerchantID(ctx context.Context, merchantID string) (*model.Store, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) GetBySlug(ctx context.Context, slug string) (*model.Store, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) List(ctx context.Context, merchantID string, limit, offset int) ([]*model.Store, int, error) {
	return nil, 0, nil
}
func (s *stubStoreRepoForCoupon) Update(ctx context.Context, store *model.Store) error { return nil }
func (s *stubStoreRepoForCoupon) UpdateStatus(ctx context.Context, id string, expectedStatus, newStatus string, rejectionReason *string, actorID ...string) (*model.Store, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) UpdateApprovalStatus(ctx context.Context, id string, newStatus string, rejectionReason *string, actorID ...string) (*model.Store, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) SubmitKYC(ctx context.Context, storeID string, kycStatus string, bankAccount *model.StoreBankAccount) (*model.Store, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) SetPublishStatus(ctx context.Context, storeID string, isPublished bool) (*model.Store, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) IsSlugAvailable(ctx context.Context, slug string, excludeID string) (bool, error) {
	return true, nil
}
func (s *stubStoreRepoForCoupon) CreateAppeal(ctx context.Context, appeal *model.StoreAppeal) error {
	return nil
}
func (s *stubStoreRepoForCoupon) GetPendingAppealByStoreID(ctx context.Context, storeID string) (*model.StoreAppeal, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) GetAppealByID(ctx context.Context, id string) (*model.StoreAppeal, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) ListAppealsByStoreID(ctx context.Context, storeID string) ([]*model.StoreAppeal, error) {
	return nil, nil
}
func (s *stubStoreRepoForCoupon) UpdateAppealStatus(ctx context.Context, id string, status string, adminComment *string) (*model.StoreAppeal, error) {
	return nil, nil
}

func TestCouponService_CRUD_Ownership_And_Validation(t *testing.T) {
	storeID := uuid.NewString()
	ownerMerchantID := uuid.NewString()
	otherMerchantID := uuid.NewString()

	storeRepo := &stubStoreRepoForCoupon{
		stores: map[string]*model.Store{
			storeID: {ID: storeID, MerchantID: ownerMerchantID},
		},
	}
	svc := service.NewCouponService(newMockCouponRepo(), storeRepo, nil)

	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: ownerMerchantID,
		Role:   auth.RoleMerchant,
	})
	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: otherMerchantID,
		Role:   auth.RoleMerchant,
	})

	maxDiscount := 50.0
	created, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:           storeID,
		MerchantID:        ownerMerchantID,
		Code:              "save20",
		Description:       "20% off",
		DiscountType:      "PERCENTAGE",
		DiscountValue:     20,
		MinOrderAmount:    100,
		MaxDiscountAmount: &maxDiscount,
		IsActive:          true,
	})
	if err != nil {
		t.Fatalf("CreateCoupon failed: %v", err)
	}
	if created.Code != "SAVE20" {
		t.Fatalf("expected uppercase SAVE20, got %s", created.Code)
	}

	// Non-owner cannot create/list/delete coupons for another store
	if _, _, err := svc.ListStoreCoupons(otherCtx, storeID, otherMerchantID, false, 10, 0); err == nil {
		t.Fatal("expected forbidden error when non-owner lists coupons")
	}
	if err := svc.DeleteCoupon(otherCtx, created.ID, storeID, otherMerchantID); err == nil {
		t.Fatal("expected forbidden error when non-owner deletes coupon")
	}

	// ValidateCoupon respects min order amount and max discount cap
	resBelowMin, err := svc.ValidateCoupon(context.Background(), storeID, "SAVE20", 80)
	if err != nil || resBelowMin.Valid {
		t.Fatalf("expected invalid coupon below minOrderAmount, got valid=%v err=%v", resBelowMin.Valid, err)
	}

	resCapped, err := svc.ValidateCoupon(context.Background(), storeID, "SAVE20", 500)
	if err != nil || !resCapped.Valid || resCapped.DiscountAmount != 50.0 {
		t.Fatalf("expected valid capped discount 50.0, got valid=%v discount=%.2f err=%v", resCapped.Valid, resCapped.DiscountAmount, err)
	}

	// Invalid percentage (>100) rejected
	if _, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerMerchantID,
		Code:          "BAD150",
		DiscountType:  "PERCENTAGE",
		DiscountValue: 150,
		IsActive:      true,
	}); err == nil {
		t.Fatal("expected error for percentage > 100")
	}

	// Update & Delete by owner
	newDesc := "Updated 20% off"
	future := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	updated, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:          created.ID,
		StoreID:     storeID,
		MerchantID:  ownerMerchantID,
		Description: &newDesc,
		ExpiresAt:   &future,
	})
	if err != nil || updated.Description != newDesc {
		t.Fatalf("UpdateCoupon failed: %v", err)
	}

	if err := svc.DeleteCoupon(ownerCtx, created.ID, storeID, ownerMerchantID); err != nil {
		t.Fatalf("DeleteCoupon failed: %v", err)
	}
}

func TestCouponService_RedeemCoupon_AtomicUsageLimit(t *testing.T) {
	storeID := uuid.NewString()
	merchantID := uuid.NewString()
	couponRepo := newMockCouponRepo()
	storeRepo := &stubStoreRepoForCoupon{
		stores: map[string]*model.Store{
			storeID: {ID: storeID, MerchantID: merchantID},
		},
	}
	svc := service.NewCouponService(couponRepo, storeRepo, nil)

	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: merchantID,
		Role:   auth.RoleMerchant,
	})
	limit := int32(3)
	created, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:        storeID,
		MerchantID:     merchantID,
		Code:           "LIMITED3",
		DiscountType:   "FIXED_AMOUNT",
		DiscountValue:  25,
		MinOrderAmount: 50,
		UsageLimit:     &limit,
		IsActive:       true,
	})
	if err != nil {
		t.Fatalf("CreateCoupon failed: %v", err)
	}

	const workers = 10
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, redeemErr := svc.RedeemCoupon(context.Background(), storeID, "LIMITED3", 100)
			results <- redeemErr
		}()
	}
	wg.Wait()
	close(results)

	successCount := 0
	failCount := 0
	for rErr := range results {
		if rErr == nil {
			successCount++
		} else {
			failCount++
		}
	}
	if successCount != 3 || failCount != 7 {
		t.Fatalf("expected 3 successes and 7 failures, got success=%d fail=%d", successCount, failCount)
	}

	fetched, err := svc.GetCoupon(ownerCtx, created.ID, storeID, merchantID)
	if err != nil {
		t.Fatalf("GetCoupon failed: %v", err)
	}
	if fetched.UsedCount != 3 {
		t.Fatalf("expected UsedCount=3, got %d", fetched.UsedCount)
	}

	valRes, err := svc.ValidateCoupon(context.Background(), storeID, "LIMITED3", 100)
	if err != nil || valRes.Valid {
		t.Fatalf("expected coupon to be invalid once limit reached, got valid=%v err=%v", valRes.Valid, err)
	}
}

func TestCouponService_ValidateCoupon_PropagatesDatabaseErrors(t *testing.T) {
	storeID := uuid.NewString()
	couponRepo := newMockCouponRepo()
	couponRepo.getByCodeFn = func(ctx context.Context, sID, code string) (*model.Coupon, error) {
		return nil, appErrors.Internal(nil, "database connection timeout")
	}
	svc := service.NewCouponService(couponRepo, &stubStoreRepoForCoupon{}, nil)

	res, err := svc.ValidateCoupon(context.Background(), storeID, "SAVE10", 100)
	if err == nil {
		t.Fatalf("expected database error to be propagated, got nil (res=%+v)", res)
	}
	if appErrors.IsNotFound(err) {
		t.Fatalf("expected internal error, not NotFound: %v", err)
	}

	// Verify NotFound still returns Valid: false without error
	couponRepo.getByCodeFn = func(ctx context.Context, sID, code string) (*model.Coupon, error) {
		return nil, appErrors.NotFound("coupon not found")
	}
	res, err = svc.ValidateCoupon(context.Background(), storeID, "MISSING", 100)
	if err != nil || res == nil || res.Valid || res.Message != "coupon not found" {
		t.Fatalf("expected invalid-coupon response for NotFound, got res=%+v err=%v", res, err)
	}
}
