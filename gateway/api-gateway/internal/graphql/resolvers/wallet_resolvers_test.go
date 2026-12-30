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

func (m *mockWalletPaymentClient) ListWalletTransactions(ctx context.Context, in *paymentpb.ListWalletTransactionsRequest, opts ...grpcPkg.CallOption) (*paymentpb.ListWalletTransactionsResponse, error) {
	return &paymentpb.ListWalletTransactionsResponse{
		Transactions: []*paymentpb.WalletTransaction{
			{
				Id:                   "wtx-1",
				WalletId:             "wal-1",
				TransactionReference: "WTX-TESTREF1",
				TransactionType:      "CREDIT",
				Amount:               100,
				Currency:             "INR",
				BalanceBefore:        0,
				BalanceAfter:         100,
				Reason:               "Top-up",
				CreatedAt:            "2026-12-29T00:00:00Z",
			},
		},
		TotalCount: 2,
		Limit:      1,
		Offset:     0,
		HasMore:    true,
	}, nil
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

	// Owner (customer/merchant) cannot call CreditWallet without paymentId
	_, err = mut.CreditWallet(aliceCtx, model.UpdateWalletBalanceInput{
		Amount:         100,
		IdempotencyKey: "self-credit-no-pay",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BadRequest when non-admin calls CreditWallet without paymentId, got %v", err)
	}

	// Owner (customer/merchant) CAN call CreditWallet on their own wallet (>= ₹100) with paymentId
	mock.balanceResp = &paymentpb.WalletBalanceResponse{
		Wallet: &paymentpb.Wallet{
			Id:       "wal-1",
			UserId:   "usr-alice",
			Balance:  200,
			Currency: "INR",
			Status:   "ACTIVE",
			Version:  2,
		},
		Transaction: &paymentpb.WalletTransaction{
			Id:                   "wtx-credit-1",
			WalletId:             "wal-1",
			TransactionReference: "WTX-CREDIT1",
			TransactionType:      "CREDIT",
			Amount:               100,
			Currency:             "INR",
			BalanceBefore:        100,
			BalanceAfter:         200,
			CreatedAt:            "2026-12-29T00:00:00Z",
		},
	}
	payID := "22222222-2222-2222-2222-222222222222"
	creditRes, err := mut.CreditWallet(aliceCtx, model.UpdateWalletBalanceInput{
		Amount:         100,
		PaymentID:      &payID,
		IdempotencyKey: "self-credit",
	})
	if err != nil || creditRes.Wallet.Balance != 200 {
		t.Errorf("expected owner CreditWallet to succeed, got res=%+v err=%v", creditRes, err)
	}

	// Bob cannot credit Alice's wallet
	bobTargetUserID := "usr-alice"
	_, err = mut.CreditWallet(bobCtx, model.UpdateWalletBalanceInput{
		UserID:         &bobTargetUserID,
		Amount:         100,
		IdempotencyKey: "bob-credit-alice",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden when Bob credits Alice's wallet, got %v", err)
	}

	// Cannot recharge wallet below ₹100
	_, err = mut.CreditWallet(aliceCtx, model.UpdateWalletBalanceInput{
		Amount:         99.99,
		IdempotencyKey: "below-min-recharge",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BadRequest when recharge amount is below ₹100, got %v", err)
	}

	// Wallet withdrawal / bank transfer is forbidden
	bankRef := "BANK_WITHDRAWAL"
	orderRef := "11111111-1111-1111-1111-111111111111"
	_, err = mut.DebitWallet(aliceCtx, model.UpdateWalletBalanceInput{
		Amount:         50,
		OrderID:        &orderRef,
		ReferenceType:  &bankRef,
		IdempotencyKey: "withdraw-attempt",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden when attempting wallet withdrawal, got %v", err)
	}

	// Debit without orderId is rejected
	_, err = mut.DebitWallet(aliceCtx, model.UpdateWalletBalanceInput{
		Amount:         50,
		IdempotencyKey: "debit-no-order",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BadRequest when debiting without orderId, got %v", err)
	}

	// Owner can retrieve paginated transaction history
	limit := 1
	offset := 0
	page, err := qry.WalletTransactionHistory(aliceCtx, nil, nil, nil, &limit, &offset)
	if err != nil {
		t.Fatalf("WalletTransactionHistory failed: %v", err)
	}
	if page.TotalCount != 2 || !page.HasMore || len(page.Transactions) != 1 {
		t.Fatalf("unexpected page response: %+v", page)
	}
	if page.Transactions[0].TransactionReference != "WTX-TESTREF1" {
		t.Errorf("expected transactionReference WTX-TESTREF1, got %s", page.Transactions[0].TransactionReference)
	}

	// Bob cannot retrieve Alice's transaction history
	aliceID := "usr-alice"
	if _, err := qry.WalletTransactionHistory(bobCtx, nil, &aliceID, nil, &limit, &offset); err == nil {
		t.Fatal("expected Forbidden when Bob queries Alice's transaction history")
	}
}
