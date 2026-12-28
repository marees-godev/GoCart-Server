package dto

import (
	"time"

	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/model"
)

type CreateStorePolicyRequest struct {
	StoreID    string
	MerchantID string
	PolicyType string
	Content    string
	IsActive   *bool
}

type UpdateStorePolicyRequest struct {
	ID         string
	StoreID    string
	MerchantID string
	PolicyType *string
	Content    *string
	IsActive   *bool
}

type CreateDefaultPolicyRequest struct {
	AdminID    string
	PolicyType string
	Content    string
	IsActive   *bool
}

type UpdateDefaultPolicyRequest struct {
	ID         string
	AdminID    string
	PolicyType *string
	Content    *string
	IsActive   *bool
}

func ToStorePolicyPB(p *model.StorePolicy) *storepb.StorePolicy {
	if p == nil {
		return nil
	}
	return &storepb.StorePolicy{
		Id:         p.ID,
		StoreId:    p.StoreID,
		PolicyType: string(p.PolicyType),
		Content:    p.Content,
		CreatedAt:  p.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:  p.UpdatedAt.UTC().Format(time.RFC3339),
		IsDefault:  p.IsDefault,
		IsActive:   p.IsActive,
	}
}
