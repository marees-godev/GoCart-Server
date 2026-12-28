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
	WalletID        string
	UserID          string
	Amount          float64
	Currency        string
	TransactionType model.WalletTransactionType
	ReferenceType   string
	ReferenceID     string
	IdempotencyKey  string
	Description     string
	RequesterUserID string
	RequesterRole   string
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
	if strings.TrimSpace(access.WalletID) != "" {
		w, err = s.repo.GetWalletByID(ctx, access.WalletID)
	} else {
		targetUserID := strings.TrimSpace(access.UserID)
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
	if !isAdminRole(dto.RequesterRole) {
		return nil, nil, appErrors.Forbidden("only administrators or verified payment flows can credit wallets")
	}
	txType := dto.TransactionType
	if txType == "" {
		txType = model.WalletTransactionCredit
	}
	if txType != model.WalletTransactionCredit && txType != model.WalletTransactionRefund {
		return nil, nil, appErrors.BadRequest("invalid credit transaction type")
	}
	return s.applyBalanceChange(ctx, dto, txType)
}

func (s *walletService) DebitWallet(ctx context.Context, dto *UpdateWalletBalanceDTO) (*model.Wallet, *model.WalletTransaction, error) {
	if dto == nil {
		return nil, nil, appErrors.BadRequest("debit payload cannot be nil")
	}
	return s.applyBalanceChange(ctx, dto, model.WalletTransactionDebit)
}

func (s *walletService) applyBalanceChange(ctx context.Context, dto *UpdateWalletBalanceDTO, txType model.WalletTransactionType) (*model.Wallet, *model.WalletTransaction, error) {
	if strings.TrimSpace(dto.RequesterUserID) == "" {
		return nil, nil, appErrors.Unauthorized("authentication required")
	}
	if math.IsNaN(dto.Amount) || math.IsInf(dto.Amount, 0) || dto.Amount <= 0 {
		return nil, nil, appErrors.BadRequest("amount must be greater than zero")
	}
	if strings.TrimSpace(dto.IdempotencyKey) == "" {
		return nil, nil, appErrors.BadRequest("idempotency_key is required")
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
		if !canAccessWallet(w.UserID, dto.RequesterUserID, dto.RequesterRole) {
			return nil, nil, appErrors.Forbidden("unauthorized access to another user's wallet")
		}
	} else if !canAccessWallet(targetUserID, dto.RequesterUserID, dto.RequesterRole) {
		return nil, nil, appErrors.Forbidden("unauthorized access to another user's wallet")
	}

	return s.repo.ApplyBalanceUpdate(ctx, repository.BalanceUpdateParams{
		WalletID:        targetWalletID,
		UserID:          targetUserID,
		TransactionType: txType,
		Amount:          model.RoundAmount(dto.Amount),
		Currency:        currency,
		ReferenceType:   strings.TrimSpace(dto.ReferenceType),
		ReferenceID:     strings.TrimSpace(dto.ReferenceID),
		IdempotencyKey:  strings.TrimSpace(dto.IdempotencyKey),
		Description:     strings.TrimSpace(dto.Description),
	})
}

func (s *walletService) ListWalletTransactions(ctx context.Context, access WalletAccessDTO, limit, offset int) ([]*model.WalletTransaction, error) {
	if strings.TrimSpace(access.RequesterUserID) == "" {
		return nil, appErrors.Unauthorized("authentication required")
	}

	var w *model.Wallet
	var err error
	if strings.TrimSpace(access.WalletID) != "" {
		w, err = s.repo.GetWalletByID(ctx, access.WalletID)
	} else {
		targetUserID := strings.TrimSpace(access.UserID)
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

	return s.repo.ListWalletTransactions(ctx, w.ID, limit, offset)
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
