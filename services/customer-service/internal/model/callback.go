package model

import (
	"time"

	"github.com/google/uuid"
)

type CallbackStatus string

const (
	CallbackStatusPending    CallbackStatus = "PENDING"
	CallbackStatusInitiated  CallbackStatus = "INITIATED"
	CallbackStatusInProgress CallbackStatus = "IN_PROGRESS"
	CallbackStatusCompleted  CallbackStatus = "COMPLETED"
	CallbackStatusFailed     CallbackStatus = "FAILED"
	CallbackStatusCancelled  CallbackStatus = "CANCELLED"
)

type CallbackRequest struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	PhoneNumber    string
	Status         CallbackStatus
	ExternalCallID *string
	ErrorMessage   *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
