package resolvers

import (
	"context"

	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
)

func requireWalletAuthAndClient(ctx context.Context, r *Resolver) (*auth.UserContext, paymentpb.PaymentServiceClient, error) {
	userCtx, _ := auth.UserFromContext(ctx)
	if userCtx == nil || userCtx.UserID == "" {
		return nil, nil, appErrors.Unauthorized("authentication required")
	}
	pClient := r.getPaymentClient()
	if pClient == nil {
		return nil, nil, appErrors.Internal(nil, "payment client unavailable")
	}
	return userCtx, pClient, nil
}

func buildUpdateWalletBalanceRequest(userCtx *auth.UserContext, input model.UpdateWalletBalanceInput, txType string) *paymentpb.UpdateWalletBalanceRequest {
	req := &paymentpb.UpdateWalletBalanceRequest{
		Amount:          input.Amount,
		TransactionType: txType,
		IdempotencyKey:  input.IdempotencyKey,
		RequesterUserId: userCtx.UserID,
		RequesterRole:   userCtx.Role,
	}
	if input.WalletID != nil {
		req.WalletId = *input.WalletID
	}
	if input.UserID != nil {
		req.UserId = *input.UserID
	}
	if req.WalletId == "" && req.UserId == "" {
		req.UserId = userCtx.UserID
	}
	if input.Currency != nil {
		req.Currency = *input.Currency
	}
	if input.Reason != nil {
		req.Reason = *input.Reason
	}
	if input.OrderID != nil {
		req.OrderId = *input.OrderID
	}
	if input.PaymentID != nil {
		req.PaymentId = *input.PaymentID
	}
	if input.ReferenceType != nil {
		req.ReferenceType = *input.ReferenceType
	}
	if input.ReferenceID != nil {
		req.ReferenceId = *input.ReferenceID
	}
	if input.Description != nil {
		req.Description = *input.Description
	}
	return req
}
