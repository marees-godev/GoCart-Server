package model

import (
	"time"

	"github.com/google/uuid"
)

type CallbackStatus string

const (
	CallbackStatusRequested  CallbackStatus = "REQUESTED"
	CallbackStatusPending    CallbackStatus = "PENDING"
	CallbackStatusInitiating CallbackStatus = "INITIATING"
	CallbackStatusInitiated  CallbackStatus = "INITIATED"
	CallbackStatusRinging    CallbackStatus = "RINGING"
	CallbackStatusInProgress CallbackStatus = "IN_PROGRESS"
	CallbackStatusCompleted  CallbackStatus = "COMPLETED"
	CallbackStatusFailed     CallbackStatus = "FAILED"
	CallbackStatusNoAnswer   CallbackStatus = "NO_ANSWER"
	CallbackStatusBusy       CallbackStatus = "BUSY"
	CallbackStatusCancelled  CallbackStatus = "CANCELLED"
)

func (s CallbackStatus) IsTerminal() bool {
	switch s {
	case CallbackStatusCompleted,
		CallbackStatusFailed,
		CallbackStatusNoAnswer,
		CallbackStatusBusy,
		CallbackStatusCancelled:
		return true
	default:
		return false
	}
}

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
