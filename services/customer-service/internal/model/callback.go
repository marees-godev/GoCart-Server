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

func (s CallbackStatus) stageRank() int {
	switch s {
	case CallbackStatusPending, CallbackStatusRequested:
		return 1
	case CallbackStatusInitiated, CallbackStatusInitiating:
		return 2
	case CallbackStatusRinging:
		return 3
	case CallbackStatusInProgress:
		return 4
	case CallbackStatusCompleted,
		CallbackStatusFailed,
		CallbackStatusNoAnswer,
		CallbackStatusBusy,
		CallbackStatusCancelled:
		return 5
	default:
		return 0
	}
}

func (s CallbackStatus) CanTransitionTo(next CallbackStatus) bool {
	if s.IsTerminal() {
		return false
	}
	return next.stageRank() > s.stageRank()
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
