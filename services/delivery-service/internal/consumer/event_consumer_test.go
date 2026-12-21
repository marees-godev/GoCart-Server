package consumer_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/consumer"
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

	// Enforce single-delivery-per-order at repository level
	if existingID, ok := r.byOrderID[delivery.OrderID]; ok {
		_ = existingID
		return nil // Idempotent no-op
	}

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
	total := len(result)
	return result, total, nil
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
	copyD := *d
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




func TestOrderConfirmed_TriggersDeliveryCreation(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	eventConsumer := consumer.NewDeliveryEventConsumer(svc)

	orderID := "ord-" + uuid.NewString()
	shippingAddr := events.ShippingAddressPayload{
		Street:        "123 Market St",
		City:          "San Francisco",
		State:         "CA",
		PostalCode:    "94105",
		Country:       "USA",
		ContactNumber: "+1-555-0199",
	}

	payload := events.OrderConfirmedEvent{
		OrderID:         orderID,
		ShippingAddress: &shippingAddr,
		PaymentStatus:   "PAID",
		ConfirmedAt:     time.Now().UTC(),
	}

	envelope, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create EventEnvelope: %v", err)
	}

	ctx := context.Background()
	if err := eventConsumer.HandleEvent(ctx, envelope); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}

	delivery, err := svc.GetDeliveryByOrderID(ctx, orderID)
	if err != nil {
		t.Fatalf("GetDeliveryByOrderID failed: %v", err)
	}

	if delivery.OrderID != orderID {
		t.Errorf("expected order_id %s, got %s", orderID, delivery.OrderID)
	}
	if delivery.Status != model.StatusCreated {
		t.Errorf("expected initial status CREATED, got %s", delivery.Status)
	}
	if delivery.DeliveryPartner == "" {
		t.Errorf("expected delivery_partner to be assigned, got empty")
	}
	if delivery.TrackingNumber == "" {
		t.Errorf("expected tracking_number to be generated, got empty")
	}
	if delivery.ShippingAddress.Street != "123 Market St" {
		t.Errorf("expected street '123 Market St', got %s", delivery.ShippingAddress.Street)
	}
	if delivery.ShippingAddress.City != "San Francisco" {
		t.Errorf("expected city 'San Francisco', got %s", delivery.ShippingAddress.City)
	}
	if delivery.ShippingAddress.PostalCode != "94105" {
		t.Errorf("expected postal_code '94105', got %s", delivery.ShippingAddress.PostalCode)
	}
	if delivery.ShippingAddress.ContactNumber != "+1-555-0199" {
		t.Errorf("expected contact_number '+1-555-0199', got %s", delivery.ShippingAddress.ContactNumber)
	}
}

func TestOrderConfirmed_Idempotency_DuplicateEvents(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	eventConsumer := consumer.NewDeliveryEventConsumer(svc)

	orderID := "ord-dup-" + uuid.NewString()
	shippingAddr := events.ShippingAddressPayload{
		Street:        "456 Elm St",
		City:          "Seattle",
		State:         "WA",
		PostalCode:    "98101",
		Country:       "USA",
		ContactNumber: "+1-555-0888",
	}

	payload := events.OrderConfirmedEvent{
		OrderID:         orderID,
		ShippingAddress: &shippingAddr,
		PaymentStatus:   "PAID",
		ConfirmedAt:     time.Now().UTC(),
	}

	ctx := context.Background()

	// 1st OrderConfirmed event
	env1, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create 1st EventEnvelope: %v", err)
	}
	if err := eventConsumer.HandleEvent(ctx, env1); err != nil {
		t.Fatalf("1st OrderConfirmed event failed: %v", err)
	}

	firstDelivery, err := svc.GetDeliveryByOrderID(ctx, orderID)
	if err != nil {
		t.Fatalf("GetDeliveryByOrderID failed after 1st event: %v", err)
	}

	// 2nd duplicate OrderConfirmed event
	env2, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create 2nd EventEnvelope: %v", err)
	}
	if err := eventConsumer.HandleEvent(ctx, env2); err != nil {
		t.Fatalf("2nd duplicate OrderConfirmed event failed: %v", err)
	}

	// 3rd duplicate OrderConfirmed event
	env3, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create 3rd EventEnvelope: %v", err)
	}
	if err := eventConsumer.HandleEvent(ctx, env3); err != nil {
		t.Fatalf("3rd duplicate OrderConfirmed event failed: %v", err)
	}

	secondDelivery, err := svc.GetDeliveryByOrderID(ctx, orderID)
	if err != nil {
		t.Fatalf("GetDeliveryByOrderID failed after duplicate events: %v", err)
	}

	if firstDelivery.ID != secondDelivery.ID {
		t.Errorf("expected same delivery ID, got %s vs %s", firstDelivery.ID, secondDelivery.ID)
	}
	if firstDelivery.TrackingNumber != secondDelivery.TrackingNumber {
		t.Errorf("expected same tracking number, got %s vs %s", firstDelivery.TrackingNumber, secondDelivery.TrackingNumber)
	}
}

func TestOrderConfirmed_MissingContactNumber_ReturnsError(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	eventConsumer := consumer.NewDeliveryEventConsumer(svc)

	orderID := "ord-no-contact-" + uuid.NewString()
	shippingAddr := events.ShippingAddressPayload{
		Street:     "123 Main St",
		City:       "Dallas",
		State:      "TX",
		PostalCode: "75001",
		Country:    "USA",
	}

	payload := events.OrderConfirmedEvent{
		OrderID:         orderID,
		ShippingAddress: &shippingAddr,
		PaymentStatus:   "PAID",
		ConfirmedAt:     time.Now().UTC(),
	}

	env, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create EventEnvelope: %v", err)
	}

	err = eventConsumer.HandleEvent(context.Background(), env)
	if err == nil {
		t.Fatalf("expected error when contact_number is missing, got nil")
	}
}

func TestOrderConfirmed_COD_PendingPayment_Succeeds(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	eventConsumer := consumer.NewDeliveryEventConsumer(svc)

	orderID := "ord-cod-" + uuid.NewString()
	shippingAddr := events.ShippingAddressPayload{
		Street:        "123 Main St",
		City:          "Dallas",
		State:         "TX",
		PostalCode:    "75001",
		Country:       "USA",
		ContactNumber: "+15551234567",
	}

	payload := events.OrderConfirmedEvent{
		OrderID:         orderID,
		OrderType:       "COD",
		ShippingAddress: &shippingAddr,
		PaymentStatus:   "PENDING",
		ConfirmedAt:     time.Now().UTC(),
	}

	env, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create EventEnvelope: %v", err)
	}

	if err := eventConsumer.HandleEvent(context.Background(), env); err != nil {
		t.Fatalf("expected COD OrderConfirmed with PENDING payment_status to succeed, got: %v", err)
	}
}

func TestOrderConfirmed_UnpaidPaymentStatus_ReturnsError(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	eventConsumer := consumer.NewDeliveryEventConsumer(svc)

	orderID := "ord-unpaid-" + uuid.NewString()
	shippingAddr := events.ShippingAddressPayload{
		Street:        "123 Main St",
		City:          "Dallas",
		State:         "TX",
		PostalCode:    "75001",
		Country:       "USA",
		ContactNumber: "+1-214-555-0199",
	}

	payload := events.OrderConfirmedEvent{
		OrderID:         orderID,
		ShippingAddress: &shippingAddr,
		PaymentStatus:   "PENDING",
		ConfirmedAt:     time.Now().UTC(),
	}

	env, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create EventEnvelope: %v", err)
	}

	err = eventConsumer.HandleEvent(context.Background(), env)
	if err == nil {
		t.Fatalf("expected error when payment_status is not PAID, got nil")
	}
	if !strings.Contains(err.Error(), "payment_status must be PAID") {
		t.Errorf("expected 'payment_status must be PAID' error, got %v", err)
	}
}

func TestOrderConfirmed_EmptyPaymentStatus_ReturnsError(t *testing.T) {
	repo := newMemoryDeliveryRepo()
	svc := service.NewDeliveryService(repo)
	eventConsumer := consumer.NewDeliveryEventConsumer(svc)

	orderID := "ord-empty-payment-" + uuid.NewString()
	shippingAddr := events.ShippingAddressPayload{
		Street:        "123 Main St",
		City:          "Dallas",
		State:         "TX",
		PostalCode:    "75001",
		Country:       "USA",
		ContactNumber: "+1-214-555-0199",
	}

	payload := events.OrderConfirmedEvent{
		OrderID:         orderID,
		ShippingAddress: &shippingAddr,
		PaymentStatus:   "",
		ConfirmedAt:     time.Now().UTC(),
	}

	env, err := events.NewEventEnvelope(events.EventTypeOrderConfirmed, "order-service", payload)
	if err != nil {
		t.Fatalf("failed to create EventEnvelope: %v", err)
	}

	err = eventConsumer.HandleEvent(context.Background(), env)
	if err == nil {
		t.Fatalf("expected error when payment_status is empty, got nil")
	}
	if !strings.Contains(err.Error(), "payment_status must be PAID") {
		t.Errorf("expected 'payment_status must be PAID' error, got %v", err)
	}
}
