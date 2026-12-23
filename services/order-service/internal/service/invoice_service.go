package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/storage"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/pdf"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/repository"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type InvoiceService interface {
	GenerateInvoice(ctx context.Context, orderID string) (*model.Invoice, error)
	GenerateInvoicePDF(ctx context.Context, orderID string) (*model.Invoice, error)
	GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error)
	GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error)
}

type invoiceService struct {
	invoiceRepo   repository.InvoiceRepository
	orderRepo     repository.OrderRepository
	userClient    client.UserClient
	storeClient   client.StoreClient
	paymentClient client.PaymentClient
	storage       storage.Uploader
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
	storageClient ...storage.Uploader,
) InvoiceService {
	if grpcTimeoutSeconds <= 0 {
		grpcTimeoutSeconds = 5
	}
	if log == nil {
		log = slog.Default()
	}
	var uploader storage.Uploader
	if len(storageClient) > 0 {
		uploader = storageClient[0]
	}
	return &invoiceService{
		invoiceRepo:   invoiceRepo,
		orderRepo:     orderRepo,
		userClient:    userClient,
		storeClient:   storeClient,
		paymentClient: paymentClient,
		storage:       uploader,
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

	if _, err := s.invoiceRepo.GetInvoiceByOrderID(ctx, orderID); err == nil {
		return nil, appErrors.Conflict("invoice is already generated for this order")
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

	now := time.Now().UTC()
	invoiceID := uuid.NewString()

	billingAddr := ord.BillingAddress
	if strings.TrimSpace(billingAddr) == "" || billingAddr == "{}" {
		billingAddr = ord.ShippingAddress
	}

	inv := &model.Invoice{
		ID:                 invoiceID,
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

	if err := s.populateCustomerSnapshot(ctx, inv); err != nil {
		return nil, err
	}
	if err := s.populateSellerSnapshot(ctx, inv); err != nil {
		return nil, err
	}
	if err := s.populatePaymentSnapshot(ctx, inv, ord.OrderType); err != nil {
		return nil, err
	}
	if inv.PaidAt == nil && ord.OrderType == model.OrderTypeCOD && !ord.UpdatedAt.IsZero() {
		paidAt := ord.UpdatedAt
		inv.PaidAt = &paidAt
	}

	invoiceNumber, err := s.invoiceRepo.NextInvoiceNumber(ctx)
	if err != nil {
		return nil, appErrors.Internal(err, "failed to generate invoice number")
	}
	inv.InvoiceNumber = invoiceNumber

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
			return nil, appErrors.Conflict("invoice is already generated for this order")
		}
		return nil, appErrors.Internal(err, "failed to persist invoice")
	}

	if s.storage != nil {
		if _, pdfErr := s.renderAndUploadPDF(ctx, inv); pdfErr != nil {
			s.log.WarnContext(ctx, "Failed to auto-upload invoice PDF to storage", "invoice_id", inv.ID, "order_id", inv.OrderID, "error", pdfErr)
		}
	}

	return inv, nil
}

func (s *invoiceService) GenerateInvoicePDF(ctx context.Context, orderID string) (*model.Invoice, error) {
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

	if strings.TrimSpace(inv.PDFURL) != "" {
		return inv, nil
	}

	if _, err := s.renderAndUploadPDF(ctx, inv); err != nil {
		return nil, err
	}
	return inv, nil
}

func (s *invoiceService) renderAndUploadPDF(ctx context.Context, inv *model.Invoice) (string, error) {
	if s.storage == nil {
		return "", appErrors.ServiceUnavailable("invoice storage is not configured")
	}

	pdfBytes, err := pdf.GenerateInvoicePDF(inv)
	if err != nil {
		return "", appErrors.Internal(err, "failed to generate invoice PDF")
	}

	key := fmt.Sprintf("invoices/%s/%s.pdf", inv.OrderID, inv.InvoiceNumber)
	pdfURL, err := s.storage.UploadBytes(ctx, key, pdfBytes, "application/pdf")
	if err != nil {
		return "", appErrors.ServiceUnavailable("failed to upload invoice PDF to storage")
	}
	if !strings.Contains(pdfURL, "?") {
		pdfURL = fmt.Sprintf("%s?download=%s.pdf", pdfURL, inv.InvoiceNumber)
	}

	var envelope *events.EventEnvelope
	if strings.TrimSpace(inv.CustomerEmail) != "" {
		evtPayload := events.InvoiceGeneratedEvent{
			InvoiceID:     inv.ID,
			InvoiceNumber: inv.InvoiceNumber,
			OrderID:       inv.OrderID,
			OrderNumber:   inv.OrderNumber,
			UserID:        inv.UserID,
			StoreID:       inv.StoreID,
			CustomerName:  inv.CustomerName,
			CustomerEmail: inv.CustomerEmail,
			TotalAmount:   inv.TotalAmount,
			Currency:      inv.Currency,
			PaymentMethod: inv.PaymentMethod,
			PDFURL:        pdfURL,
			IssuedAt:      inv.IssuedAt,
		}
		if env, envErr := events.NewEventEnvelopeWithAggregate(events.EventTypeInvoiceGenerated, "order-service", inv.OrderID, evtPayload); envErr == nil {
			envelope = env
		} else {
			s.log.WarnContext(ctx, "Failed to build InvoiceGenerated event envelope", "invoice_id", inv.ID, "error", envErr)
		}
	}

	if err := s.invoiceRepo.UpdateInvoicePDFURLWithOutbox(ctx, inv.ID, pdfURL, envelope, events.TopicInvoiceGenerated); err != nil {
		return "", appErrors.Internal(err, "failed to save invoice PDF URL")
	}
	inv.PDFURL = pdfURL
	return pdfURL, nil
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

func (s *invoiceService) populateCustomerSnapshot(ctx context.Context, inv *model.Invoice) error {
	if s.userClient == nil {
		return appErrors.ServiceUnavailable("user service client is not configured")
	}
	if strings.TrimSpace(inv.UserID) == "" {
		return appErrors.BadRequest("order user_id is required for invoice generation")
	}
	callCtx, cancel := context.WithTimeout(ctx, s.grpcTimeout)
	defer cancel()

	user, err := s.userClient.GetUser(callCtx, inv.UserID)
	if err != nil {
		s.log.ErrorContext(ctx, "Failed to fetch customer details for invoice snapshot", "user_id", inv.UserID, "error", err)
		return appErrors.ServiceUnavailable("failed to fetch customer details for invoice")
	}
	if user == nil {
		return appErrors.NotFound("customer not found for invoice")
	}
	fullName := strings.TrimSpace(user.GetFirstName() + " " + user.GetLastName())
	inv.CustomerName = fullName
	inv.CustomerEmail = user.GetEmail()
	inv.CustomerPhone = user.GetPhone()
	return nil
}

func (s *invoiceService) populateSellerSnapshot(ctx context.Context, inv *model.Invoice) error {
	if s.storeClient == nil {
		return appErrors.ServiceUnavailable("store service client is not configured")
	}
	if strings.TrimSpace(inv.StoreID) == "" {
		return appErrors.BadRequest("order store_id is required for invoice generation")
	}
	callCtx, cancel := context.WithTimeout(ctx, s.grpcTimeout)
	defer cancel()

	store, err := s.storeClient.GetStore(callCtx, inv.StoreID)
	if err != nil {
		s.log.ErrorContext(ctx, "Failed to fetch seller details for invoice snapshot", "store_id", inv.StoreID, "error", err)
		return appErrors.ServiceUnavailable("failed to fetch seller details for invoice")
	}
	if store == nil {
		return appErrors.NotFound("seller store not found for invoice")
	}
	inv.SellerName = store.GetName()
	inv.SellerEmail = store.GetBusinessEmail()
	inv.SellerPhone = store.GetBusinessPhone()
	inv.SellerAddress = store.GetAddress()
	inv.SellerGSTIN = store.GetGstin()
	return nil
}

func (s *invoiceService) populatePaymentSnapshot(ctx context.Context, inv *model.Invoice, orderType model.OrderType) error {
	if s.paymentClient == nil {
		if orderType == model.OrderTypeCOD {
			inv.PaymentMethod = string(model.OrderTypeCOD)
			return nil
		}
		return appErrors.ServiceUnavailable("payment service client is not configured")
	}
	if strings.TrimSpace(inv.OrderID) == "" {
		return appErrors.BadRequest("order_id is required for payment snapshot")
	}
	callCtx, cancel := context.WithTimeout(ctx, s.grpcTimeout)
	defer cancel()

	payment, err := s.paymentClient.GetPaymentByOrderID(callCtx, inv.OrderID)
	if (err != nil && status.Code(err) == codes.NotFound) || (err == nil && payment == nil) {
		if orderType == model.OrderTypeCOD {
			inv.PaymentMethod = string(model.OrderTypeCOD)
			return nil
		}
		return appErrors.NotFound("payment not found for invoice")
	}
	if err != nil {
		s.log.ErrorContext(ctx, "Failed to fetch payment details for invoice snapshot", "order_id", inv.OrderID, "error", err)
		return appErrors.ServiceUnavailable("failed to fetch payment details for invoice")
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
	if isPaymentCompletedStatus(payment.GetStatus()) && payment.GetUpdatedAt() != "" {
		if parsed, parseErr := time.Parse(time.RFC3339, payment.GetUpdatedAt()); parseErr == nil {
			inv.PaidAt = &parsed
		}
	}
	return nil
}

func isPaymentCompletedStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "SUCCESS", "PAID":
		return true
	default:
		return false
	}
}
