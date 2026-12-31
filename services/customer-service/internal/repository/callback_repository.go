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

type WebhookUpdateResult struct {
	Processed   bool
	Duplicate   bool
	UnknownCall bool
	Status      model.CallbackStatus
}

type CallbackRepository interface {
	CreateIfNoRecentOrActiveCallback(ctx context.Context, req *model.CallbackRequest, since time.Time) (bool, error)
	UpdateCallResult(ctx context.Context, id uuid.UUID, status model.CallbackStatus, externalCallID *string, errMsg *string) error
	GetByIDAndUserID(ctx context.Context, id, userID uuid.UUID) (*model.CallbackRequest, error)
	ListByUserID(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*model.CallbackRequest, error)
	RecordWebhookAndUpdateStatus(
		ctx context.Context,
		externalCallID string,
		newStatus model.CallbackStatus,
		rawStatus, terminationReason string,
	) (WebhookUpdateResult, error)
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
				status IN ('PENDING', 'REQUESTED', 'INITIATING', 'INITIATED', 'RINGING', 'IN_PROGRESS')
				OR (created_at >= $2 AND status NOT IN ('FAILED', 'NO_ANSWER', 'BUSY', 'CANCELLED'))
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

func (r *pgCallbackRepository) ListByUserID(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*model.CallbackRequest, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	query := `
		SELECT id, user_id, phone_number, status::text, external_call_id,
		       error_message, created_at, updated_at
		FROM callback_requests
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.pool.Query(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []*model.CallbackRequest
	for rows.Next() {
		var item model.CallbackRequest
		var statusStr string
		if err := rows.Scan(
			&item.ID,
			&item.UserID,
			&item.PhoneNumber,
			&statusStr,
			&item.ExternalCallID,
			&item.ErrorMessage,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.Status = model.CallbackStatus(statusStr)
		items = append(items, &item)
	}
	return items, rows.Err()
}

func (r *pgCallbackRepository) RecordWebhookAndUpdateStatus(
	ctx context.Context,
	externalCallID string,
	newStatus model.CallbackStatus,
	rawStatus, terminationReason string,
) (WebhookUpdateResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return WebhookUpdateResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var callbackID uuid.UUID
	var currentStatusStr string
	selectQuery := `
		SELECT id, status::text
		FROM callback_requests
		WHERE external_call_id = $1
		FOR UPDATE
	`
	if err := tx.QueryRow(ctx, selectQuery, externalCallID).Scan(&callbackID, &currentStatusStr); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WebhookUpdateResult{UnknownCall: true}, nil
		}
		return WebhookUpdateResult{}, err
	}

	currentStatus := model.CallbackStatus(currentStatusStr)

	insertEventQuery := `
		INSERT INTO callback_webhook_events (
			callback_id, external_call_id, event_status, raw_status, termination_reason
		) VALUES ($1, $2, $3, $4, NULLIF($5, ''))
		ON CONFLICT (external_call_id, event_status) DO NOTHING
	`
	tag, err := tx.Exec(ctx, insertEventQuery, callbackID, externalCallID, string(newStatus), rawStatus, terminationReason)
	if err != nil {
		return WebhookUpdateResult{}, err
	}
	if tag.RowsAffected() == 0 {
		return WebhookUpdateResult{Duplicate: true, Status: currentStatus}, nil
	}

	finalStatus := currentStatus
	if currentStatus.CanTransitionTo(newStatus) {
		updateQuery := `
			UPDATE callback_requests
			SET status = $2,
			    error_message = COALESCE(NULLIF($3, ''), error_message),
			    updated_at = NOW()
			WHERE id = $1
		`
		errText := ""
		if newStatus == model.CallbackStatusFailed || newStatus == model.CallbackStatusNoAnswer || newStatus == model.CallbackStatusBusy {
			errText = terminationReason
		}
		if _, err := tx.Exec(ctx, updateQuery, callbackID, string(newStatus), errText); err != nil {
			return WebhookUpdateResult{}, err
		}
		finalStatus = newStatus
	}

	if err := tx.Commit(ctx); err != nil {
		return WebhookUpdateResult{}, err
	}
	return WebhookUpdateResult{Processed: true, Status: finalStatus}, nil
}
