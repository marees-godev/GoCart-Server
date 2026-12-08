package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/client"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/gateway"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/payment-service/internal/repository"
)

type ProcessPaymentDTO struct {
	OrderID        string
	UserID         string
	PaymentMethod  string
	IdempotencyKey string
	// Amount supplied by client is strictly IGNORED to enforce authoritative order amount
	ClientAmount   float64
	ClientCurrency string
}

type CreateRefundDTO struct {
	PaymentID      string
	Amount         float64
	Reason         string
	IdempotencyKey string
}

type CancelPaymentDTO struct {
	PaymentID string
	OrderID   string
	Reason    string
}

type VerifyPaymentDTO struct {
	PaymentID        string
	OrderID          string
	GatewayOrderID   string
	GatewayPaymentID string
	GatewaySignature string
}

type ProcessReturnRefundDTO struct {
	ReturnID     string
	OrderID      string
	OrderItemID  string
	UserID       string
	Type         string // RETURN, REPLACEMENT, EXCHANGE
	RefundAmount float64
	Reason       string
}

type PaymentService interface {
	ProcessPayment(ctx context.Context, dto *ProcessPaymentDTO) (*model.Payment, error)
	GetPaymentByID(ctx context.Context, id string) (*model.Payment, error)
	GetPaymentByOrderID(ctx context.Context, orderID string) (*model.Payment, error)
	CreateRefund(ctx context.Context, dto *CreateRefundDTO) (*model.Refund, error)
	CancelPayment(ctx context.Context, dto *CancelPaymentDTO) (*model.Payment, error)
	VerifyPayment(ctx context.Context, dto *VerifyPaymentDTO) (*model.Payment, bool, error)
	GetRefundsByPaymentID(ctx context.Context, paymentID string) ([]*model.Refund, error)
	HandleRazorpayWebhook(ctx context.Context, body []byte) error
	HandleOrderCreated(ctx context.Context, event *events.OrderCreatedEvent, correlationID, traceID string) (*model.Payment, error)
	ProcessReturnRefund(ctx context.Context, dto *ProcessReturnRefundDTO) (*model.Refund, error)
}

type paymentService struct {
	repo           repository.PaymentRepository
	gateway        gateway.PaymentGateway
	orderClient    client.OrderClient
	gatewayTimeout time.Duration
}

func NewPaymentService(
	repo repository.PaymentRepository,
	gw gateway.PaymentGateway,
	orderClient client.OrderClient,
	gatewayTimeout ...time.Duration,
) PaymentService {
	timeout := 10 * time.Second
	if len(gatewayTimeout) > 0 && gatewayTimeout[0] > 0 {
		timeout = gatewayTimeout[0]
	}
	return &paymentService{
		repo:           repo,
		gateway:        gw,
		orderClient:    orderClient,
		gatewayTimeout: timeout,
	}
}

func (s *paymentService) ProcessPayment(ctx context.Context, dto *ProcessPaymentDTO) (*model.Payment, error) {
	if dto == nil {
		slog.WarnContext(ctx, "payment request payload is nil in ProcessPayment service")
		return nil, appErrors.BadRequest("payment request payload cannot be nil")
	}
	if dto.OrderID == "" {
		slog.WarnContext(ctx, "order_id is missing in ProcessPayment service")
		return nil, appErrors.BadRequest("order_id is required")
	}
	if dto.IdempotencyKey == "" {
		slog.WarnContext(ctx, "idempotency_key is missing in ProcessPayment service", "order_id", dto.OrderID)
		return nil, appErrors.BadRequest("client-generated idempotency_key is required")
	}

	slog.InfoContext(ctx, "processing payment in service", "order_id", dto.OrderID, "idempotency_key", dto.IdempotencyKey)

	// 1. Idempotency Check: prevent duplicate payment requests & charges
	existing, err := s.repo.GetPaymentByIdempotencyKey(ctx, dto.IdempotencyKey)
	if err == nil && existing != nil {
		slog.InfoContext(ctx, "returning existing payment for duplicate idempotency key in service", "idempotency_key", dto.IdempotencyKey, "payment_id", existing.ID)
		return existing, nil
	}

	// 2. Fetch Authoritative Order to get authoritative amount and currency
	if s.orderClient == nil {
		slog.ErrorContext(ctx, "order client is not configured in payment service", "order_id", dto.OrderID)
		return nil, appErrors.Internal(nil, "order service client is not available")
	}

	authOrder, err := s.orderClient.GetOrder(ctx, dto.OrderID)
	if err != nil || authOrder == nil {
		slog.ErrorContext(ctx, "failed to fetch authoritative order for payment in service", "order_id", dto.OrderID, "error", err)
		return nil, appErrors.BadRequest(fmt.Sprintf("cannot process payment: authoritative order error: %v", err))
	}

	authoritativeAmount := authOrder.TotalAmount
	currency := authOrder.Currency
	userID := dto.UserID
	if userID == "" {
		userID = authOrder.UserID
	}

	// Double check if payment for this order already succeeded
	existingOrderPayment, err := s.repo.GetPaymentByOrderID(ctx, dto.OrderID)
	if err == nil && existingOrderPayment != nil {
		if existingOrderPayment.Status == model.PaymentStatusSuccess || existingOrderPayment.Status == model.PaymentStatusPending {
			slog.InfoContext(ctx, "payment for order already exists and is active in service", "order_id", dto.OrderID, "status", existingOrderPayment.Status)
			return existingOrderPayment, nil
		}
	}

	if currency == "" {
		currency = "INR"
	}

	paymentMethod := model.NormalizePaymentMethod(dto.PaymentMethod)
	if strings.EqualFold(strings.TrimSpace(authOrder.OrderType), "COD") {
		paymentMethod = "COD"
	}

	// 3. Persist initial payment state (OrderCreated -> PaymentInitiated)
	txRef := fmt.Sprintf("tx_%s", uuid.New().String())
	payment := &model.Payment{
		OrderID:        dto.OrderID,
		UserID:         userID,
		PaymentMethod:  paymentMethod,
		Amount:         authoritativeAmount, // Client amount strictly overridden by order.TotalAmount
		Currency:       currency,
		Status:         model.PaymentStatusInitiated,
		TransactionID:  txRef,
		IdempotencyKey: dto.IdempotencyKey,
	}

	if err := s.repo.CreatePayment(ctx, payment); err != nil {
		slog.ErrorContext(ctx, "failed to persist initial payment record in service", "order_id", dto.OrderID, "error", err)
		return nil, err
	}

	// Transition status to PENDING before calling gateway
	payment, err = s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusPending, "", "")
	if err != nil {
		slog.ErrorContext(ctx, "failed to transition payment status to PENDING in service", "payment_id", payment.ID, "error", err)
		return nil, err
	}

	if paymentMethod == "COD" {
		if s.orderClient != nil {
			targetOrderID := payment.OrderID
			if targetOrderID == "" && authOrder != nil {
				targetOrderID = authOrder.ID
			}
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, targetOrderID, "CONFIRMED"); ordErr != nil {
				slog.WarnContext(ctx, "failed to confirm COD order", "order_id", targetOrderID, "error", ordErr)
			}
			if authOrder != nil && authOrder.ID != "" && authOrder.ID != targetOrderID {
				if ordErr := s.orderClient.UpdateOrderStatus(ctx, authOrder.ID, "CONFIRMED"); ordErr != nil {
					slog.WarnContext(ctx, "failed to confirm authoritative COD order", "order_id", authOrder.ID, "error", ordErr)
				}
			}
		}
		slog.InfoContext(ctx, "COD payment recorded as PENDING and order confirmed", "payment_id", payment.ID, "order_id", payment.OrderID)
		return payment, nil
	}

	// 4. Call Payment Gateway with explicit timeout
	gwCtx, gwCancel := context.WithTimeout(ctx, s.gatewayTimeout)
	defer gwCancel()

	gwReq := &gateway.ProcessGatewayRequest{
		PaymentID:      payment.ID,
		OrderID:        payment.OrderID,
		Amount:         payment.Amount,
		Currency:       payment.Currency,
		PaymentMethod:  payment.PaymentMethod,
		IdempotencyKey: payment.IdempotencyKey,
	}

	gwResp, gwErr := s.gateway.ProcessPayment(gwCtx, gwReq)
	if gwErr != nil {
		sanitizedErr := gateway.SanitizeGatewayError(gwErr)
		slog.WarnContext(ctx, "payment gateway processing failed in service", "payment_id", payment.ID, "error", sanitizedErr)
		// Persist FAILED state
		updated, _ := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusFailed, "", sanitizedErr.Error())
		if s.orderClient != nil {
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "PAYMENT_FAILED"); ordErr != nil {
				slog.WarnContext(ctx, "failed to update order status to PAYMENT_FAILED", "order_id", payment.OrderID, "error", ordErr)
			}
		}
		if updated != nil {
			return updated, nil
		}
		payment.Status = model.PaymentStatusFailed
		payment.FailureReason = sanitizedErr.Error()
		return payment, nil
	}

	if gwResp != nil && gwResp.Status == "SUCCESS" {
		// Persist SUCCESS state with stored Gateway Transaction ID
		updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusSuccess, gwResp.GatewayTransactionID, "")
		if err != nil {
			slog.ErrorContext(ctx, "failed to update payment to SUCCESS status in service", "payment_id", payment.ID, "error", err)
			return nil, err
		}
		if s.orderClient != nil {
			targetOrderID := payment.OrderID
			if targetOrderID == "" && authOrder != nil {
				targetOrderID = authOrder.ID
			}
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, targetOrderID, "PAID"); ordErr != nil {
				slog.WarnContext(ctx, "failed to notify order service of successful payment", "order_id", targetOrderID, "error", ordErr)
			}
			if authOrder != nil && authOrder.ID != "" && authOrder.ID != targetOrderID {
				if ordErr := s.orderClient.UpdateOrderStatus(ctx, authOrder.ID, "PAID"); ordErr != nil {
					slog.WarnContext(ctx, "failed to update authoritative order status to PAID", "order_id", authOrder.ID, "error", ordErr)
				}
			}
		}
		slog.InfoContext(ctx, "payment successfully processed in service", "payment_id", updated.ID, "gateway_tx_id", updated.GatewayTransactionID)
		return updated, nil
	}

	if gwResp != nil && (gwResp.Status == "PENDING" || gwResp.Status == "CREATED" || gwResp.Status == "INITIATED") {
		// Persist PENDING state with stored Gateway Transaction ID
		updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusPending, gwResp.GatewayTransactionID, "")
		if err != nil {
			slog.ErrorContext(ctx, "failed to update payment to PENDING status in service", "payment_id", payment.ID, "error", err)
			return nil, err
		}
		slog.InfoContext(ctx, "payment pending at gateway in service", "payment_id", updated.ID, "gateway_tx_id", updated.GatewayTransactionID)
		return updated, nil
	}

	// Gateway explicitly rejected/failed charge
	failureReason := "payment charge declined by gateway"
	if gwResp != nil && gwResp.FailureReason != "" {
		failureReason = gwResp.FailureReason
	}
	gatewayTxID := ""
	if gwResp != nil {
		gatewayTxID = gwResp.GatewayTransactionID
	}

	updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusFailed, gatewayTxID, failureReason)
	if err != nil {
		slog.ErrorContext(ctx, "failed to update payment to FAILED status in service", "payment_id", payment.ID, "error", err)
		return nil, err
	}
	if s.orderClient != nil {
		if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "PAYMENT_FAILED"); ordErr != nil {
			slog.WarnContext(ctx, "failed to update order status to PAYMENT_FAILED", "order_id", payment.OrderID, "error", ordErr)
		}
	}

	slog.InfoContext(ctx, "payment failed at gateway in service", "payment_id", updated.ID, "reason", failureReason)
	return updated, nil
}

func (s *paymentService) GetPaymentByID(ctx context.Context, id string) (*model.Payment, error) {
	if id == "" {
		slog.WarnContext(ctx, "payment id is empty in GetPaymentByID service")
		return nil, appErrors.BadRequest("payment id cannot be empty")
	}

	slog.InfoContext(ctx, "GetPaymentByID service called", "payment_id", id)

	payment, err := s.repo.GetPaymentByID(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "GetPaymentByID service failed", "payment_id", id, "error", err)
		return nil, err
	}

	slog.InfoContext(ctx, "GetPaymentByID service succeeded", "payment_id", id)
	return payment, nil
}

func (s *paymentService) GetPaymentByOrderID(ctx context.Context, orderID string) (*model.Payment, error) {
	if orderID == "" {
		slog.WarnContext(ctx, "order_id is empty in GetPaymentByOrderID service")
		return nil, appErrors.BadRequest("order_id cannot be empty")
	}

	slog.InfoContext(ctx, "GetPaymentByOrderID service called", "order_id", orderID)

	payment, err := s.repo.GetPaymentByOrderID(ctx, orderID)
	if err != nil {
		slog.WarnContext(ctx, "GetPaymentByOrderID service failed", "order_id", orderID, "error", err)
		return nil, err
	}

	slog.InfoContext(ctx, "GetPaymentByOrderID service succeeded", "order_id", orderID, "payment_id", payment.ID)
	return payment, nil
}

func (s *paymentService) CancelPayment(ctx context.Context, dto *CancelPaymentDTO) (*model.Payment, error) {
	if dto == nil {
		slog.WarnContext(ctx, "cancel payment request payload is nil in CancelPayment service")
		return nil, appErrors.BadRequest("cancel payment request payload cannot be nil")
	}
	if dto.PaymentID == "" && dto.OrderID == "" {
		slog.WarnContext(ctx, "both payment_id and order_id are empty in CancelPayment service")
		return nil, appErrors.BadRequest("payment_id or order_id is required for cancellation")
	}

	var payment *model.Payment
	var err error
	if dto.PaymentID != "" {
		payment, err = s.repo.GetPaymentByID(ctx, dto.PaymentID)
	} else {
		payment, err = s.repo.GetPaymentByOrderID(ctx, dto.OrderID)
	}
	if err != nil {
		slog.WarnContext(ctx, "payment not found for cancellation", "payment_id", dto.PaymentID, "order_id", dto.OrderID, "error", err)
		return nil, err
	}

	if payment.Status == model.PaymentStatusCancelled {
		slog.InfoContext(ctx, "payment is already cancelled, returning existing record", "payment_id", payment.ID)
		return payment, nil
	}

	if payment.Status != model.PaymentStatusInitiated && payment.Status != model.PaymentStatusPending {
		slog.WarnContext(ctx, "cancellation not permitted for payment status", "payment_id", payment.ID, "status", payment.Status)
		if payment.Status == model.PaymentStatusSuccess {
			return nil, appErrors.BadRequest("cannot cancel a successful payment; use refund instead")
		}
		return nil, appErrors.BadRequest(fmt.Sprintf("cannot cancel payment with status %s", payment.Status))
	}

	reason := dto.Reason
	if reason == "" {
		reason = "Payment cancelled"
	}

	updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusCancelled, "", reason)
	if err != nil {
		slog.ErrorContext(ctx, "failed to update payment status to CANCELLED", "payment_id", payment.ID, "error", err)
		return nil, err
	}

	slog.InfoContext(ctx, "payment successfully cancelled", "payment_id", updated.ID, "reason", reason)
	return updated, nil
}

func (s *paymentService) VerifyPayment(ctx context.Context, dto *VerifyPaymentDTO) (*model.Payment, bool, error) {
	if dto == nil {
		return nil, false, appErrors.BadRequest("verify payment payload cannot be nil")
	}
	if dto.PaymentID == "" && dto.OrderID == "" {
		return nil, false, appErrors.BadRequest("payment_id or order_id is required")
	}
	if dto.GatewayPaymentID == "" || dto.GatewaySignature == "" {
		return nil, false, appErrors.BadRequest("gateway_payment_id and gateway_signature are required")
	}

	var payment *model.Payment
	var err error
	if dto.PaymentID != "" {
		payment, err = s.repo.GetPaymentByID(ctx, dto.PaymentID)
	} else {
		payment, err = s.repo.GetPaymentByOrderID(ctx, dto.OrderID)
	}
	if err != nil {
		return nil, false, err
	}

	if payment.Status == model.PaymentStatusSuccess {
		if s.orderClient != nil {
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "PAID"); ordErr != nil {
				slog.WarnContext(ctx, "failed to sync order status to PAID on already verified payment", "order_id", payment.OrderID, "error", ordErr)
			}
		}
		return payment, true, nil
	}
	if payment.Status != model.PaymentStatusPending && payment.Status != model.PaymentStatusInitiated {
		return nil, false, appErrors.BadRequest(fmt.Sprintf("cannot verify payment in %s status", payment.Status))
	}

	gatewayOrderID := strings.TrimSpace(payment.GatewayTransactionID)
	if gatewayOrderID == "" {
		return nil, false, appErrors.FailedPrecondition("gateway order id is not initialized for this payment")
	}
	if dto.GatewayOrderID != "" && dto.GatewayOrderID != gatewayOrderID {
		return nil, false, appErrors.BadRequest("gateway_order_id does not match initiated payment")
	}

	gwCtx, cancel := context.WithTimeout(ctx, s.gatewayTimeout)
	defer cancel()

	gwResp, gwErr := s.gateway.VerifyPayment(gwCtx, &gateway.VerifyGatewayRequest{
		PaymentID:        payment.ID,
		OrderID:          payment.OrderID,
		GatewayOrderID:   gatewayOrderID,
		GatewayPaymentID: dto.GatewayPaymentID,
		GatewaySignature: dto.GatewaySignature,
	})
	if gwErr != nil {
		return nil, false, gateway.SanitizeGatewayError(gwErr)
	}

	if gwResp == nil || !gwResp.Verified {
		reason := "payment verification failed"
		if gwResp != nil && gwResp.FailureReason != "" {
			reason = gwResp.FailureReason
		}
		return payment, false, appErrors.BadRequest(reason)
	}

	txID := gwResp.GatewayTransactionID
	if txID == "" {
		txID = dto.GatewayPaymentID
	}
	updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusSuccess, txID, "")
	if err != nil {
		return nil, false, err
	}
	s.syncOrderPaidWithRetry(ctx, payment.OrderID)
	return updated, true, nil
}

func (s *paymentService) syncOrderPaidWithRetry(ctx context.Context, orderID string) {
	if s.orderClient == nil {
		return
	}
	backoffs := []time.Duration{0, 100 * time.Millisecond, 250 * time.Millisecond}
	var lastErr error
	for _, wait := range backoffs {
		if wait > 0 {
			select {
			case <-ctx.Done():
				slog.WarnContext(ctx, "context cancelled while syncing order status to PAID; relying on outbox", "order_id", orderID, "error", ctx.Err())
				return
			case <-time.After(wait):
			}
		}
		if err := s.orderClient.UpdateOrderStatus(ctx, orderID, "PAID"); err == nil {
			return
		} else {
			lastErr = err
		}
	}
	slog.WarnContext(ctx, "failed to sync order status to PAID after retries; relying on PaymentSuccessful outbox event", "order_id", orderID, "error", lastErr)
}

func (s *paymentService) CreateRefund(ctx context.Context, dto *CreateRefundDTO) (*model.Refund, error) {
	if dto == nil || dto.PaymentID == "" {
		slog.WarnContext(ctx, "payment_id is required in CreateRefund service")
		return nil, appErrors.BadRequest("payment_id is required for refund")
	}
	if dto.Amount <= 0 {
		slog.WarnContext(ctx, "refund amount must be > 0 in CreateRefund service", "amount", dto.Amount)
		return nil, appErrors.BadRequest("refund amount must be greater than zero")
	}

	slog.InfoContext(ctx, "CreateRefund service called", "payment_id", dto.PaymentID, "amount", dto.Amount)

	// 1. Idempotency check: prevent duplicate refund requests
	if dto.IdempotencyKey != "" {
		existingRef, err := s.repo.GetRefundByIdempotencyKey(ctx, dto.IdempotencyKey)
		if err != nil && !errors.Is(err, repository.ErrRefundNotFound) && !appErrors.IsNotFound(err) {
			return nil, fmt.Errorf("failed to check existing refund: %w", err)
		}
		if existingRef != nil {
			if existingRef.PaymentID == dto.PaymentID {
				slog.InfoContext(ctx, "returning existing refund for duplicate idempotency key", "idempotency_key", dto.IdempotencyKey, "refund_id", existingRef.ID)
				return existingRef, nil
			}
			slog.WarnContext(ctx, "idempotency key conflict for refund", "idempotency_key", dto.IdempotencyKey)
			return nil, appErrors.Conflict("refund request with this idempotency key already exists for a different payment")
		}
	}

	// 2. Fetch payment
	payment, err := s.repo.GetPaymentByID(ctx, dto.PaymentID)
	if err != nil {
		slog.WarnContext(ctx, "failed to get payment for refund in service", "payment_id", dto.PaymentID, "error", err)
		return nil, err
	}

	if payment.Status == model.PaymentStatusRefunded {
		slog.WarnContext(ctx, "payment is already fully refunded", "payment_id", dto.PaymentID)
		return nil, appErrors.BadRequest("payment is already fully refunded")
	}

	if payment.Status != model.PaymentStatusSuccess && payment.Status != model.PaymentStatusPartiallyRefunded {
		slog.WarnContext(ctx, "cannot refund payment in non-refundable state", "payment_id", dto.PaymentID, "status", payment.Status)
		return nil, appErrors.BadRequest(fmt.Sprintf("cannot refund payment with status %s", payment.Status))
	}

	// 3. Check refundable amount: refund amount cannot exceed refundable amount
	totalRefunded, err := s.repo.GetTotalRefundedAmount(ctx, payment.ID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to query total refunded amount", "payment_id", payment.ID, "error", err)
		return nil, err
	}

	refundableAmount := payment.Amount - totalRefunded
	if dto.Amount > refundableAmount+1e-6 {
		slog.WarnContext(ctx, "refund amount exceeds refundable amount in service",
			"payment_id", dto.PaymentID,
			"requested_amount", dto.Amount,
			"total_payment_amount", payment.Amount,
			"already_refunded", totalRefunded,
			"remaining_refundable", refundableAmount,
		)
		return nil, appErrors.BadRequest(fmt.Sprintf("refund amount %.2f exceeds refundable amount %.2f", dto.Amount, refundableAmount))
	}

	// 4. Save previous status and transition payment to REFUND_PENDING
	prevStatus := payment.Status
	_, err = s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusRefundPending, "", "")
	if err != nil {
		slog.ErrorContext(ctx, "failed to update payment to REFUND_PENDING", "payment_id", payment.ID, "error", err)
		return nil, err
	}

	// 5. Persist initial refund record (status PENDING) and publish RefundInitiated
	refund := &model.Refund{
		PaymentID:      payment.ID,
		OrderID:        payment.OrderID,
		Amount:         dto.Amount,
		Reason:         dto.Reason,
		Status:         model.RefundStatusPending,
		IdempotencyKey: dto.IdempotencyKey,
	}

	if err := s.repo.CreateRefund(ctx, refund); err != nil {
		slog.ErrorContext(ctx, "failed to create refund record in service", "payment_id", payment.ID, "error", err)
		_, _ = s.repo.UpdatePaymentStatus(ctx, payment.ID, prevStatus, "", "")
		return nil, err
	}

	// 6. Call Payment Gateway
	gwCtx, gwCancel := context.WithTimeout(ctx, s.gatewayTimeout)
	defer gwCancel()

	gwReq := &gateway.RefundGatewayRequest{
		RefundID:             refund.ID,
		PaymentID:            payment.ID,
		GatewayTransactionID: payment.GatewayTransactionID,
		Amount:               dto.Amount,
		Reason:               dto.Reason,
		IdempotencyKey:       dto.IdempotencyKey,
	}

	gwResp, gwErr := s.gateway.RefundPayment(gwCtx, gwReq)
	if gwErr != nil {
		sanitizedErr := gateway.SanitizeGatewayError(gwErr)
		slog.WarnContext(ctx, "gateway refund failed in service", "refund_id", refund.ID, "error", sanitizedErr)
		updatedRef, _ := s.repo.UpdateRefundStatus(ctx, refund.ID, model.RefundStatusFailed, "")
		_, _ = s.repo.UpdatePaymentStatus(ctx, payment.ID, prevStatus, "", sanitizedErr.Error())
		if updatedRef != nil {
			return updatedRef, sanitizedErr
		}
		refund.Status = model.RefundStatusFailed
		return refund, sanitizedErr
	}

	if gwResp != nil && gwResp.Status == "SUCCESS" {
		newTotalRefunded := totalRefunded + dto.Amount
		targetPaymentStatus := model.PaymentStatusPartiallyRefunded
		if newTotalRefunded >= payment.Amount-1e-6 {
			targetPaymentStatus = model.PaymentStatusRefunded
		}

		updatedRef, updateRefErr := s.repo.UpdateRefundStatus(ctx, refund.ID, model.RefundStatusSuccess, gwResp.GatewayRefundID)
		if updateRefErr != nil {
			slog.ErrorContext(ctx, "failed to update refund status to SUCCESS in repository", "refund_id", refund.ID, "error", updateRefErr)
			return nil, updateRefErr
		}

		_, updatePmtErr := s.repo.UpdatePaymentStatus(ctx, payment.ID, targetPaymentStatus, payment.GatewayTransactionID, "")
		if updatePmtErr != nil {
			slog.ErrorContext(ctx, "failed to update payment status after refund success", "payment_id", payment.ID, "target_status", targetPaymentStatus, "error", updatePmtErr)
			return updatedRef, updatePmtErr
		}

		if targetPaymentStatus == model.PaymentStatusRefunded && s.orderClient != nil {
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "REFUNDED"); ordErr != nil {
				slog.WarnContext(ctx, "failed to update order status to REFUNDED", "order_id", payment.OrderID, "error", ordErr)
			}
		}

		slog.InfoContext(ctx, "refund processed successfully in service",
			"refund_id", updatedRef.ID,
			"gateway_refund_id", updatedRef.GatewayRefundID,
			"payment_status", targetPaymentStatus,
		)
		return updatedRef, nil
	}

	slog.WarnContext(ctx, "gateway refund rejected in service", "refund_id", refund.ID)
	updatedRef, _ := s.repo.UpdateRefundStatus(ctx, refund.ID, model.RefundStatusFailed, "")
	_, _ = s.repo.UpdatePaymentStatus(ctx, payment.ID, prevStatus, "", "Refund declined by gateway")
	if updatedRef != nil {
		return updatedRef, nil
	}
	refund.Status = model.RefundStatusFailed
	return refund, nil
}

func (s *paymentService) GetRefundsByPaymentID(ctx context.Context, paymentID string) ([]*model.Refund, error) {
	if paymentID == "" {
		slog.WarnContext(ctx, "payment_id is empty in GetRefundsByPaymentID service")
		return nil, appErrors.BadRequest("payment_id cannot be empty")
	}
	return s.repo.GetRefundsByPaymentID(ctx, paymentID)
}

func (s *paymentService) HandleRazorpayWebhook(ctx context.Context, body []byte) error {
	if len(body) == 0 {
		slog.WarnContext(ctx, "empty body in HandleRazorpayWebhook")
		return appErrors.BadRequest("webhook body cannot be empty")
	}

	var event model.RazorpayWebhookEvent
	if err := json.Unmarshal(body, &event); err != nil {
		slog.ErrorContext(ctx, "failed to unmarshal razorpay webhook payload", "error", err)
		return appErrors.BadRequest(fmt.Sprintf("invalid webhook json payload: %v", err))
	}

	slog.InfoContext(ctx, "received razorpay webhook event", "event_type", event.Event, "account_id", event.AccountID)

	// Deduplication / event ID resolution
	eventID := event.ID
	if eventID == "" {
		eventID = event.EventID
	}
	if eventID == "" {
		entityID := event.Payload.Payment.Entity.ID
		if entityID == "" {
			entityID = event.Payload.Order.Entity.ID
		}
		if entityID == "" {
			entityID = event.Payload.Refund.Entity.ID
		}
		eventID = fmt.Sprintf("%s_%s_%d", event.Event, entityID, event.CreatedAt)
	}

	// 1. Check idempotency / deduplication in payment_webhooks
	processed, _ := s.repo.IsWebhookProcessed(ctx, eventID)
	if processed {
		slog.InfoContext(ctx, "razorpay webhook event already processed, skipping duplicate", "event_id", eventID)
		return nil
	}

	// Save webhook for audit
	_ = s.repo.SaveWebhookEvent(ctx, &model.PaymentWebhook{
		EventID:   eventID,
		Provider:  "RAZORPAY",
		EventType: event.Event,
		Payload:   body,
		Processed: false,
	})

	var procErr error
	switch event.Event {
	case "payment.authorized", "payment.created":
		procErr = s.handlePaymentPendingWebhook(ctx, &event)
	case "payment.captured", "order.paid":
		procErr = s.handlePaymentSuccessWebhook(ctx, &event)
	case "payment.failed", "payment.disputed", "payment.dispute.created":
		procErr = s.handlePaymentFailedWebhook(ctx, &event)
	case "refund.processed", "refund.created", "refund.speed_processed":
		procErr = s.handleRefundSuccessWebhook(ctx, &event)
	case "refund.failed":
		procErr = s.handleRefundFailedWebhook(ctx, &event)
	default:
		slog.InfoContext(ctx, "unhandled razorpay webhook event type acknowledged", "event_type", event.Event)
		_ = s.repo.MarkWebhookProcessed(ctx, eventID)
		return nil
	}

	if procErr == nil {
		_ = s.repo.MarkWebhookProcessed(ctx, eventID)
	}
	return procErr
}

func (s *paymentService) findPaymentForWebhook(ctx context.Context, event *model.RazorpayWebhookEvent) (*model.Payment, error) {
	p := event.Payload.Payment.Entity
	ord := event.Payload.Order.Entity

	// 1. Check notes["payment_id"] on payment entity
	if paymentID, ok := p.Notes["payment_id"]; ok && paymentID != "" {
		pmt, err := s.repo.GetPaymentByID(ctx, paymentID)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	// 2. Check notes["payment_id"] on order entity
	if paymentID, ok := ord.Notes["payment_id"]; ok && paymentID != "" {
		pmt, err := s.repo.GetPaymentByID(ctx, paymentID)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	// 3. Check receipt on order entity (contains GoCart order_id)
	if ord.Receipt != "" {
		pmt, err := s.repo.GetPaymentByOrderID(ctx, ord.Receipt)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	// 4. Check notes["order_id"] on payment entity
	if orderID, ok := p.Notes["order_id"]; ok && orderID != "" {
		pmt, err := s.repo.GetPaymentByOrderID(ctx, orderID)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	// 5. Check p.OrderID (Razorpay Order ID) against gateway_transaction_id
	if p.OrderID != "" {
		pmt, err := s.repo.GetPaymentByGatewayTransactionID(ctx, p.OrderID)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	// 6. Check p.ID (Razorpay Payment ID) against gateway_transaction_id
	if p.ID != "" {
		pmt, err := s.repo.GetPaymentByGatewayTransactionID(ctx, p.ID)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	// 7. Check ord.ID (Razorpay Order ID on order entity) against gateway_transaction_id
	if ord.ID != "" {
		pmt, err := s.repo.GetPaymentByGatewayTransactionID(ctx, ord.ID)
		if err == nil && pmt != nil {
			return pmt, nil
		}
	}

	slog.WarnContext(ctx, "could not locate payment record for razorpay webhook event",
		"event_type", event.Event,
		"razorpay_payment_id", p.ID,
		"razorpay_order_id", p.OrderID,
		"receipt", ord.Receipt,
	)
	return nil, appErrors.NotFound("payment record not found for webhook event")
}

func (s *paymentService) handlePaymentPendingWebhook(ctx context.Context, event *model.RazorpayWebhookEvent) error {
	payment, err := s.findPaymentForWebhook(ctx, event)
	if err != nil {
		return err
	}

	if payment.Status == model.PaymentStatusPending {
		slog.InfoContext(ctx, "payment is already marked PENDING, skipping webhook update", "payment_id", payment.ID)
		return nil
	}

	if !model.CanTransitionPayment(payment.Status, model.PaymentStatusPending) {
		slog.InfoContext(ctx, "payment in terminal state, skipping pending update", "payment_id", payment.ID, "current_status", payment.Status)
		return nil
	}

	gatewayTxID := event.Payload.Payment.Entity.ID
	if gatewayTxID == "" {
		gatewayTxID = event.Payload.Order.Entity.ID
	}

	pEntity := event.Payload.Payment.Entity
	paymentMethod := ""
	if pEntity.Method != "" {
		paymentMethod = model.NormalizePaymentMethod(pEntity.Method)
	}

	updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusPending, gatewayTxID, "", paymentMethod)
	if err != nil {
		slog.ErrorContext(ctx, "failed to update payment status to PENDING via webhook", "payment_id", payment.ID, "error", err)
		return err
	}

	slog.InfoContext(ctx, "payment status updated to PENDING via razorpay webhook", "payment_id", updated.ID)
	return nil
}

func (s *paymentService) handlePaymentSuccessWebhook(ctx context.Context, event *model.RazorpayWebhookEvent) error {
	payment, err := s.findPaymentForWebhook(ctx, event)
	if err != nil {
		return err
	}

	gatewayTxID := event.Payload.Payment.Entity.ID
	if gatewayTxID == "" {
		gatewayTxID = event.Payload.Order.Entity.ID
	}

	pEntity := event.Payload.Payment.Entity
	paymentMethod := ""
	if pEntity.Method != "" {
		paymentMethod = model.NormalizePaymentMethod(pEntity.Method)
	}

	if payment.Status == model.PaymentStatusSuccess {
		slog.InfoContext(ctx, "payment is already marked SUCCESS, skipping webhook update", "payment_id", payment.ID)
		if s.orderClient != nil {
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "PAID"); ordErr != nil {
				slog.WarnContext(ctx, "failed to re-assert order status to PAID on already SUCCESS payment", "order_id", payment.OrderID, "error", ordErr)
			}
		}
		return nil
	}

	if !model.CanTransitionPayment(payment.Status, model.PaymentStatusSuccess) {
		slog.WarnContext(ctx, "ignoring success webhook due to invalid state transition",
			"payment_id", payment.ID,
			"current_status", payment.Status,
			"target_status", model.PaymentStatusSuccess,
		)
		return nil
	}

	updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusSuccess, gatewayTxID, "", paymentMethod)
	if err != nil {
		slog.ErrorContext(ctx, "failed to update payment status to SUCCESS via webhook", "payment_id", payment.ID, "error", err)
		return err
	}
	if s.orderClient != nil {
		if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "PAID"); ordErr != nil {
			slog.WarnContext(ctx, "failed to update order status to PAID via webhook", "order_id", payment.OrderID, "error", ordErr)
		}
	}

	slog.InfoContext(ctx, "payment status updated to SUCCESS via razorpay webhook", "payment_id", updated.ID, "gateway_tx_id", updated.GatewayTransactionID, "payment_method", updated.PaymentMethod)
	return nil
}

func (s *paymentService) handlePaymentFailedWebhook(ctx context.Context, event *model.RazorpayWebhookEvent) error {
	payment, err := s.findPaymentForWebhook(ctx, event)
	if err != nil {
		return err
	}

	pEntity := event.Payload.Payment.Entity
	paymentMethod := ""
	if pEntity.Method != "" {
		paymentMethod = model.NormalizePaymentMethod(pEntity.Method)
	}

	if payment.Status == model.PaymentStatusFailed {
		slog.InfoContext(ctx, "payment is already marked FAILED, skipping webhook update", "payment_id", payment.ID)
		return nil
	}

	if !model.CanTransitionPayment(payment.Status, model.PaymentStatusFailed) {
		slog.WarnContext(ctx, "ignoring failed webhook due to invalid state transition",
			"payment_id", payment.ID,
			"current_status", payment.Status,
			"target_status", model.PaymentStatusFailed,
		)
		return nil
	}

	gatewayTxID := pEntity.ID
	if gatewayTxID == "" {
		gatewayTxID = event.Payload.Order.Entity.ID
	}

	failureReason := pEntity.ErrorDescription
	if failureReason == "" {
		failureReason = pEntity.ErrorReason
	}
	if failureReason == "" {
		failureReason = "Payment failed at Razorpay gateway"
	}

	updated, err := s.repo.UpdatePaymentStatus(ctx, payment.ID, model.PaymentStatusFailed, gatewayTxID, failureReason, paymentMethod)
	if err != nil {
		slog.ErrorContext(ctx, "failed to update payment status to FAILED via webhook", "payment_id", payment.ID, "error", err)
		return err
	}
	if s.orderClient != nil {
		if ordErr := s.orderClient.UpdateOrderStatus(ctx, payment.OrderID, "PAYMENT_FAILED"); ordErr != nil {
			slog.WarnContext(ctx, "failed to update order status to PAYMENT_FAILED via webhook", "order_id", payment.OrderID, "error", ordErr)
		}
	}

	slog.InfoContext(ctx, "payment status updated to FAILED via razorpay webhook", "payment_id", updated.ID, "failure_reason", failureReason)
	return nil
}

func (s *paymentService) handleRefundSuccessWebhook(ctx context.Context, event *model.RazorpayWebhookEvent) error {
	refEntity := event.Payload.Refund.Entity
	if refEntity.ID == "" {
		slog.WarnContext(ctx, "refund entity ID is empty in refund webhook")
		return nil
	}

	var targetRefund *model.Refund
	refund, err := s.repo.GetRefundByGatewayRefundID(ctx, refEntity.ID)
	if err == nil && refund != nil {
		targetRefund = refund
	}

	var targetPayment *model.Payment
	if targetRefund != nil {
		targetPayment, _ = s.repo.GetPaymentByID(ctx, targetRefund.PaymentID)
	} else {
		if paymentID, ok := refEntity.Notes["payment_id"]; ok && paymentID != "" {
			targetPayment, _ = s.repo.GetPaymentByID(ctx, paymentID)
		}
		if targetPayment == nil && refEntity.PaymentID != "" {
			targetPayment, _ = s.repo.GetPaymentByID(ctx, refEntity.PaymentID)
		}
	}

	if targetRefund != nil {
		_, _ = s.repo.UpdateRefundStatus(ctx, targetRefund.ID, model.RefundStatusSuccess, refEntity.ID)
	}

	if targetPayment != nil {
		totalRefunded, _ := s.repo.GetTotalRefundedAmount(ctx, targetPayment.ID)
		targetStatus := model.PaymentStatusPartiallyRefunded
		if totalRefunded >= targetPayment.Amount-1e-6 {
			targetStatus = model.PaymentStatusRefunded
		}
		_, _ = s.repo.UpdatePaymentStatus(ctx, targetPayment.ID, targetStatus, "", "")
		if targetStatus == model.PaymentStatusRefunded && s.orderClient != nil {
			if ordErr := s.orderClient.UpdateOrderStatus(ctx, targetPayment.OrderID, "REFUNDED"); ordErr != nil {
				slog.WarnContext(ctx, "failed to update order status to REFUNDED via webhook", "order_id", targetPayment.OrderID, "error", ordErr)
			}
		}
		slog.InfoContext(ctx, "payment marked after refund webhook", "payment_id", targetPayment.ID, "status", targetStatus, "gateway_refund_id", refEntity.ID)
	}
	return nil
}

func (s *paymentService) handleRefundFailedWebhook(ctx context.Context, event *model.RazorpayWebhookEvent) error {
	refEntity := event.Payload.Refund.Entity
	if refEntity.ID == "" {
		return nil
	}

	refund, err := s.repo.GetRefundByGatewayRefundID(ctx, refEntity.ID)
	if err == nil && refund != nil {
		_, _ = s.repo.UpdateRefundStatus(ctx, refund.ID, model.RefundStatusFailed, refEntity.ID)
		// Safely restore payment status
		totalRefunded, _ := s.repo.GetTotalRefundedAmount(ctx, refund.PaymentID)
		targetStatus := model.PaymentStatusSuccess
		if totalRefunded > 0 {
			targetStatus = model.PaymentStatusPartiallyRefunded
		}
		_, _ = s.repo.UpdatePaymentStatus(ctx, refund.PaymentID, targetStatus, "", "Refund failed at Razorpay gateway")
		slog.InfoContext(ctx, "refund marked FAILED via razorpay webhook, restored payment status", "refund_id", refund.ID, "payment_status", targetStatus)
	}
	return nil
}

func (s *paymentService) HandleOrderCreated(ctx context.Context, event *events.OrderCreatedEvent, correlationID, traceID string) (*model.Payment, error) {
	if event == nil || strings.TrimSpace(event.OrderID) == "" {
		return nil, appErrors.BadRequest("order_id is required in OrderCreated payload")
	}

	orderID := strings.TrimSpace(event.OrderID)
	if strings.EqualFold(strings.TrimSpace(event.Status), "CONFIRMED") ||
		strings.EqualFold(strings.TrimSpace(event.OrderStatus), "CONFIRMED") ||
		strings.EqualFold(strings.TrimSpace(event.Status), "PENDING_PAYMENT") ||
		strings.EqualFold(strings.TrimSpace(event.OrderStatus), "PENDING_PAYMENT") {
		slog.InfoContext(ctx, "skipping auto-payment for COD or PENDING_PAYMENT order",
			"order_id", orderID,
			"status", event.Status,
		)
		return nil, nil
	}

	// 1. Idempotency Check: if payment already exists for this order in a terminal or active state, do not re-process
	existing, err := s.repo.GetPaymentByOrderID(ctx, orderID)
	if err == nil && existing != nil {
		if existing.Status == model.PaymentStatusSuccess ||
			existing.Status == model.PaymentStatusPending ||
			existing.Status == model.PaymentStatusFailed ||
			existing.Status == model.PaymentStatusCancelled {
			slog.InfoContext(ctx, "payment for order already exists, skipping duplicate processing",
				"order_id", orderID,
				"status", existing.Status,
				"payment_id", existing.ID,
			)
			return existing, nil
		}
	}

	// 2. Generate idempotency key for payment processing
	idempKey := fmt.Sprintf("order-pay-%s", orderID)

	currency := event.Currency
	if currency == "" {
		currency = "USD"
	}

	dto := &ProcessPaymentDTO{
		OrderID:        orderID,
		UserID:         event.UserID,
		PaymentMethod:  "CREDIT_CARD",
		IdempotencyKey: idempKey,
		ClientAmount:   event.TotalAmount,
		ClientCurrency: currency,
	}

	payment, err := s.ProcessPayment(ctx, dto)
	if err != nil {
		slog.ErrorContext(ctx, "failed to process payment for order in HandleOrderCreated", "order_id", orderID, "error", err)
		return nil, err
	}

	slog.InfoContext(ctx, "payment initiated and processed for order",
		"order_id", orderID,
		"payment_id", payment.ID,
		"status", payment.Status,
	)
	return payment, nil
}

func (s *paymentService) ProcessReturnRefund(ctx context.Context, dto *ProcessReturnRefundDTO) (*model.Refund, error) {
	if dto == nil {
		return nil, appErrors.BadRequest("return refund payload cannot be nil")
	}
	if strings.TrimSpace(dto.ReturnID) == "" {
		return nil, appErrors.BadRequest("return_id is required")
	}
	if strings.TrimSpace(dto.OrderID) == "" {
		return nil, appErrors.BadRequest("order_id is required")
	}

	// 1. Return type validation: supported types are RETURN, REPLACEMENT, EXCHANGE
	normType := strings.ToUpper(strings.TrimSpace(dto.Type))
	switch normType {
	case "REPLACEMENT", "EXCHANGE":
		slog.InfoContext(ctx, "non-monetary return type bypasses payment refund calls",
			"return_id", dto.ReturnID,
			"order_id", dto.OrderID,
			"type", normType,
		)
		return nil, nil
	case "RETURN":
		// Supported monetary return type
	default:
		slog.WarnContext(ctx, "unsupported return type rejected",
			"return_id", dto.ReturnID,
			"order_id", dto.OrderID,
			"type", dto.Type,
		)
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid or unsupported return type: %q (supported: RETURN, REPLACEMENT, EXCHANGE)", dto.Type))
	}

	// 2. Deterministic idempotency key based on return ID and order ID
	idempotencyKey := fmt.Sprintf("refund_%s_%s", dto.ReturnID, dto.OrderID)

	// Idempotency check: prevent duplicate refunds when events are retried or processed multiple times
	existingRef, err := s.repo.GetRefundByIdempotencyKey(ctx, idempotencyKey)
	if err != nil && !errors.Is(err, repository.ErrRefundNotFound) && !appErrors.IsNotFound(err) {
		return nil, fmt.Errorf("failed to check existing refund: %w", err)
	}

	if existingRef != nil {
		slog.InfoContext(ctx, "returning existing refund for idempotent duplicate return event",
			"return_id", dto.ReturnID,
			"idempotency_key", idempotencyKey,
			"refund_id", existingRef.ID,
			"status", existingRef.Status,
		)
		return existingRef, nil
	}

	// 3. Payment validation: verify that original payment exists and was successfully captured
	payment, err := s.repo.GetPaymentByOrderID(ctx, dto.OrderID)
	if err != nil || payment == nil {
		slog.WarnContext(ctx, "original payment not found for order",
			"return_id", dto.ReturnID,
			"order_id", dto.OrderID,
			"error", err,
		)
		return nil, appErrors.NotFound(fmt.Sprintf("payment for order %s not found", dto.OrderID))
	}

	if payment.Status != model.PaymentStatusSuccess && payment.Status != model.PaymentStatusPartiallyRefunded {
		slog.WarnContext(ctx, "payment is not in a captured/refundable state",
			"payment_id", payment.ID,
			"order_id", payment.OrderID,
			"status", payment.Status,
		)
		return nil, appErrors.BadRequest(fmt.Sprintf("cannot refund payment with status %s; payment must be successfully captured", payment.Status))
	}

	// 4. Refund amount calculation based on returned item and applicable refund rules
	refundAmount := dto.RefundAmount
	if refundAmount <= 0 {
		orderItemID := strings.TrimSpace(dto.OrderItemID)
		if orderItemID == "" {
			slog.WarnContext(ctx, "missing order_item_id when calculating item-level return refund",
				"return_id", dto.ReturnID,
				"order_id", dto.OrderID,
			)
			return nil, appErrors.BadRequest("order_item_id is required to resolve refundable amount for item-level return")
		}

		if s.orderClient == nil {
			slog.ErrorContext(ctx, "order client unavailable to resolve refundable amount",
				"return_id", dto.ReturnID,
				"order_id", dto.OrderID,
				"order_item_id", orderItemID,
			)
			return nil, fmt.Errorf("order client unavailable to resolve refundable amount for item %s", orderItemID)
		}

		order, oErr := s.orderClient.GetOrder(ctx, dto.OrderID)
		if oErr != nil {
			slog.ErrorContext(ctx, "failed to get order to resolve item refundable amount",
				"return_id", dto.ReturnID,
				"order_id", dto.OrderID,
				"order_item_id", orderItemID,
				"error", oErr,
			)
			return nil, fmt.Errorf("failed to retrieve order %s to resolve item refundable amount: %w", dto.OrderID, oErr)
		}
		if order == nil || len(order.Items) == 0 {
			slog.WarnContext(ctx, "order not found or has no items",
				"return_id", dto.ReturnID,
				"order_id", dto.OrderID,
				"order_item_id", orderItemID,
			)
			return nil, fmt.Errorf("order %s has no items to resolve refundable amount", dto.OrderID)
		}

		itemFound := false
		for _, it := range order.Items {
			if it.ID == orderItemID || it.ProductID == orderItemID {
				itemFound = true
				if it.TotalPrice > 0 {
					refundAmount = it.TotalPrice
				} else if it.UnitPrice > 0 {
					qty := it.Quantity
					if qty <= 0 {
						qty = 1
					}
					refundAmount = it.UnitPrice * float64(qty)
				}
				break
			}
		}

		if !itemFound || refundAmount <= 0 {
			slog.WarnContext(ctx, "could not resolve valid refundable amount for order item",
				"return_id", dto.ReturnID,
				"order_id", dto.OrderID,
				"order_item_id", orderItemID,
			)
			return nil, fmt.Errorf("could not resolve refundable amount for item %s in order %s", orderItemID, dto.OrderID)
		}
	}

	if refundAmount <= 0 {
		return nil, appErrors.BadRequest("refundable amount must be greater than zero")
	}

	totalRefunded, err := s.repo.GetTotalRefundedAmount(ctx, payment.ID)
	if err != nil {
		return nil, err
	}
	remaining := payment.Amount - totalRefunded
	if remaining <= 0 {
		slog.WarnContext(ctx, "payment is already fully refunded", "payment_id", payment.ID)
		return nil, appErrors.BadRequest("payment is already fully refunded")
	}
	if refundAmount > remaining {
		slog.InfoContext(ctx, "capping refund amount to remaining refundable balance",
			"requested_amount", refundAmount,
			"remaining_balance", remaining,
		)
		refundAmount = remaining
	}

	reason := dto.Reason
	if reason == "" {
		reason = fmt.Sprintf("Refund for approved return %s", dto.ReturnID)
	}

	return s.CreateRefund(ctx, &CreateRefundDTO{
		PaymentID:      payment.ID,
		Amount:         refundAmount,
		Reason:         reason,
		IdempotencyKey: idempotencyKey,
	})
}
