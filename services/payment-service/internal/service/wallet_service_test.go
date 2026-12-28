package service_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/service"
)

type inMemoryWalletRepo struct {
	mu           sync.Mutex
	walletsByID  map[string]*model.Wallet
	walletsByUID map[string]*model.Wallet
	txByID       map[string]*model.WalletTransaction
	txByIdempKey map[string]*model.WalletTransaction
	txByWallet   map[string][]*model.WalletTransaction
}

func newInMemoryWalletRepo() *inMemoryWalletRepo {
	return &inMemoryWalletRepo{
		walletsByID:  make(map[string]*model.Wallet),
		walletsByUID: make(map[string]*model.Wallet),
		txByID:       make(map[string]*model.WalletTransaction),
		txByIdempKey: make(map[string]*model.WalletTransaction),
		txByWallet:   make(map[string][]*model.WalletTransaction),
	}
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
				(params.Currency != "" && existing.Currency != params.Currency) {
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

	txRecord := &model.WalletTransaction{
		ID:              uuid.New().String(),
		WalletID:        w.ID,
		TransactionType: params.TransactionType,
		Amount:          amount,
		Currency:        w.Currency,
		BalanceBefore:   before,
		BalanceAfter:    after,
		ReferenceType:   params.ReferenceType,
		ReferenceID:     params.ReferenceID,
		IdempotencyKey:  params.IdempotencyKey,
		Description:     params.Description,
		CreatedAt:       now,
	}
	r.txByID[txRecord.ID] = txRecord
	if params.IdempotencyKey != "" {
		r.txByIdempKey[w.ID+":"+params.IdempotencyKey] = txRecord
	}
	r.txByWallet[w.ID] = append([]*model.WalletTransaction{txRecord}, r.txByWallet[w.ID]...)

	txCopy := *txRecord
	return cloneWallet(w), &txCopy, nil
}

func (r *inMemoryWalletRepo) ListWalletTransactions(ctx context.Context, walletID string, limit, offset int) ([]*model.WalletTransaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	items := r.txByWallet[walletID]
	if offset >= len(items) {
		return nil, nil
	}
	end := offset + limit
	if limit <= 0 || end > len(items) {
		end = len(items)
	}
	return items[offset:end], nil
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
	svc := service.NewWalletService(repo)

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

	// Customer CANNOT credit their own wallet directly
	if _, _, err := svc.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          500,
		Currency:        "INR",
		IdempotencyKey:  "alice-self-credit",
		RequesterUserID: aliceID,
		RequesterRole:   "CUSTOMER",
	}); err == nil {
		t.Fatal("expected Forbidden when customer credits own wallet")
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
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        aliceWallet.ID,
		Amount:          50,
		Currency:        "INR",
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
	if _, _, err := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        bobWallet.ID,
		Amount:          30,
		Currency:        "INR",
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
	svc := service.NewWalletService(repo)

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
		Amount:          50,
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
		Amount:          50,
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
		Amount:          50,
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
	_, _, err = svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:        w.ID,
		Amount:          500,
		Currency:        "INR",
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
	svc := service.NewWalletService(repo)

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
				Amount:          25,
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
			_, _, dErr := svc.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
				WalletID:        w.ID,
				Amount:          15,
				Currency:        "INR",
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

	expected := 1000 + float64(successCredits.Load())*25 - float64(successDebits.Load())*15
	if finalWallet.Balance != expected {
		t.Fatalf("concurrent balance mismatch: expected %v, got %v", expected, finalWallet.Balance)
	}
	if finalWallet.Balance < 0 {
		t.Fatalf("wallet balance went negative: %v", finalWallet.Balance)
	}
}
