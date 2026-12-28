package maps

import (
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
)

func MapStorePolicy(p *storepb.StorePolicy) *model.StorePolicy {
	if p == nil {
		return nil
	}
	return &model.StorePolicy{
		ID:         p.Id,
		StoreID:    p.StoreId,
		PolicyType: model.StorePolicyType(p.PolicyType),
		Content:    p.Content,
		IsDefault:  p.IsDefault,
		IsActive:   p.IsActive,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
	}
}
