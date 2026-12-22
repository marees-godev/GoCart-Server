package grpc_test

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	deliveryGRPC "github.com/marees-godev/GoCart-Server/services/delivery-service/internal/grpc"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/service/shipping_fee"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type mockDeliveryService struct {
	deliveries      map[string]*model.Delivery
	byOrder         map[string]string
	byTracking      map[string]string
	partnerProfiles map[string]*model.DeliveryPartnerProfile
	etaDisclaimer   string
}

func (m *mockDeliveryService) ETADisclaimer() string {
	return m.etaDisclaimer
}

func newMockDeliveryService() *mockDeliveryService {
	return &mockDeliveryService{
		deliveries:      make(map[string]*model.Delivery),
		byOrder:         make(map[string]string),
		byTracking:      make(map[string]string),
		partnerProfiles: make(map[string]*model.DeliveryPartnerProfile),
	}
}

func (m *mockDeliveryService) HandleOrderConfirmed(ctx context.Context, payload *dto.OrderConfirmedPayload) (*model.Delivery, error) {
	if payload == nil || payload.OrderID == "" {
		return nil, appErrors.BadRequest("order_id is required")
	}
	if id, exists := m.byOrder[payload.OrderID]; exists {
		return m.deliveries[id], nil
	}

	d := &model.Delivery{
		ID:                "del-123",
		OrderID:           payload.OrderID,
		DeliveryPartner:   payload.DeliveryPartner,
		TrackingNumber:    "TRK-12345",
		ShippingAddressID: payload.ShippingAddressID,
		Status:            model.StatusCreated,
		CreatedAt:         time.Now().UTC(),
		UpdatedAt:         time.Now().UTC(),
	}
	if payload.ShippingAddress != nil {
		d.ShippingAddress = *payload.ShippingAddress
	}

	m.deliveries[d.ID] = d
	m.byOrder[d.OrderID] = d.ID
	m.byTracking[d.TrackingNumber] = d.ID
	return d, nil
}

func (m *mockDeliveryService) GetDeliveryByOrderID(ctx context.Context, orderID string) (*model.Delivery, error) {
	id, exists := m.byOrder[orderID]
	if !exists {
		return nil, appErrors.NotFound("delivery not found for order")
	}
	return m.deliveries[id], nil
}

func (m *mockDeliveryService) GetDeliveryByTrackingNumber(ctx context.Context, trackingNumber string) (*model.Delivery, error) {
	id, exists := m.byTracking[trackingNumber]
	if !exists {
		return nil, appErrors.NotFound("delivery not found for tracking number")
	}
	return m.deliveries[id], nil
}

func (m *mockDeliveryService) GetDeliveryByID(ctx context.Context, id string) (*model.Delivery, error) {
	d, exists := m.deliveries[id]
	if !exists {
		return nil, appErrors.NotFound("delivery not found")
	}
	return d, nil
}

func (m *mockDeliveryService) GetTrackingHistory(ctx context.Context, deliveryID, orderID, trackingNumber string) (*model.Delivery, []model.TrackingUpdate, error) {
	var d *model.Delivery
	var err error
	switch {
	case strings.TrimSpace(deliveryID) != "":
		d, err = m.GetDeliveryByID(ctx, strings.TrimSpace(deliveryID))
	case strings.TrimSpace(orderID) != "":
		d, err = m.GetDeliveryByOrderID(ctx, strings.TrimSpace(orderID))
	case strings.TrimSpace(trackingNumber) != "":
		d, err = m.GetDeliveryByTrackingNumber(ctx, strings.TrimSpace(trackingNumber))
	default:
		return nil, nil, appErrors.BadRequest("delivery_id, order_id, or tracking_number is required")
	}
	if err != nil {
		return nil, nil, err
	}
	return d, append([]model.TrackingUpdate(nil), d.TrackingUpdates...), nil
}

func (m *mockDeliveryService) ListDeliveries(ctx context.Context, limit, offset int, status string, deliveryPartner ...string) ([]*model.Delivery, int, error) {
	var list []*model.Delivery
	for _, d := range m.deliveries {
		if status == "" || string(d.Status) == status {
			list = append(list, d)
		}
	}
	return list, len(list), nil
}

func (m *mockDeliveryService) UpdateStatus(ctx context.Context, id string, targetStatus model.DeliveryStatus) (*model.Delivery, error) {
	return m.ProcessStatusUpdate(ctx, &dto.DeliveryStatusUpdateRequest{
		DeliveryID: id,
		Status:     targetStatus,
	})
}

func (m *mockDeliveryService) ProcessStatusUpdate(ctx context.Context, req *dto.DeliveryStatusUpdateRequest) (*model.Delivery, error) {
	if req == nil {
		return nil, appErrors.BadRequest("request is required")
	}
	cleanStatus := model.DeliveryStatus(strings.ToUpper(strings.TrimSpace(string(req.Status))))
	if !model.IsValidStatus(cleanStatus) {
		return nil, appErrors.BadRequest("invalid status")
	}

	id := strings.TrimSpace(req.DeliveryID)
	if id == "" {
		id = strings.TrimSpace(req.TrackingNumber)
	}
	if id == "" {
		id = strings.TrimSpace(req.OrderID)
	}

	d, exists := m.deliveries[id]
	if !exists {
		if delID, ok := m.byOrder[id]; ok {
			d = m.deliveries[delID]
			exists = true
		} else if delID, ok := m.byTracking[id]; ok {
			d = m.deliveries[delID]
			exists = true
		}
	}
	if !exists {
		return nil, appErrors.NotFound("delivery not found")
	}

	if d.Status == cleanStatus {
		if req.EstimatedDelivery != nil {
			d.EstimatedDelivery = req.EstimatedDelivery
		}
		if req.ActualDelivery != nil {
			d.ActualDelivery = req.ActualDelivery
		}
		return d, nil
	}

	if err := d.TransitionStatus(cleanStatus); err != nil {
		return nil, err
	}

	if req.EstimatedDelivery != nil {
		d.EstimatedDelivery = req.EstimatedDelivery
	}
	if cleanStatus == model.StatusDelivered {
		if req.ActualDelivery != nil {
			d.ActualDelivery = req.ActualDelivery
		} else if d.ActualDelivery == nil {
			now := time.Now().UTC()
			d.ActualDelivery = &now
		}
	} else if req.ActualDelivery != nil {
		d.ActualDelivery = req.ActualDelivery
	}

	d.Status = cleanStatus
	d.UpdatedAt = time.Now().UTC()
	return d, nil
}

func (m *mockDeliveryService) EstimateDelivery(ctx context.Context, orderID string, partnerID ...string) (*dto.EstimatedDeliveryResponse, error) {
	return nil, nil
}



func (m *mockDeliveryService) CreateOrUpdatePartnerProfile(ctx context.Context, profile *model.DeliveryPartnerProfile) error {
	if m.partnerProfiles == nil {
		m.partnerProfiles = make(map[string]*model.DeliveryPartnerProfile)
	}
	m.partnerProfiles[profile.PartnerID.String()] = profile
	return nil
}

func (m *mockDeliveryService) GetPartnerProfile(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error) {
	if m.partnerProfiles == nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok {
		return nil, appErrors.NotFound("partner profile not found")
	}
	return p, nil
}

func (m *mockDeliveryService) UpdatePartnerProfile(ctx context.Context, partnerID string, companyName, email, contactNumber, gstin *string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	if len(callerID) > 0 && callerID[0] != "" && callerID[0] != partnerID {
		return nil, appErrors.Forbidden("forbidden")
	}
	if m.partnerProfiles == nil {
		m.partnerProfiles = make(map[string]*model.DeliveryPartnerProfile)
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok {
		pUUID, err := uuid.Parse(partnerID)
		if err != nil {
			return nil, appErrors.BadRequest("invalid partner_id format")
		}
		p = &model.DeliveryPartnerProfile{
			ID:        uuid.New(),
			PartnerID: pUUID,
			IsActive:  true,
			CreatedAt: time.Now().UTC(),
		}
	}
	if companyName != nil {
		p.CompanyName = *companyName
	}
	if email != nil {
		p.Email = *email
	}
	if contactNumber != nil {
		p.ContactNumber = *contactNumber
	}
	if gstin != nil && *gstin != "" {
		p.GSTIN = gstin
		p.IsGSTINVerified = true
	}
	p.UpdatedAt = time.Now().UTC()
	m.partnerProfiles[partnerID] = p
	return p, nil
}

func (m *mockDeliveryService) VerifyGSTIN(ctx context.Context, partnerID string, gstin string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	if len(callerID) > 0 && callerID[0] != "" && callerID[0] != partnerID {
		return nil, appErrors.Forbidden("forbidden")
	}
	if m.partnerProfiles == nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p.GSTIN = &gstin
	p.IsGSTINVerified = true
	p.ApprovalStatus = model.ApprovalStatusPending
	return p, nil
}

func (m *mockDeliveryService) ActivatePartner(ctx context.Context, partnerID string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	if len(callerID) > 0 && callerID[0] != "" && callerID[0] != partnerID {
		return nil, appErrors.Forbidden("forbidden")
	}
	if m.partnerProfiles == nil {
		m.partnerProfiles = make(map[string]*model.DeliveryPartnerProfile)
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p.IsActive = true
	p.DeactivatedAt = nil
	p.DeactivationReason = nil
	return p, nil
}

func (m *mockDeliveryService) DeactivatePartner(ctx context.Context, partnerID string, reason string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	if len(callerID) > 0 && callerID[0] != "" && callerID[0] != partnerID {
		return nil, appErrors.Forbidden("forbidden")
	}
	if strings.TrimSpace(reason) == "" {
		return nil, appErrors.BadRequest("deactivation reason is required")
	}
	if m.partnerProfiles == nil {
		m.partnerProfiles = make(map[string]*model.DeliveryPartnerProfile)
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	now := time.Now().UTC()
	p.IsActive = false
	p.DeactivatedAt = &now
	p.DeactivationReason = &reason
	return p, nil
}

func (m *mockDeliveryService) DeletePartnerProfile(ctx context.Context, partnerID string, reason string, callerID ...string) error {
	if len(callerID) > 0 && callerID[0] != "" && callerID[0] != partnerID {
		return appErrors.Forbidden("forbidden")
	}
	if m.partnerProfiles == nil {
		return appErrors.NotFound("partner profile not found")
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return appErrors.NotFound("partner profile not found")
	}
	now := time.Now().UTC()
	p.DeletedAt = &now
	p.IsActive = false
	if reason != "" {
		p.DeletionReason = &reason
	}
	return nil
}

func (m *mockDeliveryService) ApprovePartner(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error) {
	if m.partnerProfiles == nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	if p.GSTIN == nil || *p.GSTIN == "" || !p.IsGSTINVerified {
		return nil, appErrors.BadRequest("cannot approve delivery partner: GSTIN must be provided and verified")
	}
	if p.ApprovalStatus != model.ApprovalStatusPending && p.ApprovalStatus != model.ApprovalStatusAppealed {
		return nil, appErrors.BadRequest("only profiles in PENDING or APPEALED status can be approved")
	}
	p.ApprovalStatus = model.ApprovalStatusApproved
	p.RejectionReason = nil
	return p, nil
}

func (m *mockDeliveryService) RejectPartner(ctx context.Context, partnerID string, reason string) (*model.DeliveryPartnerProfile, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, appErrors.BadRequest("rejection reason is required")
	}
	if m.partnerProfiles == nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	if p.ApprovalStatus != model.ApprovalStatusPending && p.ApprovalStatus != model.ApprovalStatusAppealed {
		return nil, appErrors.BadRequest("only profiles in PENDING or APPEALED status can be rejected")
	}
	p.ApprovalStatus = model.ApprovalStatusRejected
	p.RejectionReason = &reason
	return p, nil
}

func (m *mockDeliveryService) AppealRejection(ctx context.Context, partnerID string, reason string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	if len(callerID) > 0 && callerID[0] != "" && callerID[0] != partnerID {
		return nil, appErrors.Forbidden("forbidden")
	}
	if strings.TrimSpace(reason) == "" {
		return nil, appErrors.BadRequest("appeal reason is required")
	}
	if m.partnerProfiles == nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	p, ok := m.partnerProfiles[partnerID]
	if !ok || p.DeletedAt != nil {
		return nil, appErrors.NotFound("partner profile not found")
	}
	if p.ApprovalStatus != model.ApprovalStatusRejected {
		return nil, appErrors.BadRequest("only rejected profiles can be appealed")
	}
	now := time.Now().UTC()
	p.ApprovalStatus = model.ApprovalStatusAppealed
	p.AppealReason = &reason
	p.AppealedAt = &now
	return p, nil
}

func (m *mockDeliveryService) ListAppealedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error) {
	var list []*model.DeliveryPartnerProfile
	for _, p := range m.partnerProfiles {
		if p.ApprovalStatus == model.ApprovalStatusAppealed && p.DeletedAt == nil {
			list = append(list, p)
		}
	}
	return list, len(list), nil
}

func (m *mockDeliveryService) ListApprovedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error) {
	var list []*model.DeliveryPartnerProfile
	for _, p := range m.partnerProfiles {
		if p.ApprovalStatus == model.ApprovalStatusApproved && p.IsActive && p.DeletedAt == nil {
			list = append(list, p)
		}
	}
	return list, len(list), nil
}

func (m *mockDeliveryService) ProcessExpiredDeactivations(ctx context.Context, retentionPeriod time.Duration) (int, error) {
	count := 0
	cutoff := time.Now().UTC().Add(-retentionPeriod)
	now := time.Now().UTC()
	for _, p := range m.partnerProfiles {
		if !p.IsActive && p.DeactivatedAt != nil && p.DeactivatedAt.Before(cutoff) && p.DeletedAt == nil {
			p.DeletedAt = &now
			count++
		}
	}
	return count, nil
}


func (m *mockDeliveryService) CancelDelivery(ctx context.Context, deliveryID, orderID, reason string) (*model.Delivery, error) {
	var target *model.Delivery
	for _, d := range m.deliveries {
		if (deliveryID != "" && d.ID == deliveryID) || (orderID != "" && d.OrderID == orderID) {
			target = d
			break
		}
	}
	if target == nil {
		return nil, appErrors.NotFound("delivery not found")
	}
	if target.Status == model.StatusCancelled {
		return target, nil
	}
	if target.Status != model.StatusCreated {
		return nil, appErrors.New(appErrors.CodeUnprocessableEntity, "cannot cancel: not in CREATED status", 422)
	}
	target.Status = model.StatusCancelled
	return target, nil
}

func (m *mockDeliveryService) CalculateShippingFee(ctx context.Context, req *shipping_fee.CalculationRequest) (*shipping_fee.CalculationResult, error) {
	engine := shipping_fee.NewEngine(shipping_fee.EngineConfig{})
	return engine.Calculate(ctx, req)
}

func setupTestGRPCServer(t *testing.T, svc *mockDeliveryService) (deliverypb.DeliveryServiceClient, func()) {
	lis := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	deliveryGRPCServer := deliveryGRPC.NewDeliveryGRPCServer(svc)
	deliverypb.RegisterDeliveryServiceServer(server, deliveryGRPCServer)

	go func() {
		_ = server.Serve(lis)
	}()

	conn, err := grpc.NewClient(
		"passthrough://bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("failed to dial bufnet: %v", err)
	}

	client := deliverypb.NewDeliveryServiceClient(conn)
	cleanup := func() {
		_ = conn.Close()
		server.Stop()
		_ = lis.Close()
	}

	return client, cleanup
}

func TestGRPC_CreateDelivery(t *testing.T) {
	svc := newMockDeliveryService()
	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	// Missing shipping_address_id should fail
	_, err := client.CreateDelivery(context.Background(), &deliverypb.CreateDeliveryRequest{
		OrderId:         "order-101",
		DeliveryPartner: "BLUEDART",
		ShippingAddress: `{"street":"123 Main St","city":"Mumbai"}`,
		ContactNumber:   "+919876543210",
	})
	if err == nil {
		t.Fatal("expected error when shipping_address_id is empty, got nil")
	}
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument code, got %v", err)
	}

	// Valid creation with shipping_address_id
	resp, err := client.CreateDelivery(context.Background(), &deliverypb.CreateDeliveryRequest{
		OrderId:           "order-101",
		DeliveryPartner:   "BLUEDART",
		ShippingAddress:   `{"street":"123 Main St","city":"Mumbai"}`,
		ContactNumber:     "+919876543210",
		ShippingAddressId: "addr-uuid-101",
	})
	if err != nil {
		t.Fatalf("CreateDelivery failed: %v", err)
	}
	if resp.Delivery == nil {
		t.Fatal("expected delivery in response, got nil")
	}
	if resp.Delivery.OrderId != "order-101" {
		t.Errorf("expected order_id 'order-101', got %s", resp.Delivery.OrderId)
	}
	if resp.Delivery.DeliveryPartner != "BLUEDART" {
		t.Errorf("expected partner 'BLUEDART', got %s", resp.Delivery.DeliveryPartner)
	}
	if resp.Delivery.ContactNumber != "+919876543210" {
		t.Errorf("expected contact_number '+919876543210', got %s", resp.Delivery.ContactNumber)
	}
	if resp.Delivery.ShippingAddressId != "addr-uuid-101" {
		t.Errorf("expected shipping_address_id 'addr-uuid-101', got %s", resp.Delivery.ShippingAddressId)
	}
}

func TestGRPC_GetDeliveryByID(t *testing.T) {
	svc := newMockDeliveryService()
	svc.deliveries["del-999"] = &model.Delivery{
		ID:              "del-999",
		OrderID:         "order-999",
		TrackingNumber:  "TRK-999",
		DeliveryPartner: "DELHIVERY",
		Status:          model.StatusCreated,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	authCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "admin-1",
		"x-user-role", "ADMIN",
	))
	resp, err := client.GetDelivery(authCtx, &deliverypb.GetDeliveryRequest{Id: "del-999"})
	if err != nil {
		t.Fatalf("GetDelivery failed: %v", err)
	}
	if resp.Delivery.Id != "del-999" {
		t.Errorf("expected id 'del-999', got %s", resp.Delivery.Id)
	}

	// Not found
	_, err = client.GetDelivery(context.Background(), &deliverypb.GetDeliveryRequest{Id: "nonexistent"})
	if status.Code(err) != codes.NotFound {
		t.Errorf("expected NotFound code, got %v", status.Code(err))
	}
}

func TestGRPC_UpdateDeliveryStatus(t *testing.T) {
	svc := newMockDeliveryService()
	svc.deliveries["del-status-test"] = &model.Delivery{
		ID:        "del-status-test",
		OrderID:   "order-status-test",
		Status:    model.StatusCreated,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	// Valid transition: CREATED -> PICKED_UP
	resp, err := client.UpdateDeliveryStatus(context.Background(), &deliverypb.UpdateDeliveryStatusRequest{
		Id:     "del-status-test",
		Status: "PICKED_UP",
	})
	if err != nil {
		t.Fatalf("UpdateDeliveryStatus failed: %v", err)
	}
	if resp.Delivery.Status != "PICKED_UP" {
		t.Errorf("expected status PICKED_UP, got %s", resp.Delivery.Status)
	}

	// Idempotent transition: PICKED_UP -> PICKED_UP
	respSame, err := client.UpdateDeliveryStatus(context.Background(), &deliverypb.UpdateDeliveryStatusRequest{
		Id:     "del-status-test",
		Status: "PICKED_UP",
	})
	if err != nil {
		t.Fatalf("idempotent UpdateDeliveryStatus failed: %v", err)
	}
	if respSame.Delivery.Status != "PICKED_UP" {
		t.Errorf("expected status PICKED_UP, got %s", respSame.Delivery.Status)
	}

	// Invalid transition: PICKED_UP -> DELIVERED (skipped IN_TRANSIT, OUT_FOR_DELIVERY)
	_, err = client.UpdateDeliveryStatus(context.Background(), &deliverypb.UpdateDeliveryStatusRequest{
		Id:     "del-status-test",
		Status: "DELIVERED",
	})
	if err == nil {
		t.Fatal("expected error on invalid transition, got nil")
	}
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("expected InvalidArgument code on invalid transition, got %v", status.Code(err))
	}
}

func TestGRPC_PartnerProfile(t *testing.T) {
	svc := newMockDeliveryService()
	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	ctx := context.Background()
	partnerID := uuid.New().String()

	// 1. CreatePartnerProfile
	createResp, err := client.CreatePartnerProfile(ctx, &deliverypb.CreatePartnerProfileRequest{
		PartnerId:     partnerID,
		CompanyName:   "Flash Courier",
		Email:         "flash@example.com",
		ContactNumber: "+1-555-0199",
	})
	if err != nil {
		t.Fatalf("CreatePartnerProfile failed: %v", err)
	}
	if createResp.Profile.PartnerId != partnerID {
		t.Errorf("expected partner_id %s, got %s", partnerID, createResp.Profile.PartnerId)
	}
	if createResp.Profile.CompanyName != "Flash Courier" {
		t.Errorf("expected company_name 'Flash Courier', got %s", createResp.Profile.CompanyName)
	}

	// 1b. CreatePartnerProfile with empty company_name (registration flow)
	emptyPartnerID := uuid.New().String()
	emptyCompanyResp, err := client.CreatePartnerProfile(ctx, &deliverypb.CreatePartnerProfileRequest{
		PartnerId:     emptyPartnerID,
		CompanyName:   "",
		Email:         "partner.register@example.com",
		ContactNumber: "",
	})
	if err != nil {
		t.Fatalf("CreatePartnerProfile with empty company_name failed: %v", err)
	}
	if emptyCompanyResp.Profile.PartnerId != emptyPartnerID {
		t.Errorf("expected partner_id %s, got %s", emptyPartnerID, emptyCompanyResp.Profile.PartnerId)
	}

	// 2. GetPartnerProfile
	getResp, err := client.GetPartnerProfile(ctx, &deliverypb.GetPartnerProfileRequest{
		PartnerId: partnerID,
	})
	if err != nil {
		t.Fatalf("GetPartnerProfile failed: %v", err)
	}
	if getResp.Profile.Email != "flash@example.com" {
		t.Errorf("expected email 'flash@example.com', got %s", getResp.Profile.Email)
	}

	// 3. UpdatePartnerProfile
	newCompany := "Flash Logistics Worldwide"
	newContact := "+1-555-9999"
	updateResp, err := client.UpdatePartnerProfile(ctx, &deliverypb.UpdatePartnerProfileRequest{
		PartnerId:     partnerID,
		CompanyName:   &newCompany,
		ContactNumber: &newContact,
	})
	if err != nil {
		t.Fatalf("UpdatePartnerProfile failed: %v", err)
	}
	if updateResp.Profile.CompanyName != "Flash Logistics Worldwide" {
		t.Errorf("expected updated company_name, got %s", updateResp.Profile.CompanyName)
	}
	if updateResp.Profile.ContactNumber != "+1-555-9999" {
		t.Errorf("expected updated contact_number, got %s", updateResp.Profile.ContactNumber)
	}

	// 4. Verify GSTIN & ApprovePartner
	gstin := "29ABCDE1234F1Z5"
	verifyResp, err := client.VerifyGSTIN(ctx, &deliverypb.VerifyPartnerGSTINRequest{
		PartnerId: partnerID,
		Gstin:     gstin,
		CallerId:  partnerID,
	})
	if err != nil {
		t.Fatalf("VerifyGSTIN failed: %v", err)
	}
	if !verifyResp.Profile.IsGstinVerified {
		t.Fatalf("expected is_gstin_verified to be true")
	}

	approveResp, err := client.ApprovePartner(ctx, &deliverypb.ApprovePartnerRequest{
		PartnerId: partnerID,
	})
	if err != nil {
		t.Fatalf("ApprovePartner failed: %v", err)
	}
	if !approveResp.Profile.IsGstinVerified {
		t.Fatalf("expected is_gstin_verified to be true on approval")
	}
	if approveResp.Profile.ApprovalStatus != "APPROVED" {
		t.Fatalf("expected approval status APPROVED, got %s", approveResp.Profile.ApprovalStatus)
	}

	// 5. DeletePartnerProfile with Reason
	deleteReason := "Closing warehouse operations"
	delResp, err := client.DeletePartnerProfile(ctx, &deliverypb.DeletePartnerProfileRequest{
		PartnerId: partnerID,
		CallerId:  partnerID,
		Reason:    &deleteReason,
	})
	if err != nil {
		t.Fatalf("DeletePartnerProfile failed: %v", err)
	}
	if !delResp.Success {
		t.Fatalf("expected DeletePartnerProfile success to be true")
	}
	if delResp.Status != "deleted" {
		t.Fatalf("expected DeletePartnerProfile status to be 'deleted', got %s", delResp.Status)
	}
	if delResp.Message != "account deleted successfully" {
		t.Fatalf("expected message 'account deleted successfully', got %s", delResp.Message)
	}
}





func TestGRPC_CancelDelivery(t *testing.T) {
	svc := newMockDeliveryService()
	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()
	ctx := context.Background()

	// Delivery in CREATED status
	delID := uuid.New().String()
	orderID := uuid.New().String()
	svc.deliveries[delID] = &model.Delivery{
		ID:      delID,
		OrderID: orderID,
		Status:  model.StatusCreated,
	}

	// 1. Successful cancellation while in CREATED state
	cancelResp, err := client.CancelDelivery(ctx, &deliverypb.CancelDeliveryRequest{
		DeliveryId: delID,
		Reason:     "Customer cancelled order prior to pickup",
	})
	if err != nil {
		t.Fatalf("expected CancelDelivery to succeed: %v", err)
	}
	if !cancelResp.Success || cancelResp.Delivery.Status != "CANCELLED" {
		t.Fatalf("expected CANCELLED status, got %s", cancelResp.Delivery.Status)
	}

	// 2. Idempotent re-cancellation
	cancelResp2, err := client.CancelDelivery(ctx, &deliverypb.CancelDeliveryRequest{
		DeliveryId: delID,
	})
	if err != nil || cancelResp2.Delivery.Status != "CANCELLED" {
		t.Fatalf("expected idempotent cancellation to succeed, got %v", err)
	}

	// 3. Rejection when parcel transitioned to PICKED_UP
	pickedUpID := uuid.New().String()
	svc.deliveries[pickedUpID] = &model.Delivery{
		ID:      pickedUpID,
		OrderID: uuid.New().String(),
		Status:  model.StatusPickedUp,
	}
	_, err = client.CancelDelivery(ctx, &deliverypb.CancelDeliveryRequest{
		DeliveryId: pickedUpID,
	})
	if err == nil {
		t.Fatalf("expected cancellation of PICKED_UP shipment to be rejected")
	}

	// 4. Rejection when parcel is IN_TRANSIT
	inTransitID := uuid.New().String()
	svc.deliveries[inTransitID] = &model.Delivery{
		ID:      inTransitID,
		OrderID: uuid.New().String(),
		Status:  model.StatusInTransit,
	}
	_, err = client.CancelDelivery(ctx, &deliverypb.CancelDeliveryRequest{
		DeliveryId: inTransitID,
	})
	if err == nil {
		t.Fatalf("expected cancellation of IN_TRANSIT shipment to be rejected")
	}
}

func TestGRPC_CalculateShippingFee(t *testing.T) {
	svc := newMockDeliveryService()
	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()
	ctx := context.Background()

	// Intra-city 0-500g: ₹40
	resp, err := client.CalculateShippingFee(ctx, &deliverypb.CalculateShippingFeeRequest{
		WeightGrams: 350,
		Zone:        "INTRA_CITY",
	})
	if err != nil {
		t.Fatalf("CalculateShippingFee failed: %v", err)
	}
	if resp.ShippingFee != 40.0 {
		t.Fatalf("expected fee 40.0, got %f", resp.ShippingFee)
	}
	if resp.Currency != "INR" {
		t.Fatalf("expected currency INR, got %s", resp.Currency)
	}

	// Regional 5500g: 3-5kg base (₹230) + 1 add kg (₹50) = ₹280
	resp2, err := client.CalculateShippingFee(ctx, &deliverypb.CalculateShippingFeeRequest{
		WeightGrams: 5500,
		Zone:        "REGIONAL",
	})
	if err != nil {
		t.Fatalf("CalculateShippingFee failed: %v", err)
	}
	if resp2.ShippingFee != 280.0 {
		t.Fatalf("expected fee 280.0, got %f", resp2.ShippingFee)
	}
}

func TestGRPC_CreateDelivery_PreservesFullAddressDetails(t *testing.T) {
	svc := newMockDeliveryService()
	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	rawAddr := `{"user_id":"cust-1","label":"Office","full_name":"Rahul Sharma","email_address":"rahul@example.com","street":"42 MG Road","city":"Bengaluru","state":"Karnataka","postal_code":"560001","country":"IN","contact_number":"+91-9876543210"}`
	resp, err := client.CreateDelivery(context.Background(), &deliverypb.CreateDeliveryRequest{
		OrderId:           "ord-full-grpc-1",
		DeliveryPartner:   "partner-1",
		ShippingAddress:   rawAddr,
		ContactNumber:     "+91-9876543210",
		ShippingAddressId: "addr-1",
	})
	if err != nil {
		t.Fatalf("CreateDelivery failed: %v", err)
	}
	if resp.GetDelivery() == nil {
		t.Fatal("expected non-nil delivery")
	}

	var parsed map[string]string
	if err := json.Unmarshal([]byte(resp.Delivery.ShippingAddress), &parsed); err != nil {
		t.Fatalf("failed to unmarshal ShippingAddress: %v", err)
	}
	if parsed["full_name"] != "Rahul Sharma" || parsed["label"] != "Office" || parsed["email_address"] != "rahul@example.com" {
		t.Errorf("expected full_name, label, email_address preserved, got %+v", parsed)
	}
}

func TestGRPC_GetDeliveryTrackingHistory_AndAuthorization(t *testing.T) {
	svc := newMockDeliveryService()
	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	t1 := time.Now().UTC().Add(-2 * time.Hour)
	t2 := time.Now().UTC().Add(-1 * time.Hour)
	t3 := time.Now().UTC()

	d := &model.Delivery{
		ID:              "del-hist-1",
		OrderID:         "ord-hist-1",
		DeliveryPartner: "partner-1",
		TrackingNumber:  "TRK-HIST-1",
		Status:          model.StatusInTransit,
		ShippingAddress: model.ShippingAddress{
			UserID: "cust-owner",
			City:   "Chennai",
		},
		TrackingUpdates: []model.TrackingUpdate{
			{ID: "u1", DeliveryID: "del-hist-1", Status: model.StatusCreated, Location: "Chennai", Notes: "Delivery record created", CreatedAt: t1},
			{ID: "u2", DeliveryID: "del-hist-1", Status: model.StatusPickedUp, Location: "Warehouse", Notes: "Picked up", CreatedAt: t2},
			{ID: "u3", DeliveryID: "del-hist-1", Status: model.StatusInTransit, Location: "Hub", Notes: "In transit", CreatedAt: t3},
		},
		CreatedAt: t1,
		UpdatedAt: t3,
	}
	svc.deliveries[d.ID] = d
	svc.byOrder[d.OrderID] = d.ID
	svc.byTracking[d.TrackingNumber] = d.ID

	ownerCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "cust-owner",
		"x-user-role", "CUSTOMER",
	))
	histResp, err := client.GetDeliveryTrackingHistory(ownerCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		OrderId: "ord-hist-1",
	})
	if err != nil {
		t.Fatalf("expected owner to retrieve tracking history, got: %v", err)
	}
	if len(histResp.TrackingUpdates) != 3 {
		t.Fatalf("expected 3 tracking updates, got %d", len(histResp.TrackingUpdates))
	}
	if histResp.TrackingUpdates[0].Status != "CREATED" || histResp.TrackingUpdates[1].Status != "PICKED_UP" || histResp.TrackingUpdates[2].Status != "IN_TRANSIT" {
		t.Errorf("expected chronological statuses, got %+v", histResp.TrackingUpdates)
	}

	otherCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "cust-other",
		"x-user-role", "CUSTOMER",
	))
	_, err = client.GetDeliveryTrackingHistory(otherCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		OrderId: "ord-hist-1",
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("expected PermissionDenied for another customer, got %v", err)
	}

	_, err = client.GetDeliveryTrackingHistory(context.Background(), &deliverypb.GetDeliveryTrackingHistoryRequest{
		OrderId: "ord-hist-1",
	})
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("expected Unauthenticated for missing caller identity, got %v", err)
	}

	unassignedPartnerCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "partner-other",
		"x-user-role", "DELIVERY_PARTNER",
	))
	_, err = client.GetDeliveryTrackingHistory(unassignedPartnerCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		OrderId: "ord-hist-1",
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("expected PermissionDenied for unassigned delivery partner, got %v", err)
	}

	assignedPartnerCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "partner-1",
		"x-user-role", "DELIVERY_PARTNER",
	))
	if _, err := client.GetDeliveryTrackingHistory(assignedPartnerCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		OrderId: "ord-hist-1",
	}); err != nil {
		t.Errorf("expected assigned delivery partner to succeed, got %v", err)
	}

	adminCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "admin-1",
		"x-user-role", "ADMIN",
	))
	if _, err := client.GetDeliveryTrackingHistory(adminCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		OrderId: "ord-hist-1",
	}); err != nil {
		t.Errorf("expected admin to succeed, got %v", err)
	}
}

func TestGRPC_UpdateDeliveryStatus_WithEstimatedDeliveryAndGracefulMissingETA(t *testing.T) {
	svc := newMockDeliveryService()
	svc.deliveries["del-eta-1"] = &model.Delivery{
		ID:              "del-eta-1",
		OrderID:         "ord-eta-1",
		DeliveryPartner: "partner-1",
		TrackingNumber:  "TRK-ETA-1",
		Status:          model.StatusCreated,
		ShippingAddress: model.ShippingAddress{UserID: "cust-eta-1", City: "Bengaluru"},
		CreatedAt:       time.Now().UTC(),
		UpdatedAt:       time.Now().UTC(),
	}
	svc.byOrder["ord-eta-1"] = "del-eta-1"
	svc.byTracking["TRK-ETA-1"] = "del-eta-1"

	client, cleanup := setupTestGRPCServer(t, svc)
	defer cleanup()

	// Invalid RFC3339 timestamp returns InvalidArgument
	_, err := client.UpdateDeliveryStatus(context.Background(), &deliverypb.UpdateDeliveryStatusRequest{
		Id:                  "del-eta-1",
		Status:              "PICKED_UP",
		EstimatedDeliveryAt: "not-a-timestamp",
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument for malformed estimated_delivery_at, got %v", err)
	}

	// Missing ETA is handled gracefully on read
	custCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"x-user-id", "cust-eta-1",
		"x-user-role", "CUSTOMER",
	))
	histMissing, err := client.GetDeliveryTrackingHistory(custCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		DeliveryId: "del-eta-1",
	})
	if err != nil {
		t.Fatalf("expected GetDeliveryTrackingHistory with missing ETA to succeed, got %v", err)
	}
	if histMissing.EstimatedDeliveryAt != "" {
		t.Errorf("expected empty EstimatedDeliveryAt when missing, got %q", histMissing.EstimatedDeliveryAt)
	}
	if histMissing.IsEstimatedDeliveryGuaranteed {
		t.Error("expected IsEstimatedDeliveryGuaranteed to be false")
	}

	// Explicit ETA update succeeds and is returned as non-guaranteed
	etaStr := "2026-12-24T15:00:00Z"
	updResp, err := client.UpdateDeliveryStatus(context.Background(), &deliverypb.UpdateDeliveryStatusRequest{
		Id:                  "del-eta-1",
		Status:              "PICKED_UP",
		Location:            "Bengaluru Hub",
		EstimatedDeliveryAt: etaStr,
	})
	if err != nil {
		t.Fatalf("UpdateDeliveryStatus with ETA failed: %v", err)
	}
	if updResp.Delivery.EstimatedDeliveryAt != etaStr {
		t.Errorf("expected EstimatedDeliveryAt %q, got %q", etaStr, updResp.Delivery.EstimatedDeliveryAt)
	}
	if updResp.Delivery.IsEstimatedDeliveryGuaranteed {
		t.Error("expected IsEstimatedDeliveryGuaranteed to be false")
	}

	// Custom configured ETA disclaimer is propagated to both tracking history and delivery responses
	customNote := "Custom ETA disclaimer from ETAConfig"
	svc.etaDisclaimer = customNote
	histCustom, err := client.GetDeliveryTrackingHistory(custCtx, &deliverypb.GetDeliveryTrackingHistoryRequest{
		DeliveryId: "del-eta-1",
	})
	if err != nil {
		t.Fatalf("GetDeliveryTrackingHistory with custom disclaimer failed: %v", err)
	}
	if histCustom.EstimatedDeliveryNote != customNote {
		t.Errorf("expected custom disclaimer %q, got %q", customNote, histCustom.EstimatedDeliveryNote)
	}
	getCustom, err := client.GetDelivery(custCtx, &deliverypb.GetDeliveryRequest{Id: "del-eta-1"})
	if err != nil {
		t.Fatalf("GetDelivery with custom disclaimer failed: %v", err)
	}
	if getCustom.Delivery.EstimatedDeliveryNote != customNote {
		t.Errorf("expected custom disclaimer %q on GetDelivery, got %q", customNote, getCustom.Delivery.EstimatedDeliveryNote)
	}
}
