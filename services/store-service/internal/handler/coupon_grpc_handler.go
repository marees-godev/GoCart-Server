package handler

import (
	"context"

	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/services/store-service/internal/dto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (h *StoreGRPCHandler) CreateCoupon(ctx context.Context, req *storepb.CreateCouponRequest) (*storepb.CouponResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	coupon, err := h.couponService.CreateCoupon(ctx, dto.CreateCouponRequest{
		StoreID:           req.StoreId,
		MerchantID:        merchantID,
		Code:              req.Code,
		Description:       req.Description,
		DiscountType:      req.DiscountType,
		DiscountValue:     req.DiscountValue,
		MinOrderAmount:    req.MinOrderAmount,
		MaxDiscountAmount: req.MaxDiscountAmount,
		UsageLimit:        req.UsageLimit,
		StartsAt:          req.StartsAt,
		ExpiresAt:         req.ExpiresAt,
		IsActive:          req.IsActive,
	})
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.CouponResponse{
		Coupon: dto.ToCouponPB(coupon),
	}, nil
}

func (h *StoreGRPCHandler) UpdateCoupon(ctx context.Context, req *storepb.UpdateCouponRequest) (*storepb.CouponResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	coupon, err := h.couponService.UpdateCoupon(ctx, dto.UpdateCouponRequest{
		ID:                req.Id,
		StoreID:           req.StoreId,
		MerchantID:        merchantID,
		Code:              req.Code,
		Description:       req.Description,
		DiscountType:      req.DiscountType,
		DiscountValue:     req.DiscountValue,
		MinOrderAmount:    req.MinOrderAmount,
		MaxDiscountAmount: req.MaxDiscountAmount,
		UsageLimit:        req.UsageLimit,
		StartsAt:          req.StartsAt,
		ExpiresAt:         req.ExpiresAt,
		IsActive:          req.IsActive,
	})
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.CouponResponse{
		Coupon: dto.ToCouponPB(coupon),
	}, nil
}

func (h *StoreGRPCHandler) DeleteCoupon(ctx context.Context, req *storepb.DeleteCouponRequest) (*storepb.DeleteCouponResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	if err := h.couponService.DeleteCoupon(ctx, req.Id, req.StoreId, merchantID); err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.DeleteCouponResponse{
		Success: true,
		Message: "Coupon deleted successfully",
	}, nil
}

func (h *StoreGRPCHandler) GetCoupon(ctx context.Context, req *storepb.GetCouponRequest) (*storepb.CouponResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	coupon, err := h.couponService.GetCoupon(ctx, req.Id, req.StoreId, merchantID)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.CouponResponse{
		Coupon: dto.ToCouponPB(coupon),
	}, nil
}

func (h *StoreGRPCHandler) ListStoreCoupons(ctx context.Context, req *storepb.ListStoreCouponsRequest) (*storepb.ListStoreCouponsResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	merchantID := extractMerchantID(ctx, req.MerchantId)
	coupons, total, err := h.couponService.ListStoreCoupons(ctx, req.StoreId, merchantID, req.ActiveOnly, int(req.Limit), int(req.Offset))
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	pbCoupons := make([]*storepb.Coupon, len(coupons))
	for i, c := range coupons {
		pbCoupons[i] = dto.ToCouponPB(c)
	}

	return &storepb.ListStoreCouponsResponse{
		Coupons: pbCoupons,
		Total:   int32(total),
	}, nil
}

func (h *StoreGRPCHandler) ValidateCoupon(ctx context.Context, req *storepb.ValidateCouponRequest) (*storepb.ValidateCouponResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	result, err := h.couponService.ValidateCoupon(ctx, req.StoreId, req.Code, req.OrderAmount)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.ValidateCouponResponse{
		Valid:          result.Valid,
		DiscountAmount: result.DiscountAmount,
		Message:        result.Message,
		Coupon:         dto.ToCouponPB(result.Coupon),
	}, nil
}

func (h *StoreGRPCHandler) RedeemCoupon(ctx context.Context, req *storepb.RedeemCouponRequest) (*storepb.ValidateCouponResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	if h.couponService == nil {
		return nil, status.Error(codes.Internal, "coupon service is not configured")
	}

	result, err := h.couponService.RedeemCoupon(ctx, req.StoreId, req.Code, req.OrderAmount)
	if err != nil {
		return nil, grpcclient.ToGRPCError(err)
	}

	return &storepb.ValidateCouponResponse{
		Valid:          result.Valid,
		DiscountAmount: result.DiscountAmount,
		Message:        result.Message,
		Coupon:         dto.ToCouponPB(result.Coupon),
	}, nil
}
