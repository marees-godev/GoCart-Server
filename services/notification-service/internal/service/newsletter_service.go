package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/services/notification-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/notification-service/internal/repository"
)

type NewsletterService interface {
	Subscribe(ctx context.Context, email string, userID *string) (message string, alreadySubscribed bool, err error)
	SendDailyNewsletter(ctx context.Context) error
	Unsubscribe(ctx context.Context, token string) (string, error)
}

type newsletterService struct {
	repo            repository.NotificationRepository
	templateService TemplateService
	baseURL         string
	logger          *slog.Logger
}

func NewNewsletterService(repo repository.NotificationRepository, templateService TemplateService, baseURL string, logger *slog.Logger) NewsletterService {
	if baseURL == "" {
		baseURL = "https://gocart.com"
	}
	if logger == nil {
		logger = slog.Default()
	}

	return &newsletterService{
		repo:            repo,
		templateService: templateService,
		baseURL:         baseURL,
		logger:          logger,
	}
}

func (s *newsletterService) Subscribe(ctx context.Context, email string, userID *string) (string, bool, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if _, err := mail.ParseAddress(normEmail); err != nil {
		return "", false, errors.New("invalid email address format")
	}

	// Check if email already exists in DB
	existing, err := s.repo.GetNewsletterSubscriberByEmail(ctx, normEmail)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed checking subscriber by email", "email", normEmail, "error", err)
		return "", false, err
	}

	// If already actively subscribed, return friendly response
	if existing != nil && existing.Status == model.NewsletterStatusSubscribed {
		return "This email is already subscribed to the GoCart VIP Club!", true, nil
	}

	// Generate secure random 24-byte unsubscribe token (48 hex chars)
	tokenBytes := make([]byte, 24)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", false, fmt.Errorf("failed generating unsubscribe token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)

	// Save subscriber in database
	if existing != nil {
		// Reactivate previously unsubscribed email
		if _, err := s.repo.UpdateNewsletterSubscriberStatus(ctx, existing.ID, model.NewsletterStatusSubscribed, token); err != nil {
			return "", false, err
		}
	} else {
		// Insert brand new subscriber
		sub := &model.NewsletterSubscriber{
			Email:            normEmail,
			UserID:           userID,
			Status:           model.NewsletterStatusSubscribed,
			UnsubscribeToken: token,
		}
		if _, err := s.repo.CreateNewsletterSubscriber(ctx, sub); err != nil {
			return "", false, err
		}
	}

	// Enqueue Welcome Email Job (processed automatically by JobWorker)
	s.queueWelcomeEmail(ctx, normEmail, userID, token)

	return "Welcome to GoCart VIP Club! Check your inbox for your 10% discount code.", false, nil
}

func (s *newsletterService) queueWelcomeEmail(ctx context.Context, email string, userID *string, token string) {
	unsubscribedURL := fmt.Sprintf("%s/unsubscribe?token=%s", strings.TrimRight(s.baseURL, "/"), token)

	templateData := map[string]interface{}{
		"Email":          email,
		"DiscountCode":   "VIPWELCOME10",
		"UnsubscribeURL": unsubscribedURL,
		"Headline":       "You're in the GoCart VIP Club",
		"Message":        "Welcome aboard! As a VIP member, here is your exclusive 10% discount to use on your next order.",
	}

	subject := "🎉 Welcome to GoCart VIP Club — Here is your 10% OFF code!"
	content := fmt.Sprintf("Welcome to GoCart VIP Club! Use code VIPWELCOME10 for 10%% off. Unsubscribe: %s", unsubscribedURL)
	var templateID string

	if s.templateService != nil {
		tmpl, err := s.templateService.ResolveTemplateForChannel(ctx, "NewsletterSubscribed", "", model.ChannelEmail)
		if err == nil && tmpl != nil {
			templateID = tmpl.ID
			renderedSubject, renderedContent, rErr := s.templateService.Render(tmpl, templateData)
			if rErr == nil {
				subject = renderedSubject
				content = renderedContent
			}
		}
	}

	var channelID string
	if ch, chErr := s.repo.GetByCode(ctx, model.ChannelEmail); chErr == nil && ch != nil {
		channelID = ch.ID
	}

	job := &model.NotificationJob{
		EventID:     uuid.NewString(),
		UserID:      userID,
		ChannelID:   channelID,
		ChannelCode: model.ChannelEmail,
		TemplateID:  templateID,
		EventType:   "NewsletterSubscribed",
		Recipient:   email,
		Subject:     subject,
		Content:     content,
		Status:      model.JobStatusPending,
		MaxRetries:  3,
	}

	if err := s.repo.CreateJob(ctx, job); err != nil {
		s.logger.ErrorContext(ctx, "failed queueing newsletter welcome email job", "email", email, "error", err)
	}
}

func (s *newsletterService) SendDailyNewsletter(ctx context.Context) error {
	subscribers, err := s.repo.GetActiveSubscribers(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "failed fetching active subscribers for daily newsletter", "error", err)
		return err
	}

	if len(subscribers) == 0 {
		s.logger.InfoContext(ctx, "no active subscribers to send daily newsletter")
		return nil
	}

	var channelID string
	if ch, chErr := s.repo.GetByCode(ctx, model.ChannelEmail); chErr == nil && ch != nil {
		channelID = ch.ID
	}

	s.logger.InfoContext(ctx, "dispatching daily newsletter to subscribers", "count", len(subscribers))

	for _, sub := range subscribers {
		unsubscribeURL := fmt.Sprintf("%s/unsubscribe?token=%s", strings.TrimRight(s.baseURL, "/"), sub.UnsubscribeToken)

		templateData := map[string]interface{}{
			"Email":          sub.Email,
			"UnsubscribeURL": unsubscribeURL,
		}

		subject := "🔥 Today's Top Deals & Flash Drops on GoCart!"
		content := fmt.Sprintf("Check out today's exclusive discounts on GoCart! To unsubscribe: %s", unsubscribeURL)
		var templateID string

		// Resolve and render HTML template
		if s.templateService != nil {
			tmpl, tErr := s.templateService.ResolveTemplateForChannel(ctx, "DailyNewsletter", "", model.ChannelEmail)
			if tErr == nil && tmpl != nil {
				templateID = tmpl.ID
				renderedSubj, renderedContent, rErr := s.templateService.Render(tmpl, templateData)
				if rErr == nil {
					subject = renderedSubj
					content = renderedContent
				}
			}
		}

		dateStr := time.Now().Format("2006-01-02")
		jobEventID := fmt.Sprintf("daily-newsletter-%s-%s", sub.Email, dateStr)

		job := &model.NotificationJob{
			EventID:     jobEventID,
			ChannelID:   channelID,
			ChannelCode: model.ChannelEmail,
			TemplateID:  templateID,
			EventType:   "DailyNewsletter",
			Recipient:   sub.Email,
			Subject:     subject,
			Content:     content,
			Status:      model.JobStatusPending,
			MaxRetries:  3,
		}

		if err := s.repo.CreateJob(ctx, job); err != nil {
			if strings.Contains(err.Error(), "already exists") {
				s.logger.InfoContext(ctx, "daily newsletter already queued today for subscriber, skipping", "email", sub.Email, "event_id", jobEventID)
				continue
			}
			s.logger.ErrorContext(ctx, "failed queueing daily newsletter job", "email", sub.Email, "error", err)
		}
	}

	return nil
}

func (s *newsletterService) Unsubscribe(ctx context.Context, token string) (string, error) {
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return "", errors.New("unsubscribe token is required")
	}

	alreadyUnsubscribed, err := s.repo.UnsubscribeByToken(ctx, trimmedToken)
	if err != nil {
		s.logger.WarnContext(ctx, "failed unsubscribing token", "token", trimmedToken, "error", err)
		return "", err
	}

	if alreadyUnsubscribed {
		return "You are already unsubscribed from the GoCart VIP Club.", nil
	}

	return "You have been successfully unsubscribed from the GoCart VIP Club.", nil

}
