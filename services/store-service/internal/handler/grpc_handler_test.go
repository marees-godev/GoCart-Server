package handler_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/client/gstin"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockStoreRepo struct {
	stores  map[string]*model.Store
	slugs   map[string]string
	appeals map[string]*model.StoreAppeal
}

func newMockRepo() *mockStoreRepo {
	return &mockStoreRepo{
		stores:  make(map[string]*model.Store),
		slugs:   make(map[string]string),
		appeals: make(map[string]*model.StoreAppeal),
	}
}

func (m *mockStoreRepo) CreateAppeal(ctx context.Context, appeal *model.StoreAppeal) error {
	if appeal.ID == "" {
		appeal.ID = "appeal-" + appeal.StoreID
	}
	m.appeals[appeal.ID] = appeal
	return nil
}

func (m *mockStoreRepo) GetPendingAppealByStoreID(ctx context.Context, storeID string) (*model.StoreAppeal, error) {
	for _, a := range m.appeals {
		if a.StoreID == storeID && a.Status == model.AppealStatusPending {
			cp := *a
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *mockStoreRepo) GetAppealByID(ctx context.Context, id string) (*model.StoreAppeal, error) {
	a, ok := m.appeals[id]
	if !ok {
		return nil, appErrors.NotFound("appeal not found")
	}
	cp := *a
	return &cp, nil
}

func (m *mockStoreRepo) ListAppealsByStoreID(ctx context.Context, storeID string) ([]*model.StoreAppeal, error) {
	res := make([]*model.StoreAppeal, 0)
	for _, a := range m.appeals {
		if a.StoreID == storeID {
			cp := *a
			res = append(res, &cp)
		}
	}
	return res, nil
}

func (m *mockStoreRepo) UpdateAppealStatus(ctx context.Context, id string, status string, adminComment *string) (*model.StoreAppeal, error) {
	a, ok := m.appeals[id]
	if !ok {
		return nil, appErrors.NotFound("appeal not found")
	}
	a.Status = status
	a.AdminComment = adminComment
	m.appeals[id] = a
	cp := *a
	return &cp, nil
}

func (m *mockStoreRepo) Create(ctx context.Context, s *model.Store) error {
	if s.ID == "" {
		s.ID = "store-" + s.Slug
	}
	m.stores[s.ID] = s
	m.slugs[s.Slug] = s.ID
	return nil
}

func (m *mockStoreRepo) GetByID(ctx context.Context, id string) (*model.Store, error) {
	s, ok := m.stores[id]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	cp := *s
	return &cp, nil
}

func (m *mockStoreRepo) GetByMerchantID(ctx context.Context, merchantID string) (*model.Store, error) {
	for _, s := range m.stores {
		if s.MerchantID == merchantID {
			cp := *s
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("store not found")
}

func (m *mockStoreRepo) GetBySlug(ctx context.Context, slug string) (*model.Store, error) {
	id, ok := m.slugs[slug]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	cp := *m.stores[id]
	return &cp, nil
}

func (m *mockStoreRepo) List(ctx context.Context, merchantID string, limit, offset int) ([]*model.Store, int, error) {
	res := make([]*model.Store, 0)
	for _, s := range m.stores {
		if merchantID == "" || s.MerchantID == merchantID {
			cp := *s
			res = append(res, &cp)
		}
	}
	return res, len(res), nil
}

func (m *mockStoreRepo) Update(ctx context.Context, s *model.Store) error {
	existing, ok := m.stores[s.ID]
	if !ok {
		return appErrors.NotFound("store not found")
	}
	if existing.Slug != s.Slug {
		delete(m.slugs, existing.Slug)
		m.slugs[s.Slug] = s.ID
	}
	m.stores[s.ID] = s
	return nil
}

func (m *mockStoreRepo) IsSlugAvailable(ctx context.Context, slug string, excludeID string) (bool, error) {
	id, ok := m.slugs[slug]
	if !ok {
		return true, nil
	}
	if excludeID != "" && id == excludeID {
		return true, nil
	}
	return false, nil
}

func (m *mockStoreRepo) UpdateStatus(ctx context.Context, id string, expectedStatus, newStatus string, rejectionReason *string, actorID ...string) (*model.Store, error) {
	existing, ok := m.stores[id]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	if existing.ApprovalStatus != expectedStatus {
		return nil, appErrors.UnprocessableEntity("invalid state transition")
	}
	existing.ApprovalStatus = newStatus
	existing.RejectionReason = rejectionReason
	m.stores[id] = existing
	cp := *existing
	return &cp, nil
}

func (m *mockStoreRepo) UpdateApprovalStatus(ctx context.Context, id string, newStatus string, rejectionReason *string, actorID ...string) (*model.Store, error) {
	existing, ok := m.stores[id]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	existing.ApprovalStatus = newStatus
	existing.RejectionReason = rejectionReason
	if newStatus == model.StoreStatusSuspended || newStatus == model.StoreStatusClosed {
		existing.IsPublished = false
	}
	m.stores[id] = existing
	cp := *existing
	return &cp, nil
}

func (m *mockStoreRepo) SubmitKYC(ctx context.Context, storeID string, kycStatus string, bankAccount *model.StoreBankAccount) (*model.Store, error) {
	existing, ok := m.stores[storeID]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	existing.KYCStatus = kycStatus
	existing.BankAccount = bankAccount
	m.stores[storeID] = existing
	cp := *existing
	return &cp, nil
}

func (m *mockStoreRepo) SetPublishStatus(ctx context.Context, storeID string, isPublished bool) (*model.Store, error) {
	existing, ok := m.stores[storeID]
	if !ok {
		return nil, appErrors.NotFound("store not found")
	}
	existing.IsPublished = isPublished
	m.stores[storeID] = existing
	cp := *existing
	return &cp, nil
}

type mockGSTINClient struct{}

func (m *mockGSTINClient) VerifyGSTIN(ctx context.Context, gstinStr string) (*gstin.GSTINResponse, error) {
	return &gstin.GSTINResponse{
		Success: true,
		GSTIN:   gstinStr,
		Data: &gstin.GSTINData{
			GSTIN:       gstinStr,
			Status:      "Active",
			BlockStatus: "Unblocked",
		},
	}, nil
}

func TestGRPCHandler_CreateStore(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-10",
		Role:   auth.RoleMerchant,
	})

	req := &storepb.CreateStoreRequest{
		Name:        "Gadget Store",
		Description: "Latest smartphones and laptops",
		Address:     "100 Tech Blvd",
	}

	resp, err := h.CreateStore(ctx, req)
	if err != nil {
		t.Fatalf("expected CreateStore success, got %v", err)
	}
	if resp.Store == nil || resp.Store.Name != "Gadget Store" || resp.Store.MerchantId != "merchant-10" {
		t.Errorf("unexpected store in response: %+v", resp.Store)
	}
}

func TestGRPCHandler_GetStore_NotFound(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	req := &storepb.GetStoreRequest{
		Id: "non-existent",
	}

	_, err := h.GetStore(context.Background(), req)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.NotFound {
		t.Errorf("expected NOT_FOUND status, got %v", err)
	}
}

func TestGRPCHandler_UpdateStore_OwnershipDenied(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:         "store-55",
		MerchantID: "merchant-legit",
		Name:       "Legit Store",
		Slug:       "legit-store",
	})

	// Attacker calling gRPC
	attackerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-hacker",
	})

	newName := "Hijacked Store"
	req := &storepb.UpdateStoreRequest{
		Id:   "store-55",
		Name: &newName,
	}

	_, err := h.UpdateStore(attackerCtx, req)
	if err == nil {
		t.Fatal("expected PermissionDenied error, got nil")
	}

	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.PermissionDenied {
		t.Errorf("expected PERMISSION_DENIED status, got %v", err)
	}
}

func TestGRPCHandler_ListStores(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:         "s1",
		MerchantID: "m1",
		Name:       "Store 1",
		Slug:       "store-1",
	})

	resp, err := h.ListStores(context.Background(), &storepb.ListStoresRequest{
		MerchantId: "m1",
	})
	if err != nil {
		t.Fatalf("expected ListStores success, got %v", err)
	}
	if resp.Total != 1 || len(resp.Stores) != 1 {
		t.Errorf("expected 1 store, got total=%d", resp.Total)
	}
}

func TestGRPCHandler_SubmitStore(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		Name:           "Draft Store",
		Slug:           "draft-store",
		ApprovalStatus: model.StoreStatusDraft,
	})

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	resp, err := h.SubmitStore(ctx, &storepb.SubmitStoreRequest{
		StoreId: "store-1",
	})
	if err != nil {
		t.Fatalf("expected SubmitStore success, got %v", err)
	}
	if resp.Store == nil || resp.Store.ApprovalStatus != model.StoreStatusPendingApproval {
		t.Errorf("expected status %s, got %v", model.StoreStatusPendingApproval, resp.Store)
	}
}

func TestGRPCHandler_ApproveStore(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		Name:           "Pending Store",
		Slug:           "pending-store",
		ApprovalStatus: model.StoreStatusPendingApproval,
	})

	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "admin-1",
		Role:   auth.RoleAdmin,
	})

	resp, err := h.ApproveStore(adminCtx, &storepb.ApproveStoreRequest{
		StoreId: "store-1",
	})
	if err != nil {
		t.Fatalf("expected ApproveStore success, got %v", err)
	}
	if resp.Store == nil || resp.Store.ApprovalStatus != model.StoreStatusApproved {
		t.Errorf("expected status %s, got %v", model.StoreStatusApproved, resp.Store)
	}
}

func TestGRPCHandler_RejectStore(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		Name:           "Pending Store",
		Slug:           "pending-store",
		ApprovalStatus: model.StoreStatusPendingApproval,
	})

	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "admin-1",
		Role:   auth.RoleAdmin,
	})

	resp, err := h.RejectStore(adminCtx, &storepb.RejectStoreRequest{
		StoreId:         "store-1",
		RejectionReason: "Incomplete bank details",
	})
	if err != nil {
		t.Fatalf("expected RejectStore success, got %v", err)
	}
	if resp.Store == nil || resp.Store.ApprovalStatus != model.StoreStatusRejected {
		t.Errorf("expected status %s, got %v", model.StoreStatusRejected, resp.Store)
	}
	if resp.Store.RejectionReason != "Incomplete bank details" {
		t.Errorf("expected rejection reason to match, got %s", resp.Store.RejectionReason)
	}
}

func TestGRPCHandler_RejectStore_MissingReason(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		Name:           "Pending Store",
		Slug:           "pending-store",
		ApprovalStatus: model.StoreStatusPendingApproval,
	})

	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "admin-1",
		Role:   auth.RoleAdmin,
	})

	_, err := h.RejectStore(adminCtx, &storepb.RejectStoreRequest{
		StoreId:         "store-1",
		RejectionReason: "",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.InvalidArgument {
		t.Errorf("expected INVALID_ARGUMENT status, got %v", err)
	}
}

func TestGRPCHandler_ApproveStore_SelfApprovalDenied(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		Name:           "Pending Store",
		Slug:           "pending-store",
		ApprovalStatus: model.StoreStatusPendingApproval,
	})

	merchantAsAdminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleAdmin,
	})

	_, err := h.ApproveStore(merchantAsAdminCtx, &storepb.ApproveStoreRequest{
		StoreId: "store-1",
	})
	if err == nil {
		t.Fatal("expected error when merchant approves own store, got nil")
	}

	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.PermissionDenied {
		t.Errorf("expected PERMISSION_DENIED status, got %v", err)
	}
}

func TestGRPCHandler_SubmitKYC_And_Publishing(t *testing.T) {
	repo := newMockRepo()
	mockClient := &mockGSTINClient{}
	svc := service.NewStoreService(repo, mockClient)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		Name:           "Approved Store",
		Slug:           "approved-store",
		ApprovalStatus: model.StoreStatusApproved,
	})

	merchantCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "merchant-1",
		Role:   auth.RoleMerchant,
	})

	gstinVal := "33AAACC1206D1ZN"
	// 1. Submit KYC
	kycRes, err := h.SubmitKYC(merchantCtx, &storepb.SubmitKYCRequest{
		StoreId:           "store-1",
		BankName:          "Main Bank",
		AccountNumber:     "9876543210",
		AccountHolderName: "Owner Name",
		Gstin:             &gstinVal,
	})
	if err != nil {
		t.Fatalf("expected SubmitKYC success, got %v", err)
	}
	if kycRes.Store.KycStatus != model.KYCStatusPending {
		t.Errorf("expected KYC status PENDING, got %s", kycRes.Store.KycStatus)
	}

	// 2. Publish Store
	pubRes, err := h.PublishStore(merchantCtx, &storepb.PublishStoreRequest{
		StoreId: "store-1",
	})
	if err != nil {
		t.Fatalf("expected PublishStore success, got %v", err)
	}
	if !pubRes.Store.IsPublished {
		t.Error("expected IsPublished to be true")
	}

	// 3. Unpublish Store
	unpubRes, err := h.UnpublishStore(merchantCtx, &storepb.UnpublishStoreRequest{
		StoreId: "store-1",
	})
	if err != nil {
		t.Fatalf("expected UnpublishStore success, got %v", err)
	}
	if unpubRes.Store.IsPublished {
		t.Error("expected IsPublished to be false")
	}
}

func TestGRPCHandler_SuspendStore(t *testing.T) {
	repo := newMockRepo()
	svc := service.NewStoreService(repo)
	h := handler.NewStoreGRPCHandler(svc)

	_ = repo.Create(context.Background(), &model.Store{
		ID:             "store-1",
		MerchantID:     "merchant-1",
		ApprovalStatus: model.StoreStatusApproved,
		IsPublished:    true,
	})

	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "admin-1",
		Role:   auth.RoleAdmin,
	})

	susRes, err := h.SuspendStore(adminCtx, &storepb.SuspendStoreRequest{
		StoreId: "store-1",
		Reason:  "Fraudulent activity detected",
	})
	if err != nil {
		t.Fatalf("expected SuspendStore success, got %v", err)
	}

	if susRes.Store.ApprovalStatus != model.StoreStatusSuspended {
		t.Errorf("expected status %s, got %s", model.StoreStatusSuspended, susRes.Store.ApprovalStatus)
	}
	if susRes.Store.IsPublished {
		t.Error("expected IsPublished to be false after suspension")
	}
}

type stubCouponService struct {
	createFn   func(ctx context.Context, req dto.CreateCouponRequest) (*model.Coupon, error)
	updateFn   func(ctx context.Context, req dto.UpdateCouponRequest) (*model.Coupon, error)
	deleteFn   func(ctx context.Context, id, storeID, merchantID string) error
	getFn      func(ctx context.Context, id, storeID, merchantID string) (*model.Coupon, error)
	listFn     func(ctx context.Context, storeID, merchantID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error)
	validateFn func(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error)
	redeemFn   func(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error)
}

func (s *stubCouponService) CreateCoupon(ctx context.Context, req dto.CreateCouponRequest) (*model.Coupon, error) {
	return s.createFn(ctx, req)
}
func (s *stubCouponService) UpdateCoupon(ctx context.Context, req dto.UpdateCouponRequest) (*model.Coupon, error) {
	return s.updateFn(ctx, req)
}
func (s *stubCouponService) DeleteCoupon(ctx context.Context, id, storeID, merchantID string) error {
	return s.deleteFn(ctx, id, storeID, merchantID)
}
func (s *stubCouponService) GetCoupon(ctx context.Context, id, storeID, merchantID string) (*model.Coupon, error) {
	return s.getFn(ctx, id, storeID, merchantID)
}
func (s *stubCouponService) ListStoreCoupons(ctx context.Context, storeID, merchantID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
	return s.listFn(ctx, storeID, merchantID, activeOnly, limit, offset)
}
func (s *stubCouponService) ValidateCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error) {
	return s.validateFn(ctx, storeID, code, orderAmount)
}
func (s *stubCouponService) RedeemCoupon(ctx context.Context, storeID, code string, orderAmount float64) (*dto.ValidateCouponResult, error) {
	return s.redeemFn(ctx, storeID, code, orderAmount)
}
func (s *stubCouponService) ProcessExpiredCoupons(ctx context.Context) (int64, error) {
	return 0, nil
}

func TestGRPCHandler_CouponCRUDAndValidation(t *testing.T) {
	repo := newMockRepo()
	h := handler.NewStoreGRPCHandler(service.NewStoreService(repo))

	storeID := uuid.NewString()
	couponID := uuid.NewString()
	merchantID := "merchant-1"
	ctx := auth.WithUser(context.Background(), &auth.UserContext{UserID: merchantID, Role: auth.RoleMerchant})

	// Unconfigured coupon service returns Internal
	if _, err := h.CreateCoupon(ctx, &storepb.CreateCouponRequest{}); status.Code(err) != codes.Internal {
		t.Fatalf("expected Internal when couponService not set, got %v", status.Code(err))
	}

	sample := &model.Coupon{
		ID:            couponID,
		StoreID:       storeID,
		Code:          "SAVE15",
		DiscountType:  model.DiscountTypePercentage,
		DiscountValue: 15,
		IsActive:      true,
	}

	h.SetCouponService(&stubCouponService{
		createFn: func(ctx context.Context, req dto.CreateCouponRequest) (*model.Coupon, error) {
			return sample, nil
		},
		getFn: func(ctx context.Context, id, sID, mID string) (*model.Coupon, error) {
			if mID != merchantID {
				return nil, appErrors.Forbidden("you do not own this store")
			}
			return sample, nil
		},
		listFn: func(ctx context.Context, sID, mID string, activeOnly bool, limit, offset int) ([]*model.Coupon, int, error) {
			return []*model.Coupon{sample}, 1, nil
		},
		updateFn: func(ctx context.Context, req dto.UpdateCouponRequest) (*model.Coupon, error) {
			cp := *sample
			if req.IsActive != nil {
				cp.IsActive = *req.IsActive
			}
			return &cp, nil
		},
		deleteFn: func(ctx context.Context, id, sID, mID string) error {
			return nil
		},
		validateFn: func(ctx context.Context, sID, code string, orderAmount float64) (*dto.ValidateCouponResult, error) {
			return &dto.ValidateCouponResult{Valid: true, DiscountAmount: 15, Message: "coupon is valid", Coupon: sample}, nil
		},
	})

	created, err := h.CreateCoupon(ctx, &storepb.CreateCouponRequest{StoreId: storeID, Code: "SAVE15", DiscountType: "PERCENTAGE", DiscountValue: 15, IsActive: true})
	if err != nil || created.GetCoupon().GetCode() != "SAVE15" {
		t.Fatalf("CreateCoupon failed: resp=%+v err=%v", created, err)
	}

	got, err := h.GetCoupon(ctx, &storepb.GetCouponRequest{Id: couponID, StoreId: storeID})
	if err != nil || got.GetCoupon().GetId() != couponID {
		t.Fatalf("GetCoupon failed: resp=%+v err=%v", got, err)
	}

	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "other-merchant", Role: auth.RoleMerchant})
	if _, err := h.GetCoupon(otherCtx, &storepb.GetCouponRequest{Id: couponID, StoreId: storeID}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected PermissionDenied for non-owner GetCoupon, got %v", status.Code(err))
	}

	listResp, err := h.ListStoreCoupons(ctx, &storepb.ListStoreCouponsRequest{StoreId: storeID, ActiveOnly: true, Limit: 10, Offset: 0})
	if err != nil || listResp.GetTotal() != 1 || len(listResp.GetCoupons()) != 1 {
		t.Fatalf("ListStoreCoupons failed: resp=%+v err=%v", listResp, err)
	}

	inactive := false
	updResp, err := h.UpdateCoupon(ctx, &storepb.UpdateCouponRequest{Id: couponID, StoreId: storeID, IsActive: &inactive})
	if err != nil || updResp.GetCoupon().GetIsActive() {
		t.Fatalf("UpdateCoupon deactivation failed: resp=%+v err=%v", updResp, err)
	}

	valResp, err := h.ValidateCoupon(ctx, &storepb.ValidateCouponRequest{StoreId: storeID, Code: "SAVE15", OrderAmount: 100})
	if err != nil || !valResp.GetValid() || valResp.GetDiscountAmount() != 15 {
		t.Fatalf("ValidateCoupon failed: resp=%+v err=%v", valResp, err)
	}

	delResp, err := h.DeleteCoupon(ctx, &storepb.DeleteCouponRequest{Id: couponID, StoreId: storeID})
	if err != nil || !delResp.GetSuccess() {
		t.Fatalf("DeleteCoupon failed: resp=%+v err=%v", delResp, err)
	}
}
