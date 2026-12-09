package consumer

import (
	"context"
	"fmt"
	"strings"

	"github.com/marees-godev/GoCart-Server/contracts/events"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/service"
)

type inventoryStockPayload struct {
	ProductID              string  `json:"product_id"`
	VariantID              *string `json:"variant_id,omitempty"`
	AvailableQuantity      int     `json:"available_quantity"`
	TotalAvailableQuantity *int    `json:"total_available_quantity,omitempty"`
	LowStockThreshold      int     `json:"low_stock_threshold"`
}

// InventoryEventConsumer syncs product and variant stock/status from inventory domain events.
type InventoryEventConsumer struct {
	productService service.ProductService
}

func NewInventoryEventConsumer(productService service.ProductService) *InventoryEventConsumer {
	return &InventoryEventConsumer{
		productService: productService,
	}
}

func (c *InventoryEventConsumer) HandleEvent(ctx context.Context, envelope *events.EventEnvelope) error {
	if envelope == nil {
		return appErrors.BadRequest("event envelope is nil")
	}

	if envelope.CorrelationID != "" {
		ctx = logger.WithCorrelationID(ctx, envelope.CorrelationID)
		ctx = logger.WithRequestID(ctx, envelope.CorrelationID)
	}

	switch envelope.EventType {
	case "InventoryCreated", "InventoryRestocked", "InventoryUpdated", "InventoryReserved", "InventoryReleased", "InventoryCommitted", "InventoryLow":
		var payload inventoryStockPayload
		if err := envelope.UnmarshalData(&payload); err != nil {
			return fmt.Errorf("failed to unmarshal %s payload: %w", envelope.EventType, err)
		}
		if strings.TrimSpace(payload.ProductID) == "" {
			return nil
		}
		qty := payload.AvailableQuantity
		if payload.TotalAvailableQuantity != nil {
			qty = *payload.TotalAvailableQuantity
		}
		return c.productService.SyncInventoryStock(
			ctx,
			strings.TrimSpace(payload.ProductID),
			payload.VariantID,
			qty,
			payload.LowStockThreshold,
		)
	default:
		return nil
	}
}
