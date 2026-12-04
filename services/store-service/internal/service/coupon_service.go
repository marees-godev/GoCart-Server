package service

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/repository"
)

type CouponService interface {
	CreateCoupon(ctx context.Context, req dto.CreateCouponRequest) (*model.Coupon, error)
	UpdateCoupon(ctx context.Context, req dto.UpdateCouponRequest) (*model.Coupon, error)
	DeleteCoupon(ctx context.Context, id, storeID, merchantID string) error
	GetCoupon(ctx context.Context, id, storeID, merchantID string) (*model.Coupon, error)
	ListStoreCoupons(ctx context.Context, storeID, merchantID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error)
	ValidateCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error)
	RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error)
}

type couponService struct {
	repo      repository.CouponRepository
	storeRepo repository.StoreRepository
	log       *slog.Logger
}

func NewCouponService(repo repository.CouponRepository, storeRepo repository.StoreRepository, log *slog.Logger) CouponService {
	if log == nil {
		log = slog.Default()
	}
	return &couponService{
		repo:      repo,
		storeRepo: storeRepo,
		log:       log,
	}
}

func (s *couponService) verifyStoreOwnership(ctx context.Context, storeID, merchantID string) error {
	if _, err := uuid.Parse(strings.TrimSpace(storeID)); err != nil {
		return appErrors.BadRequest("invalid store_id uuid format")
	}
	store, err := s.storeRepo.GetByID(ctx, strings.TrimSpace(storeID))
	if err != nil {
		return err
	}
	if store == nil {
		return appErrors.NotFound("store not found")
	}

	if user, ok := auth.UserFromContext(ctx); ok && user != nil && strings.EqualFold(user.Role, auth.RoleAdmin) {
		return nil
	}

	actorID := strings.TrimSpace(merchantID)
	if user, ok := auth.UserFromContext(ctx); ok && user != nil && user.UserID != "" {
		actorID = user.UserID
	}
	if actorID == "" || store.MerchantID != actorID {
		return appErrors.Forbidden("you do not own this store")
	}
	return nil
}

func parseOptionalTime(raw string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return nil, appErrors.BadRequest("invalid timestamp format: must be RFC3339")
	}
	utc := t.UTC()
	return &utc, nil
}

func validateCouponBusinessRules(c *model.Coupon) error {
	if strings.TrimSpace(c.Code) == "" {
		return appErrors.BadRequest("coupon code is required")
	}
	if len(strings.TrimSpace(c.Code)) > 50 {
		return appErrors.BadRequest("coupon code must be at most 50 characters")
	}
	if !c.DiscountType.IsValid() {
		return appErrors.BadRequest("discount_type must be PERCENTAGE or FIXED_AMOUNT")
	}
	if c.DiscountValue <= 0 {
		return appErrors.BadRequest("discount_value must be greater than 0")
	}
	if c.DiscountType == model.DiscountTypePercentage && c.DiscountValue > 100 {
		return appErrors.BadRequest("percentage discount_value cannot exceed 100")
	}
	if c.MinOrderAmount < 0 {
		return appErrors.BadRequest("min_order_amount cannot be negative")
	}
	if c.MaxDiscountAmount != nil && *c.MaxDiscountAmount < 0 {
		return appErrors.BadRequest("max_discount_amount cannot be negative")
	}
	if c.UsageLimit != nil && *c.UsageLimit <= 0 {
		return appErrors.BadRequest("usage_limit must be greater than 0")
	}
	if c.StartsAt != nil && c.ExpiresAt != nil && !c.ExpiresAt.After(*c.StartsAt) {
		return appErrors.BadRequest("expires_at must be after starts_at")
	}
	return nil
}

func (s *couponService) CreateCoupon(ctx context.Context, req dto.CreateCouponRequest) (*model.Coupon, error) {
	if err := s.verifyStoreOwnership(ctx, req.StoreID, req.MerchantID); err != nil {
		return nil, err
	}

	startsAt, err := parseOptionalTime(req.StartsAt)
	if err != nil {
		return nil, err
	}
	expiresAt, err := parseOptionalTime(req.ExpiresAt)
	if err != nil {
		return nil, err
	}

	var usageLimit *int
	if req.UsageLimit != nil {
		v := int(*req.UsageLimit)
		usageLimit = &v
	}

	now := time.Now().UTC()
	coupon := &model.Coupon{
		ID:                uuid.New().String(),
		StoreID:           strings.TrimSpace(req.StoreID),
		Code:              strings.ToUpper(strings.TrimSpace(req.Code)),
		Description:       strings.TrimSpace(req.Description),
		DiscountType:      model.DiscountType(strings.ToUpper(strings.TrimSpace(req.DiscountType))),
		DiscountValue:     req.DiscountValue,
		MinOrderAmount:    req.MinOrderAmount,
		MaxDiscountAmount: req.MaxDiscountAmount,
		UsageLimit:        usageLimit,
		UsedCount:         0,
		StartsAt:          startsAt,
		ExpiresAt:         expiresAt,
		IsActive:          req.IsActive,
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	if err := validateCouponBusinessRules(coupon); err != nil {
		return nil, err
	}
	if err := s.repo.CreateCoupon(ctx, coupon); err != nil {
		return nil, err
	}
	return coupon, nil
}

func (s *couponService) UpdateCoupon(ctx context.Context, req dto.UpdateCouponRequest) (*model.Coupon, error) {
	if _, err := uuid.Parse(strings.TrimSpace(req.ID)); err != nil {
		return nil, appErrors.BadRequest("invalid coupon id uuid format")
	}

	existing, err := s.repo.GetCouponByID(ctx, strings.TrimSpace(req.ID))
	if err != nil {
		return nil, err
	}
	if req.StoreID != "" && existing.StoreID != strings.TrimSpace(req.StoreID) {
		return nil, appErrors.NotFound("coupon not found")
	}
	if err := s.verifyStoreOwnership(ctx, existing.StoreID, req.MerchantID); err != nil {
		return nil, err
	}

	if req.Code != nil {
		existing.Code = strings.ToUpper(strings.TrimSpace(*req.Code))
	}
	if req.Description != nil {
		existing.Description = strings.TrimSpace(*req.Description)
	}
	if req.DiscountType != nil {
		existing.DiscountType = model.DiscountType(strings.ToUpper(strings.TrimSpace(*req.DiscountType)))
	}
	if req.DiscountValue != nil {
		existing.DiscountValue = *req.DiscountValue
	}
	if req.MinOrderAmount != nil {
		existing.MinOrderAmount = *req.MinOrderAmount
	}
	if req.MaxDiscountAmount != nil {
		existing.MaxDiscountAmount = req.MaxDiscountAmount
	}
	if req.UsageLimit != nil {
		v := int(*req.UsageLimit)
		existing.UsageLimit = &v
	}
	if req.StartsAt != nil {
		t, err := parseOptionalTime(*req.StartsAt)
		if err != nil {
			return nil, err
		}
		existing.StartsAt = t
	}
	if req.ExpiresAt != nil {
		t, err := parseOptionalTime(*req.ExpiresAt)
		if err != nil {
			return nil, err
		}
		existing.ExpiresAt = t
	}
	if req.IsActive != nil {
		existing.IsActive = *req.IsActive
	}
	existing.UpdatedAt = time.Now().UTC()

	if err := validateCouponBusinessRules(existing); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateCoupon(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *couponService) DeleteCoupon(ctx context.Context, id, storeID, merchantID string) error {
	if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
		return appErrors.BadRequest("invalid coupon id uuid format")
	}
	existing, err := s.repo.GetCouponByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if storeID != "" && existing.StoreID != strings.TrimSpace(storeID) {
		return appErrors.NotFound("coupon not found")
	}
	if err := s.verifyStoreOwnership(ctx, existing.StoreID, merchantID); err != nil {
		return err
	}
	return s.repo.DeleteCoupon(ctx, existing.ID, existing.StoreID)
}

func (s *couponService) GetCoupon(ctx context.Context, id, storeID, merchantID string) (*model.Coupon, error) {
	if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
		return nil, appErrors.BadRequest("invalid coupon id uuid format")
	}
	existing, err := s.repo.GetCouponByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if storeID != "" && existing.StoreID != strings.TrimSpace(storeID) {
		return nil, appErrors.NotFound("coupon not found")
	}
	if err := s.verifyStoreOwnership(ctx, existing.StoreID, merchantID); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *couponService) ListStoreCoupons(ctx context.Context, storeID, merchantID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
	if err := s.verifyStoreOwnership(ctx, storeID, merchantID); err != nil {
		return nil, 0, err
	}
	return s.repo.ListCouponsByStoreID(ctx, strings.TrimSpace(storeID), activeOnly, limit, offset)
}

func calculateCouponDiscount(coupon *model.Coupon, orderAmount float64) float64 {
	var discount float64
	switch coupon.DiscountType {
	case model.DiscountTypePercentage:
		discount = orderAmount * (coupon.DiscountValue / 100.0)
		if coupon.MaxDiscountAmount != nil && discount > *coupon.MaxDiscountAmount {
			discount = *coupon.MaxDiscountAmount
		}
	case model.DiscountTypeFixedAmount:
		discount = coupon.DiscountValue
	}
	if discount > orderAmount {
		discount = orderAmount
	}
	return math.Round(discount*100) / 100
}

func validateCouponEligibility(coupon *model.Coupon, orderAmount float64, now time.Time) string {
	if !coupon.IsActive {
		return "coupon is inactive"
	}
	if coupon.StartsAt != nil && now.Before(*coupon.StartsAt) {
		return "coupon is not yet active"
	}
	if coupon.ExpiresAt != nil && now.After(*coupon.ExpiresAt) {
		return "coupon has expired"
	}
	if coupon.UsageLimit != nil && coupon.UsedCount >= *coupon.UsageLimit {
		return "coupon usage limit reached"
	}
	if orderAmount < coupon.MinOrderAmount {
		return "order amount does not meet minimum requirement"
	}
	return ""
}

func (s *couponService) ValidateCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error) {
	if _, err := uuid.Parse(strings.TrimSpace(storeID)); err != nil {
		return nil, appErrors.BadRequest("invalid store_id uuid format")
	}
	if strings.TrimSpace(code) == "" {
		return nil, appErrors.BadRequest("coupon code is required")
	}
	if orderAmount < 0 {
		return nil, appErrors.BadRequest("order_amount cannot be negative")
	}

	coupon, err := s.repo.GetCouponByCode(ctx, strings.TrimSpace(storeID), strings.TrimSpace(code))
	if err != nil {
		if appErrors.IsNotFound(err) {
			return &dto.ValidateCouponResult{
				Valid:   false,
				Message: "coupon not found",
			}, nil
		}
		return nil, err
	}

	if reason := validateCouponEligibility(coupon, orderAmount, time.Now().UTC()); reason != "" {
		return &dto.ValidateCouponResult{Valid: false, Message: reason, Coupon: coupon}, nil
	}

	discount := calculateCouponDiscount(coupon, orderAmount)
	return &dto.ValidateCouponResult{
		Valid:          true,
		DiscountAmount: discount,
		Message:        "coupon is valid",
		Coupon:         coupon,
	}, nil
}

func (s *couponService) RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error) {
	cleanedStoreID := strings.TrimSpace(storeID)
	cleanedCode := strings.TrimSpace(code)
	if _, err := uuid.Parse(cleanedStoreID); err != nil {
		return nil, appErrors.BadRequest("invalid store_id uuid format")
	}
	if cleanedCode == "" {
		return nil, appErrors.BadRequest("coupon code is required")
	}
	if orderAmount < 0 {
		return nil, appErrors.BadRequest("order_amount cannot be negative")
	}

	coupon, err := s.repo.RedeemCoupon(ctx, cleanedStoreID, cleanedCode, orderAmount)
	if err != nil {
		if !appErrors.IsNotFound(err) {
			return nil, err
		}
		existing, lookupErr := s.repo.GetCouponByCode(ctx, cleanedStoreID, cleanedCode)
		if lookupErr != nil {
			if appErrors.IsNotFound(lookupErr) {
				return nil, appErrors.NotFound("coupon not found")
			}
			return nil, lookupErr
		}
		if reason := validateCouponEligibility(existing, orderAmount, time.Now().UTC()); reason != "" {
			return nil, appErrors.FailedPrecondition(reason)
		}
		return nil, err
	}

	return &dto.ValidateCouponResult{
		Valid:          true,
		DiscountAmount: calculateCouponDiscount(coupon, orderAmount),
		Message:        "coupon redeemed",
		Coupon:         coupon,
	}, nil
}
