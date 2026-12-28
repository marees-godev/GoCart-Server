package handler

import (
	"context"

	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (h *StoreGRPCHandler) CreateStorePolicy(ctx context.Context, req *storepb.CreateStorePolicyRequest) (*storepb.StorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	policy, err := h.policyService.CreatePolicy(ctx, dto.CreateStorePolicyRequest{
		StoreID:    req.StoreId,
		MerchantID: merchantID,
		PolicyType: req.PolicyType,
		Content:    req.Content,
		IsActive:   req.IsActive,
	})
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.StorePolicyResponse{
		Policy: dto.ToStorePolicyPB(policy),
	}, nil
}

func (h *StoreGRPCHandler) UpdateStorePolicy(ctx context.Context, req *storepb.UpdateStorePolicyRequest) (*storepb.StorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	policy, err := h.policyService.UpdatePolicy(ctx, dto.UpdateStorePolicyRequest{
		ID:         req.Id,
		StoreID:    req.StoreId,
		MerchantID: merchantID,
		PolicyType: req.PolicyType,
		Content:    req.Content,
		IsActive:   req.IsActive,
	})
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.StorePolicyResponse{
		Policy: dto.ToStorePolicyPB(policy),
	}, nil
}

func (h *StoreGRPCHandler) DeleteStorePolicy(ctx context.Context, req *storepb.DeleteStorePolicyRequest) (*storepb.DeleteStorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	if err := h.policyService.DeletePolicy(ctx, req.Id, req.StoreId, merchantID); err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.DeleteStorePolicyResponse{
		Success: true,
		Message: "Store policy deleted successfully",
	}, nil
}

func (h *StoreGRPCHandler) GetStorePolicy(ctx context.Context, req *storepb.GetStorePolicyRequest) (*storepb.StorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	policy, err := h.policyService.GetPolicy(ctx, req.Id, req.StoreId, merchantID)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.StorePolicyResponse{
		Policy: dto.ToStorePolicyPB(policy),
	}, nil
}

func (h *StoreGRPCHandler) ListStorePolicies(ctx context.Context, req *storepb.ListStorePoliciesRequest) (*storepb.ListStorePoliciesResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	policies, total, err := h.policyService.ListStorePolicies(ctx, req.StoreId, merchantID)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	pbPolicies := make([]*storepb.StorePolicy, len(policies))
	for i, p := range policies {
		pbPolicies[i] = dto.ToStorePolicyPB(p)
	}

	return &storepb.ListStorePoliciesResponse{
		Policies: pbPolicies,
		Total:    int32(total),
	}, nil
}

func (h *StoreGRPCHandler) CreateDefaultPolicy(ctx context.Context, req *storepb.CreateDefaultPolicyRequest) (*storepb.StorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	adminID := extractMerchantID(ctx, req.AdminId)
	policy, err := h.policyService.CreateDefaultPolicy(ctx, dto.CreateDefaultPolicyRequest{
		AdminID:    adminID,
		PolicyType: req.PolicyType,
		Content:    req.Content,
		IsActive:   req.IsActive,
	})
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.StorePolicyResponse{
		Policy: dto.ToStorePolicyPB(policy),
	}, nil
}

func (h *StoreGRPCHandler) UpdateDefaultPolicy(ctx context.Context, req *storepb.UpdateDefaultPolicyRequest) (*storepb.StorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	adminID := extractMerchantID(ctx, req.AdminId)
	policy, err := h.policyService.UpdateDefaultPolicy(ctx, dto.UpdateDefaultPolicyRequest{
		ID:         req.Id,
		AdminID:    adminID,
		PolicyType: req.PolicyType,
		Content:    req.Content,
		IsActive:   req.IsActive,
	})
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.StorePolicyResponse{
		Policy: dto.ToStorePolicyPB(policy),
	}, nil
}

func (h *StoreGRPCHandler) DeleteDefaultPolicy(ctx context.Context, req *storepb.DeleteDefaultPolicyRequest) (*storepb.DeleteStorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	adminID := extractMerchantID(ctx, req.AdminId)
	if err := h.policyService.DeleteDefaultPolicy(ctx, req.Id, adminID); err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.DeleteStorePolicyResponse{
		Success: true,
		Message: "Default policy deleted successfully",
	}, nil
}

func (h *StoreGRPCHandler) ListDefaultPolicies(ctx context.Context, req *storepb.ListDefaultPoliciesRequest) (*storepb.ListStorePoliciesResponse, error) {
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	adminID := extractMerchantID(ctx, "")
	policies, total, err := h.policyService.ListDefaultPolicies(ctx, adminID)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	pbPolicies := make([]*storepb.StorePolicy, len(policies))
	for i, p := range policies {
		pbPolicies[i] = dto.ToStorePolicyPB(p)
	}

	return &storepb.ListStorePoliciesResponse{
		Policies: pbPolicies,
		Total:    int32(total),
	}, nil
}

func (h *StoreGRPCHandler) GetPublicStorePolicies(ctx context.Context, req *storepb.GetPublicStorePoliciesRequest) (*storepb.ListStorePoliciesResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	policies, total, err := h.policyService.GetPublicStorePolicies(ctx, req.StoreId)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	pbPolicies := make([]*storepb.StorePolicy, len(policies))
	for i, p := range policies {
		pbPolicies[i] = dto.ToStorePolicyPB(p)
	}

	return &storepb.ListStorePoliciesResponse{
		Policies: pbPolicies,
		Total:    int32(total),
	}, nil
}

func (h *StoreGRPCHandler) GetPublicStorePolicyByType(ctx context.Context, req *storepb.GetPublicStorePolicyByTypeRequest) (*storepb.StorePolicyResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.policyService == nil {
		return nil, status.Error(codes.Internal, "policy service is not configured")
	}

	policy, err := h.policyService.GetPublicStorePolicyByType(ctx, req.StoreId, req.PolicyType)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.StorePolicyResponse{
		Policy: dto.ToStorePolicyPB(policy),
	}, nil
}
