package grpc

import (
	"context"
	"time"

	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/grpcclient"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/service"
)

func (s *PaymentGRPCServer) ensureWalletService() error {
	if s.walletService == nil {
		return grpcclient.MapAppErrorToGRPC(appErrors.Internal(nil, "wallet service not configured"))
	}
	return nil
}

func (s *PaymentGRPCServer) CreateWallet(ctx context.Context, req *paymentpb.CreateWalletRequest) (*paymentpb.WalletResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, err := s.walletService.CreateWallet(ctx, &service.CreateWalletDTO{
		UserID:          req.UserId,
		Currency:        req.Currency,
		InitialBalance:  req.InitialBalance,
		RequesterUserID: req.RequesterUserId,
		RequesterRole:   req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletResponse{Wallet: mapModelToProtoWallet(w)}, nil
}

func (s *PaymentGRPCServer) GetWallet(ctx context.Context, req *paymentpb.GetWalletRequest) (*paymentpb.WalletResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, err := s.walletService.GetWalletByID(ctx, service.WalletAccessDTO{
		WalletID:        req.WalletId,
		RequesterUserID: req.RequesterUserId,
		RequesterRole:   req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletResponse{Wallet: mapModelToProtoWallet(w)}, nil
}

func (s *PaymentGRPCServer) GetWalletByUserID(ctx context.Context, req *paymentpb.GetWalletByUserIDRequest) (*paymentpb.WalletResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, err := s.walletService.GetWalletByUserID(ctx, service.WalletAccessDTO{
		UserID:          req.UserId,
		RequesterUserID: req.RequesterUserId,
		RequesterRole:   req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletResponse{Wallet: mapModelToProtoWallet(w)}, nil
}

func (s *PaymentGRPCServer) ActivateWallet(ctx context.Context, req *paymentpb.UpdateWalletStatusRequest) (*paymentpb.WalletResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, err := s.walletService.ActivateWallet(ctx, service.WalletAccessDTO{
		WalletID:        req.WalletId,
		UserID:          req.UserId,
		RequesterUserID: req.RequesterUserId,
		RequesterRole:   req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletResponse{Wallet: mapModelToProtoWallet(w)}, nil
}

func (s *PaymentGRPCServer) DeactivateWallet(ctx context.Context, req *paymentpb.UpdateWalletStatusRequest) (*paymentpb.WalletResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, err := s.walletService.DeactivateWallet(ctx, service.WalletAccessDTO{
		WalletID:        req.WalletId,
		UserID:          req.UserId,
		RequesterUserID: req.RequesterUserId,
		RequesterRole:   req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletResponse{Wallet: mapModelToProtoWallet(w)}, nil
}

func (s *PaymentGRPCServer) CreditWallet(ctx context.Context, req *paymentpb.UpdateWalletBalanceRequest) (*paymentpb.WalletBalanceResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, tx, err := s.walletService.CreditWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:             req.WalletId,
		UserID:               req.UserId,
		Amount:               req.Amount,
		Currency:             req.Currency,
		TransactionReference: req.TransactionReference,
		TransactionType:      model.WalletTransactionType(req.TransactionType),
		Reason:               req.Reason,
		OrderID:              req.OrderId,
		PaymentID:            req.PaymentId,
		ReferenceType:        req.ReferenceType,
		ReferenceID:          req.ReferenceId,
		IdempotencyKey:       req.IdempotencyKey,
		Description:          req.Description,
		RequesterUserID:      req.RequesterUserId,
		RequesterRole:        req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletBalanceResponse{
		Wallet:      mapModelToProtoWallet(w),
		Transaction: mapModelToProtoWalletTransaction(tx),
	}, nil
}

func (s *PaymentGRPCServer) DebitWallet(ctx context.Context, req *paymentpb.UpdateWalletBalanceRequest) (*paymentpb.WalletBalanceResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	w, tx, err := s.walletService.DebitWallet(ctx, &service.UpdateWalletBalanceDTO{
		WalletID:             req.WalletId,
		UserID:               req.UserId,
		Amount:               req.Amount,
		Currency:             req.Currency,
		TransactionReference: req.TransactionReference,
		TransactionType:      model.WalletTransactionDebit,
		Reason:               req.Reason,
		OrderID:              req.OrderId,
		PaymentID:            req.PaymentId,
		ReferenceType:        req.ReferenceType,
		ReferenceID:          req.ReferenceId,
		IdempotencyKey:       req.IdempotencyKey,
		Description:          req.Description,
		RequesterUserID:      req.RequesterUserId,
		RequesterRole:        req.RequesterRole,
	})
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	return &paymentpb.WalletBalanceResponse{
		Wallet:      mapModelToProtoWallet(w),
		Transaction: mapModelToProtoWalletTransaction(tx),
	}, nil
}

func (s *PaymentGRPCServer) ListWalletTransactions(ctx context.Context, req *paymentpb.ListWalletTransactionsRequest) (*paymentpb.ListWalletTransactionsResponse, error) {
	if err := s.ensureWalletService(); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, grpcclient.MapAppErrorToGRPC(appErrors.BadRequest("request cannot be nil"))
	}

	page, err := s.walletService.ListWalletTransactionsPaginated(ctx, service.WalletAccessDTO{
		WalletID:        req.WalletId,
		UserID:          req.UserId,
		RequesterUserID: req.RequesterUserId,
		RequesterRole:   req.RequesterRole,
	}, int(req.Limit), int(req.Offset), model.WalletTransactionType(req.TransactionType))
	if err != nil {
		return nil, grpcclient.MapAppErrorToGRPC(err)
	}

	resp := &paymentpb.ListWalletTransactionsResponse{
		Transactions: make([]*paymentpb.WalletTransaction, 0, len(page.Transactions)),
		TotalCount:   int32(page.TotalCount),
		Limit:        int32(page.Limit),
		Offset:       int32(page.Offset),
		HasMore:      page.HasMore,
	}
	for _, item := range page.Transactions {
		resp.Transactions = append(resp.Transactions, mapModelToProtoWalletTransaction(item))
	}
	return resp, nil
}

func mapModelToProtoWallet(w *model.Wallet) *paymentpb.Wallet {
	if w == nil {
		return nil
	}
	var activatedAt, deactivatedAt string
	if w.ActivatedAt != nil {
		activatedAt = w.ActivatedAt.Format(time.RFC3339)
	}
	if w.DeactivatedAt != nil {
		deactivatedAt = w.DeactivatedAt.Format(time.RFC3339)
	}
	return &paymentpb.Wallet{
		Id:            w.ID,
		UserId:        w.UserID,
		Balance:       w.Balance,
		Currency:      w.Currency,
		Status:        string(w.Status),
		Version:       w.Version,
		ActivatedAt:   activatedAt,
		DeactivatedAt: deactivatedAt,
		CreatedAt:     w.CreatedAt.Format(time.RFC3339),
		UpdatedAt:     w.UpdatedAt.Format(time.RFC3339),
	}
}

func mapModelToProtoWalletTransaction(tx *model.WalletTransaction) *paymentpb.WalletTransaction {
	if tx == nil {
		return nil
	}
	return &paymentpb.WalletTransaction{
		Id:                   tx.ID,
		WalletId:             tx.WalletID,
		TransactionReference: tx.TransactionReference,
		TransactionType:      string(tx.TransactionType),
		Amount:               tx.Amount,
		Currency:             tx.Currency,
		BalanceBefore:        tx.BalanceBefore,
		BalanceAfter:         tx.BalanceAfter,
		Reason:               tx.Reason,
		OrderId:              tx.OrderID,
		PaymentId:            tx.PaymentID,
		ReferenceType:        tx.ReferenceType,
		ReferenceId:          tx.ReferenceID,
		IdempotencyKey:       tx.IdempotencyKey,
		Description:          tx.Description,
		CreatedAt:            tx.CreatedAt.Format(time.RFC3339),
	}
}
