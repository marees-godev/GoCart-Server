package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/model"
)

type stubRepo struct {
	hasRecent bool
	updateErr error
	created   *model.CallbackRequest
	updated   map[uuid.UUID]model.CallbackStatus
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
