package service_test

import (
	"context"
	"strings"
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
	coupons map[string]*model.Coupon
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
	for _, c := range m.coupons {
		if c.StoreID == storeID && strings.EqualFold(c.Code, code) {
			cp := *c
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("coupon not found")
}

func (m *mockCouponRepo) ListCouponsByStoreID(ctx context.Context, storeID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
	var res []*model.Coupon
	for _, c := range m.coupons {
		if c.StoreID == storeID && (!activeOnly || c.IsActive) {
			cp := *c
			res = append(res, &cp)
		}
	}
	return res, len(res), nil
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
