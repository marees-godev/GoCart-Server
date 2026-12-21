package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/service"
)

type memoryDeliveryRepo struct {
	mu                sync.RWMutex
	deliveries        map[string]*model.Delivery
	byOrderID         map[string]string
	byTracking        map[string]string
	warehouses        map[uuid.UUID]*model.Warehouse
	partnerProfiles   map[uuid.UUID]*model.DeliveryPartnerProfile
	partnerWarehouses map[uuid.UUID][]uuid.UUID
}

func newMemoryDeliveryRepo() repository.DeliveryRepository {
	return &memoryDeliveryRepo{
		deliveries:        make(map[string]*model.Delivery),
		byOrderID:         make(map[string]string),
		byTracking:        make(map[string]string),
		warehouses:        make(map[uuid.UUID]*model.Warehouse),
		partnerProfiles:   make(map[uuid.UUID]*model.DeliveryPartnerProfile),
		partnerWarehouses: make(map[uuid.UUID][]uuid.UUID),
	}
}

func (r *memoryDeliveryRepo) Create(ctx context.Context, delivery *model.Delivery) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if delivery.ID == "" {
		delivery.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if delivery.CreatedAt.IsZero() {
		delivery.CreatedAt = now
	}
	if delivery.UpdatedAt.IsZero() {
		delivery.UpdatedAt = now
	}

	stored := *delivery
	stored.TrackingUpdates = append(stored.TrackingUpdates, model.TrackingUpdate{
		ID:         uuid.NewString(),
		DeliveryID: stored.ID,
		Status:     stored.Status,
		Location:   stored.ShippingAddress.City,
		Notes:      "Delivery record created",
		CreatedAt:  stored.CreatedAt,
	})
	delivery.TrackingUpdates = append([]model.TrackingUpdate(nil), stored.TrackingUpdates...)
	r.deliveries[delivery.ID] = &stored
	r.byOrderID[delivery.OrderID] = delivery.ID
	r.byTracking[delivery.TrackingNumber] = delivery.ID
	return nil
}

func (r *memoryDeliveryRepo) GetByID(ctx context.Context, id string) (*model.Delivery, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	d, ok := r.deliveries[id]
	if !ok {
		return nil, appErrors.NotFound("delivery not found")
	}
	copyD := *d
	return &copyD, nil
}

func (r *memoryDeliveryRepo) GetByOrderID(ctx context.Context, orderID string) (*model.Delivery, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	id, ok := r.byOrderID[orderID]
	if !ok {
		return nil, appErrors.NotFound("delivery not found for order")
	}
	return r.GetByID(ctx, id)
}

func (r *memoryDeliveryRepo) GetByTrackingNumber(ctx context.Context, trackingNumber string) (*model.Delivery, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	id, ok := r.byTracking[trackingNumber]
	if !ok {
		return nil, appErrors.NotFound("delivery not found for tracking number")
	}
	return r.GetByID(ctx, id)
}

func (r *memoryDeliveryRepo) List(ctx context.Context, limit, offset int, status string, deliveryPartners ...string) ([]*model.Delivery, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []*model.Delivery
	for _, d := range r.deliveries {
		if status == "" || string(d.Status) == status {
			copyD := *d
			result = append(result, &copyD)
		}
	}
	return result, len(result), nil
}

func (r *memoryDeliveryRepo) UpdateStatus(ctx context.Context, id string, status model.DeliveryStatus) (*model.Delivery, error) {
	return r.UpdateStatusWithDetails(ctx, id, status, nil, nil, "", "")
}

func (r *memoryDeliveryRepo) UpdateStatusWithDetails(ctx context.Context, id string, status model.DeliveryStatus, estimatedDelivery, actualDelivery *time.Time, location, notes string) (*model.Delivery, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	d, ok := r.deliveries[id]
	if !ok {
		return nil, appErrors.NotFound("delivery not found")
	}

	cleanStatus := model.DeliveryStatus(strings.ToUpper(strings.TrimSpace(string(status))))
	if !model.IsValidStatus(cleanStatus) {
		return nil, appErrors.BadRequest("invalid or unknown delivery status: " + string(status))
	}

	if d.Status == cleanStatus {
		if estimatedDelivery != nil {
			d.EstimatedDelivery = estimatedDelivery
		}
		if actualDelivery != nil {
			d.ActualDelivery = actualDelivery
		}
		copyD := *d
		return &copyD, nil
	}

	if err := d.TransitionStatus(cleanStatus); err != nil {
		return nil, err
	}

	if estimatedDelivery != nil {
		d.EstimatedDelivery = estimatedDelivery
	}
	if cleanStatus == model.StatusDelivered {
		if actualDelivery != nil {
			d.ActualDelivery = actualDelivery
		} else if d.ActualDelivery == nil {
			now := time.Now().UTC()
			d.ActualDelivery = &now
		}
	} else if actualDelivery != nil {
		d.ActualDelivery = actualDelivery
	}

	d.Status = cleanStatus
	d.UpdatedAt = time.Now().UTC()
	d.TrackingUpdates = append(d.TrackingUpdates, model.TrackingUpdate{
		ID:         uuid.NewString(),
		DeliveryID: d.ID,
		Status:     cleanStatus,
		Location:   location,
		Notes:      notes,
		CreatedAt:  d.UpdatedAt,
	})
	copyD := *d
	copyD.TrackingUpdates = append([]model.TrackingUpdate(nil), d.TrackingUpdates...)
	return &copyD, nil
}

func (r *memoryDeliveryRepo) GetTrackingHistory(ctx context.Context, deliveryID string) ([]model.TrackingUpdate, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	d, ok := r.deliveries[deliveryID]
	if !ok {
		return nil, appErrors.NotFound("delivery not found")
	}
	return append([]model.TrackingUpdate(nil), d.TrackingUpdates...), nil
}

func (r *memoryDeliveryRepo) GetAvailableWarehouses(ctx context.Context) ([]*model.Warehouse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make([]*model.Warehouse, 0, len(r.warehouses))
	for _, w := range r.warehouses {
		if w.IsActive {
			cp := *w
			res = append(res, &cp)
		}
	}
	return res, nil
}

func (r *memoryDeliveryRepo) GetWarehouseByID(ctx context.Context, partnerID uuid.UUID, id uuid.UUID) (*model.Warehouse, error) {
	if partnerID == uuid.Nil {
		return nil, appErrors.BadRequest("delivery_partner_id is mandatory to proceed")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	w, ok := r.warehouses[id]
	if !ok || w.DeliveryPartnerID != partnerID {
		return nil, appErrors.NotFound("warehouse not found")
	}
	cp := *w
	return &cp, nil
}




func (r *memoryDeliveryRepo) GetWarehousesByPartnerID(ctx context.Context, partnerID uuid.UUID) ([]*model.Warehouse, error) {
	if partnerID == uuid.Nil {
		return nil, appErrors.BadRequest("delivery_partner_id is mandatory to proceed")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make([]*model.Warehouse, 0)
	for _, w := range r.warehouses {
		if w.DeliveryPartnerID == partnerID {
			cp := *w
			res = append(res, &cp)
		}
	}
	return res, nil
}

func (r *memoryDeliveryRepo) GetPartnerWarehouses(ctx context.Context, partnerID uuid.UUID) ([]*model.Warehouse, error) {
	return r.GetWarehousesByPartnerID(ctx, partnerID)
}

func (r *memoryDeliveryRepo) CreateWarehouse(ctx context.Context, w *model.Warehouse) error {
	if w.DeliveryPartnerID == uuid.Nil {
		return appErrors.BadRequest("delivery_partner_id is mandatory to proceed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if w.ID == uuid.Nil {
		w.ID = uuid.New()
	}
	cp := *w
	r.warehouses[w.ID] = &cp
	return nil
}

func (r *memoryDeliveryRepo) UpdateWarehouse(ctx context.Context, w *model.Warehouse) (*model.Warehouse, error) {
	if w.DeliveryPartnerID == uuid.Nil {
		return nil, appErrors.BadRequest("delivery_partner_id is mandatory to proceed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.warehouses[w.ID]
	if !ok || existing.DeliveryPartnerID != w.DeliveryPartnerID {
		return nil, appErrors.NotFound("warehouse not found")
	}
	cp := *w
	r.warehouses[w.ID] = &cp
	return &cp, nil
}




func (r *memoryDeliveryRepo) DeleteWarehouse(ctx context.Context, partnerID uuid.UUID, id uuid.UUID) error {
	if partnerID == uuid.Nil {
		return appErrors.BadRequest("delivery_partner_id is mandatory to proceed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.warehouses[id]
	if !ok || existing.DeliveryPartnerID != partnerID {
		return appErrors.NotFound("warehouse not found")
	}
	delete(r.warehouses, id)
	return nil
}

func (r *memoryDeliveryRepo) CreateOrUpdatePartnerProfile(ctx context.Context, profile *model.DeliveryPartnerProfile) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if profile.ID == uuid.Nil {
		profile.ID = uuid.New()
	}
	cp := *profile
	r.partnerProfiles[profile.PartnerID] = &cp
	return nil
}

func (r *memoryDeliveryRepo) GetPartnerProfile(ctx context.Context, partnerID uuid.UUID) (*model.DeliveryPartnerProfile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.partnerProfiles[partnerID]
	if !ok {
		return nil, appErrors.NotFound("partner profile not found")
	}
	cp := *p
	return &cp, nil
}

func (r *memoryDeliveryRepo) GetPartnerProfileByCompanyName(ctx context.Context, name string) (*model.DeliveryPartnerProfile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clean := strings.ToLower(strings.TrimSpace(name))
	for _, p := range r.partnerProfiles {
		if strings.ToLower(strings.TrimSpace(p.CompanyName)) == clean {
			cp := *p
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("partner profile not found")
}

func (r *memoryDeliveryRepo) GetPartnerProfileByGSTIN(ctx context.Context, gstin string) (*model.DeliveryPartnerProfile, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clean := strings.ToUpper(strings.TrimSpace(gstin))
	for _, p := range r.partnerProfiles {
		if p.GSTIN != nil && strings.ToUpper(strings.TrimSpace(*p.GSTIN)) == clean && p.DeletedAt == nil {
			cp := *p
			return &cp, nil
		}
	}
	return nil, appErrors.NotFound("delivery partner profile not found")
}

func (r *memoryDeliveryRepo) ListAppealedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make([]*model.DeliveryPartnerProfile, 0)
	for _, p := range r.partnerProfiles {
		if p.ApprovalStatus == model.ApprovalStatusAppealed && p.DeletedAt == nil {
			cp := *p
			res = append(res, &cp)
		}
	}
	return res, len(res), nil
}

func (r *memoryDeliveryRepo) ListApprovedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make([]*model.DeliveryPartnerProfile, 0)
	for _, p := range r.partnerProfiles {
		if p.ApprovalStatus == model.ApprovalStatusApproved && p.IsActive && p.DeletedAt == nil {
			cp := *p
			res = append(res, &cp)
		}
	}
	return res, len(res), nil
}

func (r *memoryDeliveryRepo) SoftDeletePartnerProfile(ctx context.Context, partnerID uuid.UUID, deletedAt time.Time, reason ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return appErrors.NotFound("partner profile not found")
	}
	p.DeletedAt = &deletedAt
	p.IsActive = false
	if len(reason) > 0 && reason[0] != "" {
		p.DeletionReason = &reason[0]
	}
	return nil
}

func (r *memoryDeliveryRepo) SoftDeleteExpiredDeactivatedPartners(ctx context.Context, cutoff time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	now := time.Now().UTC()
	for _, p := range r.partnerProfiles {
		if !p.IsActive && p.DeactivatedAt != nil && (p.DeactivatedAt.Before(cutoff) || p.DeactivatedAt.Equal(cutoff)) && p.DeletedAt == nil {
			p.DeletedAt = &now
			count++
		}
	}
	return count, nil
}




func setupTestApp(t *testing.T) (*fiber.App, service.DeliveryService) {
	t.Helper()
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)

	app := fiber.New()
	h := handler.NewDeliveryHandler(svc)
	h.RegisterRoutes(app)

	return app, svc
}

func TestCustomerTrackingEndpoint_ByOrderID(t *testing.T) {
	app, svc := setupTestApp(t)
	ctx := context.Background()

	orderID := "ord-" + uuid.NewString()
	delivery, err := svc.HandleOrderConfirmed(ctx, &dto.OrderConfirmedPayload{
		OrderID:         orderID,
		DeliveryPartner: "FEDEX",
		ShippingAddress: &model.ShippingAddress{
			Street:        "789 Pine St",
			City:          "Portland",
			State:         "OR",
			PostalCode:    "97201",
			Country:       "USA",
			ContactNumber: "+1-555-0123",
		},
	})
	if err != nil {
		t.Fatalf("failed to create delivery: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/orders/"+orderID+"/tracking", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	var trackingResp dto.TrackingResponse
	if err := json.Unmarshal(body, &trackingResp); err != nil {
		t.Fatalf("failed to unmarshal tracking response: %v", err)
	}

	if trackingResp.OrderID != orderID {
		t.Errorf("expected order_id %s, got %s", orderID, trackingResp.OrderID)
	}
	if trackingResp.TrackingNumber != delivery.TrackingNumber {
		t.Errorf("expected tracking_number %s, got %s", delivery.TrackingNumber, trackingResp.TrackingNumber)
	}
	if trackingResp.DeliveryPartner != "FEDEX" {
		t.Errorf("expected delivery_partner 'FEDEX', got %s", trackingResp.DeliveryPartner)
	}
	if trackingResp.Status != model.StatusCreated {
		t.Errorf("expected status 'CREATED', got %s", trackingResp.Status)
	}
	if trackingResp.ShippingAddress.Street != "789 Pine St" {
		t.Errorf("expected street '789 Pine St', got %s", trackingResp.ShippingAddress.Street)
	}
	if trackingResp.ShippingAddress.ContactNumber != "+1-555-0123" {
		t.Errorf("expected contact_number '+1-555-0123', got %s", trackingResp.ShippingAddress.ContactNumber)
	}
	if trackingResp.UpdatedAt == "" {
		t.Errorf("expected updated_at to be non-empty")
	}
}

func TestCustomerTrackingEndpoint_ByTrackingNumber(t *testing.T) {
	app, svc := setupTestApp(t)
	ctx := context.Background()

	orderID := "ord-" + uuid.NewString()
	delivery, err := svc.HandleOrderConfirmed(ctx, &dto.OrderConfirmedPayload{
		OrderID:         orderID,
		DeliveryPartner: "DHL",
		ShippingAddress: &model.ShippingAddress{
			Street:        "100 Broadway",
			City:          "New York",
			State:         "NY",
			PostalCode:    "10005",
			Country:       "USA",
			ContactNumber: "+1-555-0199",
		},
	})
	if err != nil {
		t.Fatalf("failed to create delivery: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/deliveries/"+delivery.TrackingNumber, nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	var trackingResp dto.TrackingResponse
	if err := json.Unmarshal(body, &trackingResp); err != nil {
		t.Fatalf("failed to unmarshal tracking response: %v", err)
	}

	if trackingResp.TrackingNumber != delivery.TrackingNumber {
		t.Errorf("expected tracking_number %s, got %s", delivery.TrackingNumber, trackingResp.TrackingNumber)
	}
	if trackingResp.DeliveryPartner != "DHL" {
		t.Errorf("expected delivery_partner 'DHL', got %s", trackingResp.DeliveryPartner)
	}
}

func TestCustomerTrackingEndpoint_NotFound(t *testing.T) {
	app, _ := setupTestApp(t)

	// Non-existent order tracking
	req1 := httptest.NewRequest(http.MethodGet, "/orders/non-existent-order-id/tracking", nil)
	resp1, err := app.Test(req1)
	if err != nil {
		t.Fatalf("failed to execute request: %v", err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusNotFound {
		t.Errorf("expected status 404 for non-existent order, got %d", resp1.StatusCode)
	}

	// Non-existent tracking number
	req2 := httptest.NewRequest(http.MethodGet, "/deliveries/NON_EXISTENT_TRK_NUM", nil)
	resp2, err := app.Test(req2)
	if err != nil {
		t.Fatalf("failed to execute request: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("expected status 404 for non-existent tracking number, got %d", resp2.StatusCode)
	}
}

func TestDeliveryStatusUpdate_ValidTransition(t *testing.T) {
	app, svc := setupTestApp(t)
	ctx := context.Background()

	orderID := "ord-" + uuid.NewString()
	delivery, err := svc.HandleOrderConfirmed(ctx, &dto.OrderConfirmedPayload{
		OrderID: orderID,
		ShippingAddress: &model.ShippingAddress{
			Street:        "123 Elm St",
			City:          "Boston",
			State:         "MA",
			PostalCode:    "02108",
			Country:       "USA",
			ContactNumber: "+1-555-0101",
		},
	})
	if err != nil {
		t.Fatalf("failed to create delivery: %v", err)
	}

	// Update CREATED -> PICKED_UP
	updateBody, _ := json.Marshal(dto.UpdateStatusRequest{
		Status: model.StatusPickedUp,
	})
	req := httptest.NewRequest(http.MethodPatch, "/deliveries/"+delivery.ID+"/status", bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("failed to execute PATCH request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	var respMap map[string]any
	if err := json.Unmarshal(body, &respMap); err != nil {
		t.Fatalf("failed to unmarshal JSON response: %v", err)
	}

	if respMap["status"] != string(model.StatusPickedUp) {
		t.Errorf("expected status PICKED_UP, got %v", respMap["status"])
	}
}

func TestDeliveryStatusUpdate_DisallowedTransition_Rejected(t *testing.T) {
	app, svc := setupTestApp(t)
	ctx := context.Background()

	orderID := "ord-" + uuid.NewString()
	delivery, err := svc.HandleOrderConfirmed(ctx, &dto.OrderConfirmedPayload{
		OrderID: orderID,
		ShippingAddress: &model.ShippingAddress{
			Street:        "123 Elm St",
			City:          "Boston",
			State:         "MA",
			PostalCode:    "02108",
			Country:       "USA",
			ContactNumber: "+1-555-0102",
		},
	})
	if err != nil {
		t.Fatalf("failed to create delivery: %v", err)
	}

	// Disallowed: CREATED -> DELIVERED (skipping intermediate states)
	updateBody, _ := json.Marshal(dto.UpdateStatusRequest{
		Status: model.StatusDelivered,
	})
	req := httptest.NewRequest(http.MethodPatch, "/deliveries/"+delivery.ID+"/status", bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("failed to execute PATCH request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected status 422 Unprocessable Entity, got %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	var errResp map[string]any
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatalf("failed to unmarshal error response: %v", err)
	}

	errDetails, ok := errResp["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected 'error' object in response, got %v", errResp)
	}

	if errDetails["code"] != appErrors.CodeUnprocessableEntity {
		t.Errorf("expected code UNPROCESSABLE_ENTITY, got %v", errDetails["code"])
	}
}

func TestDeliveryStatusUpdate_TerminalState_Rejected(t *testing.T) {
	app, svc := setupTestApp(t)
	ctx := context.Background()

	orderID := "ord-" + uuid.NewString()
	delivery, err := svc.HandleOrderConfirmed(ctx, &dto.OrderConfirmedPayload{
		OrderID: orderID,
		ShippingAddress: &model.ShippingAddress{
			Street:        "123 Elm St",
			City:          "Boston",
			State:         "MA",
			PostalCode:    "02108",
			Country:       "USA",
			ContactNumber: "+1-555-0103",
		},
	})
	if err != nil {
		t.Fatalf("failed to create delivery: %v", err)
	}

	// Transition to FAILED (terminal state)
	_, err = svc.UpdateStatus(ctx, delivery.ID, model.StatusFailed)
	if err != nil {
		t.Fatalf("failed to transition to FAILED: %v", err)
	}

	// Attempt transition out of FAILED -> DELIVERED
	updateBody, _ := json.Marshal(dto.UpdateStatusRequest{
		Status: model.StatusDelivered,
	})
	req := httptest.NewRequest(http.MethodPatch, "/deliveries/"+delivery.ID+"/status", bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("failed to execute PATCH request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected status 422 for terminal state transition, got %d", resp.StatusCode)
	}
}

func TestDeliveryStatusUpdate_NotFound(t *testing.T) {
	app, _ := setupTestApp(t)

	updateBody, _ := json.Marshal(dto.UpdateStatusRequest{
		Status: model.StatusPickedUp,
	})
	req := httptest.NewRequest(http.MethodPatch, "/deliveries/non-existent-id/status", bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("failed to execute request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected status 404 for non-existent delivery, got %d", resp.StatusCode)
	}
}


func TestPartnerProfile_NeverBypassesAuthentication(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)

	t.Run("Protected endpoint rejects request when JWT secret is empty", func(t *testing.T) {
		app := fiber.New()
		h := handler.NewDeliveryHandler(svc) // no secret provided
		h.RegisterRoutes(app)

		req := httptest.NewRequest(http.MethodGet, "/api/partners/me", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusInternalServerError {
			t.Errorf("expected 500 rejection because authentication cannot be configured, got %d", resp.StatusCode)
		}
	})

	t.Run("Protected endpoint rejects request when unauthenticated", func(t *testing.T) {
		app := fiber.New()
		h := handler.NewDeliveryHandler(svc, "test-secret-key-12345")
		h.RegisterRoutes(app)

		req := httptest.NewRequest(http.MethodGet, "/api/partners/me", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("expected 401 Unauthorized for missing token, got %d", resp.StatusCode)
		}
	})
}

func TestDeliveryTrackingHistory_ChronologicalAndAuthorized(t *testing.T) {
	secret := "test-secret-key-for-tracking-history"
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	app := fiber.New()
	h := handler.NewDeliveryHandler(svc, secret)
	h.RegisterRoutes(app)

	ctx := context.Background()
	orderID := "ord-" + uuid.NewString()
	delivery, err := svc.HandleOrderConfirmed(ctx, &dto.OrderConfirmedPayload{
		OrderID:         orderID,
		DeliveryPartner: "FEDEX",
		ShippingAddress: &model.ShippingAddress{
			UserID:        "cust-101",
			Street:        "10 Main St",
			City:          "Austin",
			State:         "TX",
			PostalCode:    "78701",
			Country:       "USA",
			ContactNumber: "+1-555-0101",
		},
	})
	if err != nil {
		t.Fatalf("HandleOrderConfirmed failed: %v", err)
	}

	if _, err := svc.ProcessStatusUpdate(ctx, &dto.DeliveryStatusUpdateRequest{
		DeliveryID: delivery.ID,
		Status:     model.StatusPickedUp,
		Location:   "Austin Origin",
		Notes:      "Picked up from seller",
	}); err != nil {
		t.Fatalf("ProcessStatusUpdate PICKED_UP failed: %v", err)
	}
	if _, err := svc.ProcessStatusUpdate(ctx, &dto.DeliveryStatusUpdateRequest{
		DeliveryID: delivery.ID,
		Status:     model.StatusInTransit,
		Location:   "Dallas Hub",
		Notes:      "Departed facility",
	}); err != nil {
		t.Fatalf("ProcessStatusUpdate IN_TRANSIT failed: %v", err)
	}

	ownerToken, err := auth.GenerateToken(auth.UserContext{
		UserID: "cust-101",
		Role:   auth.RoleCustomer,
	}, secret, time.Hour)
	if err != nil {
		t.Fatalf("failed to generate owner token: %v", err)
	}
	otherToken, err := auth.GenerateToken(auth.UserContext{
		UserID: "cust-999",
		Role:   auth.RoleCustomer,
	}, secret, time.Hour)
	if err != nil {
		t.Fatalf("failed to generate other token: %v", err)
	}

	reqOwner := httptest.NewRequest(http.MethodGet, "/orders/"+orderID+"/tracking/history", nil)
	reqOwner.Header.Set("Authorization", "Bearer "+ownerToken)
	respOwner, err := app.Test(reqOwner)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer respOwner.Body.Close()
	if respOwner.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for owner, got %d", respOwner.StatusCode)
	}

	var histBody struct {
		DeliveryID      string                       `json:"delivery_id"`
		OrderID         string                       `json:"order_id"`
		TrackingUpdates []dto.TrackingUpdateResponse `json:"tracking_updates"`
	}
	if err := json.NewDecoder(respOwner.Body).Decode(&histBody); err != nil {
		t.Fatalf("failed to decode history body: %v", err)
	}
	if len(histBody.TrackingUpdates) != 3 {
		t.Fatalf("expected 3 non-overwritten tracking updates, got %d", len(histBody.TrackingUpdates))
	}
	if histBody.TrackingUpdates[0].Status != model.StatusCreated ||
		histBody.TrackingUpdates[1].Status != model.StatusPickedUp ||
		histBody.TrackingUpdates[2].Status != model.StatusInTransit {
		t.Errorf("expected chronological status sequence CREATED -> PICKED_UP -> IN_TRANSIT, got %+v", histBody.TrackingUpdates)
	}
	for i, upd := range histBody.TrackingUpdates {
		if upd.CreatedAt == "" {
			t.Errorf("expected timestamp on tracking event %d", i)
		}
	}

	reqOther := httptest.NewRequest(http.MethodGet, "/orders/"+orderID+"/tracking/history", nil)
	reqOther.Header.Set("Authorization", "Bearer "+otherToken)
	respOther, err := app.Test(reqOther)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer respOther.Body.Close()
	if respOther.StatusCode != http.StatusForbidden {
		t.Errorf("expected 403 Forbidden for another customer, got %d", respOther.StatusCode)
	}
}
