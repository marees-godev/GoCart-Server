package resolvers

import (
	"context"
	"testing"

	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/client"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	grpcPkg "google.golang.org/grpc"
)

type mockWalletPaymentClient struct {
	paymentpb.PaymentServiceClient
	walletResp         *paymentpb.WalletResponse
	walletErr          error
	balanceResp        *paymentpb.WalletBalanceResponse
	balanceErr         error
	lastCreateReq      *paymentpb.CreateWalletRequest
	lastGetByUserIDReq *paymentpb.GetWalletByUserIDRequest
	lastCreditReq      *paymentpb.UpdateWalletBalanceRequest
}

func (m *mockWalletPaymentClient) CreateWallet(ctx context.Context, in *paymentpb.CreateWalletRequest, opts ...grpcPkg.CallOption) (*paymentpb.WalletResponse, error) {
	m.lastCreateReq = in
	return m.walletResp, m.walletErr
}

func (m *mockWalletPaymentClient) GetWalletByUserID(ctx context.Context, in *paymentpb.GetWalletByUserIDRequest, opts ...grpcPkg.CallOption) (*paymentpb.WalletResponse, error) {
	m.lastGetByUserIDReq = in
	return m.walletResp, m.walletErr
}

func (m *mockWalletPaymentClient) CreditWallet(ctx context.Context, in *paymentpb.UpdateWalletBalanceRequest, opts ...grpcPkg.CallOption) (*paymentpb.WalletBalanceResponse, error) {
	m.lastCreditReq = in
	return m.balanceResp, m.balanceErr
}

func TestWalletResolvers_AuthAndIsolation(t *testing.T) {
	mock := &mockWalletPaymentClient{
		walletResp: &paymentpb.WalletResponse{
			Wallet: &paymentpb.Wallet{
				Id:       "wal-1",
				UserId:   "usr-alice",
				Balance:  100,
				Currency: "INR",
				Status:   "ACTIVE",
				Version:  1,
			},
		},
	}
	clientMgr := &client.ClientManager{PaymentClient: mock}
	mut := &mutationResolver{Resolver: &Resolver{ClientMgr: clientMgr}}
	qry := &queryResolver{Resolver: &Resolver{ClientMgr: clientMgr}}

	// Unauthenticated request rejected
	if _, err := qry.MyWallet(context.Background()); err == nil {
		t.Fatal("expected Unauthorized error for unauthenticated MyWallet")
	}

	// Bob cannot query Alice's wallet
	bobCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "usr-bob",
		Role:   auth.RoleCustomer,
	})
	_, err := qry.WalletByUserID(bobCtx, "usr-alice")
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden when Bob queries Alice's wallet, got %v", err)
	}

	// Alice can create and fetch her wallet
	aliceCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "usr-alice",
		Role:   auth.RoleCustomer,
	})
	w, err := mut.CreateWallet(aliceCtx, nil)
	if err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}
	if w.UserID != "usr-alice" || w.Balance != 100 {
		t.Errorf("unexpected wallet returned: %+v", w)
	}
	if mock.lastCreateReq == nil || mock.lastCreateReq.RequesterUserId != "usr-alice" {
		t.Errorf("expected RequesterUserId usr-alice, got %+v", mock.lastCreateReq)
	}

	// Customer cannot initialize a wallet with a non-zero initial balance
	nonZero := 500.0
	_, err = mut.CreateWallet(aliceCtx, &model.CreateWalletInput{
		InitialBalance: &nonZero,
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden when customer passes non-zero initialBalance, got %v", err)
	}

	// Customer cannot call CreditWallet directly
	_, err = mut.CreditWallet(aliceCtx, model.UpdateWalletBalanceInput{
		Amount:         100,
		IdempotencyKey: "self-credit",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden when customer calls CreditWallet, got %v", err)
	}
}
