package dto

import (
	"time"

	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
)

type CreateCouponRequest struct {
	StoreID           string
	MerchantID        string
	Code              string
	Description       string
	DiscountType      string
	DiscountValue     float64
	MinOrderAmount    float64
	MaxDiscountAmount *float64
	UsageLimit        *int32
	StartsAt          string
	ExpiresAt         string
	IsActive          bool
}

type UpdateCouponRequest struct {
	ID                string
	StoreID           string
	MerchantID        string
	Code              *string
	Description       *string
	DiscountType      *string
	DiscountValue     *float64
	MinOrderAmount    *float64
	MaxDiscountAmount *float64
	UsageLimit        *int32
	StartsAt          *string
	ExpiresAt         *string
	IsActive          *bool
}

type ValidateCouponResult struct {
	Valid          bool
	DiscountAmount float64
	Message        string
	Coupon         *model.Coupon
}

func ToCouponPB(c *model.Coupon) *storepb.Coupon {
	if c == nil {
		return nil
	}
	pb := &storepb.Coupon{
		Id:             c.ID,
		StoreId:        c.StoreID,
		Code:           c.Code,
		Description:    c.Description,
		DiscountType:   string(c.DiscountType),
		DiscountValue:  c.DiscountValue,
		MinOrderAmount: c.MinOrderAmount,
		UsedCount:      int32(c.UsedCount),
		IsActive:       c.IsActive,
		CreatedAt:      c.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:      c.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if c.MaxDiscountAmount != nil {
		v := *c.MaxDiscountAmount
		pb.MaxDiscountAmount = &v
	}
	if c.UsageLimit != nil {
		v := int32(*c.UsageLimit)
		pb.UsageLimit = &v
	}
	if c.StartsAt != nil {
		pb.StartsAt = c.StartsAt.UTC().Format(time.RFC3339)
	}
	if c.ExpiresAt != nil {
		pb.ExpiresAt = c.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if c.DeletedAt != nil {
		pb.DeletedAt = c.DeletedAt.UTC().Format(time.RFC3339)
	}
	return pb
}
