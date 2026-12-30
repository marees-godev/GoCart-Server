package service_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/service"
)

type inMemoryWalletRepo struct {
	mu                sync.Mutex
	walletsByID       map[string]*model.Wallet
	walletsByUID      map[string]*model.Wallet
	txByID            map[string]*model.WalletTransaction
	txByRef           map[string]*model.WalletTransaction
	txByIdempKey      map[string]*model.WalletTransaction
	creditByPaymentID map[string]*model.WalletTransaction
	debitByOrderID    map[string]*model.WalletTransaction
	txByWallet        map[string][]*model.WalletTransaction
}

func newInMemoryWalletRepo() *inMemoryWalletRepo {
	return &inMemoryWalletRepo{
		walletsByID:       make(map[string]*model.Wallet),
		walletsByUID:      make(map[string]*model.Wallet),
		txByID:            make(map[string]*model.WalletTransaction),
		txByRef:           make(map[string]*model.WalletTransaction),
		txByIdempKey:      make(map[string]*model.WalletTransaction),
		creditByPaymentID: make(map[string]*model.WalletTransaction),
		debitByOrderID:    make(map[string]*model.WalletTransaction),
		txByWallet:        make(map[string][]*model.WalletTransaction),
	}
}

type mockOrderClientForWallet struct {
	mu     sync.RWMutex
	orders map[string]*client.AuthoritativeOrder
}

func newMockOrderClientForWallet() *mockOrderClientForWallet {
	return &mockOrderClientForWallet{
		orders: make(map[string]*client.AuthoritativeOrder),
	}
}

func (m *mockOrderClientForWallet) AddOrder(ord *client.AuthoritativeOrder) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.orders[ord.ID] = ord
}

func (m *mockOrderClientForWallet) GetOrder(ctx context.Context, orderID string) (*client.AuthoritativeOrder, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ord, ok := m.orders[orderID]
	if !ok {
		return nil, appErrors.NotFound("authoritative order not found")
	}
	cp := *ord
	return &cp, nil
}

func (m *mockOrderClientForWallet) UpdateOrderStatus(ctx context.Context, orderID string, status string) error {
	return nil
}

type mockPaymentRepoForWallet struct {
	repository.PaymentRepository
	payments map[string]*model.Payment
}

func newMockPaymentRepoForWallet() *mockPaymentRepoForWallet {
	return &mockPaymentRepoForWallet{
		payments: make(map[string]*model.Payment),
	}
}

func (m *mockPaymentRepoForWallet) GetPaymentByID(ctx context.Context, id string) (*model.Payment, error) {
	p, ok := m.payments[id]
	if !ok {
		return nil, appErrors.NotFound("payment not found")
	}
	cp := *p
	return &cp, nil
}

func cloneWallet(w *model.Wallet) *model.Wallet {
	cp := *w
	return &cp
}

func (r *inMemoryWalletRepo) CreateWallet(ctx context.Context, w *model.Wallet) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.walletsByUID[w.UserID]; exists {
		return appErrors.Conflict("wallet already exists for customer")
	}

	now := time.Now().UTC()
	w.ID = uuid.New().String()
	w.Version = 1
	w.CreatedAt = now
	w.UpdatedAt = now
	if w.Status == "" {
		w.Status = model.WalletStatusActive
	}
	if w.Status == model.WalletStatusActive {
		w.ActivatedAt = &now
	} else {
		w.DeactivatedAt = &now
	}

	stored := cloneWallet(w)
	r.walletsByID[w.ID] = stored
	r.walletsByUID[w.UserID] = stored
	if w.Balance > 0 {
		ref := model.GenerateTransactionReference()
		idempKey := "initial-deposit-" + w.ID
		initTx := &model.WalletTransaction{
			ID:                   uuid.New().String(),
			WalletID:             w.ID,
			TransactionReference: ref,
			TransactionType:      model.WalletTransactionCredit,
			Amount:               model.RoundAmount(w.Balance),
			Currency:             w.Currency,
			BalanceBefore:        0,
			BalanceAfter:         model.RoundAmount(w.Balance),
			Reason:               "Initial wallet balance",
			ReferenceType:        "INITIAL_DEPOSIT",
			IdempotencyKey:       idempKey,
			Description:          "Initial wallet balance",
			CreatedAt:            now,
		}
		r.txByID[initTx.ID] = initTx
		r.txByRef[ref] = initTx
		r.txByIdempKey[w.ID+":"+idempKey] = initTx
		r.txByWallet[w.ID] = []*model.WalletTransaction{initTx}
	}
	return nil
}

func (r *inMemoryWalletRepo) GetWalletByID(ctx context.Context, id string) (*model.Wallet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, ok := r.walletsByID[id]
	if !ok {
		return nil, appErrors.NotFound("wallet not found")
	}
	return cloneWallet(w), nil
}

func (r *inMemoryWalletRepo) GetWalletByUserID(ctx context.Context, userID string) (*model.Wallet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, ok := r.walletsByUID[userID]
	if !ok {
		return nil, appErrors.NotFound("wallet not found")
	}
	return cloneWallet(w), nil
}

func (r *inMemoryWalletRepo) UpdateWalletStatus(ctx context.Context, id string, status model.WalletStatus) (*model.Wallet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, ok := r.walletsByID[id]
	if !ok {
		return nil, appErrors.NotFound("wallet not found")
	}
	if w.Status == status {
		return cloneWallet(w), nil
	}

	now := time.Now().UTC()
	w.Status = status
	if status == model.WalletStatusActive {
		w.ActivatedAt = &now
	} else {
		w.DeactivatedAt = &now
	}
	w.Version++
	w.UpdatedAt = now
	return cloneWallet(w), nil
}

func (r *inMemoryWalletRepo) ApplyBalanceUpdate(ctx context.Context, params repository.BalanceUpdateParams) (*model.Wallet, *model.WalletTransaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var w *model.Wallet
	var ok bool
	if params.WalletID != "" {
		w, ok = r.walletsByID[params.WalletID]
	} else {
		w, ok = r.walletsByUID[params.UserID]
	}
	if !ok {
		return nil, nil, appErrors.NotFound("wallet not found")
	}

	amount := model.RoundAmount(params.Amount)

	if params.IdempotencyKey != "" {
		scopedKey := w.ID + ":" + params.IdempotencyKey
		if existing, ok := r.txByIdempKey[scopedKey]; ok {
			if existing.TransactionType != params.TransactionType ||
				existing.Amount != amount ||
				(params.Currency != "" && existing.Currency != params.Currency) ||
				existing.OrderID != params.OrderID ||
				existing.PaymentID != params.PaymentID {
				return nil, nil, appErrors.Conflict("idempotency key already used for a different wallet operation")
			}
			txCopy := *existing
			return cloneWallet(w), &txCopy, nil
		}
	}

	if w.Status != model.WalletStatusActive {
		return nil, nil, appErrors.Conflict("wallet is inactive")
	}
	if params.Currency != "" && w.Currency != params.Currency {
		return nil, nil, appErrors.BadRequest("currency mismatch: wallet uses " + w.Currency)
	}

	before := model.RoundAmount(w.Balance)
	var after float64

	switch params.TransactionType {
	case model.WalletTransactionCredit, model.WalletTransactionRefund:
		after = model.RoundAmount(before + amount)
	case model.WalletTransactionDebit:
		if before < amount {
			return nil, nil, appErrors.BadRequest("insufficient wallet balance")
		}
		after = model.RoundAmount(before - amount)
	default:
		return nil, nil, appErrors.BadRequest("unsupported transaction type")
	}

	now := time.Now().UTC()
	w.Balance = after
	w.Version++
	w.UpdatedAt = now

	if params.TransactionType == model.WalletTransactionCredit && params.PaymentID != "" {
		if _, exists := r.creditByPaymentID[params.PaymentID]; exists {
			return nil, nil, appErrors.Conflict("payment has already been credited to a wallet")
		}
	}
	if params.TransactionType == model.WalletTransactionDebit && params.OrderID != "" {
		if _, exists := r.debitByOrderID[params.OrderID]; exists {
			return nil, nil, appErrors.Conflict("order has already been debited from a wallet")
		}
	}

	txRef := params.TransactionReference
	if txRef == "" {
		txRef = model.GenerateTransactionReference()
	}
	if _, dup := r.txByRef[txRef]; dup {
		return nil, nil, appErrors.Conflict("duplicate wallet transaction reference")
	}

	txRecord := &model.WalletTransaction{
		ID:                   uuid.New().String(),
		WalletID:             w.ID,
		TransactionReference: txRef,
		TransactionType:      params.TransactionType,
		Amount:               amount,
		Currency:             w.Currency,
		BalanceBefore:        before,
		BalanceAfter:         after,
		Reason:               params.Reason,
		OrderID:              params.OrderID,
		PaymentID:            params.PaymentID,
		ReferenceType:        params.ReferenceType,
		ReferenceID:          params.ReferenceID,
		IdempotencyKey:       params.IdempotencyKey,
		Description:          params.Description,
		CreatedAt:            now,
	}
	r.txByID[txRecord.ID] = txRecord
	r.txByRef[txRef] = txRecord
	if params.TransactionType == model.WalletTransactionCredit && params.PaymentID != "" {
		r.creditByPaymentID[params.PaymentID] = txRecord
	}
	if params.TransactionType == model.WalletTransactionDebit && params.OrderID != "" {
		r.debitByOrderID[params.OrderID] = txRecord
	}
	if params.IdempotencyKey != "" {
		r.txByIdempKey[w.ID+":"+params.IdempotencyKey] = txRecord
	}
	r.txByWallet[w.ID] = append([]*model.WalletTransaction{txRecord}, r.txByWallet[w.ID]...)

	txCopy := *txRecord
	return cloneWallet(w), &txCopy, nil
}

func (r *inMemoryWalletRepo) ListWalletTransactions(ctx context.Context, walletID string, limit, offset int) ([]*model.WalletTransaction, error) {
	page, err := r.ListWalletTransactionsPaginated(ctx, walletID, limit, offset, "")
	if err != nil {
		return nil, err
	}
	return page.Transactions, nil
}

func (r *inMemoryWalletRepo) ListWalletTransactionsPaginated(ctx context.Context, walletID string, limit, offset int, txType model.WalletTransactionType) (*model.WalletTransactionPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if txType != "" && !txType.IsValid() {
		return nil, appErrors.BadRequest("invalid wallet transaction type filter")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	var filtered []*model.WalletTransaction
	for _, item := range r.txByWallet[walletID] {
		if txType == "" || item.TransactionType == txType {
			cp := *item
			filtered = append(filtered, &cp)
		}
	}

	total := len(filtered)
	if offset >= total {
		return &model.WalletTransactionPage{
			Transactions: []*model.WalletTransaction{},
			TotalCount:   total,
			Limit:        limit,
			Offset:       offset,
			HasMore:      false,
		}, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	slice := filtered[offset:end]
	return &model.WalletTransactionPage{
		Transactions: slice,
		TotalCount:   total,
		Limit:        limit,
		Offset:       offset,
		HasMore:      offset+len(slice) < total,
	}, nil
}

func TestWalletCreationAndEligibility(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	svc := service.NewWalletService(repo)

	custID := uuid.New().String()
	// Customer cannot create a wallet with a non-zero initial balance
	_, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "usd",
		InitialBalance:  100.50,
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Fatalf("expected Forbidden when customer sets non-zero initial balance, got %v", err)
	}

	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "usd",
		InitialBalance:  0,
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("expected wallet creation to succeed, got %v", err)
	}
	if w.Currency != "USD" {
		t.Errorf("expected normalized currency USD, got %s", w.Currency)
	}
	if w.Balance != 0 {
		t.Errorf("expected balance 0, got %v", w.Balance)
	}
	if w.Status != model.WalletStatusActive {
		t.Errorf("expected ACTIVE status, got %s", w.Status)
	}

	// Duplicate wallet creation should fail with Conflict
	_, err = svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "USD",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeConflict {
		t.Errorf("expected Conflict error on duplicate wallet, got %v", err)
	}

	// Merchant is also an eligible platform customer
	merchantID := uuid.New().String()
	mw, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          merchantID,
		Currency:        "INR",
		RequesterUserID: merchantID,
		RequesterRole:   "MERCHANT",
	})
	if err != nil || mw.UserID != merchantID {
		t.Fatalf("expected MERCHANT to be eligible for customer wallet, got err=%v", err)
	}

	// Unrecognized/ineligible role should be rejected
	otherID := uuid.New().String()
	_, err = svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          otherID,
		Currency:        "INR",
		RequesterUserID: otherID,
		RequesterRole:   "GUEST",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden for ineligible role, got %v", err)
	}
}

func TestWalletAuthorizationIsolation(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	payRepo := newMockPaymentRepoForWallet()
	orderCli := newMockOrderClientForWallet()
	svc := service.NewWalletServiceWithDependencies(repo, payRepo, orderCli)

	aliceID := uuid.New().String()
	bobID := uuid.New().String()
	adminID := uuid.New().String()

	aliceWallet, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          aliceID,
		Currency:        "INR",
		InitialBalance:  500,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("failed to create Alice wallet: %v", err)
	}

	// Bob cannot read Alice's wallet by ID or UserID
	if _, err := svc.GetWalletByID(ctx, service.WalletAccessDTO{
		WalletID:        aliceWallet.ID,
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected error when Bob reads Alice's wallet by ID")
	}

	if _, err := svc.GetWalletByUserID(ctx, service.WalletAccessDTO{
		UserID:          aliceID,
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected error when Bob reads Alice's wallet by UserID")
	}

	// Bob cannot deactivate, credit, or debit Alice's wallet
	if _, err := svc.DeactivateWallet(ctx, service.WalletAccessDTO{
		WalletID:        aliceWallet.ID,
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected error when Bob deactivates Alice's wallet")
	}

	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          50,
		Currency:        "INR",
		IdempotencyKey:  "bob-hack-1",
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected error when Bob credits Alice's wallet")
	}

	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          50,
		Currency:        "INR",
		OrderID:         uuid.New().String(),
		IdempotencyKey:  "bob-hack-2",
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected error when Bob debits Alice's wallet")
	}

	// Admin CAN access Alice's wallet
	got, err := svc.GetWalletByID(ctx, service.WalletAccessDTO{
		WalletID:        aliceWallet.ID,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil || got.ID != aliceWallet.ID {
		t.Fatalf("expected Admin to read Alice's wallet, got err=%v", err)
	}

	// Owner (customer/merchant) CAN credit their own wallet (>= ₹100) with a verified payment
	verifiedPayID := uuid.New().String()
	payRepo.payments[verifiedPayID] = &model.Payment{
		ID:            verifiedPayID,
		UserID:        aliceID,
		Amount:        100,
		Currency:      "INR",
		PaymentMethod: "UPI",
		Status:        model.PaymentStatusSuccess,
	}
	creditedAlice, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          100,
		Currency:        "INR",
		PaymentID:       verifiedPayID,
		IdempotencyKey:  "alice-self-credit",
		RequesterUserID: aliceID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || creditedAlice.Balance != 600 {
		t.Fatalf("expected owner credit to succeed with balance 600, got balance=%v err=%v", creditedAlice, err)
	}
	// Debit back 100 so Alice's balance remains 500 for subsequent checks
	resetOrderID := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: resetOrderID, UserID: aliceID, TotalAmount: 100, Currency: "INR", Status: "PENDING"})
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          100,
		Currency:        "INR",
		OrderID:         resetOrderID,
		IdempotencyKey:  "alice-self-debit-reset",
		RequesterUserID: aliceID,
		RequesterRole:   "CUSTOMER",
	}); err != nil {
		t.Fatalf("reset debit failed: %v", err)
	}

	// Bob reusing Alice's idempotency key on Bob's wallet must NOT expose Alice's wallet
	bobWallet, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          bobID,
		Currency:        "INR",
		InitialBalance:  100,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("failed to create Bob wallet: %v", err)
	}
	sharedKey := "shared-idemp-key-1"
	aliceOrderID := uuid.New().String()
	bobOrderID := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: aliceOrderID, UserID: aliceID, TotalAmount: 50, Currency: "INR", Status: "PENDING"})
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: bobOrderID, UserID: bobID, TotalAmount: 20, Currency: "INR", Status: "PENDING"})
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          50,
		Currency:        "INR",
		OrderID:         aliceOrderID,
		IdempotencyKey:  sharedKey,
		RequesterUserID: aliceID,
		RequesterRole:   "CUSTOMER",
	}); err != nil {
		t.Fatalf("Alice debit failed: %v", err)
	}
	bobAfter, bobTx, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        bobWallet.ID,
		Amount:          20,
		Currency:        "INR",
		OrderID:         bobOrderID,
		IdempotencyKey:  sharedKey,
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("Bob debit with same idempotency key on his own wallet failed: %v", err)
	}
	if bobAfter.ID != bobWallet.ID || bobAfter.UserID != bobID || bobTx.WalletID != bobWallet.ID || bobAfter.Balance != 80 {
		t.Fatalf("idempotency key leaked or mutated wrong wallet: wallet=%+v tx=%+v", bobAfter, bobTx)
	}
	// Reusing same key on Bob's wallet with different amount must conflict
	bobOrderID2 := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: bobOrderID2, UserID: bobID, TotalAmount: 30, Currency: "INR", Status: "PENDING"})
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        bobWallet.ID,
		Amount:          30,
		Currency:        "INR",
		OrderID:         bobOrderID2,
		IdempotencyKey:  sharedKey,
		RequesterUserID: bobID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected Conflict when reusing idempotency key with different amount")
	}
}

func TestWalletActivationDeactivationAndCurrencyConsistency(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	orderCli := newMockOrderClientForWallet()
	svc := service.NewWalletServiceWithDependencies(repo, nil, orderCli)

	userID := uuid.New().String()
	adminID := uuid.New().String()
	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          userID,
		Currency:        "INR",
		InitialBalance:  200,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("create wallet failed: %v", err)
	}

	// Missing idempotency key rejected
	_, _, err = svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100,
		Currency:        "INR",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BadRequest on missing idempotency_key, got %v", err)
	}

	// Currency mismatch rejected
	_, _, err = svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100,
		Currency:        "USD",
		IdempotencyKey:  "curr-mismatch",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BadRequest on currency mismatch, got %v", err)
	}

	// Deactivate wallet
	deactivated, err := svc.DeactivateWallet(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: userID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || deactivated.Status != model.WalletStatusInactive {
		t.Fatalf("expected wallet INACTIVE, got status=%v err=%v", deactivated, err)
	}

	// Credit & debit fail when inactive
	_, _, err = svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100,
		Currency:        "INR",
		IdempotencyKey:  "inactive-credit",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeConflict {
		t.Errorf("expected Conflict on credit to inactive wallet, got %v", err)
	}

	// Reactivate wallet
	activated, err := svc.ActivateWallet(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: userID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || activated.Status != model.WalletStatusActive {
		t.Fatalf("expected wallet ACTIVE, got status=%v err=%v", activated, err)
	}

	// Insufficient balance rejected
	overdrawOrderID := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: overdrawOrderID, UserID: userID, TotalAmount: 500, Currency: "INR", Status: "PENDING"})
	_, _, err = svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          500,
		Currency:        "INR",
		OrderID:         overdrawOrderID,
		IdempotencyKey:  "overdraw",
		RequesterUserID: userID,
		RequesterRole:   "CUSTOMER",
	})
	if appErr, ok := err.(*appErrors.AppError); !ok || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BadRequest on insufficient balance, got %v", err)
	}
}

func TestWalletConcurrentBalanceUpdates(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	orderCli := newMockOrderClientForWallet()
	svc := service.NewWalletServiceWithDependencies(repo, nil, orderCli)

	userID := uuid.New().String()
	adminID := uuid.New().String()
	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          userID,
		Currency:        "INR",
		InitialBalance:  1000,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("create wallet failed: %v", err)
	}

	const workers = 40
	var wg sync.WaitGroup
	var successCredits atomic.Int64
	var successDebits atomic.Int64

	for i := 0; i < workers; i++ {
		wg.Add(2)
		idx := i
		go func() {
			defer wg.Done()
			_, _, cErr := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
				WalletID:        w.ID,
				Amount:          125,
				Currency:        "INR",
				IdempotencyKey:  fmt.Sprintf("credit-%d", idx),
				RequesterUserID: adminID,
				RequesterRole:   "ADMIN",
			})
			if cErr == nil {
				successCredits.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			ordID := uuid.New().String()
			orderCli.AddOrder(&client.AuthoritativeOrder{ID: ordID, UserID: userID, TotalAmount: 15, Currency: "INR", Status: "PENDING"})
			_, _, dErr := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
				WalletID:        w.ID,
				Amount:          15,
				Currency:        "INR",
				OrderID:         ordID,
				IdempotencyKey:  fmt.Sprintf("debit-%d", idx),
				RequesterUserID: userID,
				RequesterRole:   "CUSTOMER",
			})
			if dErr == nil {
				successDebits.Add(1)
			}
		}()
	}
	wg.Wait()

	finalWallet, err := svc.GetWalletByID(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: userID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("failed to fetch final wallet: %v", err)
	}

	expected := 1000 + float64(successCredits.Load())*125 - float64(successDebits.Load())*15
	if finalWallet.Balance != expected {
		t.Fatalf("concurrent balance mismatch: expected %v, got %v", expected, finalWallet.Balance)
	}
	if finalWallet.Balance < 0 {
		t.Fatalf("wallet balance went negative: %v", finalWallet.Balance)
	}

	// Verify ledger reconciliation: every balance update has a unique ledger entry
	page, err := svc.ListWalletTransactionsPaginated(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: userID,
		RequesterRole:   "CUSTOMER",
	}, 100, 0, "")
	if err != nil {
		t.Fatalf("ListWalletTransactionsPaginated failed: %v", err)
	}
	expectedEntries := int(successCredits.Load()+successDebits.Load()) + 1
	if page.TotalCount != expectedEntries {
		t.Fatalf("expected %d ledger entries, got %d", expectedEntries, page.TotalCount)
	}
	seenRefs := make(map[string]struct{}, page.TotalCount)
	var ledgerBalance float64
	for _, tx := range page.Transactions {
		if tx.TransactionReference == "" {
			t.Fatalf("ledger entry missing transaction_reference: %+v", tx)
		}
		if _, dup := seenRefs[tx.TransactionReference]; dup {
			t.Fatalf("duplicate transaction_reference found: %s", tx.TransactionReference)
		}
		seenRefs[tx.TransactionReference] = struct{}{}
		switch tx.TransactionType {
		case model.WalletTransactionCredit, model.WalletTransactionRefund:
			ledgerBalance += tx.Amount
		case model.WalletTransactionDebit:
			ledgerBalance -= tx.Amount
		}
	}
	if model.RoundAmount(ledgerBalance) != finalWallet.Balance {
		t.Fatalf("ledger sum %v does not match wallet balance %v", ledgerBalance, finalWallet.Balance)
	}
}

func TestWalletLedgerCreditsDebitsIdempotencyAndPagination(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	orderCli := newMockOrderClientForWallet()
	svc := service.NewWalletServiceWithDependencies(repo, nil, orderCli)

	custID := uuid.New().String()
	adminID := uuid.New().String()
	otherID := uuid.New().String()
	orderID := uuid.New().String()
	paymentID := uuid.New().String()

	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "INR",
		InitialBalance:  0,
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}

	// Credit recorded with reason, payment_id, and unique reference
	cw, cTx, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          300,
		Currency:        "INR",
		Reason:          "Verified wallet top-up",
		PaymentID:       paymentID,
		ReferenceType:   "PAYMENT",
		ReferenceID:     paymentID,
		IdempotencyKey:  "ledger-credit-1",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("CreditWallet failed: %v", err)
	}
	if cw.Balance != 300 || cTx.BalanceBefore != 0 || cTx.BalanceAfter != 300 {
		t.Fatalf("unexpected credit balance state: wallet=%v tx=%+v", cw.Balance, cTx)
	}
	if cTx.TransactionReference == "" || cTx.Reason != "Verified wallet top-up" || cTx.PaymentID != paymentID {
		t.Fatalf("credit ledger metadata incomplete: %+v", cTx)
	}

	// Duplicate credit with identical idempotency key returns original entry without double-crediting
	dupW, dupTx, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          300,
		Currency:        "INR",
		Reason:          "Verified wallet top-up",
		PaymentID:       paymentID,
		IdempotencyKey:  "ledger-credit-1",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("idempotent CreditWallet retry failed: %v", err)
	}
	if dupW.Balance != 300 || dupTx.ID != cTx.ID || dupTx.TransactionReference != cTx.TransactionReference {
		t.Fatalf("idempotent retry altered state or returned different tx: wallet=%v tx=%+v", dupW.Balance, dupTx)
	}

	// Debit recorded with order_id, reason, and unique reference
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: orderID, UserID: custID, TotalAmount: 120, Currency: "INR", Status: "PENDING"})
	dw, dTx, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          120,
		Currency:        "INR",
		Reason:          "Order checkout payment",
		OrderID:         orderID,
		ReferenceType:   "ORDER",
		ReferenceID:     orderID,
		IdempotencyKey:  "ledger-debit-1",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("DebitWallet failed: %v", err)
	}
	if dw.Balance != 180 || dTx.BalanceBefore != 300 || dTx.BalanceAfter != 180 {
		t.Fatalf("unexpected debit balance state: wallet=%v tx=%+v", dw.Balance, dTx)
	}
	if dTx.TransactionReference == "" || dTx.TransactionReference == cTx.TransactionReference || dTx.OrderID != orderID {
		t.Fatalf("debit ledger metadata incomplete or ref collision: %+v", dTx)
	}

	// Invalid order_id UUID rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          10,
		Currency:        "INR",
		OrderID:         "not-a-uuid",
		IdempotencyKey:  "invalid-order-uuid",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest for invalid order_id UUID")
	}

	// Pagination & filtering
	page1, err := svc.ListWalletTransactionsPaginated(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}, 1, 0, "")
	if err != nil {
		t.Fatalf("page1 failed: %v", err)
	}
	if page1.TotalCount != 2 || len(page1.Transactions) != 1 || !page1.HasMore {
		t.Fatalf("unexpected page1 metadata: %+v", page1)
	}

	debitOnly, err := svc.ListWalletTransactionsPaginated(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}, 10, 0, model.WalletTransactionDebit)
	if err != nil || debitOnly.TotalCount != 1 || debitOnly.Transactions[0].TransactionType != model.WalletTransactionDebit {
		t.Fatalf("unexpected debit filter result: page=%+v err=%v", debitOnly, err)
	}

	// Non-owner cannot view transaction history
	if _, err := svc.ListWalletTransactionsPaginated(ctx, service.WalletAccessDTO{
		WalletID:        w.ID,
		RequesterUserID: otherID,
		RequesterRole:   "CUSTOMER",
	}, 10, 0, ""); err == nil {
		t.Fatal("expected Forbidden when non-owner reads wallet transaction history")
	}
}

func TestWalletLedgerSecurityAndInputValidations(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	payRepo := newMockPaymentRepoForWallet()
	orderCli := newMockOrderClientForWallet()
	svc := service.NewWalletServiceWithDependencies(repo, payRepo, orderCli)

	custID := uuid.New().String()
	otherID := uuid.New().String()
	adminID := uuid.New().String()
	orderID := uuid.New().String()

	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "INR",
		InitialBalance:  100,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}

	// Sub-cent amount that rounds to 0.00 rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          0.004,
		Currency:        "INR",
		OrderID:         orderID,
		IdempotencyKey:  "subcent-debit",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest for sub-cent amount rounding to 0")
	}

	// Amount exceeding DECIMAL(12,2) rejected
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          10000000000.00,
		Currency:        "INR",
		IdempotencyKey:  "overflow-credit",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	}); err == nil {
		t.Fatal("expected BadRequest for overflow amount")
	}

	// Overlong idempotency_key rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          10,
		Currency:        "INR",
		OrderID:         orderID,
		IdempotencyKey:  strings.Repeat("a", 256),
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest for overlong idempotency_key")
	}

	// Mismatched wallet_id and user_id rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		UserID:          otherID,
		Amount:          10,
		Currency:        "INR",
		OrderID:         orderID,
		IdempotencyKey:  "mismatch-ids",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	}); err == nil {
		t.Fatal("expected BadRequest for mismatched wallet_id and user_id")
	}

	// Non-admin supplied custom transaction_reference is ignored (server generates WTX-...)
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: orderID, UserID: custID, TotalAmount: 10, Currency: "INR", Status: "PENDING"})
	_, tx, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:             w.ID,
		Amount:               10,
		Currency:             "INR",
		TransactionReference: "SPOOFED-REF-1",
		OrderID:              orderID,
		IdempotencyKey:       "strict-retry-key",
		RequesterUserID:      custID,
		RequesterRole:        "CUSTOMER",
	})
	if err != nil {
		t.Fatalf("DebitWallet failed: %v", err)
	}
	if tx.TransactionReference == "SPOOFED-REF-1" || !strings.HasPrefix(tx.TransactionReference, "WTX-") {
		t.Fatalf("expected server-generated WTX- reference, got %q", tx.TransactionReference)
	}

	// Retry omitting order_id when original had order_id must be rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          10,
		Currency:        "INR",
		IdempotencyKey:  "strict-retry-key",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected error when debit omits order_id")
	}

	// Minimum ₹100 wallet recharge validation
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          99.99,
		Currency:        "INR",
		TransactionType: model.WalletTransactionCredit,
		IdempotencyKey:  "below-min-recharge",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest for recharge amount below ₹100")
	}

	// Exact ₹100.00 recharge succeeds with verified payment
	exactPayID := uuid.New().String()
	payRepo.payments[exactPayID] = &model.Payment{
		ID:            exactPayID,
		UserID:        custID,
		Amount:        100.00,
		Currency:      "INR",
		PaymentMethod: "UPI",
		Status:        model.PaymentStatusSuccess,
	}
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100.00,
		Currency:        "INR",
		PaymentID:       exactPayID,
		TransactionType: model.WalletTransactionCredit,
		IdempotencyKey:  "exact-min-recharge",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err != nil {
		t.Fatalf("expected ₹100.00 recharge to succeed, got %v", err)
	}

	// Non-admin cannot issue a REFUND credit (bypasses min recharge & requires admin)
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          2.50,
		Currency:        "INR",
		TransactionType: model.WalletTransactionRefund,
		IdempotencyKey:  "non-admin-refund-attempt",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected Forbidden when non-admin attempts REFUND credit")
	}

	// Refund below ₹100.00 is permitted for ADMIN
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          2.50,
		Currency:        "INR",
		TransactionType: model.WalletTransactionRefund,
		IdempotencyKey:  "small-refund-allowed",
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	}); err != nil {
		t.Fatalf("expected small refund below ₹100.00 to succeed, got %v", err)
	}

	// Wallet withdrawal / bank transfer is forbidden
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          50,
		Currency:        "INR",
		OrderID:         orderID,
		ReferenceType:   "BANK_WITHDRAWAL",
		IdempotencyKey:  "withdraw-attempt",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected Forbidden for wallet withdrawal/transfer attempt")
	}
}

func TestWalletUserRechargeRequiresVerifiedPayment(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	payRepo := newMockPaymentRepoForWallet()
	svc := service.NewWalletService(repo, payRepo)

	custID := uuid.New().String()
	otherID := uuid.New().String()

	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "INR",
		InitialBalance:  0,
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	})
	if err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}

	// 1. Missing payment_id rejected
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          200,
		Currency:        "INR",
		IdempotencyKey:  "no-payment-id",
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	}); err == nil {
		t.Fatal("expected BadRequest when user recharge omits payment_id")
	}

	// 2. Unverified (PENDING) payment rejected
	pendingPayID := uuid.New().String()
	payRepo.payments[pendingPayID] = &model.Payment{
		ID:            pendingPayID,
		UserID:        custID,
		Amount:        200,
		Currency:      "INR",
		PaymentMethod: "UPI",
		Status:        model.PaymentStatusPending,
	}
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          200,
		Currency:        "INR",
		PaymentID:       pendingPayID,
		IdempotencyKey:  "pending-pay",
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	}); err == nil {
		t.Fatal("expected BadRequest for unverified PENDING payment")
	}

	// 3. Payment belonging to another user rejected
	otherPayID := uuid.New().String()
	payRepo.payments[otherPayID] = &model.Payment{
		ID:            otherPayID,
		UserID:        otherID,
		Amount:        200,
		Currency:      "INR",
		PaymentMethod: "CARD",
		Status:        model.PaymentStatusSuccess,
	}
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          200,
		Currency:        "INR",
		PaymentID:       otherPayID,
		IdempotencyKey:  "other-user-pay",
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	}); err == nil {
		t.Fatal("expected Forbidden for another user's payment")
	}

	// 4. Verified payment with mismatched amount rejected
	okPayID := uuid.New().String()
	payRepo.payments[okPayID] = &model.Payment{
		ID:            okPayID,
		UserID:        custID,
		Amount:        200,
		Currency:      "INR",
		PaymentMethod: "UPI",
		Status:        model.PaymentStatusSuccess,
	}
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          500,
		Currency:        "INR",
		PaymentID:       okPayID,
		IdempotencyKey:  "mismatch-amount-pay",
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	}); err == nil {
		t.Fatal("expected BadRequest when recharge amount does not match payment amount")
	}

	// 5. Valid verified payment succeeds
	credited, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          200,
		Currency:        "INR",
		PaymentID:       okPayID,
		IdempotencyKey:  "valid-pay-1",
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	})
	if err != nil || credited.Balance != 200 {
		t.Fatalf("expected verified payment recharge to succeed, got balance=%v err=%v", credited, err)
	}

	// 6. Reusing the same payment_id with a new idempotency_key is rejected
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          200,
		Currency:        "INR",
		PaymentID:       okPayID,
		IdempotencyKey:  "valid-pay-replay-new-key",
		RequesterUserID: custID,
		RequesterRole:   "MERCHANT",
	}); err == nil {
		t.Fatal("expected Conflict when reusing an already-credited payment_id")
	}
}

func TestWalletDebitValidatesOrderExistenceOwnershipAndPayableAmount(t *testing.T) {
	ctx := context.Background()
	repo := newInMemoryWalletRepo()
	orderCli := newMockOrderClientForWallet()
	svc := service.NewWalletServiceWithDependencies(repo, nil, orderCli)

	custID := uuid.New().String()
	otherID := uuid.New().String()
	adminID := uuid.New().String()

	w, err := svc.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          custID,
		Currency:        "INR",
		InitialBalance:  500,
		RequesterUserID: adminID,
		RequesterRole:   "ADMIN",
	})
	if err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}

	// 1. Non-existent order rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100,
		Currency:        "INR",
		OrderID:         uuid.New().String(),
		IdempotencyKey:  "missing-ord",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected NotFound for non-existent order")
	}

	// 2. Order owned by another user rejected
	otherOrderID := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: otherOrderID, UserID: otherID, TotalAmount: 100, Currency: "INR", Status: "PENDING"})
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100,
		Currency:        "INR",
		OrderID:         otherOrderID,
		IdempotencyKey:  "other-ord",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected Forbidden when debiting another user's order")
	}

	// 3. Cancelled / non-payable order rejected
	cancelledOrderID := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: cancelledOrderID, UserID: custID, TotalAmount: 100, Currency: "INR", Status: "CANCELLED"})
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          100,
		Currency:        "INR",
		OrderID:         cancelledOrderID,
		IdempotencyKey:  "cancelled-ord",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest for cancelled order")
	}

	// 4. Payable amount mismatch rejected
	validOrderID := uuid.New().String()
	orderCli.AddOrder(&client.AuthoritativeOrder{ID: validOrderID, UserID: custID, TotalAmount: 150, Currency: "INR", Status: "PENDING"})
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          50,
		Currency:        "INR",
		OrderID:         validOrderID,
		IdempotencyKey:  "mismatch-amt-ord",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest when debit amount differs from order total")
	}

	// 5. Currency mismatch rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          150,
		Currency:        "USD",
		OrderID:         validOrderID,
		IdempotencyKey:  "mismatch-curr-ord",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected BadRequest when debit currency differs from order currency")
	}

	// 6. Valid order succeeds
	dw, dTx, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          150,
		Currency:        "INR",
		OrderID:         validOrderID,
		IdempotencyKey:  "valid-ord-debit",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || dw.Balance != 350 {
		t.Fatalf("expected valid order debit to succeed with balance 350, got balance=%v err=%v", dw, err)
	}

	// 6b. Idempotency retry with uppercase order_id UUID normalizes and returns original transaction
	retryW, retryTx, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          150,
		Currency:        "INR",
		OrderID:         strings.ToUpper(validOrderID),
		IdempotencyKey:  "valid-ord-debit",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	})
	if err != nil || retryW.Balance != 350 || retryTx.ID != dTx.ID {
		t.Fatalf("expected uppercase UUID idempotency retry to succeed, got balance=%v tx=%+v err=%v", retryW, retryTx, err)
	}

	// 7. Reusing same order_id with a different idempotency_key is rejected
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          150,
		Currency:        "INR",
		OrderID:         validOrderID,
		IdempotencyKey:  "valid-ord-debit-replay",
		RequesterUserID: custID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected Conflict when debiting the same order twice")
	}
}
