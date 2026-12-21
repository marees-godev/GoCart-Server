package consumer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/marees-godev/GoCart-Server/contracts/events"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/service"
)

type OrderEventConsumer struct {
	orderService   service.OrderService
	invoiceService service.InvoiceService
}

func NewOrderEventConsumer(orderService service.OrderService, invoiceService ...service.InvoiceService) *OrderEventConsumer {
	var invSvc service.InvoiceService
	if len(invoiceService) > 0 {
		invSvc = invoiceService[0]
	}
	return &OrderEventConsumer{
		orderService:   orderService,
		invoiceService: invSvc,
	}
}

// HandleEvent processes payment events to transition order lifecycle states idempotently.
func (c *OrderEventConsumer) HandleEvent(ctx context.Context, envelope *events.EventEnvelope) error {
	if envelope == nil {
		return appErrors.BadRequest("event envelope is nil")
	}

	// Propagate Correlation ID and Request ID into context
	if envelope.CorrelationID != "" {
		ctx = logger.WithCorrelationID(ctx, envelope.CorrelationID)
		ctx = logger.WithRequestID(ctx, envelope.CorrelationID)
	}

	switch envelope.EventType {
	case events.EventTypePaymentSuccessful:
		var payload events.PaymentSuccessfulEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal PaymentSuccessfulEvent payload: %w", err)
		}
		if strings.TrimSpace(payload.OrderID) == "" {
			payload.OrderID = envelope.AggregateID
		}
		_, err := c.orderService.HandlePaymentSuccessful(ctx, &payload, envelope.CorrelationID, envelope.TraceID)
		if err != nil {
			var appErr *appErrors.AppError
			if errors.As(err, &appErr) && (appErr.Code == appErrors.CodeBadRequest || appErr.Code == appErrors.CodeConflict || appErr.Code == appErrors.CodeNotFound) {
				slog.WarnContext(ctx, "non-retryable error in HandlePaymentSuccessful, acknowledging event",
					"order_id", payload.OrderID,
					"error", err,
				)
				return nil
			}
			return err
		}
		return nil

	case events.EventTypePaymentFailed:
		var payload events.PaymentFailedEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal PaymentFailedEvent payload: %w", err)
		}
		if strings.TrimSpace(payload.OrderID) == "" {
			payload.OrderID = envelope.AggregateID
		}
		_, err := c.orderService.HandlePaymentFailed(ctx, &payload, envelope.CorrelationID, envelope.TraceID)
		if err != nil {
			var appErr *appErrors.AppError
			if errors.As(err, &appErr) && (appErr.Code == appErrors.CodeBadRequest || appErr.Code == appErrors.CodeConflict || appErr.Code == appErrors.CodeNotFound) {
				slog.WarnContext(ctx, "non-retryable error in HandlePaymentFailed, acknowledging event",
					"order_id", payload.OrderID,
					"error", err,
				)
				return nil
			}
			return err
		}
		return nil

	case events.EventTypePaymentCancelled:
		var payload events.PaymentCancelledEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal PaymentCancelledEvent payload: %w", err)
		}
		if strings.TrimSpace(payload.OrderID) == "" {
			payload.OrderID = envelope.AggregateID
		}
		_, err := c.orderService.HandlePaymentCancelled(ctx, &payload, envelope.CorrelationID, envelope.TraceID)
		if err != nil {
			var appErr *appErrors.AppError
			if errors.As(err, &appErr) && (appErr.Code == appErrors.CodeBadRequest || appErr.Code == appErrors.CodeConflict || appErr.Code == appErrors.CodeNotFound) {
				slog.WarnContext(ctx, "non-retryable error in HandlePaymentCancelled, acknowledging event",
					"order_id", payload.OrderID,
					"error", err,
				)
				return nil
			}
			return err
		}
		return nil

	case events.EventTypeOrderPaymentConfirmed:
		if c.invoiceService == nil {
			return nil
		}
		var payload events.OrderPaymentConfirmedEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal OrderPaymentConfirmedEvent payload: %w", err)
		}
		orderID := strings.TrimSpace(payload.OrderID)
		if orderID == "" {
			orderID = strings.TrimSpace(envelope.AggregateID)
		}
		if orderID == "" {
			return nil
		}
		inv, err := c.invoiceService.GenerateInvoice(ctx, orderID)
		if err != nil {
			var appErr *appErrors.AppError
			if errors.As(err, &appErr) && (appErr.Code == appErrors.CodeBadRequest || appErr.Code == appErrors.CodeConflict || appErr.Code == appErrors.CodeNotFound || appErr.Code == appErrors.CodeFailedPrecondition) {
				slog.WarnContext(ctx, "non-retryable error in GenerateInvoice, acknowledging event",
					"order_id", orderID,
					"error", err,
				)
				return nil
			}
			return err
		}
		if inv != nil {
			slog.InfoContext(ctx, "Invoice generated from OrderPaymentConfirmed event",
				"order_id", orderID,
				"invoice_id", inv.ID,
				"invoice_number", inv.InvoiceNumber,
			)
		}
		return nil

	case events.EventTypeOrderShipped:
		var payload events.OrderShippedEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal OrderShippedEvent payload: %w", err)
		}
		orderID := strings.TrimSpace(payload.OrderID)
		if orderID == "" {
			orderID = strings.TrimSpace(envelope.AggregateID)
		}
		if orderID == "" {
			return nil
		}
		_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusShipped)
		return err

	case events.EventTypeOrderDelivered:
		var payload events.OrderDeliveredEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal OrderDeliveredEvent payload: %w", err)
		}
		orderID := strings.TrimSpace(payload.OrderID)
		if orderID == "" {
			orderID = strings.TrimSpace(envelope.AggregateID)
		}
		if orderID == "" {
			return nil
		}
		_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusDelivered)
		return err

	case events.EventTypeOrderCancelled:
		var payload events.OrderCancelledEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal OrderCancelledEvent payload: %w", err)
		}
		orderID := strings.TrimSpace(payload.OrderID)
		if orderID == "" {
			orderID = strings.TrimSpace(envelope.AggregateID)
		}
		if orderID == "" {
			return nil
		}
		reason := payload.Reason
		if strings.TrimSpace(reason) == "" {
			reason = "Order cancelled"
		}
		_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusCancelled, reason)
		return err

	case events.EventTypeDeliveryStatusChanged:
		var payload events.DeliveryStatusChangedEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal DeliveryStatusChangedEvent payload: %w", err)
		}
		orderID := strings.TrimSpace(payload.OrderID)
		if orderID == "" {
			orderID = strings.TrimSpace(envelope.AggregateID)
		}
		if orderID == "" {
			return nil
		}
		switch strings.ToUpper(strings.TrimSpace(payload.NewStatus)) {
		case "PICKED_UP", "IN_TRANSIT":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusShipped)
			return err
		case "OUT_FOR_DELIVERY":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusOutForDelivery)
			return err
		case "DELIVERED":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusDelivered)
			return err
		case "CANCELLED":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusCancelled, "Delivery cancelled")
			return err
		default:
			return nil
		}

	case events.EventTypeDeliveryStatusUpdated:
		var payload events.DeliveryStatusUpdatedEvent
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal DeliveryStatusUpdatedEvent payload: %w", err)
		}
		orderID := strings.TrimSpace(payload.OrderID)
		if orderID == "" {
			orderID = strings.TrimSpace(envelope.AggregateID)
		}
		if orderID == "" {
			return nil
		}
		switch strings.ToUpper(strings.TrimSpace(payload.NewStatus)) {
		case "PICKED_UP", "IN_TRANSIT":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusShipped)
			return err
		case "OUT_FOR_DELIVERY":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusOutForDelivery)
			return err
		case "DELIVERED":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusDelivered)
			return err
		case "CANCELLED":
			_, err := c.orderService.UpdateOrderStatus(ctx, orderID, model.OrderStatusCancelled, "Delivery cancelled")
			return err
		default:
			return nil
		}

	default:
		// Silently acknowledge unhandled events
		return nil
	}
}
