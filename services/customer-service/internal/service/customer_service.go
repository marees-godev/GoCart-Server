package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/repository"
)

var (
	ErrInvalidUserID      = errors.New("invalid user id")
	ErrInvalidCallbackID  = errors.New("invalid callback id")
	ErrInvalidPhoneNumber = errors.New("please enter a valid phone number with country code (e.g. +919876543210)")
	ErrPhoneMismatch      = errors.New("phone number must match your registered profile phone number")
	ErrDuplicateCallback  = errors.New("a callback request was already placed recently; please wait before trying again")
	ErrCallbackFailed     = errors.New("unable to initiate callback at this time")
	ErrInvalidWebhook     = errors.New("invalid webhook payload")
)

var e164Regex = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)

type UserPhoneLookup interface {
	GetPhoneNumber(ctx context.Context, userID string) (string, error)
}

type RequestCallbackInput struct {
	UserID      string
	PhoneNumber string
}

type CustomerService struct {
	repo            repository.CallbackRepository
	callClient      client.OutboundCallClient
	userLookup      UserPhoneLookup
	cooldownMinutes int
	log             *slog.Logger
}

func NewCustomerService(
	repo repository.CallbackRepository,
	callClient client.OutboundCallClient,
	userLookup UserPhoneLookup,
	cooldownMinutes int,
	log *slog.Logger,
) *CustomerService {
	if cooldownMinutes <= 0 {
		cooldownMinutes = 5
	}
	return &CustomerService{
		repo:            repo,
		callClient:      callClient,
		userLookup:      userLookup,
		cooldownMinutes: cooldownMinutes,
		log:             log,
	}
}

func (s *CustomerService) RequestCallback(ctx context.Context, input RequestCallbackInput) (*model.CallbackRequest, string, error) {
	userUUID, err := uuid.Parse(strings.TrimSpace(input.UserID))
	if err != nil {
		return nil, "", ErrInvalidUserID
	}

	phone := normalizePhoneNumber(input.PhoneNumber)
	if s.userLookup != nil {
		profilePhoneRaw, lookupErr := s.userLookup.GetPhoneNumber(ctx, userUUID.String())
		if lookupErr != nil && s.log != nil {
			s.log.Warn("Failed to look up user profile phone",
				slog.String("user_id", userUUID.String()),
				slog.Any("error", lookupErr),
			)
		}
		profilePhone := normalizePhoneNumber(profilePhoneRaw)
		if profilePhone != "" {
			if phone == "" {
				phone = profilePhone
			} else if !phonesMatch(phone, profilePhone) {
				return nil, "", ErrPhoneMismatch
			}
		}
	}
	if !e164Regex.MatchString(phone) {
		return nil, "", ErrInvalidPhoneNumber
	}

	since := time.Now().UTC().Add(-time.Duration(s.cooldownMinutes) * time.Minute)
	cb := &model.CallbackRequest{
		ID:          uuid.New(),
		UserID:      userUUID,
		PhoneNumber: phone,
		Status:      model.CallbackStatusPending,
	}

	created, err := s.repo.CreateIfNoRecentOrActiveCallback(ctx, cb, since)
	if err != nil {
		return nil, "", fmt.Errorf("create callback request: %w", err)
	}
	if !created {
		return nil, "", ErrDuplicateCallback
	}

	externalCallID, callErr := s.callClient.TriggerOutboundCall(ctx, phone, map[string]string{
		"callback_id": cb.ID.String(),
		"user_id":     userUUID.String(),
	})
	if callErr != nil {
		errText := "outbound call initiation failed"
		if updateErr := s.repo.UpdateCallResult(ctx, cb.ID, model.CallbackStatusFailed, nil, &errText); updateErr != nil {
			if s.log != nil {
				s.log.Error("Failed to update callback status to FAILED",
					slog.String("callback_id", cb.ID.String()),
					slog.String("user_id", userUUID.String()),
					slog.Any("error", updateErr),
				)
			}
		} else {
			cb.Status = model.CallbackStatusFailed
			cb.ErrorMessage = &errText
		}
		if s.log != nil {
			s.log.Error("Outbound callback initiation failed",
				slog.String("callback_id", cb.ID.String()),
				slog.String("user_id", userUUID.String()),
				slog.Any("error", callErr),
			)
		}
		return cb, "Failed to initiate callback. Please try again later.", ErrCallbackFailed
	}

	if err := s.repo.UpdateCallResult(ctx, cb.ID, model.CallbackStatusInitiated, &externalCallID, nil); err != nil {
		if s.log != nil {
			s.log.Error("Failed to update callback status to INITIATED",
				slog.String("callback_id", cb.ID.String()),
				slog.String("user_id", userUUID.String()),
				slog.Any("error", err),
			)
		}
		return nil, "", fmt.Errorf("update callback status: %w", err)
	}
	cb.Status = model.CallbackStatusInitiated
	cb.ExternalCallID = &externalCallID

	return cb, "Callback request accepted. You will receive a call from GoCart support shortly.", nil
}

func (s *CustomerService) GetCallbackStatus(ctx context.Context, callbackID, userID string) (*model.CallbackRequest, error) {
	cbUUID, err := uuid.Parse(strings.TrimSpace(callbackID))
	if err != nil {
		return nil, ErrInvalidCallbackID
	}
	userUUID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.GetByIDAndUserID(ctx, cbUUID, userUUID)
}

func (s *CustomerService) ListCallbacks(ctx context.Context, userID string, limit, offset int) ([]*model.CallbackRequest, error) {
	userUUID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.ListByUserID(ctx, userUUID, limit, offset)
}

func (s *CustomerService) ProcessBolnaWebhook(
	ctx context.Context,
	externalCallID, rawStatus, terminationReason string,
) (repository.WebhookUpdateResult, error) {
	callID := strings.TrimSpace(externalCallID)
	if callID == "" {
		return repository.WebhookUpdateResult{}, ErrInvalidWebhook
	}

	mappedStatus, ok := mapBolnaStatus(rawStatus)
	if !ok {
		if s.log != nil {
			s.log.Warn("Ignoring unrecognized Bolna webhook status",
				slog.String("external_call_id", callID),
				slog.String("raw_status", rawStatus),
			)
		}
		return repository.WebhookUpdateResult{}, nil
	}

	res, err := s.repo.RecordWebhookAndUpdateStatus(ctx, callID, mappedStatus, strings.TrimSpace(rawStatus), strings.TrimSpace(terminationReason))
	if err != nil {
		if s.log != nil {
			s.log.Error("Failed to process Bolna webhook",
				slog.String("external_call_id", callID),
				slog.String("status", string(mappedStatus)),
				slog.Any("error", err),
			)
		}
		return repository.WebhookUpdateResult{}, err
	}

	if res.UnknownCall && s.log != nil {
		s.log.Warn("Received Bolna webhook for unknown call reference",
			slog.String("external_call_id", callID),
			slog.String("status", string(mappedStatus)),
		)
	}
	return res, nil
}

func mapBolnaStatus(raw string) (model.CallbackStatus, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "scheduled", "prepared", "queued", "rescheduled", "initiated":
		return model.CallbackStatusInitiating, true
	case "ringing":
		return model.CallbackStatusRinging, true
	case "in-progress", "call-disconnected":
		return model.CallbackStatusInProgress, true
	case "completed":
		return model.CallbackStatusCompleted, true
	case "no-answer":
		return model.CallbackStatusNoAnswer, true
	case "busy":
		return model.CallbackStatusBusy, true
	case "canceled", "cancelled":
		return model.CallbackStatusCancelled, true
	case "failed", "stopped", "error", "balance-low":
		return model.CallbackStatusFailed, true
	default:
		return "", false
	}
}

func phonesMatch(submitted, profile string) bool {
	if submitted == profile {
		return true
	}
	sDigits := strings.TrimPrefix(submitted, "+")
	pDigits := strings.TrimPrefix(profile, "+")
	if len(pDigits) == 10 && len(sDigits) > 10 && strings.HasSuffix(sDigits, pDigits) {
		return true
	}
	return false
}

func normalizePhoneNumber(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	for i, r := range trimmed {
		if r == '+' && i == 0 {
			b.WriteRune(r)
		} else if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
