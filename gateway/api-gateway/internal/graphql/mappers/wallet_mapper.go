package maps

import (
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
)

func MapWallet(w *paymentpb.Wallet) *model.Wallet {
	if w == nil {
		return nil
	}

	var activatedAt *string
	if w.ActivatedAt != "" {
		v := w.ActivatedAt
		activatedAt = &v
	}

	var deactivatedAt *string
	if w.DeactivatedAt != "" {
		v := w.DeactivatedAt
		deactivatedAt = &v
	}

	return &model.Wallet{
		ID:            w.Id,
		UserID:        w.UserId,
		Balance:       w.Balance,
		Currency:      w.Currency,
		Status:        model.WalletStatus(w.Status),
		Version:       int(w.Version),
		ActivatedAt:   activatedAt,
		DeactivatedAt: deactivatedAt,
		CreatedAt:     w.CreatedAt,
		UpdatedAt:     w.UpdatedAt,
	}
}

func MapWalletTransaction(tx *paymentpb.WalletTransaction) *model.WalletTransaction {
	if tx == nil {
		return nil
	}

	var refType *string
	if tx.ReferenceType != "" {
		v := tx.ReferenceType
		refType = &v
	}

	var refID *string
	if tx.ReferenceId != "" {
		v := tx.ReferenceId
		refID = &v
	}

	var idempKey *string
	if tx.IdempotencyKey != "" {
		v := tx.IdempotencyKey
		idempKey = &v
	}

	var desc *string
	if tx.Description != "" {
		v := tx.Description
		desc = &v
	}

	var reason *string
	if tx.Reason != "" {
		v := tx.Reason
		reason = &v
	}

	var orderID *string
	if tx.OrderId != "" {
		v := tx.OrderId
		orderID = &v
	}

	var paymentID *string
	if tx.PaymentId != "" {
		v := tx.PaymentId
		paymentID = &v
	}

	return &model.WalletTransaction{
		ID:                   tx.Id,
		WalletID:             tx.WalletId,
		TransactionReference: tx.TransactionReference,
		TransactionType:      model.WalletTransactionType(tx.TransactionType),
		Amount:               tx.Amount,
		Currency:             tx.Currency,
		BalanceBefore:        tx.BalanceBefore,
		BalanceAfter:         tx.BalanceAfter,
		Reason:               reason,
		OrderID:              orderID,
		PaymentID:            paymentID,
		ReferenceType:        refType,
		ReferenceID:          refID,
		IdempotencyKey:       idempKey,
		Description:          desc,
		CreatedAt:            tx.CreatedAt,
	}
}
