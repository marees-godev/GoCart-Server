package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/model"
)

var ErrCallbackNotFound = errors.New("callback request not found")

type CallbackRepository interface {
	CreateIfNoRecentOrActiveCallback(ctx context.Context, req *model.CallbackRequest, since time.Time) (bool, error)
	UpdateCallResult(ctx context.Context, id uuid.UUID, status model.CallbackStatus, externalCallID *string, errMsg *string) error
	GetByIDAndUserID(ctx context.Context, id, userID uuid.UUID) (*model.CallbackRequest, error)
}

type pgCallbackRepository struct {
	pool *pgxpool.Pool
}

func NewCallbackRepository(pool *pgxpool.Pool) CallbackRepository {
	return &pgCallbackRepository{pool: pool}
}

func (r *pgCallbackRepository) CreateIfNoRecentOrActiveCallback(
	ctx context.Context,
	req *model.CallbackRequest,
	since time.Time,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize concurrent callback requests per user to prevent cooldown bypasses.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, req.UserID.String()); err != nil {
		return false, err
	}

	var exists bool
	checkQuery := `
		SELECT EXISTS (
			SELECT 1
			FROM callback_requests
			WHERE user_id = $1
			  AND (
				status IN ('PENDING', 'IN_PROGRESS')
				OR (created_at >= $2 AND status NOT IN ('FAILED', 'CANCELLED'))
			  )
		)
	`
	if err := tx.QueryRow(ctx, checkQuery, req.UserID, since).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}

	insertQuery := `
		INSERT INTO callback_requests (
			id, user_id, phone_number, status, external_call_id, error_message
		) VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at, updated_at
	`
	if err := tx.QueryRow(
		ctx,
		insertQuery,
		req.ID,
		req.UserID,
		req.PhoneNumber,
		string(req.Status),
		req.ExternalCallID,
		req.ErrorMessage,
	).Scan(&req.CreatedAt, &req.UpdatedAt); err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (r *pgCallbackRepository) UpdateCallResult(
	ctx context.Context,
	id uuid.UUID,
	status model.CallbackStatus,
	externalCallID *string,
	errMsg *string,
) error {
	query := `
		UPDATE callback_requests
		SET status = $2,
		    external_call_id = COALESCE($3, external_call_id),
		    error_message = $4,
		    updated_at = NOW()
		WHERE id = $1
	`
	tag, err := r.pool.Exec(ctx, query, id, string(status), externalCallID, errMsg)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallbackNotFound
	}
	return nil
}

func (r *pgCallbackRepository) GetByIDAndUserID(ctx context.Context, id, userID uuid.UUID) (*model.CallbackRequest, error) {
	query := `
		SELECT id, user_id, phone_number, status::text, external_call_id,
		       error_message, created_at, updated_at
		FROM callback_requests
		WHERE id = $1 AND user_id = $2
	`
	var item model.CallbackRequest
	var statusStr string
	err := r.pool.QueryRow(ctx, query, id, userID).Scan(
		&item.ID,
		&item.UserID,
		&item.PhoneNumber,
		&statusStr,
		&item.ExternalCallID,
		&item.ErrorMessage,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCallbackNotFound
		}
		return nil, err
	}
	item.Status = model.CallbackStatus(statusStr)
	return &item, nil
}
