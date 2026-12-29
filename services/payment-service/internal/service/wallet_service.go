package service

import (
	"context"
	"math"
	"strings"

	"github.com/google/uuid"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/repository"
)

const (
	minWalletCreditAmount = 100.00
	maxWalletAmount       = 9999999999.99
	maxIdempotencyKeyLen  = 255
	maxTransactionRefLen  = 100
	maxReferenceTypeLen   = 50
	maxReferenceIDLen     = 255
	maxLedgerTextLen      = 1000
)

type CreateWalletDTO struct {
	UserID          string
	Currency        string
	InitialBalance  float64
	RequesterUserID string
	RequesterRole   string
}

type WalletAccessDTO struct {
	WalletID        string
	UserID          string
	RequesterUserID string
	RequesterRole   string
}

type UpdateWalletBalanceDTO struct {
	WalletID             string
	UserID               string
	Amount               float64
	Currency             string
	TransactionReference string
	TransactionType      model.WalletTransactionType
	Reason               string
	OrderID              string
	PaymentID            string
	ReferenceType        string
	ReferenceID          string
	IdempotencyKey       string
	Description          string
	RequesterUserID      string
	RequesterRole        string
}

type WalletService interface {
	CreateWallet(ctx context.Context, dto *CreateWalletDTO) (*model.Wallet, error)
	GetWalletByID(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error)
	GetWalletByUserID(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error)
	ActivateWallet(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error)
	DeactivateWallet(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error)
	CreditWallet(ctx context.Context, dto *UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error)
	DebitWallet(ctx context.Context, dto *UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error)
	ListWalletTransactions(ctx context.Context, access WalletAccessDTO, limit, offset int) ([]*model.WalletTransaction, error)
	ListWalletTransactionsPaginated(ctx context.Context, access WalletAccessDTO, limit, offset int, txType model.WalletTransactionType) (*model.WalletTransactionPage, error)
}

type walletService struct {
	repo repository.WalletRepository
}

func NewWalletService(repo repository.WalletRepository) WalletService {
	return &walletService{repo: repo}
}

func (s *walletService) CreateWallet(ctx context.Context, dto *CreateWalletDTO) (*model.Wallet, error) {
	if dto == nil {
		return nil, appErrors.BadRequest("wallet request payload cannot be nil")
	}
	if strings.TrimSpace(dto.RequesterUserID) == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}

	targetUserID := strings.TrimSpace(dto.UserID)
	if targetUserID == "" {
		targetUserID = strings.TrimSpace(dto.RequesterUserID)
	}
	if _, err := uuid.Parse(targetUserID); err != nil {
		return nil, appErrors.BadRequest("valid customer user_id UUID is required")
	}

	if !isEligibleCustomerRole(dto.RequesterRole) && !isAdminRole(dto.RequesterRole) {
		return nil, appErrors.Forbidden("only eligible customers can have a wallet")
	}
	if !isAdminRole(dto.RequesterRole) && dto.RequesterUserID != targetUserID {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}

	currency, ok := model.NormalizeCurrency(dto.Currency)
	if !ok {
		return nil, appErrors.BadRequest("unsupported or invalid currency code")
	}

	if math.IsNaN(dto.InitialBalance) || math.IsInf(dto.InitialBalance, 0) || dto.InitialBalance < 0 {
		return nil, appErrors.BadRequest("initial balance cannot be negative")
	}
	if dto.InitialBalance > maxWalletAmount {
		return nil, appErrors.BadRequest("initial balance exceeds maximum allowed value")
	}
	if dto.InitialBalance > 0 && !isAdminRole(dto.RequesterRole) {
		return nil, appErrors.Forbidden("only administrators can create a wallet with a non-zero initial balance")
	}

	w := &model.Wallet{
		UserID:   targetUserID,
		Balance:  model.RoundAmount(dto.InitialBalance),
		Currency: currency,
		Status:   model.WalletStatusActive,
	}

	if err := s.repo.CreateWallet(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

func (s *walletService) GetWalletByID(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error) {
	if strings.TrimSpace(access.RequesterUserID) == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}
	if strings.TrimSpace(access.WalletID) == "" {
		return nil, appErrors.BadRequest("wallet_id is required")
	}

	w, err := s.repo.GetWalletByID(ctx, access.WalletID)
	if err != nil {
		return nil, err
	}

	if !canAccessWallet(w.UserID, access.RequesterUserID, access.RequesterRole) {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}
	return w, nil
}

func (s *walletService) GetWalletByUserID(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error) {
	if strings.TrimSpace(access.RequesterUserID) == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}

	targetUserID := strings.TrimSpace(access.UserID)
	if targetUserID == "" {
		targetUserID = strings.TrimSpace(access.RequesterUserID)
	}

	if !canAccessWallet(targetUserID, access.RequesterUserID, access.RequesterRole) {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}

	return s.repo.GetWalletByUserID(ctx, targetUserID)
}

func (s *walletService) ActivateWallet(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error) {
	return s.setWalletStatus(ctx, access, model.WalletStatusActive)
}

func (s *walletService) DeactivateWallet(ctx context.Context, access WalletAccessDTO) (*model.Wallet, error) {
	return s.setWalletStatus(ctx, access, model.WalletStatusInactive)
}

func (s *walletService) setWalletStatus(ctx context.Context, access WalletAccessDTO, status model.WalletStatus) (*model.Wallet, error) {
	if strings.TrimSpace(access.RequesterUserID) == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}

	var w *model.Wallet
	var err error
	targetUserID := strings.TrimSpace(access.UserID)
	if strings.TrimSpace(access.WalletID) != "" {
		w, err = s.repo.GetWalletByID(ctx, access.WalletID)
		if err == nil && targetUserID != "" && w.UserID != targetUserID {
			return nil, appErrors.BadRequest("wallet_id does not belong to specified user_id")
		}
	} else {
		if targetUserID == "" {
			targetUserID = strings.TrimSpace(access.RequesterUserID)
		}
		if !canAccessWallet(targetUserID, access.RequesterUserID, access.RequesterRole) {
			return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
		}
		w, err = s.repo.GetWalletByUserID(ctx, targetUserID)
	}
	if err != nil {
		return nil, err
	}

	if !canAccessWallet(w.UserID, access.RequesterUserID, access.RequesterRole) {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}

	return s.repo.UpdateWalletStatus(ctx, w.ID, status)
}

func (s *walletService) CreditWallet(ctx context.Context, dto *UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error) {
	if dto == nil {
		return nil, nil, appErrors.BadRequest("credit payload cannot be nil")
	}
	txType := dto.TransactionType
	if txType == "" {
		txType = model.WalletTransactionCredit
	}
	if txType != model.WalletTransactionCredit && txType != model.WalletTransactionRefund {
		return nil, nil, appErrors.BadRequest("invalid credit transaction type")
	}
	if txType == model.WalletTransactionRefund && !isAdminRole(dto.RequesterRole) {
		return nil, nil, appErrors.Forbidden("only administrators can issue wallet refunds")
	}
	if txType == model.WalletTransactionCredit && model.RoundAmount(dto.Amount) < minWalletCreditAmount {
		return nil, nil, appErrors.BadRequest("minimum wallet recharge amount is ₹100")
	}
	return s.applyBalanceChange(ctx, dto, txType)
}

func (s *walletService) DebitWallet(ctx context.Context, dto *UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error) {
	if dto == nil {
		return nil, nil, appErrors.BadRequest("debit payload cannot be nil")
	}
	refType := strings.ToUpper(strings.TrimSpace(dto.ReferenceType))
	if refType != "" && refType != "ORDER" && refType != "PRODUCT_PURCHASE" {
		return nil, nil, appErrors.Forbidden("wallet withdrawals or transfers to bank accounts or other payment methods are not allowed")
	}
	if strings.TrimSpace(dto.OrderID) == "" {
		return nil, nil, appErrors.BadRequest("wallet balance can only be used to purchase products with a valid order_id")
	}
	debitDTO := *dto
	if refType == "" {
		debitDTO.ReferenceType = "ORDER"
	} else {
		debitDTO.ReferenceType = refType
	}
	return s.applyBalanceChange(ctx, &debitDTO, model.WalletTransactionDebit)
}

func (s *walletService) applyBalanceChange(ctx context.Context, dto *UpdateWalletBalanceDTO, txType model.WalletTransactionType) (*model.Wallet, *model.WalletTransaction, error) {
	if strings.TrimSpace(dto.RequesterUserID) == "" {
		return nil, nil, appErrors.Unauthorized("authentication required")
	}
	if math.IsNaN(dto.Amount) || math.IsInf(dto.Amount, 0) || dto.Amount <= 0 {
		return nil, nil, appErrors.BadRequest("amount must be greater than zero")
	}
	roundedAmount := model.RoundAmount(dto.Amount)
	if roundedAmount <= 0 {
		return nil, nil, appErrors.BadRequest("amount must be at least 0.01")
	}
	if roundedAmount > maxWalletAmount {
		return nil, nil, appErrors.BadRequest("amount exceeds maximum allowed value")
	}
	idempotencyKey := strings.TrimSpace(dto.IdempotencyKey)
	if idempotencyKey == "" {
		return nil, nil, appErrors.BadRequest("idempotency_key is required")
	}
	if len(idempotencyKey) > maxIdempotencyKeyLen {
		return nil, nil, appErrors.BadRequest("idempotency_key exceeds maximum length")
	}

	var currency string
	if strings.TrimSpace(dto.Currency) != "" {
		normalized, ok := model.NormalizeCurrency(dto.Currency)
		if !ok {
			return nil, nil, appErrors.BadRequest("unsupported or invalid currency code")
		}
		currency = normalized
	}

	targetWalletID := strings.TrimSpace(dto.WalletID)
	targetUserID := strings.TrimSpace(dto.UserID)
	if targetWalletID == "" && targetUserID == "" {
		targetUserID = strings.TrimSpace(dto.RequesterUserID)
	}

	if targetWalletID != "" {
		w, err := s.repo.GetWalletByID(ctx, targetWalletID)
		if err != nil {
			return nil, nil, err
		}
		if targetUserID != "" && w.UserID != targetUserID {
			return nil, nil, appErrors.BadRequest("wallet_id does not belong to specified user_id")
		}
		if !canAccessWallet(w.UserID, dto.RequesterUserID, dto.RequesterRole) {
			return nil, nil, appErrors.Forbidden("unauthorized access to another user's wallet")
		}
	} else if !canAccessWallet(targetUserID, dto.RequesterUserID, dto.RequesterRole) {
		return nil, nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}

	orderID := strings.TrimSpace(dto.OrderID)
	if orderID != "" {
		if _, err := uuid.Parse(orderID); err != nil {
			return nil, nil, appErrors.BadRequest("valid order_id UUID is required")
		}
	}
	paymentID := strings.TrimSpace(dto.PaymentID)
	if paymentID != "" {
		if _, err := uuid.Parse(paymentID); err != nil {
			return nil, nil, appErrors.BadRequest("valid payment_id UUID is required")
		}
	}

	referenceType := strings.TrimSpace(dto.ReferenceType)
	if len(referenceType) > maxReferenceTypeLen {
		return nil, nil, appErrors.BadRequest("reference_type exceeds maximum length")
	}
	referenceID := strings.TrimSpace(dto.ReferenceID)
	if len(referenceID) > maxReferenceIDLen {
		return nil, nil, appErrors.BadRequest("reference_id exceeds maximum length")
	}

	reason := strings.TrimSpace(dto.Reason)
	description := strings.TrimSpace(dto.Description)
	if len(reason) > maxLedgerTextLen {
		return nil, nil, appErrors.BadRequest("reason exceeds maximum length")
	}
	if len(description) > maxLedgerTextLen {
		return nil, nil, appErrors.BadRequest("description exceeds maximum length")
	}
	if reason == "" && description != "" {
		reason = description
	}

	// Only admins may supply a custom transaction_reference; server always generates one for non-admins.
	txRef := ""
	if isAdminRole(dto.RequesterRole) {
		txRef = strings.TrimSpace(dto.TransactionReference)
		if len(txRef) > maxTransactionRefLen {
			return nil, nil, appErrors.BadRequest("transaction_reference exceeds maximum length")
		}
	}

	return s.repo.ApplyBalanceUpdate(ctx, repository.BalanceUpdateParams{
		WalletID:             targetWalletID,
		UserID:               targetUserID,
		TransactionReference: txRef,
		TransactionType:      txType,
		Amount:               roundedAmount,
		Currency:             currency,
		Reason:               reason,
		OrderID:              orderID,
		PaymentID:            paymentID,
		ReferenceType:        referenceType,
		ReferenceID:          referenceID,
		IdempotencyKey:       idempotencyKey,
		Description:          description,
	})
}

func (s *walletService) ListWalletTransactions(ctx context.Context, access WalletAccessDTO, limit, offset int) ([]*model.WalletTransaction, error) {
	page, err := s.ListWalletTransactionsPaginated(ctx, access, limit, offset, "")
	if err != nil {
		return nil, err
	}
	return page.Transactions, nil
}

func (s *walletService) ListWalletTransactionsPaginated(ctx context.Context, access WalletAccessDTO, limit, offset int, txType model.WalletTransactionType) (*model.WalletTransactionPage, error) {
	if strings.TrimSpace(access.RequesterUserID) == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}

	var w *model.Wallet
	var err error
	targetUserID := strings.TrimSpace(access.UserID)
	if strings.TrimSpace(access.WalletID) != "" {
		w, err = s.repo.GetWalletByID(ctx, access.WalletID)
		if err == nil && targetUserID != "" && w.UserID != targetUserID {
			return nil, appErrors.BadRequest("wallet_id does not belong to specified user_id")
		}
	} else {
		if targetUserID == "" {
			targetUserID = strings.TrimSpace(access.RequesterUserID)
		}
		if !canAccessWallet(targetUserID, access.RequesterUserID, access.RequesterRole) {
			return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
		}
		w, err = s.repo.GetWalletByUserID(ctx, targetUserID)
	}
	if err != nil {
		return nil, err
	}

	if !canAccessWallet(w.UserID, access.RequesterUserID, access.RequesterRole) {
		return nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}

	return s.repo.ListWalletTransactionsPaginated(ctx, w.ID, limit, offset, txType)
}

func isAdminRole(role string) bool {
	return strings.EqualFold(strings.TrimSpace(role), "ADMIN")
}

func isEligibleCustomerRole(role string) bool {
	normalized := strings.ToUpper(strings.TrimSpace(role))
	switch normalized {
	case "", "CUSTOMER", "USER", "MERCHANT", "DELIVERY_PARTNER":
		return true
	default:
		return false
	}
}

func canAccessWallet(ownerUserID, requesterUserID, requesterRole string) bool {
	if isAdminRole(requesterRole) {
		return true
	}
	return ownerUserID != "" && ownerUserID == requesterUserID
}
