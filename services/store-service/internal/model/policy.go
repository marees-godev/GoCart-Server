package model

import (
	"strings"
	"time"
)

type PolicyType string

const (
	PolicyTypeReturn             PolicyType = "RETURN_POLICY"
	PolicyTypeRefund             PolicyType = "REFUND_POLICY"
	PolicyTypeCancellation       PolicyType = "CANCELLATION_POLICY"
	PolicyTypeShipping           PolicyType = "SHIPPING_POLICY"
	PolicyTypePrivacy            PolicyType = "PRIVACY_POLICY"
	PolicyTypeTermsAndConditions PolicyType = "TERMS_AND_CONDITIONS"
)

func NormalizePolicyType(raw string) PolicyType {
	normalized := strings.ToUpper(strings.TrimSpace(raw))
	normalized = strings.ReplaceAll(normalized, " ", "_")
	normalized = strings.ReplaceAll(normalized, "-", "_")
	return PolicyType(normalized)
}

func (p PolicyType) IsValid() bool {
	switch p {
	case PolicyTypeReturn,
		PolicyTypeRefund,
		PolicyTypeCancellation,
		PolicyTypeShipping,
		PolicyTypePrivacy,
		PolicyTypeTermsAndConditions:
		return true
	default:
		return false
	}
}

type StorePolicy struct {
	ID         string     `json:"id" db:"id"`
	StoreID    string     `json:"store_id" db:"store_id"`
	PolicyType PolicyType `json:"policy_type" db:"policy_type"`
	Content    string     `json:"content" db:"content"`
	IsDefault  bool       `json:"is_default" db:"-"`
	IsActive   bool       `json:"is_active" db:"is_active"`
	CreatedBy  *string    `json:"created_by,omitempty" db:"created_by"`
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at" db:"updated_at"`
}
