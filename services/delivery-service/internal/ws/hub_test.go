package ws_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/service"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/ws"
)

const testJWTSecret = "test-delivery-ws-secret"

type memDeliveryRepo struct {
	repository.DeliveryRepository
	mu         sync.RWMutex
	byID       map[string]*model.Delivery
	byOrder    map[string]*model.Delivery
	byTracking map[string]*model.Delivery
}

func newMemDeliveryRepo() *memDeliveryRepo {
	return &memDeliveryRepo{
		byID:       make(map[string]*model.Delivery),
		byOrder:    make(map[string]*model.Delivery),
		byTracking: make(map[string]*model.Delivery),
	}
}

func cloneDelivery(d *model.Delivery) *model.Delivery {
	if d == nil {
		return nil
	}
	cp := *d
	if d.EstimatedDelivery != nil {
		t := *d.EstimatedDelivery
		cp.EstimatedDelivery = &t
	}
	if d.ActualDelivery != nil {
		t := *d.ActualDelivery
		cp.ActualDelivery = &t
	}
	if len(d.TrackingUpdates) > 0 {
		cp.TrackingUpdates = make([]model.TrackingUpdate, len(d.TrackingUpdates))
		copy(cp.TrackingUpdates, d.TrackingUpdates)
	}
	return &cp
}

func (r *memDeliveryRepo) Create(_ context.Context, d *model.Delivery) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.byOrder[d.OrderID]; ok {
		*d = *cloneDelivery(existing)
		return nil
	}
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	if d.UpdatedAt.IsZero() {
		d.UpdatedAt = now
	}
	if d.Status == "" {
		d.Status = model.StatusCreated
	}
	d.TrackingUpdates = []model.TrackingUpdate{
		{
			ID:         uuid.NewString(),
			DeliveryID: d.ID,
			Status:     d.Status,
			Location:   d.ShippingAddress.City,
			Notes:      "Delivery record created",
			CreatedAt:  d.CreatedAt,
		},
	}
	cp := cloneDelivery(d)
	r.byID[cp.ID] = cp
	r.byOrder[cp.OrderID] = cp
	r.byTracking[cp.TrackingNumber] = cp
	return nil
}

func (r *memDeliveryRepo) GetByID(_ context.Context, id string) (*model.Delivery, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if d, ok := r.byID[id]; ok {
		return cloneDelivery(d), nil
	}
	return nil, appErrors.NotFound("delivery not found")
}

func (r *memDeliveryRepo) GetByOrderID(_ context.Context, orderID string) (*model.Delivery, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if d, ok := r.byOrder[orderID]; ok {
		return cloneDelivery(d), nil
	}
	return nil, appErrors.NotFound("delivery not found")
}

func (r *memDeliveryRepo) GetByTrackingNumber(_ context.Context, trackingNumber string) (*model.Delivery, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if d, ok := r.byTracking[trackingNumber]; ok {
		return cloneDelivery(d), nil
	}
	return nil, appErrors.NotFound("delivery not found")
}

func (r *memDeliveryRepo) List(_ context.Context, limit, offset int, status string, _ ...string) ([]*model.Delivery, int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*model.Delivery
	for _, d := range r.byID {
		if status == "" || strings.EqualFold(string(d.Status), status) {
			out = append(out, cloneDelivery(d))
		}
	}
	return out, len(out), nil
}

func (r *memDeliveryRepo) UpdateStatus(ctx context.Context, id string, status model.DeliveryStatus) (*model.Delivery, error) {
	return r.UpdateStatusWithDetails(ctx, id, status, nil, nil, "", "")
}

func (r *memDeliveryRepo) UpdateStatusWithDetails(_ context.Context, id string, status model.DeliveryStatus, est, act *time.Time, location, notes string) (*model.Delivery, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.byID[id]
	if !ok {
		d, ok = r.byOrder[id]
		if !ok {
			return nil, appErrors.NotFound("delivery not found")
		}
	}
	if err := d.TransitionStatus(status); err != nil {
		return nil, err
	}
	if est != nil {
		d.EstimatedDelivery = est
	}
	if act != nil {
		d.ActualDelivery = act
	} else if status == model.StatusDelivered && d.ActualDelivery == nil {
		now := time.Now().UTC()
		d.ActualDelivery = &now
	}
	d.TrackingUpdates = append(d.TrackingUpdates, model.TrackingUpdate{
		ID:         uuid.NewString(),
		DeliveryID: d.ID,
		Status:     status,
		Location:   location,
		Notes:      notes,
		CreatedAt:  time.Now().UTC(),
	})
	return cloneDelivery(d), nil
}

func (r *memDeliveryRepo) GetTrackingHistory(_ context.Context, deliveryID string) ([]model.TrackingUpdate, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.byID[deliveryID]
	if !ok {
		return nil, appErrors.NotFound("delivery not found")
	}
	return append([]model.TrackingUpdate(nil), d.TrackingUpdates...), nil
}

func (r *memDeliveryRepo) CreateOrUpdatePartnerProfile(_ context.Context, _ *model.DeliveryPartnerProfile) error {
	return nil
}
func (r *memDeliveryRepo) GetPartnerProfile(_ context.Context, _ uuid.UUID) (*model.DeliveryPartnerProfile, error) {
	return nil, appErrors.NotFound("not found")
}
func (r *memDeliveryRepo) GetPartnerProfileByCompanyName(_ context.Context, _ string) (*model.DeliveryPartnerProfile, error) {
	return nil, appErrors.NotFound("not found")
}
func (r *memDeliveryRepo) UpdatePartnerProfile(_ context.Context, _ uuid.UUID, _, _, _, _ *string) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) VerifyPartnerGSTIN(_ context.Context, _ uuid.UUID, _ string) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) ActivatePartner(_ context.Context, _ uuid.UUID) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) DeactivatePartner(_ context.Context, _ uuid.UUID, _ string) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) DeletePartnerProfile(_ context.Context, _ uuid.UUID, _ string) error {
	return nil
}
func (r *memDeliveryRepo) ApprovePartner(_ context.Context, _ uuid.UUID) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) RejectPartner(_ context.Context, _ uuid.UUID, _ string) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) AppealRejection(_ context.Context, _ uuid.UUID, _ string) (*model.DeliveryPartnerProfile, error) {
	return nil, nil
}
func (r *memDeliveryRepo) ListAppealedPartners(_ context.Context, _, _ int) ([]*model.DeliveryPartnerProfile, int, error) {
	return nil, 0, nil
}
func (r *memDeliveryRepo) ListApprovedPartners(_ context.Context, _, _ int) ([]*model.DeliveryPartnerProfile, int, error) {
	return nil, 0, nil
}
func (r *memDeliveryRepo) ProcessExpiredDeactivations(_ context.Context, _ time.Duration) (int, error) {
	return 0, nil
}
func (r *memDeliveryRepo) GetAvailableWarehouses(_ context.Context) ([]*model.Warehouse, error) {
	return nil, nil
}
func (r *memDeliveryRepo) GetWarehousesByPartnerID(_ context.Context, _ uuid.UUID) ([]*model.Warehouse, error) {
	return nil, nil
}

func TestHubFilterBroadcastAndSlowConsumerDisconnect(t *testing.T) {
	hub := ws.NewHub()
	c1, ch1 := hub.Subscribe(ws.Filter{OrderID: "order-1"})
	defer hub.Unsubscribe(c1)

	c2, ch2 := hub.Subscribe(ws.Filter{OrderID: "order-2"})
	defer hub.Unsubscribe(c2)

	cSlow, chSlow := hub.Subscribe(ws.Filter{OrderID: "order-1"})

	if got := hub.ClientCount(); got != 3 {
		t.Fatalf("expected 3 clients, got %d", got)
	}

	hub.Broadcast(ws.TrackingEvent{
		EventType: ws.EventStatusChanged,
		OrderID:   "order-1",
		Status:    model.StatusInTransit,
	})

	select {
	case msg := <-ch1:
		var evt ws.TrackingEvent
		if err := json.Unmarshal(msg, &evt); err != nil {
			t.Fatalf("failed to unmarshal event: %v", err)
		}
		if evt.Status != model.StatusInTransit {
			t.Fatalf("expected IN_TRANSIT, got %s", evt.Status)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for order-1 event")
	}

	select {
	case msg := <-ch2:
		t.Fatalf("order-2 client should not receive order-1 event, got: %s", string(msg))
	case <-time.After(50 * time.Millisecond):
	}

	// Fill cSlow buffer (64) without draining, then broadcast 1 more -> cSlow should be disconnected.
	for i := 0; i < 65; i++ {
		hub.Broadcast(ws.TrackingEvent{
			EventType: ws.EventStatusChanged,
			OrderID:   "order-1",
			Status:    model.StatusInTransit,
		})
	}
	hub.Unsubscribe(c1)
	if got := hub.ClientCount(); got != 1 {
		t.Fatalf("expected slow consumer to be disconnected leaving 1 client (c2), got %d", got)
	}
	// Verify chSlow is closed after draining buffered items.
	for len(chSlow) > 0 {
		<-chSlow
	}
	if _, open := <-chSlow; open {
		t.Fatal("expected slow consumer channel to be closed")
	}
	_ = cSlow
}

func TestFromDelivery_EstimatedWithoutActualDoesNotPanic(t *testing.T) {
	est := time.Now().UTC().Add(24 * time.Hour)
	d := &model.Delivery{
		ID:                "del-1",
		OrderID:           "ord-1",
		TrackingNumber:    "TRK-1",
		DeliveryPartner:   "FastShip",
		Status:            model.StatusCreated,
		EstimatedDelivery: &est,
		ActualDelivery:    nil,
		CreatedAt:         time.Now().UTC(),
		UpdatedAt:         time.Now().UTC(),
	}
	resp := dto.FromDelivery(d)
	if resp.EstimatedDelivery == nil {
		t.Fatal("expected EstimatedDelivery to be populated")
	}
	if resp.ActualDelivery != nil {
		t.Fatal("expected ActualDelivery to be nil")
	}
}

func TestWebSocketDeliveryAuthAndAuthorization(t *testing.T) {
	repo := newMemDeliveryRepo()
	hub := ws.NewHub()
	svc := service.NewDeliveryService(repo, hub)

	mux := http.NewServeMux()
	ws.NewHandler(hub, svc, nil, testJWTSecret, "http://localhost:3000").RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	orderID := uuid.NewString()
	_, err := svc.HandleOrderConfirmed(context.Background(), &dto.OrderConfirmedPayload{
		OrderID:         orderID,
		DeliveryPartner: "partner-assigned",
		ShippingAddress: &model.ShippingAddress{
			UserID:        "owner-1",
			Street:        "123 Main St",
			City:          "Mumbai",
			State:         "MH",
			PostalCode:    "400001",
			Country:       "IN",
			ContactNumber: "+919999999999",
		},
	})
	if err != nil {
		t.Fatalf("HandleOrderConfirmed failed: %v", err)
	}

	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")

	// 1. Unauthenticated -> 401
	_, resp, err := websocket.DefaultDialer.Dial(wsBase+"/ws/orders/"+orderID+"/tracking", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got err=%v resp=%v", err, resp)
	}

	// 2. Wildcard /ws/deliveries/tracking without identifier -> 400
	adminTok, _ := auth.GenerateToken(auth.UserContext{UserID: "admin-1", Role: auth.RoleAdmin}, testJWTSecret, time.Hour)
	adminHdr := http.Header{"Authorization": []string{"Bearer " + adminTok}}
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/deliveries/tracking", adminHdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for empty filter, got err=%v resp=%v", err, resp)
	}

	// 3. Untrusted Origin -> 403
	badOriginHdr := http.Header{
		"Authorization": []string{"Bearer " + adminTok},
		"Origin":        []string{"https://evil.example.com"},
	}
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/orders/"+orderID+"/tracking", badOriginHdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for untrusted origin, got err=%v resp=%v", err, resp)
	}

	// 4. Other customer -> 403
	otherCustTok, _ := auth.GenerateToken(auth.UserContext{UserID: "other-cust", Role: auth.RoleCustomer}, testJWTSecret, time.Hour)
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/orders/"+orderID+"/tracking", http.Header{"Authorization": []string{"Bearer " + otherCustTok}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for non-owner customer, got err=%v resp=%v", err, resp)
	}

	// 5. Unassigned delivery partner -> 403
	otherPartnerTok, _ := auth.GenerateToken(auth.UserContext{UserID: "partner-other", PartnerID: "partner-other", Role: auth.RoleDeliveryPartner}, testJWTSecret, time.Hour)
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"/ws/orders/"+orderID+"/tracking", http.Header{"Authorization": []string{"Bearer " + otherPartnerTok}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for unassigned partner, got err=%v resp=%v", err, resp)
	}

	// 6. Owner customer can connect and receive snapshot, but cannot mutate status
	ownerTok, _ := auth.GenerateToken(auth.UserContext{UserID: "owner-1", Role: auth.RoleCustomer}, testJWTSecret, time.Hour)
	custConn, _, err := websocket.DefaultDialer.Dial(wsBase+"/ws/orders/"+orderID+"/tracking", http.Header{"Authorization": []string{"Bearer " + ownerTok}})
	if err != nil {
		t.Fatalf("owner customer dial failed: %v", err)
	}
	defer func() { _ = custConn.Close() }()
	_ = custConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := custConn.ReadMessage(); err != nil {
		t.Fatalf("failed to read owner snapshot: %v", err)
	}
	if err := custConn.WriteJSON(ws.ClientMessage{Action: "update_status", Status: model.StatusPickedUp}); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	_ = custConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, errBytes, err := custConn.ReadMessage()
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	var errEvt ws.TrackingEvent
	_ = json.Unmarshal(errBytes, &errEvt)
	if errEvt.Code != appErrors.CodeForbidden {
		t.Fatalf("expected FORBIDDEN for customer update_status, got %+v", errEvt)
	}
}

func TestWebSocketDeliveryLifecycleAndRejection(t *testing.T) {
	repo := newMemDeliveryRepo()
	hub := ws.NewHub()
	svc := service.NewDeliveryService(repo, hub)

	mux := http.NewServeMux()
	ws.NewHandler(hub, svc, nil, testJWTSecret).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	orderID := uuid.NewString()
	// Pre-create delivery via HandleOrderConfirmed, then connect as assigned partner
	created, err := svc.HandleOrderConfirmed(context.Background(), &dto.OrderConfirmedPayload{
		OrderID:         orderID,
		DeliveryPartner: "partner-assigned",
		ShippingAddress: &model.ShippingAddress{
			UserID:        "owner-1",
			Street:        "123 Main St",
			City:          "Mumbai",
			State:         "MH",
			PostalCode:    "400001",
			Country:       "IN",
			ContactNumber: "+919999999999",
		},
	})
	if err != nil {
		t.Fatalf("HandleOrderConfirmed failed: %v", err)
	}

	partnerTok, _ := auth.GenerateToken(auth.UserContext{
		UserID:    "partner-assigned",
		PartnerID: "partner-assigned",
		Role:      auth.RoleDeliveryPartner,
	}, testJWTSecret, time.Hour)
	hdr := http.Header{"Authorization": []string{"Bearer " + partnerTok}}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/orders/" + orderID + "/tracking"

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("failed to dial websocket: %v", err)
	}
	defer func() { _ = conn.Close() }()

	readEvent := func() ws.TrackingEvent {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, data, rErr := conn.ReadMessage()
		if rErr != nil {
			t.Fatalf("failed to read websocket message: %v", rErr)
		}
		var evt ws.TrackingEvent
		if uErr := json.Unmarshal(data, &evt); uErr != nil {
			t.Fatalf("failed to unmarshal event: %v", uErr)
		}
		return evt
	}

	// 1. Initial snapshot
	snap := readEvent()
	if snap.EventType != ws.EventSnapshot || snap.DeliveryID != created.ID || snap.Status != model.StatusCreated {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// 2. Reject invalid transition (CREATED -> DELIVERED) sent over WebSocket
	if wErr := conn.WriteJSON(ws.ClientMessage{
		Action:   "update_status",
		Status:   model.StatusDelivered,
		Location: "Mumbai",
	}); wErr != nil {
		t.Fatalf("failed to write invalid transition message: %v", wErr)
	}
	errEvt := readEvent()
	if errEvt.EventType != ws.EventError || errEvt.Code != appErrors.CodeUnprocessableEntity {
		t.Fatalf("expected UNPROCESSABLE_ENTITY error event, got %+v", errEvt)
	}

	// 3. Walk through valid delivery lifecycle via WebSocket
	steps := []struct {
		status   model.DeliveryStatus
		location string
		notes    string
	}{
		{model.StatusPickedUp, "Mumbai Hub", "Picked up by courier"},
		{model.StatusInTransit, "Pune Sorting", "In transit"},
		{model.StatusOutForDelivery, "Pune Local", "Out for delivery"},
		{model.StatusDelivered, "Customer Door", "Delivered"},
	}

	for _, step := range steps {
		if wErr := conn.WriteJSON(ws.ClientMessage{
			Action:   "update_status",
			Status:   step.status,
			Location: step.location,
			Notes:    step.notes,
		}); wErr != nil {
			t.Fatalf("failed to send update_status for %s: %v", step.status, wErr)
		}
		ev := readEvent()
		if ev.EventType != ws.EventStatusChanged {
			t.Fatalf("expected %s, got %s (err=%s)", ws.EventStatusChanged, ev.EventType, ev.Error)
		}
		if ev.Status != step.status {
			t.Fatalf("expected status %s, got %s", step.status, ev.Status)
		}
		if step.status == model.StatusDelivered && ev.ActualDelivery == nil {
			t.Fatal("expected actual_delivery timestamp to be set on DELIVERED")
		}
	}

	// 4. Verify terminal state transition (DELIVERED -> IN_TRANSIT) is rejected
	if wErr := conn.WriteJSON(ws.ClientMessage{
		Action: "update_status",
		Status: model.StatusInTransit,
	}); wErr != nil {
		t.Fatalf("failed to write terminal transition test: %v", wErr)
	}
	termErr := readEvent()
	if termErr.EventType != ws.EventError || termErr.Code != appErrors.CodeUnprocessableEntity {
		t.Fatalf("expected UNPROCESSABLE_ENTITY error for terminal state, got %+v", termErr)
	}
}
