package handler

import (
	"context"
	"errors"
	"time"

	customerpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/customer"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/customer-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type CustomerGRPCHandler struct {
	customerpb.UnimplementedCustomerServiceServer
	svc *service.CustomerService
}

func NewCustomerGRPCHandler(svc *service.CustomerService) *CustomerGRPCHandler {
	return &CustomerGRPCHandler{svc: svc}
}

func (h *CustomerGRPCHandler) RequestCallback(
	ctx context.Context,
	req *customerpb.RequestCallbackRequest,
) (*customerpb.RequestCallbackResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	cb, msg, err := h.svc.RequestCallback(ctx, service.RequestCallbackInput{
		UserID:      req.GetUserId(),
		PhoneNumber: req.GetPhoneNumber(),
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidUserID),
			errors.Is(err, service.ErrInvalidPhoneNumber):
			return nil, status.Error(codes.InvalidArgument, err.Error())
		case errors.Is(err, service.ErrPhoneMismatch):
			return nil, status.Error(codes.PermissionDenied, err.Error())
		case errors.Is(err, service.ErrDuplicateCallback):
			return nil, status.Error(codes.ResourceExhausted, err.Error())
		case errors.Is(err, service.ErrCallbackFailed):
			return &customerpb.RequestCallbackResponse{
				CallbackId: cb.ID.String(),
				Status:     string(cb.Status),
				Message:    msg,
			}, nil
		default:
			return nil, status.Error(codes.Internal, "failed to process callback request")
		}
	}

	extID := ""
	if cb.ExternalCallID != nil {
		extID = *cb.ExternalCallID
	}

	return &customerpb.RequestCallbackResponse{
		CallbackId:     cb.ID.String(),
		Status:         string(cb.Status),
		Message:        msg,
		ExternalCallId: extID,
	}, nil
}

func (h *CustomerGRPCHandler) GetCallbackStatus(
	ctx context.Context,
	req *customerpb.GetCallbackStatusRequest,
) (*customerpb.GetCallbackStatusResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	cb, err := h.svc.GetCallbackStatus(ctx, req.GetCallbackId(), req.GetUserId())
	if err != nil {
		if errors.Is(err, repository.ErrCallbackNotFound) {
			return nil, status.Error(codes.NotFound, err.Error())
		}
		if errors.Is(err, service.ErrInvalidUserID) || errors.Is(err, service.ErrInvalidCallbackID) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		return nil, status.Error(codes.Internal, "failed to fetch callback status")
	}

	return toCallbackStatusProto(cb), nil
}

func (h *CustomerGRPCHandler) ListCallbacks(
	ctx context.Context,
	req *customerpb.ListCallbacksRequest,
) (*customerpb.ListCallbacksResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	items, err := h.svc.ListCallbacks(ctx, req.GetUserId(), int(req.GetLimit()), int(req.GetOffset()))
	if err != nil {
		if errors.Is(err, service.ErrInvalidUserID) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		return nil, status.Error(codes.Internal, "failed to list callbacks")
	}

	out := make([]*customerpb.GetCallbackStatusResponse, 0, len(items))
	for _, item := range items {
		out = append(out, toCallbackStatusProto(item))
	}
	return &customerpb.ListCallbacksResponse{Callbacks: out}, nil
}

func (h *CustomerGRPCHandler) ProcessBolnaWebhook(
	ctx context.Context,
	req *customerpb.ProcessBolnaWebhookRequest,
) (*customerpb.ProcessBolnaWebhookResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	res, err := h.svc.ProcessBolnaWebhook(ctx, req.GetExternalCallId(), req.GetStatus(), req.GetTerminationReason())
	if err != nil {
		if errors.Is(err, service.ErrInvalidWebhook) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		return nil, status.Error(codes.Internal, "failed to process webhook")
	}

	return &customerpb.ProcessBolnaWebhookResponse{
		Processed:   res.Processed,
		Duplicate:   res.Duplicate,
		UnknownCall: res.UnknownCall,
		Status:      string(res.Status),
	}, nil
}

func toCallbackStatusProto(cb *model.CallbackRequest) *customerpb.GetCallbackStatusResponse {
	extID := ""
	if cb.ExternalCallID != nil {
		extID = *cb.ExternalCallID
	}
	errMsg := ""
	if cb.ErrorMessage != nil {
		errMsg = *cb.ErrorMessage
	}

	return &customerpb.GetCallbackStatusResponse{
		CallbackId:     cb.ID.String(),
		UserId:         cb.UserID.String(),
		PhoneNumber:    cb.PhoneNumber,
		Status:         string(cb.Status),
		ExternalCallId: extID,
		ErrorMessage:   errMsg,
		CreatedAt:      cb.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:      cb.UpdatedAt.UTC().Format(time.RFC3339),
	}
}
