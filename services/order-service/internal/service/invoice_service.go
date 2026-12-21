package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/repository"
)

type InvoiceService interface {
	GenerateInvoice(ctx context.Context, orderID string) (*model.Invoice, error)
	GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error)
	GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error)
}

type invoiceService struct {
	invoiceRepo   repository.InvoiceRepository
	orderRepo     repository.OrderRepository
	userClient    client.UserClient
	storeClient   client.StoreClient
	paymentClient client.PaymentClient
	grpcTimeout   time.Duration
	log           *slog.Logger
}

func NewInvoiceService(
	invoiceRepo repository.InvoiceRepository,
	orderRepo repository.OrderRepository,
	userClient client.UserClient,
	storeClient client.StoreClient,
	paymentClient client.PaymentClient,
	grpcTimeoutSeconds int,
	log *slog.Logger,
) InvoiceService {
	if grpcTimeoutSeconds <= 0 {
		grpcTimeoutSeconds = 5
	}
	if log == nil {
		log = slog.Default()
	}
	return &invoiceService{
		invoiceRepo:   invoiceRepo,
		orderRepo:     orderRepo,
		userClient:    userClient,
		storeClient:   storeClient,
		paymentClient: paymentClient,
		grpcTimeout:   time.Duration(grpcTimeoutSeconds) * time.Second,
		log:           log,
	}
}

func (s *invoiceService) GenerateInvoice(ctx context.Context, orderID string) (*model.Invoice, error) {
	if strings.TrimSpace(orderID) == "" {
		return nil, appErrors.BadRequest("order_id is required")
	}
	if _, err := uuid.Parse(orderID); err != nil {
		return nil, appErrors.BadRequest("invalid order_id format: must be valid UUID")
	}

	if existing, err := s.invoiceRepo.GetInvoiceByOrderID(ctx, orderID); err == nil {
		return existing, nil
	} else if !errors.Is(err, repository.ErrInvoiceNotFound) {
		return nil, appErrors.Internal(err, "failed to check existing invoice")
	}

	ord, err := s.orderRepo.GetOrderByID(ctx, orderID)
	if err != nil {
		if errors.Is(err, repository.ErrOrderNotFound) {
			return nil, appErrors.NotFound("order not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch order")
	}

	if !model.IsOrderEligibleForInvoice(ord) {
		return nil, appErrors.FailedPrecondition("order is not eligible for invoice generation")
	}

	invoiceNumber, err := s.invoiceRepo.NextInvoiceNumber(ctx)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to generate invoice number")
	}

	now := time.Now().UTC()
	invoiceID := uuid.NewString()

	billingAddr := ord.BillingAddress
	if strings.TrimSpace(billingAddr) == "" || billingAddr == "{}" {
		billingAddr = ord.ShippingAddress
	}

	inv := &model.Invoice{
		ID:                 invoiceID,
		InvoiceNumber:      invoiceNumber,
		OrderID:            ord.ID,
		OrderNumber:        ord.OrderNumber,
		UserID:             ord.UserID,
		StoreID:            ord.StoreID,
		BillingAddress:     billingAddr,
		ShippingAddress:    ord.ShippingAddress,
		Subtotal:           ord.Subtotal,
		TaxAmount:          ord.TaxAmount,
		DiscountAmount:     ord.DiscountAmount,
		ShippingFee:        ord.ShippingFee,
		PlatformFee:        ord.PlatformFee,
		TotalAmount:        ord.TotalAmount,
		Currency:           ord.Currency,
		PaymentStatus:      string(ord.PaymentStatus),
		Status:             model.InvoiceStatusIssued,
		IsInvoiceGenerated: true,
		IssuedAt:           now,
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	s.populateCustomerSnapshot(ctx, inv)
	s.populateSellerSnapshot(ctx, inv)
	s.populatePaymentSnapshot(ctx, inv)

	inv.Items = make([]model.InvoiceItem, len(ord.Items))
	for i, item := range ord.Items {
		inv.Items[i] = model.InvoiceItem{
			ID:             uuid.NewString(),
			InvoiceID:      invoiceID,
			OrderItemID:    item.ID,
			ProductID:      item.ProductID,
			VariantID:      item.VariantID,
			SKU:            item.SKU,
			ProductName:    item.ProductName,
			Quantity:       item.Quantity,
			UnitPrice:      item.UnitPrice,
			TaxAmount:      item.Tax,
			DiscountAmount: item.Discount,
			TotalPrice:     item.TotalPrice,
		}
	}

	if err := s.invoiceRepo.CreateInvoice(ctx, inv); err != nil {
		if errors.Is(err, repository.ErrInvoiceAlreadyExists) {
			existing, getErr := s.invoiceRepo.GetInvoiceByOrderID(ctx, orderID)
			if getErr == nil {
				return existing, nil
			}
		}
		return nil, appErrors.Internal(err, "failed to persist invoice")
	}

	return inv, nil
}

func (s *invoiceService) GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error) {
	if strings.TrimSpace(orderID) == "" {
		return nil, appErrors.BadRequest("order_id is required")
	}
	if _, err := uuid.Parse(orderID); err != nil {
		return nil, appErrors.BadRequest("invalid order_id format: must be valid UUID")
	}
	inv, err := s.invoiceRepo.GetInvoiceByOrderID(ctx, orderID)
	if err != nil {
		if errors.Is(err, repository.ErrInvoiceNotFound) {
			return nil, appErrors.NotFound("invoice not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch invoice")
	}
	return inv, nil
}

func (s *invoiceService) GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error) {
	if strings.TrimSpace(id) == "" {
		return nil, appErrors.BadRequest("invoice id is required")
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, appErrors.BadRequest("invalid invoice id format: must be valid UUID")
	}
	inv, err := s.invoiceRepo.GetInvoiceByID(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrInvoiceNotFound) {
			return nil, appErrors.NotFound("invoice not found")
		}
		return nil, appErrors.Internal(err, "failed to fetch invoice")
	}
	return inv, nil
}

func (s *invoiceService) populateCustomerSnapshot(ctx context.Context, inv *model.Invoice) {
	if s.userClient == nil || inv.UserID == "" {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, s.grpcTimeout)
	defer cancel()

	user, err := s.userClient.GetUser(callCtx, inv.UserID)
	if err != nil {
		s.log.WarnContext(ctx, "Failed to fetch customer details for invoice snapshot", "user_id", inv.UserID, "error", err)
		return
	}
	if user == nil {
		return
	}
	fullName := strings.TrimSpace(user.GetFirstName() + " " + user.GetLastName())
	inv.CustomerName = fullName
	inv.CustomerEmail = user.GetEmail()
	inv.CustomerPhone = user.GetPhone()
}

func (s *invoiceService) populateSellerSnapshot(ctx context.Context, inv *model.Invoice) {
	if s.storeClient == nil || inv.StoreID == "" {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, s.grpcTimeout)
	defer cancel()

	store, err := s.storeClient.GetStore(callCtx, inv.StoreID)
	if err != nil {
		s.log.WarnContext(ctx, "Failed to fetch seller details for invoice snapshot", "store_id", inv.StoreID, "error", err)
		return
	}
	if store == nil {
		return
	}
	inv.SellerName = store.GetName()
	inv.SellerEmail = store.GetBusinessEmail()
	inv.SellerPhone = store.GetBusinessPhone()
	inv.SellerAddress = store.GetAddress()
	inv.SellerGSTIN = store.GetGstin()
}

func (s *invoiceService) populatePaymentSnapshot(ctx context.Context, inv *model.Invoice) {
	if s.paymentClient == nil || inv.OrderID == "" {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, s.grpcTimeout)
	defer cancel()

	payment, err := s.paymentClient.GetPaymentByOrderID(callCtx, inv.OrderID)
	if err != nil {
		s.log.WarnContext(ctx, "Failed to fetch payment details for invoice snapshot", "order_id", inv.OrderID, "error", err)
		return
	}
	if payment == nil {
		return
	}
	inv.PaymentID = payment.GetId()
	inv.PaymentMethod = payment.GetPaymentMethod()
	if payment.GetStatus() != "" {
		inv.PaymentStatus = payment.GetStatus()
	}
	ref := payment.GetGatewayTransactionId()
	if ref == "" {
		ref = payment.GetTransactionReference()
	}
	inv.TransactionReference = ref
	if payment.GetCreatedAt() != "" {
		if parsed, parseErr := time.Parse(time.RFC3339, payment.GetCreatedAt()); parseErr == nil {
			inv.PaidAt = &parsed
		}
	}
}
