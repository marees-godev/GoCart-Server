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
	ErrInvalidPhoneNumber = errors.New("please enter a valid phone number with country code (e.g. +919876543210)")
	ErrDuplicateCallback  = errors.New("a callback request was already placed recently; please wait before trying again")
	ErrCallbackFailed     = errors.New("unable to initiate callback at this time")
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
	if phone == "" && s.userLookup != nil {
		profilePhone, lookupErr := s.userLookup.GetPhoneNumber(ctx, userUUID.String())
		if lookupErr == nil {
			phone = normalizePhoneNumber(profilePhone)
		}
	}
	if !e164Regex.MatchString(phone) {
		return nil, "", ErrInvalidPhoneNumber
	}

	since := time.Now().UTC().Add(-time.Duration(s.cooldownMinutes) * time.Minute)
	exists, err := s.repo.HasRecentOrActiveCallback(ctx, userUUID, since)
	if err != nil {
		return nil, "", fmt.Errorf("check recent callback: %w", err)
	}
	if exists {
		return nil, "", ErrDuplicateCallback
	}

	cb := &model.CallbackRequest{
		ID:          uuid.New(),
		UserID:      userUUID,
		PhoneNumber: phone,
		Status:      model.CallbackStatusPending,
	}

	if err := s.repo.Create(ctx, cb); err != nil {
		return nil, "", fmt.Errorf("create callback request: %w", err)
	}

	externalCallID, callErr := s.callClient.TriggerOutboundCall(ctx, phone, map[string]string{
		"callback_id": cb.ID.String(),
		"user_id":     userUUID.String(),
	})
	if callErr != nil {
		errText := "outbound call initiation failed"
		_ = s.repo.UpdateCallResult(ctx, cb.ID, model.CallbackStatusFailed, nil, &errText)
		cb.Status = model.CallbackStatusFailed
		cb.ErrorMessage = &errText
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
		return nil, "", fmt.Errorf("update callback status: %w", err)
	}
	cb.Status = model.CallbackStatusInitiated
	cb.ExternalCallID = &externalCallID

	return cb, "Callback request accepted. You will receive a call from GoCart support shortly.", nil
}

func (s *CustomerService) GetCallbackStatus(ctx context.Context, callbackID, userID string) (*model.CallbackRequest, error) {
	cbUUID, err := uuid.Parse(strings.TrimSpace(callbackID))
	if err != nil {
		return nil, errors.New("invalid callback id")
	}
	userUUID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrInvalidUserID
	}
	return s.repo.GetByIDAndUserID(ctx, cbUUID, userUUID)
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
