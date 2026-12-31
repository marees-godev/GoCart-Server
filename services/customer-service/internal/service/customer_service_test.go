package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/repository"
)

type stubRepo struct {
	hasRecent   bool
	updateErr   error
	created     *model.CallbackRequest
	updated     map[uuid.UUID]model.CallbackStatus
	seenEvents  map[string]bool
	unknownCall bool
}

func (s *stubRepo) CreateIfNoRecentOrActiveCallback(_ context.Context, req *model.CallbackRequest, _ time.Time) (bool, error) {
	if s.hasRecent {
		return false, nil
	}
	req.CreatedAt = time.Now().UTC()
	req.UpdatedAt = req.CreatedAt
	s.created = req
	return true, nil
}

func (s *stubRepo) UpdateCallResult(_ context.Context, id uuid.UUID, status model.CallbackStatus, extID *string, errMsg *string) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	if s.updated == nil {
		s.updated = make(map[uuid.UUID]model.CallbackStatus)
	}
	s.updated[id] = status
	if s.created != nil && s.created.ID == id {
		s.created.Status = status
		s.created.ExternalCallID = extID
		s.created.ErrorMessage = errMsg
	}
	return nil
}

func (s *stubRepo) GetByIDAndUserID(_ context.Context, id, userID uuid.UUID) (*model.CallbackRequest, error) {
	if s.created != nil && s.created.ID == id && s.created.UserID == userID {
		return s.created, nil
	}
	return nil, errors.New("not found")
}

func (s *stubRepo) ListByUserID(_ context.Context, userID uuid.UUID, _, _ int) ([]*model.CallbackRequest, error) {
	if s.created != nil && s.created.UserID == userID {
		return []*model.CallbackRequest{s.created}, nil
	}
	return nil, nil
}

func (s *stubRepo) RecordWebhookAndUpdateStatus(
	_ context.Context,
	externalCallID string,
	newStatus model.CallbackStatus,
	_, _ string,
) (repository.WebhookUpdateResult, error) {
	if s.unknownCall {
		return repository.WebhookUpdateResult{UnknownCall: true}, nil
	}
	if s.seenEvents == nil {
		s.seenEvents = make(map[string]bool)
	}
	key := externalCallID + ":" + string(newStatus)
	if s.seenEvents[key] {
		cur := newStatus
		if s.created != nil {
			cur = s.created.Status
		}
		return repository.WebhookUpdateResult{Duplicate: true, Status: cur}, nil
	}
	s.seenEvents[key] = true
	if s.created != nil && s.created.Status.CanTransitionTo(newStatus) {
		s.created.Status = newStatus
	}
	cur := newStatus
	if s.created != nil {
		cur = s.created.Status
	}
	return repository.WebhookUpdateResult{Processed: true, Status: cur}, nil
}

type stubCallClient struct {
	execID string
	err    error
}

func (s *stubCallClient) TriggerOutboundCall(_ context.Context, _ string, _ map[string]string) (string, error) {
	return s.execID, s.err
}

type stubUserLookup struct {
	phone string
}

func (s *stubUserLookup) GetPhoneNumber(_ context.Context, _ string) (string, error) {
	return s.phone, nil
}

func TestRequestCallback_Success(t *testing.T) {
	repo := &stubRepo{}
	svc := NewCustomerService(repo, &stubCallClient{execID: "exec-99"}, nil, 5, nil)

	cb, msg, err := svc.RequestCallback(context.Background(), RequestCallbackInput{
		UserID:      uuid.NewString(),
		PhoneNumber: "+91 98765 43210",
	})
	if err != nil {
		t.Fatalf("expected nil err, got %v", err)
	}
	if cb.Status != model.CallbackStatusInitiated {
		t.Fatalf("expected INITIATED, got %s", cb.Status)
	}
	if cb.PhoneNumber != "+919876543210" {
		t.Fatalf("expected normalized phone, got %s", cb.PhoneNumber)
	}
	if msg == "" {
		t.Fatal("expected confirmation message")
	}
}

func TestRequestCallback_FallsBackToProfilePhone(t *testing.T) {
	repo := &stubRepo{}
	svc := NewCustomerService(repo, &stubCallClient{execID: "exec-100"}, &stubUserLookup{phone: "+919876543210"}, 5, nil)

	cb, _, err := svc.RequestCallback(context.Background(), RequestCallbackInput{
		UserID:      uuid.NewString(),
		PhoneNumber: "",
	})
	if err != nil {
		t.Fatalf("expected nil err, got %v", err)
	}
	if cb.PhoneNumber != "+919876543210" {
		t.Fatalf("expected profile phone, got %s", cb.PhoneNumber)
	}
}

func TestRequestCallback_RejectsArbitraryPhoneWhenProfileHasPhone(t *testing.T) {
	repo := &stubRepo{}
	svc := NewCustomerService(repo, &stubCallClient{execID: "exec-101"}, &stubUserLookup{phone: "+919876543210"}, 5, nil)

	_, _, err := svc.RequestCallback(context.Background(), RequestCallbackInput{
		UserID:      uuid.NewString(),
		PhoneNumber: "+919111111111",
	})
	if !errors.Is(err, ErrPhoneMismatch) {
		t.Fatalf("expected ErrPhoneMismatch, got %v", err)
	}
}

func TestRequestCallback_RejectsDuplicateWithinCooldown(t *testing.T) {
	repo := &stubRepo{hasRecent: true}
	svc := NewCustomerService(repo, &stubCallClient{execID: "exec-1"}, nil, 5, nil)

	_, _, err := svc.RequestCallback(context.Background(), RequestCallbackInput{
		UserID:      uuid.NewString(),
		PhoneNumber: "+919876543210",
	})
	if !errors.Is(err, ErrDuplicateCallback) {
		t.Fatalf("expected ErrDuplicateCallback, got %v", err)
	}
}

func TestRequestCallback_RejectsInvalidPhone(t *testing.T) {
	svc := NewCustomerService(&stubRepo{}, &stubCallClient{}, nil, 5, nil)

	_, _, err := svc.RequestCallback(context.Background(), RequestCallbackInput{
		UserID:      uuid.NewString(),
		PhoneNumber: "12345",
	})
	if !errors.Is(err, ErrInvalidPhoneNumber) {
		t.Fatalf("expected ErrInvalidPhoneNumber, got %v", err)
	}
}

func TestRequestCallback_MarksFailedOnProviderError(t *testing.T) {
	repo := &stubRepo{}
	svc := NewCustomerService(repo, &stubCallClient{err: errors.New("bolna 500")}, nil, 5, nil)

	cb, _, err := svc.RequestCallback(context.Background(), RequestCallbackInput{
		UserID:      uuid.NewString(),
		PhoneNumber: "+919876543210",
	})
	if !errors.Is(err, ErrCallbackFailed) {
		t.Fatalf("expected ErrCallbackFailed, got %v", err)
	}
	if cb == nil || cb.Status != model.CallbackStatusFailed {
		t.Fatalf("expected FAILED status, got %+v", cb)
	}
}

func TestGetCallbackStatus_InvalidCallbackID(t *testing.T) {
	svc := NewCustomerService(&stubRepo{}, &stubCallClient{}, nil, 5, nil)

	_, err := svc.GetCallbackStatus(context.Background(), "not-a-uuid", uuid.NewString())
	if !errors.Is(err, ErrInvalidCallbackID) {
		t.Fatalf("expected ErrInvalidCallbackID, got %v", err)
	}
}

func TestProcessBolnaWebhook_StatusMappingAndIdempotency(t *testing.T) {
	repo := &stubRepo{
		created: &model.CallbackRequest{
			ID:     uuid.New(),
			UserID: uuid.New(),
			Status: model.CallbackStatusInitiated,
		},
	}
	svc := NewCustomerService(repo, &stubCallClient{}, nil, 5, nil)

	res, err := svc.ProcessBolnaWebhook(context.Background(), "exec-1", "ringing", "")
	if err != nil || !res.Processed || res.Status != model.CallbackStatusRinging {
		t.Fatalf("expected RINGING processed, got %+v err=%v", res, err)
	}

	// Duplicate ringing webhook should be ignored idempotently.
	dup, err := svc.ProcessBolnaWebhook(context.Background(), "exec-1", "ringing", "")
	if err != nil || !dup.Duplicate {
		t.Fatalf("expected duplicate=true, got %+v err=%v", dup, err)
	}

	// Out-of-order status (ringing after in-progress) should not move backwards.
	inProg, err := svc.ProcessBolnaWebhook(context.Background(), "exec-1", "in-progress", "")
	if err != nil || inProg.Status != model.CallbackStatusInProgress {
		t.Fatalf("expected IN_PROGRESS, got %+v err=%v", inProg, err)
	}
	backward, err := svc.ProcessBolnaWebhook(context.Background(), "exec-1", "queued", "")
	if err != nil || backward.Status != model.CallbackStatusInProgress {
		t.Fatalf("expected status to remain IN_PROGRESS, got %+v err=%v", backward, err)
	}

	// Terminal status completed.
	done, err := svc.ProcessBolnaWebhook(context.Background(), "exec-1", "completed", "user_hangup")
	if err != nil || !done.Processed || done.Status != model.CallbackStatusCompleted {
		t.Fatalf("expected COMPLETED, got %+v err=%v", done, err)
	}

	// Out-of-order status after terminal should not overwrite COMPLETED.
	late, err := svc.ProcessBolnaWebhook(context.Background(), "exec-1", "in-progress", "")
	if err != nil || late.Status != model.CallbackStatusCompleted {
		t.Fatalf("expected status to remain COMPLETED, got %+v err=%v", late, err)
	}
}

func TestProcessBolnaWebhook_UnknownCallHandledSafely(t *testing.T) {
	repo := &stubRepo{unknownCall: true}
	svc := NewCustomerService(repo, &stubCallClient{}, nil, 5, nil)

	res, err := svc.ProcessBolnaWebhook(context.Background(), "exec-unknown", "no-answer", "")
	if err != nil || !res.UnknownCall {
		t.Fatalf("expected unknownCall=true without error, got %+v err=%v", res, err)
	}
}
