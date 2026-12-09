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
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.coupons {
		if existing.DeletedAt == nil && existing.StoreID == coupon.StoreID && strings.EqualFold(existing.Code, coupon.Code) {
			return appErrors.Conflict("coupon code already exists for this store")
		}
	}
	cp := *coupon
	m.coupons[coupon.ID] = &cp
	return nil
}

func (m *mockCouponRepo) UpdateCoupon(ctx context.Context, coupon *model.Coupon) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.coupons[coupon.ID]
	if !ok || existing.DeletedAt != nil {
		return appErrors.NotFound("coupon not found")
	}
	cp := *coupon
	m.coupons[coupon.ID] = &cp
	return nil
}

func (m *mockCouponRepo) DeleteCoupon(ctx context.Context, id, storeID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.coupons[id]
	if !ok || c.StoreID != storeID || c.DeletedAt != nil {
		return appErrors.NotFound("coupon not found")
	}
	now := time.Now().UTC()
	c.IsActive = false
	c.DeletedAt = &now
	c.UpdatedAt = now
	return nil
}

func (m *mockCouponRepo) SoftDeleteExpiredCoupons(ctx context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	var count int64
	for _, c := range m.coupons {
		if c.DeletedAt == nil && c.IsExpiredOnDate(now) {
			c.IsActive = false
			c.DeletedAt = &now
			c.UpdatedAt = now
			count++
		}
	}
	return count, nil
}

func (m *mockCouponRepo) GetCouponByID(ctx context.Context, id string) (*model.Coupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.coupons[id]
	if !ok || c.DeletedAt != nil {
		return nil, appErrors.NotFound("coupon not found")
	}
	cp := *c
	return &cp, nil
}

func (m *mockCouponRepo) GetCouponByCode(ctx context.Context, storeID, code string) (*model.Coupon, error) {
	if m.getByCodeFn != nil {
		return m.getByCodeFn(ctx, storeID, code)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.coupons {
		if c.DeletedAt == nil && c.StoreID == storeID && strings.EqualFold(c.Code, code) {
			cp := *c
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("coupon not found")
}

func (m *mockCouponRepo) ListCouponsByStoreID(ctx context.Context, storeID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	var res []*model.Coupon
	for _, c := range m.coupons {
		if c.DeletedAt == nil && c.StoreID == storeID && (!activeOnly || c.IsActive) {
			cp := *c
			res = append(res, &cp)
		}
	}
	total := len(res)
	if offset >= total {
		return []*model.Coupon{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return res[offset:end], total, nil
}

func (m *mockCouponRepo) RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*model.Coupon, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for _, c := range m.coupons {
		if c.DeletedAt == nil && c.StoreID == storeID && strings.EqualFold(c.Code, code) {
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
	futureExp := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	created, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:           storeID,
		MerchantID:        ownerMerchantID,
		Code:              "save20",
		Description:       "20% off",
		DiscountType:      "PERCENTAGE",
		DiscountValue:     20,
		MinOrderAmount:    100,
		MaxDiscountAmount: &maxDiscount,
		ExpiresAt:         futureExp,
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
		ExpiresAt:     futureExp,
		IsActive:      true,
	}); err == nil {
		t.Fatal("expected error for percentage > 100")
	}

	// Missing expires_at rejected on CreateCoupon and UpdateCoupon
	if _, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerMerchantID,
		Code:          "NOEXP",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 10,
		IsActive:      true,
	}); err == nil {
		t.Fatal("expected error when expires_at is missing on CreateCoupon")
	}
	emptyExp := ""
	if _, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:         created.ID,
		StoreID:    storeID,
		MerchantID: ownerMerchantID,
		ExpiresAt:  &emptyExp,
	}); err == nil {
		t.Fatal("expected error when expires_at is explicitly empty on UpdateCoupon")
	}

	// Past starts_at and expires_at rejected on CreateCoupon and UpdateCoupon
	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	if _, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerMerchantID,
		Code:          "PASTSTART",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 10,
		StartsAt:      yesterday,
		ExpiresAt:     futureExp,
		IsActive:      true,
	}); err == nil {
		t.Fatal("expected error when starts_at is in the past on CreateCoupon")
	}
	if _, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerMerchantID,
		Code:          "PASTEXP",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 10,
		ExpiresAt:     yesterday,
		IsActive:      true,
	}); err == nil {
		t.Fatal("expected error when expires_at is in the past on CreateCoupon")
	}
	if _, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:         created.ID,
		StoreID:    storeID,
		MerchantID: ownerMerchantID,
		StartsAt:   &yesterday,
		ExpiresAt:  &futureExp,
	}); err == nil {
		t.Fatal("expected error when starts_at is in the past on UpdateCoupon")
	}
	if _, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:         created.ID,
		StoreID:    storeID,
		MerchantID: ownerMerchantID,
		ExpiresAt:  &yesterday,
	}); err == nil {
		t.Fatal("expected error when expires_at is in the past on UpdateCoupon")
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
	futureExp := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	created, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:        storeID,
		MerchantID:     merchantID,
		Code:           "LIMITED3",
		DiscountType:   "FIXED_AMOUNT",
		DiscountValue:  25,
		MinOrderAmount: 50,
		UsageLimit:     &limit,
		ExpiresAt:      futureExp,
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

func TestCouponService_DeactivationValidityPeriodsAndPagination(t *testing.T) {
	storeID := uuid.NewString()
	ownerID := uuid.NewString()
	otherID := uuid.NewString()

	storeRepo := &stubStoreRepoForCoupon{
		stores: map[string]*model.Store{
			storeID: {ID: storeID, MerchantID: ownerID},
		},
	}
	svc := service.NewCouponService(newMockCouponRepo(), storeRepo, nil)
	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: ownerID, Role: auth.RoleMerchant})
	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: otherID, Role: auth.RoleMerchant})

	futureExp := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)

	// Create active and future coupons
	active, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerID,
		Code:          "ACTIVE10",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 10,
		ExpiresAt:     futureExp,
		IsActive:      true,
	})
	if err != nil {
		t.Fatalf("CreateCoupon ACTIVE10 failed: %v", err)
	}

	futureStart := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	if _, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerID,
		Code:          "FUTURE10",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 10,
		StartsAt:      futureStart,
		ExpiresAt:     futureExp,
		IsActive:      true,
	}); err != nil {
		t.Fatalf("CreateCoupon FUTURE10 failed: %v", err)
	}

	// Coupon whose expires_at date matches current date is automatically deactivated & soft-deleted
	couponRepo := newMockCouponRepo()
	svcWithSweep := service.NewCouponService(couponRepo, storeRepo, nil)
	todayExp := time.Now().UTC()
	todayID := uuid.NewString()
	_ = couponRepo.CreateCoupon(context.Background(), &model.Coupon{
		ID:            todayID,
		StoreID:       storeID,
		Code:          "TODAYEXP",
		DiscountType:  model.DiscountTypeFixedAmount,
		DiscountValue: 10,
		ExpiresAt:     &todayExp,
		IsActive:      true,
	})
	if listAfterSweep, totalAfterSweep, err := svcWithSweep.ListStoreCoupons(ownerCtx, storeID, ownerID, false, 10, 0); err != nil || totalAfterSweep != 0 || len(listAfterSweep) != 0 {
		t.Fatalf("expected TODAYEXP to be soft-deleted and excluded from listing, got total=%d len=%d err=%v", totalAfterSweep, len(listAfterSweep), err)
	}
	storedToday := couponRepo.coupons[todayID]
	if storedToday == nil || storedToday.IsActive || storedToday.DeletedAt == nil {
		t.Fatalf("expected TODAYEXP to be inactive and soft-deleted in repo, got %+v", storedToday)
	}

	// Validity period checks
	if res, err := svc.ValidateCoupon(context.Background(), storeID, "FUTURE10", 100); err != nil || res.Valid || res.Message != "coupon is not yet active" {
		t.Fatalf("expected not-yet-active validation failure, got res=%+v err=%v", res, err)
	}

	// Non-owner cannot GetCoupon or UpdateCoupon
	if _, err := svc.GetCoupon(otherCtx, active.ID, storeID, otherID); err == nil {
		t.Fatal("expected forbidden error when non-owner gets coupon")
	}
	inactive := false
	if _, err := svc.UpdateCoupon(otherCtx, dto.UpdateCouponRequest{ID: active.ID, StoreID: storeID, MerchantID: otherID, ExpiresAt: &futureExp, IsActive: &inactive}); err == nil {
		t.Fatal("expected forbidden error when non-owner updates coupon")
	}

	// Deactivate coupon via UpdateCoupon and verify ValidateCoupon rejects it
	deactivated, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:         active.ID,
		StoreID:    storeID,
		MerchantID: ownerID,
		ExpiresAt:  &futureExp,
		IsActive:   &inactive,
	})
	if err != nil || deactivated.IsActive {
		t.Fatalf("expected coupon deactivation to succeed, got isActive=%v err=%v", deactivated.IsActive, err)
	}
	if res, err := svc.ValidateCoupon(context.Background(), storeID, "ACTIVE10", 100); err != nil || res.Valid || res.Message != "coupon is inactive" {
		t.Fatalf("expected inactive validation failure, got res=%+v err=%v", res, err)
	}

	// ListStoreCoupons activeOnly & pagination
	activeList, activeTotal, err := svc.ListStoreCoupons(ownerCtx, storeID, ownerID, true, 10, 0)
	if err != nil || activeTotal != 1 || len(activeList) != 1 {
		t.Fatalf("expected 1 active coupon, got total=%d len=%d err=%v", activeTotal, len(activeList), err)
	}
	page1, allTotal, err := svc.ListStoreCoupons(ownerCtx, storeID, ownerID, false, 1, 0)
	if err != nil || allTotal != 2 || len(page1) != 1 {
		t.Fatalf("expected total=2 len=1 on page 1, got total=%d len=%d err=%v", allTotal, len(page1), err)
	}

	// Manual DeleteCoupon soft-deletes and excludes from GetCoupon & ListStoreCoupons
	if err := svc.DeleteCoupon(ownerCtx, active.ID, storeID, ownerID); err != nil {
		t.Fatalf("DeleteCoupon failed: %v", err)
	}
	if _, err := svc.GetCoupon(ownerCtx, active.ID, storeID, ownerID); err == nil {
		t.Fatal("expected NotFound for soft-deleted coupon")
	}
	if _, remainingTotal, err := svc.ListStoreCoupons(ownerCtx, storeID, ownerID, false, 10, 0); err != nil || remainingTotal != 1 {
		t.Fatalf("expected 1 remaining non-deleted coupon, got total=%d err=%v", remainingTotal, err)
	}
}

func TestCouponService_CalendarDateAndRolling24HourDuration(t *testing.T) {
	ownerID := uuid.NewString()
	storeID := uuid.NewString()
	storeRepo := &stubStoreRepoForCoupon{
		stores: map[string]*model.Store{
			storeID: {ID: storeID, MerchantID: ownerID},
		},
	}
	couponRepo := newMockCouponRepo()
	svc := service.NewCouponService(couponRepo, storeRepo, nil)
	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: ownerID, Role: auth.RoleMerchant})

	// 1. Calendar date for today only (e.g. "2026-12-09") expires at end of that day (23:59:59.999999999 UTC)
	todayDate := time.Now().UTC().Format("2006-01-02")
	calCoupon, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerID,
		Code:          "TODAYONLY",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 10,
		StartsAt:      todayDate,
		ExpiresAt:     todayDate,
		IsActive:      true,
	})
	if err != nil {
		t.Fatalf("CreateCoupon for today's calendar date failed: %v", err)
	}
	if !calCoupon.IsActive || calCoupon.DeletedAt != nil {
		t.Fatalf("expected TODAYONLY to remain active until end of day, got isActive=%v deletedAt=%v", calCoupon.IsActive, calCoupon.DeletedAt)
	}
	if calCoupon.ExpiresAt.Hour() != 23 || calCoupon.ExpiresAt.Minute() != 59 || calCoupon.ExpiresAt.Second() != 59 {
		t.Fatalf("expected calendar date expiry at end of day 23:59:59, got %v", calCoupon.ExpiresAt)
	}
	if res, err := svc.ValidateCoupon(context.Background(), storeID, "TODAYONLY", 100); err != nil || !res.Valid {
		t.Fatalf("expected TODAYONLY to be valid during today, got res=%+v err=%v", res, err)
	}

	// 2. Rolling 24-hour duration: startsAt.Add(24 * time.Hour)
	startsAt := time.Now().UTC().Truncate(time.Second)
	rollingExp := startsAt.Add(24 * time.Hour)
	rollingCoupon, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       storeID,
		MerchantID:    ownerID,
		Code:          "ROLLING24",
		DiscountType:  "PERCENTAGE",
		DiscountValue: 15,
		StartsAt:      startsAt.Format(time.RFC3339),
		ExpiresAt:     rollingExp.Format(time.RFC3339),
		IsActive:      true,
	})
	if err != nil {
		t.Fatalf("CreateCoupon for rolling 24h failed: %v", err)
	}
	if !rollingCoupon.ExpiresAt.Equal(rollingExp) {
		t.Fatalf("expected rolling expiry %v, got %v", rollingExp, rollingCoupon.ExpiresAt)
	}
	if rollingCoupon.IsExpiredOnDate(startsAt.Add(23 * time.Hour)) {
		t.Fatalf("expected rolling 24h coupon not to be expired at +23h")
	}
	if !rollingCoupon.IsExpiredOnDate(startsAt.Add(24*time.Hour + time.Second)) {
		t.Fatalf("expected rolling 24h coupon to be expired after +24h")
	}

	// 3. Store timezone handling (Asia/Kolkata = UTC+05:30): calendar date stored as UTC start/end of day in store timezone
	istStoreID := uuid.NewString()
	istLoc, _ := time.LoadLocation("Asia/Kolkata")
	storeRepo.stores[istStoreID] = &model.Store{ID: istStoreID, MerchantID: ownerID, Timezone: "Asia/Kolkata"}
	istDate := time.Now().In(istLoc).Format("2006-01-02")
	istCoupon, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       istStoreID,
		MerchantID:    ownerID,
		Code:          "ISTDAY",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 20,
		StartsAt:      istDate,
		ExpiresAt:     istDate,
		IsActive:      true,
	})
	if err != nil {
		t.Fatalf("CreateCoupon in Asia/Kolkata failed: %v", err)
	}
	if istCoupon.StartsAt.Location() != time.UTC || istCoupon.ExpiresAt.Location() != time.UTC {
		t.Fatalf("expected timestamps converted to UTC before storing, got starts=%v expires=%v", istCoupon.StartsAt.Location(), istCoupon.ExpiresAt.Location())
	}
	localStart := istCoupon.StartsAt.In(istLoc)
	localEnd := istCoupon.ExpiresAt.In(istLoc)
	if localStart.Hour() != 0 || localStart.Minute() != 0 || localEnd.Hour() != 23 || localEnd.Minute() != 59 || localEnd.Second() != 59 {
		t.Fatalf("expected 00:00:00..23:59:59 in Asia/Kolkata, got %v..%v", localStart, localEnd)
	}

	// UpdateCoupon maintains consistent store timezone handling
	nextISTDate := time.Now().In(istLoc).AddDate(0, 0, 1).Format("2006-01-02")
	updatedIST, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:         istCoupon.ID,
		StoreID:    istStoreID,
		MerchantID: ownerID,
		ExpiresAt:  &nextISTDate,
	})
	if err != nil {
		t.Fatalf("UpdateCoupon in Asia/Kolkata failed: %v", err)
	}
	if updatedIST.ExpiresAt.In(istLoc).Hour() != 23 || updatedIST.ExpiresAt.In(istLoc).Minute() != 59 {
		t.Fatalf("expected UpdateCoupon expiry at 23:59 in Asia/Kolkata, got %v", updatedIST.ExpiresAt.In(istLoc))
	}

	// Past expiration timestamp on today's date is rejected
	pastToday := time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339)
	if _, err := svc.CreateCoupon(ownerCtx, dto.CreateCouponRequest{
		StoreID:       istStoreID,
		MerchantID:    ownerID,
		Code:          "PASTTS",
		DiscountType:  "FIXED_AMOUNT",
		DiscountValue: 5,
		ExpiresAt:     pastToday,
		IsActive:      true,
	}); err == nil {
		t.Fatal("expected error for past expires_at timestamp")
	}

	// Partial update without ExpiresAt retains existing expiry
	newDiscount := 35.0
	newUsageLimit := int32(50)
	partialUpdated, err := svc.UpdateCoupon(ownerCtx, dto.UpdateCouponRequest{
		ID:            istCoupon.ID,
		StoreID:       istStoreID,
		MerchantID:    ownerID,
		DiscountValue: &newDiscount,
		UsageLimit:    &newUsageLimit,
	})
	if err != nil {
		t.Fatalf("partial UpdateCoupon without ExpiresAt failed: %v", err)
	}
	if partialUpdated.DiscountValue != 35.0 || partialUpdated.UsageLimit == nil || *partialUpdated.UsageLimit != 50 {
		t.Fatalf("expected updated discount=35 and usageLimit=50, got discount=%v usageLimit=%v", partialUpdated.DiscountValue, partialUpdated.UsageLimit)
	}
	if !partialUpdated.ExpiresAt.Equal(*updatedIST.ExpiresAt) {
		t.Fatalf("expected retained ExpiresAt %v, got %v", updatedIST.ExpiresAt, partialUpdated.ExpiresAt)
	}
}
