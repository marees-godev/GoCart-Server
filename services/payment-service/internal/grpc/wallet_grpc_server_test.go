package grpc_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	paymentGRPC "github.com/marees-godev/GoCart-Server/services/payment-service/internal/grpc"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockWalletServiceForGRPC struct {
	wallets map[string]*model.Wallet
}

func newMockWalletServiceForGRPC() *mockWalletServiceForGRPC {
	return &mockWalletServiceForGRPC{wallets: make(map[string]*model.Wallet)}
}

func (m *mockWalletServiceForGRPC) CreateWallet(ctx context.Context, dto *service.CreateWalletDTO) (*model.Wallet, error) {
	if dto.RequesterUserID == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}
	now := time.Now().UTC()
	w := &model.Wallet{
		ID:          uuid.New().String(),
		UserID:      dto.UserID,
		Balance:     dto.InitialBalance,
		Currency:    "INR",
		Status:      model.WalletStatusActive,
		Version:     1,
		ActivatedAt: &now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	m.wallets[w.ID] = w
	m.wallets["user_"+w.UserID] = w
	return w, nil
}

func (m *mockWalletServiceForGRPC) GetWalletByID(ctx context.Context, access service.WalletAccessDTO) (*model.Wallet, error) {
	w, ok := m.wallets[access.WalletID]
	if !ok {
		return nil, appErrors.NotFound("wallet not found")
	}
	if access.RequesterRole != "ADMIN" && w.UserID != access.RequesterUserID {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}
	return w, nil
}

func (m *mockWalletServiceForGRPC) GetWalletByUserID(ctx context.Context, access service.WalletAccessDTO) (*model.Wallet, error) {
	w, ok := m.wallets["user_"+access.UserID]
	if !ok {
		return nil, appErrors.NotFound("wallet not found")
	}
	if access.RequesterRole != "ADMIN" && w.UserID != access.RequesterUserID {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}
	return w, nil
}

func (m *mockWalletServiceForGRPC) ActivateWallet(ctx context.Context, access service.WalletAccessDTO) (*model.Wallet, error) {
	w, err := m.GetWalletByID(ctx, access)
	if err != nil {
		return nil, err
	}
	w.Status = model.WalletStatusActive
	return w, nil
}

func (m *mockWalletServiceForGRPC) DeactivateWallet(ctx context.Context, access service.WalletAccessDTO) (*model.Wallet, error) {
	w, err := m.GetWalletByID(ctx, access)
	if err != nil {
		return nil, err
	}
	w.Status = model.WalletStatusInactive
	return w, nil
}

func (m *mockWalletServiceForGRPC) CreditWallet(ctx context.Context, dto *service.UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error) {
	w, err := m.GetWalletByID(ctx, service.WalletAccessDTO{
		WalletID:        dto.WalletID,
		RequesterUserID: dto.RequesterUserID,
		RequesterRole:   dto.RequesterRole,
	})
	if err != nil {
		return nil, nil, err
	}
	before := w.Balance
	w.Balance += dto.Amount
	tx := &model.WalletTransaction{
		ID:              uuid.New().String(),
		WalletID:        w.ID,
		TransactionType: model.WalletTransactionCredit,
		Amount:          dto.Amount,
		Currency:        w.Currency,
		BalanceBefore:   before,
		BalanceAfter:    w.Balance,
		CreatedAt:       time.Now().UTC(),
	}
	return w, tx, nil
}

func (m *mockWalletServiceForGRPC) DebitWallet(ctx context.Context, dto *service.UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error) {
	w, err := m.GetWalletByID(ctx, service.WalletAccessDTO{
		WalletID:        dto.WalletID,
		RequesterUserID: dto.RequesterUserID,
		RequesterRole:   dto.RequesterRole,
	})
	if err != nil {
		return nil, nil, err
	}
	before := w.Balance
	w.Balance -= dto.Amount
	tx := &model.WalletTransaction{
		ID:              uuid.New().String(),
		WalletID:        w.ID,
		TransactionType: model.WalletTransactionDebit,
		Amount:          dto.Amount,
		Currency:        w.Currency,
		BalanceBefore:   before,
		BalanceAfter:    w.Balance,
		CreatedAt:       time.Now().UTC(),
	}
	return w, tx, nil
}

func (m *mockWalletServiceForGRPC) ListWalletTransactions(ctx context.Context, access service.WalletAccessDTO, limit, offset int) ([]*model.WalletTransaction, error) {
	return nil, nil
}

func (m *mockWalletServiceForGRPC) ListWalletTransactionsPaginated(ctx context.Context, access service.WalletAccessDTO, limit, offset int, txType model.WalletTransactionType) (*model.WalletTransactionPage, error) {
	return &model.WalletTransactionPage{
		Transactions: []*model.WalletTransaction{},
		TotalCount:   0,
		Limit:        limit,
		Offset:       offset,
		HasMore:      false,
	}, nil
}

func TestWalletGRPCServerEndpoints(t *testing.T) {
	ctx := context.Background()
	paySvc := newMockPaymentService()
	walletSvc := newMockWalletServiceForGRPC()
	srv := paymentGRPC.NewPaymentGRPCServer(paySvc, walletSvc)

	aliceID := uuid.New().String()
	bobID := uuid.New().String()

	createResp, err := srv.CreateWallet(ctx, &paymentpb.CreateWalletRequest{
		UserId:          aliceID,
		Currency:        "INR",
		InitialBalance:  100,
		RequesterUserId: aliceID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}
	if createResp.GetWallet().GetBalance() != 100 {
		t.Errorf("expected balance 100, got %v", createResp.GetWallet().GetBalance())
	}

	// Bob denied access to Alice's wallet
	_, err = srv.GetWallet(ctx, &paymentpb.GetWalletRequest{
		WalletId:        createResp.GetWallet().GetId(),
		RequesterUserId: bobID,
		RequesterRole:   "CUSTOMER",
	})
	if st, ok := status.FromError(err); !ok || st.Code() != codes.PermissionDenied {
		t.Errorf("expected PermissionDenied, got %v", err)
	}

	// Credit wallet
	creditResp, err := srv.CreditWallet(ctx, &paymentpb.UpdateWalletBalanceRequest{
		WalletId:        createResp.GetWallet().GetId(),
		Amount:          50,
		Currency:        "INR",
		IdempotencyKey:  "k1",
		RequesterUserId: aliceID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || creditResp.GetWallet().GetBalance() != 150 {
		t.Fatalf("CreditWallet failed: balance=%v err=%v", creditResp.GetWallet().GetBalance(), err)
	}

	// Deactivate & Reactivate
	deactResp, err := srv.DeactivateWallet(ctx, &paymentpb.UpdateWalletStatusRequest{
		WalletId:        createResp.GetWallet().GetId(),
		RequesterUserId: aliceID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || deactResp.GetWallet().GetStatus() != "INACTIVE" {
		t.Fatalf("DeactivateWallet failed: %v", err)
	}

	actResp, err := srv.ActivateWallet(ctx, &paymentpb.UpdateWalletStatusRequest{
		WalletId:        createResp.GetWallet().GetId(),
		RequesterUserId: aliceID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || actResp.GetWallet().GetStatus() != "ACTIVE" {
		t.Fatalf("ActivateWallet failed: %v", err)
	}
}
