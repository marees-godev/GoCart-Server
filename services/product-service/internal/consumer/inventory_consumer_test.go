package consumer

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/marees-godev/GoCart-Server/contracts/events"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/product-service/internal/model"
)

type syncCall struct {
	productID         string
	variantID         *string
	availableQuantity int
	lowStockThreshold int
}

type stubProductService struct {
	calls []syncCall
}

func (s *stubProductService) CreateProduct(ctx context.Context, req dto.CreateProductRequest) (*model.Product, error) {
	return nil, nil
}
func (s *stubProductService) GetProduct(ctx context.Context, id string) (*model.Product, error) {
	return nil, nil
}
func (s *stubProductService) ListProducts(ctx context.Context, req dto.ListProductsRequest) ([]*model.Product, int32, error) {
	return nil, 0, nil
}
func (s *stubProductService) ListProductsWithFacets(ctx context.Context, req dto.ListProductsRequest) (*model.ProductListResult, error) {
	return nil, nil
}
func (s *stubProductService) SearchProducts(ctx context.Context, req dto.SearchProductsRequest) ([]*model.Product, int32, error) {
	return nil, 0, nil
}
func (s *stubProductService) SearchProductsWithFacets(ctx context.Context, req dto.SearchProductsRequest) (*model.ProductListResult, error) {
	return nil, nil
}
func (s *stubProductService) UpdateProduct(ctx context.Context, req dto.UpdateProductRequest) (*model.Product, error) {
	return nil, nil
}
func (s *stubProductService) DeleteProduct(ctx context.Context, id string) error { return nil }
func (s *stubProductService) DeleteProductVariant(ctx context.Context, productID, variantID string) error {
	return nil
}
func (s *stubProductService) ListRecentSearches(ctx context.Context, userID, sessionID string, limit int) ([]*model.RecentSearch, error) {
	return nil, nil
}
func (s *stubProductService) RecordRecentSearch(ctx context.Context, userID, sessionID, query string) (*model.RecentSearch, error) {
	return nil, nil
}
func (s *stubProductService) DeleteRecentSearch(ctx context.Context, id, userID, sessionID string) (bool, error) {
	return false, nil
}
func (s *stubProductService) ClearRecentSearches(ctx context.Context, userID, sessionID string) error {
	return nil
}
func (s *stubProductService) ReportProduct(ctx context.Context, req dto.ReportProductRequest) (*model.ProductReport, error) {
	return nil, nil
}
func (s *stubProductService) ListProductReports(ctx context.Context, req dto.ListProductReportsRequest) ([]*model.ProductReport, int32, error) {
	return nil, 0, nil
}
func (s *stubProductService) UpdateProductReportStatus(ctx context.Context, req dto.UpdateProductReportStatusRequest) (*model.ProductReport, error) {
	return nil, nil
}
func (s *stubProductService) SyncInventoryStock(ctx context.Context, productID string, variantID *string, availableQuantity int, lowStockThreshold int) error {
	s.calls = append(s.calls, syncCall{
		productID:         productID,
		variantID:         variantID,
		availableQuantity: availableQuantity,
		lowStockThreshold: lowStockThreshold,
	})
	return nil
}

func TestInventoryEventConsumer_HandleEvent(t *testing.T) {
	svc := &stubProductService{}
	c := NewInventoryEventConsumer(svc)

	varID := "var-1"
	payloadBytes, _ := json.Marshal(map[string]interface{}{
		"product_id":          "prod-1",
		"variant_id":          varID,
		"available_quantity":  0,
		"low_stock_threshold": 5,
	})

	for _, evtType := range []string{"InventoryCreated", "InventoryRestocked", "InventoryUpdated", "InventoryReserved", "InventoryReleased", "InventoryCommitted"} {
		env := &events.EventEnvelope{
			EventType: evtType,
			Data:      payloadBytes,
		}
		if err := c.HandleEvent(context.Background(), env); err != nil {
			t.Fatalf("HandleEvent(%s) failed: %v", evtType, err)
		}
	}

	if len(svc.calls) != 6 {
		t.Fatalf("expected 6 SyncInventoryStock calls, got %d", len(svc.calls))
	}
	if svc.calls[0].productID != "prod-1" || svc.calls[0].variantID == nil || *svc.calls[0].variantID != varID || svc.calls[0].availableQuantity != 0 {
		t.Fatalf("unexpected sync call payload: %+v", svc.calls[0])
	}

	// Unrelated event is ignored cleanly
	if err := c.HandleEvent(context.Background(), &events.EventEnvelope{EventType: "OrderCreated", Data: payloadBytes}); err != nil {
		t.Fatalf("expected unrelated event to be ignored, got %v", err)
	}
	if len(svc.calls) != 6 {
		t.Fatalf("expected no additional calls for unrelated event, got %d", len(svc.calls))
	}

	// Multi-warehouse event uses total_available_quantity (30) instead of single-warehouse available_quantity (10)
	multiWhPayload, _ := json.Marshal(map[string]interface{}{
		"product_id":               "prod-1",
		"variant_id":               varID,
		"available_quantity":       10,
		"total_available_quantity": 30,
		"low_stock_threshold":      5,
	})
	if err := c.HandleEvent(context.Background(), &events.EventEnvelope{EventType: "InventoryRestocked", Data: multiWhPayload}); err != nil {
		t.Fatalf("HandleEvent(multi-warehouse) failed: %v", err)
	}
	if got := svc.calls[len(svc.calls)-1].availableQuantity; got != 30 {
		t.Fatalf("expected aggregate multi-warehouse stock 30, got %d", got)
	}
}
