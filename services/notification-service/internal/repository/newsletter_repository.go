package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/marees-godev/GoCart-Server/services/notification-service/internal/model"
)

func (r *notificationRepository) GetNewsletterSubscriberByEmail(ctx context.Context, email string) (*model.NewsletterSubscriber, error) {
	query := `
		SELECT id, email, user_id, status, unsubscribe_token, 
		subscribed_at, unsubscribed_at, created_at, updated_at FROM newsletter_subscribers
		WHERE email = $1;
	`

	var sub model.NewsletterSubscriber
	err := r.pool.QueryRow(ctx, query, email).Scan(&sub.ID, &sub.Email, &sub.UserID, &sub.Status, &sub.UnsubscribeToken, &sub.SubscribedAt, &sub.UnsubscribedAt, &sub.CreatedAt, &sub.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &sub, nil
}

func (r *notificationRepository) CreateNewsletterSubscriber(ctx context.Context, sub *model.NewsletterSubscriber) (*model.NewsletterSubscriber, error) {
	now := time.Now()
	query := `
		INSERT INTO newsletter_subscribers (email, user_id, status, unsubscribe_token, subscribed_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5, $5)
		RETURNING id, email, user_id, status, unsubscribe_token, subscribed_at, unsubscribed_at, created_at, updated_at;
	`

	var created model.NewsletterSubscriber
	err := r.pool.QueryRow(ctx, query, sub.Email, sub.UserID, sub.Status, sub.UnsubscribeToken, now).Scan(
		&created.ID, &created.Email, &created.UserID, &created.Status, &created.UnsubscribeToken, &created.SubscribedAt, &created.UnsubscribedAt, &created.CreatedAt, &created.UpdatedAt)

	if err != nil {
		return nil, err
	}

	return &created, nil
}

func (r *notificationRepository) UpdateNewsletterSubscriberStatus(ctx context.Context, id string, status model.NewsletterStatus, token string) (*model.NewsletterSubscriber, error) {
	now := time.Now()
	query := `
		UPDATE newsletter_subscribers
		SET status = $1, unsubscribe_token = $2, subscribed_at = $3,
		unsubscribed_at = NULL, updated_at = $3
		WHERE id = $4
		RETURNING id, email, user_id, status, unsubscribe_token, subscribed_at,
		unsubscribed_at, created_at, updated_at;	
	`

	var updated model.NewsletterSubscriber
	err := r.pool.QueryRow(ctx, query, status, token, now, id).Scan(
		&updated.ID, &updated.Email, &updated.UserID, &updated.Status, &updated.UnsubscribeToken,
		&updated.SubscribedAt, &updated.UnsubscribedAt, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (r *notificationRepository) GetActiveSubscribers(ctx context.Context) ([]*model.NewsletterSubscriber, error) {
	query := `
		SELECT id, email, status, unsubscribe_token
		FROM newsletter_subscribers
		WHERE status = 'SUBSCRIBED';
	`

	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var subscribers []*model.NewsletterSubscriber
	for rows.Next() {
		var s model.NewsletterSubscriber
		if err := rows.Scan(&s.ID, &s.Email, &s.Status, &s.UnsubscribeToken); err != nil {
			return nil, err
		}
		subscribers = append(subscribers, &s)
	}
	return subscribers, nil
}

func (r *notificationRepository) UnsubscribeByToken(ctx context.Context, token string) (bool, error) {
	var currentStatus string
	err := r.pool.QueryRow(ctx, "SELECT status FROM newsletter_subscribers WHERE unsubscribe_token = $1", token).Scan(&currentStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, errors.New("invalid unsubscribe token")
		}
		return false, err
	}

	if currentStatus == string(model.NewsletterStatusUnsubscribed) {
		return true, nil
	}

	now := time.Now()
	query := `
		UPDATE newsletter_subscribers
		SET status = 'UNSUBSCRIBED', unsubscribed_at = $1, updated_at = $1
		WHERE unsubscribe_token = $2;
	`

	_, err = r.pool.Exec(ctx, query, now, token)
	if err != nil {
		return false, err
	}
	return false, nil
}