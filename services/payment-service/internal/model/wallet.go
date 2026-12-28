package model

import (
	"math"
	"strings"
	"time"
)

type WalletStatus string

const (
	WalletStatusActive   WalletStatus = "ACTIVE"
	WalletStatusInactive WalletStatus = "INACTIVE"
)

func (s WalletStatus) IsValid() bool {
	switch s {
	case WalletStatusActive, WalletStatusInactive:
		return true
	default:
		return false
	}
}

type WalletTransactionType string

const (
	WalletTransactionCredit     WalletTransactionType = "CREDIT"
	WalletTransactionDebit      WalletTransactionType = "DEBIT"
	WalletTransactionRefund     WalletTransactionType = "REFUND"
	WalletTransactionAdjustment WalletTransactionType = "ADJUSTMENT"
)

func (t WalletTransactionType) IsValid() bool {
	switch t {
	case WalletTransactionCredit, WalletTransactionDebit, WalletTransactionRefund, WalletTransactionAdjustment:
		return true
	default:
		return false
	}
}

type Wallet struct {
	ID            string       `json:"id"`
	UserID        string       `json:"user_id"`
	Balance       float64      `json:"balance"`
	Currency      string       `json:"currency"`
	Status        WalletStatus `json:"status"`
	Version       int64        `json:"version"`
	ActivatedAt   *time.Time   `json:"activated_at,omitempty"`
	DeactivatedAt *time.Time   `json:"deactivated_at,omitempty"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

type WalletTransaction struct {
	ID              string                `json:"id"`
	WalletID        string                `json:"wallet_id"`
	TransactionType WalletTransactionType `json:"transaction_type"`
	Amount          float64               `json:"amount"`
	Currency        string                `json:"currency"`
	BalanceBefore   float64               `json:"balance_before"`
	BalanceAfter    float64               `json:"balance_after"`
	ReferenceType   string                `json:"reference_type,omitempty"`
	ReferenceID     string                `json:"reference_id,omitempty"`
	IdempotencyKey  string                `json:"idempotency_key,omitempty"`
	Description     string                `json:"description,omitempty"`
	CreatedAt       time.Time             `json:"created_at"`
}

var supportedCurrencies = map[string]struct{}{
	"INR": {},
	"USD": {},
	"EUR": {},
	"GBP": {},
	"AUD": {},
	"CAD": {},
	"SGD": {},
	"JPY": {},
}

func NormalizeCurrency(raw string) (string, bool) {
	c := strings.ToUpper(strings.TrimSpace(raw))
	if c == "" {
		return "INR", true
	}
	if len(c) != 3 {
		return "", false
	}
	if _, ok := supportedCurrencies[c]; !ok {
		return "", false
	}
	return c, true
}

func RoundAmount(amount float64) float64 {
	return math.Round(amount*100) / 100
}
