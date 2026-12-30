package repository

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
)

type BalanceUpdateParams struct {
	WalletID             string
	UserID               string
	TransactionReference string
	TransactionType      model.WalletTransactionType
	Amount               float64
	Currency             string
	Reason               string
	OrderID              string
	PaymentID            string
	ReferenceType        string
	ReferenceID          string
	IdempotencyKey       string
	Description          string
}

type WalletRepository interface {
	CreateWallet(ctx context.Context, wallet *model.Wallet) error
	GetWalletByID(ctx context.Context, id string) (*model.Wallet, error)
	GetWalletByUserID(ctx context.Context, userID string) (*model.Wallet, error)
	UpdateWalletStatus(ctx context.Context, id string, status model.WalletStatus) (*model.Wallet, error)
	ApplyBalanceUpdate(ctx context.Context, params BalanceUpdateParams) (*model.Wallet, *model.WalletTransaction, error)
	ListWalletTransactions(ctx context.Context, walletID string, limit, offset int) ([]*model.WalletTransaction, error)
	ListWalletTransactionsPaginated(ctx context.Context, walletID string, limit, offset int, txType model.WalletTransactionType) (*model.WalletTransactionPage, error)
}

type pgWalletRepository struct {
	pool *pgxpool.Pool
}

func NewWalletRepository(pool *pgxpool.Pool) WalletRepository {
	return &pgWalletRepository{pool: pool}
}

func (r *pgWalletRepository) CreateWallet(ctx context.Context, w *model.Wallet) error {
	if w == nil {
		return appErrors.BadRequest("wallet model cannot be nil")
	}
	if _, err := uuid.Parse(w.UserID); err != nil {
		return appErrors.BadRequest("valid user_id UUID is required")
	}

	status := w.Status
	if status == "" {
		status = model.WalletStatusActive
	}

	var idParam *string
	if w.ID != "" {
		if _, err := uuid.Parse(w.ID); err == nil {
			idParam = &w.ID
		}
	}

	var activatedAt *time.Time
	var deactivatedAt *time.Time
	now := time.Now().UTC()
	if status == model.WalletStatusActive {
		activatedAt = &now
	} else {
		deactivatedAt = &now
	}

	query := `
		INSERT INTO wallets (
			id,
			user_id,
			balance,
			currency,
			status,
			version,
			activated_at,
			deactivated_at,
			created_at,
			updated_at
		) VALUES (
			COALESCE(NULLIF($1::text, '')::uuid, gen_random_uuid()),
			$2::uuid,
			$3,
			$4::text,
			$5::wallet_status,
			1,
			$6,
			$7,
			NOW(),
			NOW()
		)
		RETURNING id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
	`

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return appErrors.Internal(err, "failed to begin create wallet transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	initialBalance := model.RoundAmount(w.Balance)

	err = tx.QueryRow(ctx, query,
		idParam,
		w.UserID,
		initialBalance,
		w.Currency,
		string(status),
		activatedAt,
		deactivatedAt,
	).Scan(
		&w.ID,
		&w.Balance,
		&w.Currency,
		&w.Status,
		&w.Version,
		&w.ActivatedAt,
		&w.DeactivatedAt,
		&w.CreatedAt,
		&w.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return appErrors.Conflict("wallet already exists for customer")
		}
		slog.ErrorContext(ctx, "failed to create wallet", "user_id", w.UserID, "error", err)
		return appErrors.Internal(err, "failed to create wallet")
	}

	if initialBalance > 0 {
		txRef := model.GenerateTransactionReference()
		idempKey := "initial-deposit-" + w.ID
		insertInitialTx := `
			INSERT INTO wallet_transactions (
				wallet_id,
				transaction_reference,
				transaction_type,
				amount,
				currency,
				balance_before,
				balance_after,
				reason,
				reference_type,
				idempotency_key,
				description,
				created_at
			) VALUES (
				$1::uuid,
				$2::text,
				'CREDIT'::wallet_transaction_type,
				$3,
				$4::text,
				0,
				$3,
				'Initial wallet balance',
				'INITIAL_DEPOSIT',
				$5::text,
				'Initial wallet balance',
				NOW()
			)
		`
		if _, err := tx.Exec(ctx, insertInitialTx, w.ID, txRef, initialBalance, w.Currency, idempKey); err != nil {
			return appErrors.Internal(err, "failed to record initial wallet transaction")
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return appErrors.Internal(err, "failed to commit wallet creation")
	}

	return nil
}

func (r *pgWalletRepository) GetWalletByID(ctx context.Context, id string) (*model.Wallet, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, appErrors.BadRequest("valid wallet id UUID is required")
	}

	query := `
		SELECT id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
		FROM wallets
		WHERE id = $1::uuid
	`
	return r.scanWallet(ctx, r.pool.QueryRow(ctx, query, id))
}

func (r *pgWalletRepository) GetWalletByUserID(ctx context.Context, userID string) (*model.Wallet, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, appErrors.BadRequest("valid user_id UUID is required")
	}

	query := `
		SELECT id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
		FROM wallets
		WHERE user_id = $1::uuid
	`
	return r.scanWallet(ctx, r.pool.QueryRow(ctx, query, userID))
}

func (r *pgWalletRepository) UpdateWalletStatus(ctx context.Context, id string, status model.WalletStatus) (*model.Wallet, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, appErrors.BadRequest("valid wallet id UUID is required")
	}
	if !status.IsValid() {
		return nil, appErrors.BadRequest("invalid wallet status")
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to begin transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockQuery := `
		SELECT id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
		FROM wallets
		WHERE id = $1::uuid
		FOR UPDATE
	`
	w, err := r.scanWallet(ctx, tx.QueryRow(ctx, lockQuery, id))
	if err != nil {
		return nil, err
	}

	if w.Status == status {
		if err := tx.Commit(ctx); err != nil {
			return nil, appErrors.Internal(err, "failed to commit transaction")
		}
		return w, nil
	}

	updateQuery := `
		UPDATE wallets
		SET status = $1::wallet_status,
		    activated_at = CASE WHEN $1::text = 'ACTIVE' THEN NOW() ELSE activated_at END,
		    deactivated_at = CASE WHEN $1::text = 'INACTIVE' THEN NOW() ELSE deactivated_at END,
		    version = version + 1,
		    updated_at = NOW()
		WHERE id = $2::uuid AND version = $3
		RETURNING id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
	`
	updated, err := r.scanWallet(ctx, tx.QueryRow(ctx, updateQuery, string(status), id, w.Version))
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, appErrors.Internal(err, "failed to commit wallet status update")
	}

	return updated, nil
}

func (r *pgWalletRepository) ApplyBalanceUpdate(ctx context.Context, params BalanceUpdateParams) (*model.Wallet, *model.WalletTransaction, error) {
	if params.Amount <= 0 {
		return nil, nil, appErrors.BadRequest("amount must be greater than zero")
	}
	if !params.TransactionType.IsValid() {
		return nil, nil, appErrors.BadRequest("invalid wallet transaction type")
	}
	if params.OrderID != "" {
		parsed, err := uuid.Parse(params.OrderID)
		if err != nil {
			return nil, nil, appErrors.BadRequest("valid order_id UUID is required")
		}
		params.OrderID = parsed.String()
	}
	if params.PaymentID != "" {
		parsed, err := uuid.Parse(params.PaymentID)
		if err != nil {
			return nil, nil, appErrors.BadRequest("valid payment_id UUID is required")
		}
		params.PaymentID = parsed.String()
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, nil, appErrors.Internal(err, "failed to begin balance update transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockQuery string
	var lockArg string
	if params.WalletID != "" {
		if _, err := uuid.Parse(params.WalletID); err != nil {
			return nil, nil, appErrors.BadRequest("valid wallet id UUID is required")
		}
		lockQuery = `
			SELECT id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
			FROM wallets
			WHERE id = $1::uuid
			FOR UPDATE
		`
		lockArg = params.WalletID
	} else {
		if _, err := uuid.Parse(params.UserID); err != nil {
			return nil, nil, appErrors.BadRequest("valid user_id UUID is required")
		}
		lockQuery = `
			SELECT id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
			FROM wallets
			WHERE user_id = $1::uuid
			FOR UPDATE
		`
		lockArg = params.UserID
	}

	w, err := r.scanWallet(ctx, tx.QueryRow(ctx, lockQuery, lockArg))
	if err != nil {
		return nil, nil, err
	}

	amount := model.RoundAmount(params.Amount)

	if params.IdempotencyKey != "" {
		existingTx, err := r.getTransactionByWalletAndIdempotencyKeyTx(ctx, tx, w.ID, params.IdempotencyKey)
		if err == nil && existingTx != nil {
			if existingTx.TransactionType != params.TransactionType ||
				existingTx.Amount != amount ||
				(params.Currency != "" && existingTx.Currency != params.Currency) ||
				existingTx.OrderID != params.OrderID ||
				existingTx.PaymentID != params.PaymentID {
				return nil, nil, appErrors.Conflict("idempotency key already used for a different wallet operation")
			}
			if cErr := tx.Commit(ctx); cErr != nil {
				return nil, nil, appErrors.Internal(cErr, "failed to commit idempotent lookup")
			}
			return w, existingTx, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, appErrors.Internal(err, "failed to check wallet idempotency key")
		}
	}

	if w.Status != model.WalletStatusActive {
		return nil, nil, appErrors.Conflict("wallet is inactive")
	}
	if params.Currency != "" && w.Currency != params.Currency {
		return nil, nil, appErrors.BadRequest("currency mismatch: wallet uses " + w.Currency)
	}

	if params.TransactionType == model.WalletTransactionDebit && params.OrderID != "" {
		var alreadyDebited bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM wallet_transactions
				WHERE order_id = $1::uuid AND transaction_type = 'DEBIT'
			)
		`, params.OrderID).Scan(&alreadyDebited); err != nil {
			return nil, nil, appErrors.Internal(err, "failed to verify existing order debit")
		}
		if alreadyDebited {
			return nil, nil, appErrors.Conflict("order has already been debited from a wallet")
		}
	}

	if params.TransactionType == model.WalletTransactionCredit && params.PaymentID != "" {
		var alreadyCredited bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM wallet_transactions
				WHERE payment_id = $1::uuid AND transaction_type = 'CREDIT'
			)
		`, params.PaymentID).Scan(&alreadyCredited); err != nil {
			return nil, nil, appErrors.Internal(err, "failed to verify existing payment credit")
		}
		if alreadyCredited {
			return nil, nil, appErrors.Conflict("payment has already been credited to a wallet")
		}
	}

	balanceBefore := model.RoundAmount(w.Balance)
	var balanceAfter float64

	switch params.TransactionType {
	case model.WalletTransactionCredit, model.WalletTransactionRefund:
		balanceAfter = model.RoundAmount(balanceBefore + amount)
	case model.WalletTransactionDebit:
		if balanceBefore < amount {
			return nil, nil, appErrors.BadRequest("insufficient wallet balance")
		}
		balanceAfter = model.RoundAmount(balanceBefore - amount)
	default:
		return nil, nil, appErrors.BadRequest("unsupported transaction type for balance update")
	}

	updateQuery := `
		UPDATE wallets
		SET balance = $1,
		    version = version + 1,
		    updated_at = NOW()
		WHERE id = $2::uuid AND version = $3
		RETURNING id, user_id, balance, currency, status, version, activated_at, deactivated_at, created_at, updated_at
	`
	updatedWallet, err := r.scanWallet(ctx, tx.QueryRow(ctx, updateQuery, balanceAfter, w.ID, w.Version))
	if err != nil {
		return nil, nil, err
	}

	txRef := strings.TrimSpace(params.TransactionReference)
	if txRef == "" {
		txRef = model.GenerateTransactionReference()
	}

	txRecord := &model.WalletTransaction{
		WalletID:             w.ID,
		TransactionReference: txRef,
		TransactionType:      params.TransactionType,
		Amount:               amount,
		Currency:             w.Currency,
		BalanceBefore:        balanceBefore,
		BalanceAfter:         balanceAfter,
		Reason:               params.Reason,
		OrderID:              params.OrderID,
		PaymentID:            params.PaymentID,
		ReferenceType:        params.ReferenceType,
		ReferenceID:          params.ReferenceID,
		IdempotencyKey:       params.IdempotencyKey,
		Description:          params.Description,
	}

	insertTxQuery := `
		INSERT INTO wallet_transactions (
			wallet_id,
			transaction_reference,
			transaction_type,
			amount,
			currency,
			balance_before,
			balance_after,
			reason,
			order_id,
			payment_id,
			reference_type,
			reference_id,
			idempotency_key,
			description,
			created_at
		) VALUES (
			$1::uuid,
			$2::text,
			$3::wallet_transaction_type,
			$4,
			$5::text,
			$6,
			$7,
			NULLIF($8::text, ''),
			NULLIF($9::text, '')::uuid,
			NULLIF($10::text, '')::uuid,
			NULLIF($11::text, ''),
			NULLIF($12::text, ''),
			NULLIF($13::text, ''),
			NULLIF($14::text, ''),
			NOW()
		)
		RETURNING id, created_at
	`
	err = tx.QueryRow(ctx, insertTxQuery,
		txRecord.WalletID,
		txRecord.TransactionReference,
		string(txRecord.TransactionType),
		txRecord.Amount,
		txRecord.Currency,
		txRecord.BalanceBefore,
		txRecord.BalanceAfter,
		txRecord.Reason,
		txRecord.OrderID,
		txRecord.PaymentID,
		txRecord.ReferenceType,
		txRecord.ReferenceID,
		txRecord.IdempotencyKey,
		txRecord.Description,
	).Scan(&txRecord.ID, &txRecord.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "credit_payment_id") {
				return nil, nil, appErrors.Conflict("payment has already been credited to a wallet")
			}
			if strings.Contains(pgErr.ConstraintName, "debit_order_id") {
				return nil, nil, appErrors.Conflict("order has already been debited from a wallet")
			}
			return nil, nil, appErrors.Conflict("duplicate wallet transaction reference or idempotency key")
		}
		return nil, nil, appErrors.Internal(err, "failed to record wallet transaction")
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, appErrors.Internal(err, "failed to commit wallet balance update")
	}

	return updatedWallet, txRecord, nil
}

func (r *pgWalletRepository) ListWalletTransactions(ctx context.Context, walletID string, limit, offset int) ([]*model.WalletTransaction, error) {
	page, err := r.ListWalletTransactionsPaginated(ctx, walletID, limit, offset, "")
	if err != nil {
		return nil, err
	}
	return page.Transactions, nil
}

func (r *pgWalletRepository) ListWalletTransactionsPaginated(ctx context.Context, walletID string, limit, offset int, txType model.WalletTransactionType) (*model.WalletTransactionPage, error) {
	if _, err := uuid.Parse(walletID); err != nil {
		return nil, appErrors.BadRequest("valid wallet id UUID is required")
	}
	if txType != "" && !txType.IsValid() {
		return nil, appErrors.BadRequest("invalid wallet transaction type filter")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	var totalCount int
	var countErr error
	if txType != "" {
		countErr = r.pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM wallet_transactions
			WHERE wallet_id = $1::uuid AND transaction_type = $2::wallet_transaction_type
		`, walletID, string(txType)).Scan(&totalCount)
	} else {
		countErr = r.pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM wallet_transactions
			WHERE wallet_id = $1::uuid
		`, walletID).Scan(&totalCount)
	}
	if countErr != nil {
		return nil, appErrors.Internal(countErr, "failed to count wallet transactions")
	}

	var rows pgx.Rows
	var err error
	if txType != "" {
		rows, err = r.pool.Query(ctx, `
			SELECT id, wallet_id, transaction_reference, transaction_type, amount, currency,
			       balance_before, balance_after,
			       COALESCE(reason, ''), COALESCE(order_id::text, ''), COALESCE(payment_id::text, ''),
			       COALESCE(reference_type, ''), COALESCE(reference_id, ''), COALESCE(idempotency_key, ''),
			       COALESCE(description, ''), created_at
			FROM wallet_transactions
			WHERE wallet_id = $1::uuid AND transaction_type = $2::wallet_transaction_type
			ORDER BY created_at DESC, id DESC
			LIMIT $3 OFFSET $4
		`, walletID, string(txType), limit, offset)
	} else {
		rows, err = r.pool.Query(ctx, `
			SELECT id, wallet_id, transaction_reference, transaction_type, amount, currency,
			       balance_before, balance_after,
			       COALESCE(reason, ''), COALESCE(order_id::text, ''), COALESCE(payment_id::text, ''),
			       COALESCE(reference_type, ''), COALESCE(reference_id, ''), COALESCE(idempotency_key, ''),
			       COALESCE(description, ''), created_at
			FROM wallet_transactions
			WHERE wallet_id = $1::uuid
			ORDER BY created_at DESC, id DESC
			LIMIT $2 OFFSET $3
		`, walletID, limit, offset)
	}
	if err != nil {
		return nil, appErrors.Internal(err, "failed to list wallet transactions")
	}
	defer rows.Close()

	result := make([]*model.WalletTransaction, 0)
	for rows.Next() {
		item := &model.WalletTransaction{}
		if err := rows.Scan(
			&item.ID,
			&item.WalletID,
			&item.TransactionReference,
			&item.TransactionType,
			&item.Amount,
			&item.Currency,
			&item.BalanceBefore,
			&item.BalanceAfter,
			&item.Reason,
			&item.OrderID,
			&item.PaymentID,
			&item.ReferenceType,
			&item.ReferenceID,
			&item.IdempotencyKey,
			&item.Description,
			&item.CreatedAt,
		); err != nil {
			return nil, appErrors.Internal(err, "failed to scan wallet transaction")
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, appErrors.Internal(err, "error iterating wallet transactions")
	}

	return &model.WalletTransactionPage{
		Transactions: result,
		TotalCount:   totalCount,
		Limit:        limit,
		Offset:       offset,
		HasMore:      offset+len(result) < totalCount,
	}, nil
}

func (r *pgWalletRepository) scanWallet(ctx context.Context, row pgx.Row) (*model.Wallet, error) {
	w := &model.Wallet{}
	err := row.Scan(
		&w.ID,
		&w.UserID,
		&w.Balance,
		&w.Currency,
		&w.Status,
		&w.Version,
		&w.ActivatedAt,
		&w.DeactivatedAt,
		&w.CreatedAt,
		&w.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, appErrors.NotFound("wallet not found")
		}
		slog.ErrorContext(ctx, "failed to scan wallet row", "error", err)
		return nil, appErrors.Internal(err, "failed to query wallet")
	}
	return w, nil
}

func (r *pgWalletRepository) getTransactionByWalletAndIdempotencyKeyTx(ctx context.Context, tx pgx.Tx, walletID, key string) (*model.WalletTransaction, error) {
	query := `
		SELECT id, wallet_id, transaction_reference, transaction_type, amount, currency,
		       balance_before, balance_after,
		       COALESCE(reason, ''), COALESCE(order_id::text, ''), COALESCE(payment_id::text, ''),
		       COALESCE(reference_type, ''), COALESCE(reference_id, ''), COALESCE(idempotency_key, ''),
		       COALESCE(description, ''), created_at
		FROM wallet_transactions
		WHERE wallet_id = $1::uuid AND idempotency_key = $2::text
	`
	item := &model.WalletTransaction{}
	err := tx.QueryRow(ctx, query, walletID, key).Scan(
		&item.ID,
		&item.WalletID,
		&item.TransactionReference,
		&item.TransactionType,
		&item.Amount,
		&item.Currency,
		&item.BalanceBefore,
		&item.BalanceAfter,
		&item.Reason,
		&item.OrderID,
		&item.PaymentID,
		&item.ReferenceType,
		&item.ReferenceID,
		&item.IdempotencyKey,
		&item.Description,
		&item.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return item, nil
}
