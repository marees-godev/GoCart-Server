package repository_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/repository"
)

func TestLiveDatabaseWalletConcurrencyAndLifecycle(t *testing.T) {
	_ = godotenv.Load("../../.env")
	_ = godotenv.Load(".env")
	dbURL := os.Getenv("PAYMENT_SERVICE_DATABASE_URL")
	if dbURL == "" {
		t.Skip("Skipping live database test: PAYMENT_SERVICE_DATABASE_URL not configured")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Skipf("skipping live database test: failed to initialize pool: %v", err)
		return
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		t.Skipf("skipping live database test: database unreachable: %v", err)
		return
	}

	repo := repository.NewWalletRepository(pool)
	userID := uuid.New().String()

	w := &model.Wallet{
		UserID:   userID,
		Balance:  500.00,
		Currency: "INR",
		Status:   model.WalletStatusActive,
	}
	if err := repo.CreateWallet(ctx, w); err != nil {
		t.Fatalf("CreateWallet failed: %v", err)
	}

	defer func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM wallet_transactions WHERE wallet_id = $1::uuid", w.ID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM wallets WHERE id = $1::uuid", w.ID)
	}()

	const workers = 10
	var wg sync.WaitGroup
	var credits atomic.Int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		idx := i
		go func() {
			defer wg.Done()
			_, _, err := repo.ApplyBalanceUpdate(ctx, repository.BalanceUpdateParams{
				WalletID:        w.ID,
				TransactionType: model.WalletTransactionCredit,
				Amount:          10.00,
				Currency:        "INR",
				IdempotencyKey:  fmt.Sprintf("live-credit-%s-%d", w.ID, idx),
			})
			if err == nil {
				credits.Add(1)
			}
		}()
	}
	wg.Wait()

	got, err := repo.GetWalletByID(ctx, w.ID)
	if err != nil {
		t.Fatalf("GetWalletByID failed: %v", err)
	}
	expected := 500.00 + float64(credits.Load())*10.00
	if got.Balance != expected {
		t.Fatalf("expected balance %v, got %v", expected, got.Balance)
	}

	// Verify immutability trigger blocks UPDATE and DELETE on wallet_transactions
	page, err := repo.ListWalletTransactionsPaginated(ctx, w.ID, 100, 0, "")
	if err != nil {
		t.Fatalf("ListWalletTransactionsPaginated failed: %v", err)
	}
	if page.TotalCount != int(credits.Load())+1 {
		t.Fatalf("expected %d ledger rows, got %d", credits.Load()+1, page.TotalCount)
	}
	if len(page.Transactions) > 0 {
		txID := page.Transactions[0].ID
		if _, uErr := pool.Exec(ctx, "UPDATE wallet_transactions SET amount = 999 WHERE id = $1::uuid", txID); uErr == nil {
			t.Fatal("expected immutability trigger to reject UPDATE on wallet_transactions")
		}
		if _, dErr := pool.Exec(ctx, "DELETE FROM wallet_transactions WHERE id = $1::uuid", txID); dErr == nil {
			t.Fatal("expected immutability trigger to reject DELETE on wallet_transactions")
		}
	}
}
