package model

import "time"

type DiscountType string

const (
	DiscountTypePercentage  DiscountType = "PERCENTAGE"
	DiscountTypeFixedAmount DiscountType = "FIXED_AMOUNT"
)

func (d DiscountType) IsValid() bool {
	return d == DiscountTypePercentage || d == DiscountTypeFixedAmount
}

type Coupon struct {
	ID                string       `json:"id" db:"id"`
	StoreID           string       `json:"store_id" db:"store_id"`
	Code              string       `json:"code" db:"code"`
	Description       string       `json:"description" db:"description"`
	DiscountType      DiscountType `json:"discount_type" db:"discount_type"`
	DiscountValue     float64      `json:"discount_value" db:"discount_value"`
	MinOrderAmount    float64      `json:"min_order_amount" db:"min_order_amount"`
	MaxDiscountAmount *float64     `json:"max_discount_amount,omitempty" db:"max_discount_amount"`
	UsageLimit        *int         `json:"usage_limit,omitempty" db:"usage_limit"`
	UsedCount         int          `json:"used_count" db:"used_count"`
	StartsAt          *time.Time   `json:"starts_at,omitempty" db:"starts_at"`
	ExpiresAt         *time.Time   `json:"expires_at" db:"expires_at"`
	IsActive          bool         `json:"is_active" db:"is_active"`
	DeletedAt         *time.Time   `json:"deleted_at,omitempty" db:"deleted_at"`
	CreatedAt         time.Time    `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time    `json:"updated_at" db:"updated_at"`
}

func (c *Coupon) IsExpiredOnDate(now time.Time) bool {
	if c == nil || c.ExpiresAt == nil {
		return false
	}
	return !c.ExpiresAt.After(now)
}

func EndOfDate(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 23, 59, 59, int(time.Second-1), loc).UTC()
}
