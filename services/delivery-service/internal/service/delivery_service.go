package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/client"
	gstinClientPkg "github.com/marees-godev/GoCart-Server/services/delivery-service/internal/client/gstin"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/config"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/service/shipping_fee"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/ws"
)

type DeliveryService interface {
	HandleOrderConfirmed(ctx context.Context, payload *dto.OrderConfirmedPayload) (*model.Delivery, error)
	GetDeliveryByOrderID(ctx context.Context, orderID string) (*model.Delivery, error)
	GetDeliveryByTrackingNumber(ctx context.Context, trackingNumber string) (*model.Delivery, error)
	GetDeliveryByID(ctx context.Context, id string) (*model.Delivery, error)
	GetTrackingHistory(ctx context.Context, deliveryID, orderID, trackingNumber string) (*model.Delivery, []model.TrackingUpdate, error)
	ListDeliveries(ctx context.Context, limit, offset int, status string, deliveryPartner ...string) ([]*model.Delivery, int, error)
	UpdateStatus(ctx context.Context, id string, targetStatus model.DeliveryStatus) (*model.Delivery, error)
	ProcessStatusUpdate(ctx context.Context, req *dto.DeliveryStatusUpdateRequest) (*model.Delivery, error)
	CancelDelivery(ctx context.Context, deliveryID, orderID, reason string) (*model.Delivery, error)
	CalculateShippingFee(ctx context.Context, req *shipping_fee.CalculationRequest) (*shipping_fee.CalculationResult, error)

	// Estimated delivery using order_service and transit rules
	EstimateDelivery(ctx context.Context, orderID string, partnerID ...string) (*dto.EstimatedDeliveryResponse, error)

	// Partner Management & Lifecycle
	CreateOrUpdatePartnerProfile(ctx context.Context, profile *model.DeliveryPartnerProfile) error
	GetPartnerProfile(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error)
	UpdatePartnerProfile(ctx context.Context, partnerID string, companyName, email, contactNumber, gstin *string, callerID ...string) (*model.DeliveryPartnerProfile, error)
	VerifyGSTIN(ctx context.Context, partnerID string, gstin string, callerID ...string) (*model.DeliveryPartnerProfile, error)
	ActivatePartner(ctx context.Context, partnerID string, callerID ...string) (*model.DeliveryPartnerProfile, error)
	DeactivatePartner(ctx context.Context, partnerID string, reason string, callerID ...string) (*model.DeliveryPartnerProfile, error)
	DeletePartnerProfile(ctx context.Context, partnerID string, reason string, callerID ...string) error
	ApprovePartner(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error)
	RejectPartner(ctx context.Context, partnerID string, reason string) (*model.DeliveryPartnerProfile, error)
	AppealRejection(ctx context.Context, partnerID string, reason string, callerID ...string) (*model.DeliveryPartnerProfile, error)
	ListAppealedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error)
	ListApprovedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error)
	ProcessExpiredDeactivations(ctx context.Context, retentionPeriod time.Duration) (int, error)
}

type deliveryService struct {
	repo            repository.DeliveryRepository
	orderClient     client.OrderClient
	inventoryClient client.InventoryClient
	gstinClient     gstinClientPkg.GSTINClient
	shippingEngine  *shipping_fee.Engine
	etaRules        ETARules
	wsHub           *ws.Hub
	logger          *slog.Logger
}

func NewDeliveryService(repo repository.DeliveryRepository, args ...any) DeliveryService {
	s := &deliveryService{
		repo:     repo,
		etaRules: DefaultETARules(),
		logger:   slog.Default(),
		shippingEngine: shipping_fee.NewEngine(shipping_fee.EngineConfig{
			DefaultModel: shipping_fee.ModelWeightBased,
			BaseFlatRate: 50.0,
			Currency:     shipping_fee.DefaultCurrency,
		}),
	}
	for _, arg := range args {
		switch v := arg.(type) {
		case client.OrderClient:
			s.orderClient = v
		case client.InventoryClient:
			s.inventoryClient = v
		case gstinClientPkg.GSTINClient:
			s.gstinClient = v
		case *shipping_fee.Engine:
			if v != nil {
				s.shippingEngine = v
			}
		case ETARules:
			s.etaRules = v
		case config.ETAConfig:
			s.etaRules = ETARulesFromConfig(v)
		case *ws.Hub:
			s.wsHub = v
		case *slog.Logger:
			if v != nil {
				s.logger = v
			}
		}
	}
	return s
}

func (s *deliveryService) ETADisclaimer() string {
	if strings.TrimSpace(s.etaRules.Disclaimer) != "" {
		return strings.TrimSpace(s.etaRules.Disclaimer)
	}
	return DefaultETADisclaimer
}

func (s *deliveryService) HandleOrderConfirmed(ctx context.Context, payload *dto.OrderConfirmedPayload) (*model.Delivery, error) {
	if payload == nil || strings.TrimSpace(payload.OrderID) == "" {
		s.logger.Warn("HandleOrderConfirmed failed: order_id is required")
		return nil, appErrors.BadRequest("order_id is required")
	}

	orderID := strings.TrimSpace(payload.OrderID)

	// Idempotency check: return existing delivery if already created
	existing, err := s.repo.GetByOrderID(ctx, orderID)
	if err == nil && existing != nil {
		s.logger.Info("Delivery already exists for order (idempotent)", slog.String("order_id", orderID), slog.String("delivery_id", existing.ID))
		return existing, nil
	}

	var addr model.ShippingAddress
	if payload.ShippingAddress != nil {
		addr = *payload.ShippingAddress
	}
	shippingAddressID := strings.TrimSpace(payload.ShippingAddressID)

	// Retrieve order from order_service if orderClient is configured and address info is needed or for authoritative enrichment
	if s.orderClient != nil {
		if ord, oErr := s.orderClient.GetOrder(ctx, orderID); oErr == nil && ord != nil {
			isPaid := strings.EqualFold(strings.TrimSpace(ord.PaymentStatus), "PAID")
			isCODPending := strings.EqualFold(strings.TrimSpace(ord.OrderType), "COD") && strings.EqualFold(strings.TrimSpace(ord.PaymentStatus), "PENDING")
			if !isPaid && !isCODPending {
				s.logger.Warn("HandleOrderConfirmed rejected: order payment_status is not PAID", slog.String("order_id", orderID), slog.String("payment_status", ord.PaymentStatus), slog.String("order_type", ord.OrderType))
				return nil, appErrors.BadRequest("cannot create delivery: order payment_status must be PAID")
			}
			if shippingAddressID == "" && strings.TrimSpace(ord.ShippingAddressID) != "" {
				shippingAddressID = strings.TrimSpace(ord.ShippingAddressID)
			}
			if strings.TrimSpace(addr.City) == "" && strings.TrimSpace(ord.ShippingAddress.City) != "" {
				addr.City = ord.ShippingAddress.City
			}
			if strings.TrimSpace(addr.State) == "" && strings.TrimSpace(ord.ShippingAddress.State) != "" {
				addr.State = ord.ShippingAddress.State
			}
			if strings.TrimSpace(addr.Street) == "" && strings.TrimSpace(ord.ShippingAddress.Street) != "" {
				addr.Street = ord.ShippingAddress.Street
			}
			if strings.TrimSpace(addr.PostalCode) == "" && strings.TrimSpace(ord.ShippingAddress.PostalCode) != "" {
				addr.PostalCode = ord.ShippingAddress.PostalCode
			}
			if strings.TrimSpace(addr.Country) == "" && strings.TrimSpace(ord.ShippingAddress.Country) != "" {
				addr.Country = ord.ShippingAddress.Country
			}
			if strings.TrimSpace(addr.ContactNumber) == "" && strings.TrimSpace(ord.ShippingAddress.ContactNumber) != "" {
				addr.ContactNumber = ord.ShippingAddress.ContactNumber
			}
			if strings.TrimSpace(addr.UserID) == "" && strings.TrimSpace(ord.UserID) != "" {
				addr.UserID = strings.TrimSpace(ord.UserID)
			}
			if strings.TrimSpace(addr.Label) == "" && strings.TrimSpace(ord.ShippingAddress.Label) != "" {
				addr.Label = strings.TrimSpace(ord.ShippingAddress.Label)
			}
			if strings.TrimSpace(addr.FullName) == "" && strings.TrimSpace(ord.ShippingAddress.FullName) != "" {
				addr.FullName = strings.TrimSpace(ord.ShippingAddress.FullName)
			}
			if strings.TrimSpace(addr.EmailAddress) == "" && strings.TrimSpace(ord.ShippingAddress.EmailAddress) != "" {
				addr.EmailAddress = strings.TrimSpace(ord.ShippingAddress.EmailAddress)
			}
		}
	}

	if strings.TrimSpace(addr.ContactNumber) == "" {
		s.logger.Warn("HandleOrderConfirmed failed: contact_number is required in shipping address", slog.String("order_id", orderID))
		return nil, appErrors.BadRequest("contact_number is required in shipping address")
	}

	model.NormalizeAddressFromTokens(&addr)

	rawPartner := strings.TrimSpace(payload.DeliveryPartner)
	var partnerUUID uuid.UUID
	var partnerName string
	if rawPartner != "" {
		if pUUID, pErr := uuid.Parse(rawPartner); pErr == nil {
			partnerUUID = pUUID
			if prof, profErr := s.repo.GetPartnerProfile(ctx, partnerUUID); profErr == nil && prof != nil {
				if prof.ApprovalStatus != model.ApprovalStatusApproved || !prof.IsActive || !prof.IsGSTINVerified {
					s.logger.Warn("HandleOrderConfirmed rejected: delivery partner is not approved or active", slog.String("partner_id", partnerUUID.String()), slog.String("approval_status", string(prof.ApprovalStatus)), slog.Bool("is_active", prof.IsActive), slog.Bool("is_gstin_verified", prof.IsGSTINVerified))
					return nil, appErrors.BadRequest("cannot assign delivery: partner is not approved or active for delivery operations")
				}
				if strings.TrimSpace(prof.CompanyName) != "" {
					partnerName = strings.TrimSpace(prof.CompanyName)
				}
			}
		} else {
			partnerName = rawPartner
			if prof, profErr := s.repo.GetPartnerProfileByCompanyName(ctx, rawPartner); profErr == nil && prof != nil {
				if prof.ApprovalStatus != model.ApprovalStatusApproved || !prof.IsActive || !prof.IsGSTINVerified {
					s.logger.Warn("HandleOrderConfirmed rejected: delivery partner is not approved or active", slog.String("partner_name", rawPartner), slog.String("approval_status", string(prof.ApprovalStatus)), slog.Bool("is_active", prof.IsActive), slog.Bool("is_gstin_verified", prof.IsGSTINVerified))
					return nil, appErrors.BadRequest("cannot assign delivery: partner is not approved or active for delivery operations")
				}
				partnerUUID = prof.PartnerID
			}
		}
	}
	if partnerName == "" {
		if rawPartner != "" {
			partnerName = rawPartner
		} else if approved, _, listErr := s.repo.ListApprovedPartners(ctx, 100, 0); listErr == nil && len(approved) > 0 {
			idx := int64(0)
			if idxBig, randErr := rand.Int(rand.Reader, big.NewInt(int64(len(approved)))); randErr != nil {
				s.logger.Warn("HandleOrderConfirmed: failed to generate random partner index, defaulting to first partner", slog.String("order_id", orderID), slog.Any("error", randErr))
			} else if idxBig != nil {
				idx = idxBig.Int64()
			}
			chosen := approved[idx]
			partnerUUID = chosen.PartnerID
			if strings.TrimSpace(chosen.CompanyName) != "" {
				partnerName = strings.TrimSpace(chosen.CompanyName)
			} else {
				partnerName = chosen.PartnerID.String()
			}
		} else {
			partnerName = "STANDARD"
		}
	}

	now := time.Now().UTC()

	// Transit SLA Calculation:
	// Use warehouse location from delivery partner check availability and set estimated delivery date
	var originWarehouse *model.Warehouse
	var originCity, originState string

	var partnerIDStr string
	if partnerUUID != uuid.Nil {
		partnerIDStr = partnerUUID.String()
	}
	warehouses := s.fetchPartnerWarehouses(ctx, partnerIDStr)
	if len(warehouses) > 0 {
		if addr.City == "" {
			model.InferCityStateFromWarehouses(&addr, warehouses)
		}
		originWarehouse = resolveProvisionalWarehouse(warehouses, addr.City, addr.State)
	}
	if originWarehouse == nil {
		if avail := s.fetchAvailableWarehouses(ctx); len(avail) > 0 {
			if addr.City == "" {
				model.InferCityStateFromWarehouses(&addr, avail)
			}
			originWarehouse = resolveProvisionalWarehouse(avail, addr.City, addr.State)
		}
	}
	if originWarehouse != nil {
		originCity = originWarehouse.City
		originState = originWarehouse.State
		if addr.City == "" && originCity != "" {
			addr.City = originCity
		}
	}

	transitResult := CalculateTransitDeliveryDateWithRules(originCity, originState, addr.City, addr.State, now, s.etaRules)
	targetDate := transitResult.TargetDate

	trackingNumber, err := s.generateTrackingNumber(partnerName)
	if err != nil {
		s.logger.Error("Failed to generate tracking number", slog.String("order_id", orderID), slog.Any("error", err))
		return nil, err
	}

	delivery := &model.Delivery{
		ID:                uuid.NewString(),
		OrderID:           orderID,
		DeliveryPartner:   partnerName,
		TrackingNumber:    trackingNumber,
		ShippingAddress:   addr,
		ShippingAddressID: shippingAddressID,
		Status:            model.StatusCreated,
		EstimatedDelivery: &targetDate,
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	s.logger.Info("Creating delivery record", slog.String("order_id", orderID), slog.String("partner", partnerName), slog.String("tracking_number", trackingNumber), slog.Time("estimated_delivery", targetDate))
	if err := s.repo.Create(ctx, delivery); err != nil {
		s.logger.Error("Failed to persist delivery record", slog.String("order_id", orderID), slog.Any("error", err))
		return nil, err
	}

	persisted, err := s.repo.GetByOrderID(ctx, orderID)
	if err == nil && persisted != nil {
		s.broadcastTrackingEvent(ws.EventCreated, "", persisted, persisted.ShippingAddress.City, "Delivery record created")
		return persisted, nil
	}

	s.broadcastTrackingEvent(ws.EventCreated, "", delivery, delivery.ShippingAddress.City, "Delivery record created")
	return delivery, nil
}

func (s *deliveryService) EstimateDelivery(ctx context.Context, orderID string, partnerID ...string) (*dto.EstimatedDeliveryResponse, error) {
	cleanOrderID := strings.TrimSpace(orderID)
	if cleanOrderID == "" {
		return nil, appErrors.BadRequest("order_id is required")
	}

	var destCity, destState string
	var destAddr *model.ShippingAddress

	// 1. Fetch authoritative order from order_service
	if s.orderClient != nil {
		ord, err := s.orderClient.GetOrder(ctx, cleanOrderID)
		if err != nil {
			return nil, err
		}
		destCity = ord.ShippingAddress.City
		destState = ord.ShippingAddress.State
		destAddr = &ord.ShippingAddress
	} else {
		// Fallback to existing delivery if order_client is not configured
		del, err := s.repo.GetByOrderID(ctx, cleanOrderID)
		if err == nil && del != nil {
			destCity = del.ShippingAddress.City
			destState = del.ShippingAddress.State
			destAddr = &del.ShippingAddress
		} else {
			return nil, appErrors.NotFound("order not found in order service")
		}
	}

	partner := "STANDARD"
	if len(partnerID) > 0 && strings.TrimSpace(partnerID[0]) != "" {
		partner = strings.TrimSpace(partnerID[0])
	}

	now := time.Now().UTC()

	// 2. Check warehouse location from delivery partner and check availability
	var originWarehouse *model.Warehouse
	var originCity, originState string
	warehouses := s.fetchPartnerWarehouses(ctx, partner)
	if len(warehouses) > 0 {
		originWarehouse = resolveProvisionalWarehouse(warehouses, destCity, destState)
	}
	if originWarehouse == nil {
		if avail := s.fetchAvailableWarehouses(ctx); len(avail) > 0 {
			originWarehouse = resolveProvisionalWarehouse(avail, destCity, destState)
		}
	}
	if originWarehouse != nil {
		originCity = originWarehouse.City
		originState = originWarehouse.State
	}

	// 3. Calculate estimated transit delivery date:
	// - Same-city delivery: 1–2 days (target: 2 days)
	// - Within the same state: 2–4 days (target: 4 days)
	// - Inter-state delivery: 4–7 days (target: 7 days)
	transitResult := CalculateTransitDeliveryDateWithRules(originCity, originState, destCity, destState, now, s.etaRules)

	return &dto.EstimatedDeliveryResponse{
		OrderID:               cleanOrderID,
		DeliveryPartner:       partner,
		DeliveryType:          transitResult.DeliveryType,
		TransitEstimate:       transitResult.EstimatedTransit,
		MinDays:               transitResult.MinDays,
		MaxDays:               transitResult.MaxDays,
		EstimatedDelivery:     transitResult.TargetDate,
		IsGuaranteed:          false,
		EstimatedDeliveryNote: transitResult.Disclaimer,
		OriginWarehouse:       originWarehouse,
		DestinationCity:       destCity,
		DestinationState:      destState,
		ShippingAddress:       destAddr,
	}, nil
}

func (s *deliveryService) GetDeliveryByOrderID(ctx context.Context, orderID string) (*model.Delivery, error) {
	cleanID := strings.TrimSpace(orderID)
	if cleanID == "" {
		s.logger.Warn("GetDeliveryByOrderID failed: order_id is required")
		return nil, appErrors.BadRequest("order_id is required")
	}
	s.logger.Info("Retrieving delivery by order ID", slog.String("order_id", cleanID))
	return s.repo.GetByOrderID(ctx, cleanID)
}

func (s *deliveryService) GetDeliveryByTrackingNumber(ctx context.Context, trackingNumber string) (*model.Delivery, error) {
	cleanNum := strings.TrimSpace(trackingNumber)
	if cleanNum == "" {
		s.logger.Warn("GetDeliveryByTrackingNumber failed: tracking_number is required")
		return nil, appErrors.BadRequest("tracking_number is required")
	}
	s.logger.Info("Retrieving delivery by tracking number", slog.String("tracking_number", cleanNum))
	return s.repo.GetByTrackingNumber(ctx, cleanNum)
}

func (s *deliveryService) GetDeliveryByID(ctx context.Context, id string) (*model.Delivery, error) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		s.logger.Warn("GetDeliveryByID failed: id is required")
		return nil, appErrors.BadRequest("id is required")
	}
	s.logger.Info("Retrieving delivery by ID", slog.String("delivery_id", cleanID))
	delivery, err := s.repo.GetByID(ctx, cleanID)
	if err != nil && appErrors.IsNotFound(err) {
		orderDelivery, orderErr := s.repo.GetByOrderID(ctx, cleanID)
		if orderErr == nil && orderDelivery != nil {
			return orderDelivery, nil
		}
	}
	return delivery, err
}

func (s *deliveryService) GetTrackingHistory(ctx context.Context, deliveryID, orderID, trackingNumber string) (*model.Delivery, []model.TrackingUpdate, error) {
	cleanDeliveryID := strings.TrimSpace(deliveryID)
	cleanOrderID := strings.TrimSpace(orderID)
	cleanTracking := strings.TrimSpace(trackingNumber)

	if cleanDeliveryID == "" && cleanOrderID == "" && cleanTracking == "" {
		s.logger.Warn("GetTrackingHistory failed: delivery_id, order_id, or tracking_number is required")
		return nil, nil, appErrors.BadRequest("delivery_id, order_id, or tracking_number is required")
	}

	var delivery *model.Delivery
	var err error

	switch {
	case cleanDeliveryID != "":
		delivery, err = s.GetDeliveryByID(ctx, cleanDeliveryID)
	case cleanOrderID != "":
		delivery, err = s.GetDeliveryByOrderID(ctx, cleanOrderID)
	default:
		delivery, err = s.GetDeliveryByTrackingNumber(ctx, cleanTracking)
	}
	if err != nil {
		return nil, nil, err
	}

	updates, histErr := s.repo.GetTrackingHistory(ctx, delivery.ID)
	if histErr != nil {
		return nil, nil, histErr
	}
	if len(updates) == 0 && len(delivery.TrackingUpdates) > 0 {
		updates = append([]model.TrackingUpdate(nil), delivery.TrackingUpdates...)
	}
	delivery.TrackingUpdates = updates
	return delivery, updates, nil
}

func (s *deliveryService) ListDeliveries(ctx context.Context, limit, offset int, status string, deliveryPartner ...string) ([]*model.Delivery, int, error) {
	var partners []string
	if len(deliveryPartner) > 0 && strings.TrimSpace(deliveryPartner[0]) != "" {
		pid := strings.TrimSpace(deliveryPartner[0])
		partners = append(partners, pid)

		if parsedID, parseErr := uuid.Parse(pid); parseErr == nil {
			if profile, err := s.repo.GetPartnerProfile(ctx, parsedID); err == nil && profile != nil {
				if name := strings.TrimSpace(profile.CompanyName); name != "" && name != pid {
					partners = append(partners, name)
				}
			}
		}
	}

	s.logger.Info("Listing deliveries", slog.Int("limit", limit), slog.Int("offset", offset), slog.String("status", status))
	return s.repo.List(ctx, limit, offset, status, partners...)
}

func (s *deliveryService) UpdateStatus(ctx context.Context, id string, targetStatus model.DeliveryStatus) (*model.Delivery, error) {
	return s.ProcessStatusUpdate(ctx, &dto.DeliveryStatusUpdateRequest{
		DeliveryID: id,
		Status:     targetStatus,
	})
}

func (s *deliveryService) ProcessStatusUpdate(ctx context.Context, req *dto.DeliveryStatusUpdateRequest) (*model.Delivery, error) {
	if req == nil {
		s.logger.Warn("ProcessStatusUpdate failed: request is nil")
		return nil, appErrors.BadRequest("status update request is required")
	}
	if req.EstimatedDelivery != nil && req.EstimatedDelivery.IsZero() {
		s.logger.Warn("ProcessStatusUpdate rejected: zero estimated_delivery timestamp")
		return nil, appErrors.BadRequest("estimated_delivery cannot be zero")
	}

	cleanStatus := model.DeliveryStatus(strings.ToUpper(strings.TrimSpace(string(req.Status))))
	if !model.IsValidStatus(cleanStatus) {
		s.logger.Warn("ProcessStatusUpdate rejected: invalid or unknown status", slog.String("status", string(req.Status)))
		return nil, appErrors.BadRequest("invalid or unknown delivery status: " + string(req.Status))
	}

	identifier := strings.TrimSpace(req.TrackingNumber)
	if identifier == "" {
		identifier = strings.TrimSpace(req.DeliveryID)
	}
	if identifier == "" {
		identifier = strings.TrimSpace(req.OrderID)
	}
	if identifier == "" {
		s.logger.Warn("ProcessStatusUpdate failed: missing delivery identifier")
		return nil, appErrors.BadRequest("tracking_number, delivery_id, or order_id is required")
	}

	delivery, err := s.repo.GetByTrackingNumber(ctx, identifier)
	if err != nil && appErrors.IsNotFound(err) {
		delivery, err = s.repo.GetByID(ctx, identifier)
	}
	if err != nil && appErrors.IsNotFound(err) {
		delivery, err = s.repo.GetByOrderID(ctx, identifier)
	}
	if err != nil {
		s.logger.Error("ProcessStatusUpdate failed: delivery not found", slog.String("identifier", identifier), slog.Any("error", err))
		return nil, err
	}

	// Idempotency: Duplicate delivery events handled safely
	if delivery.Status == cleanStatus {
		s.logger.Info("Delivery is already in target status (idempotent)", slog.String("delivery_id", delivery.ID), slog.String("status", string(cleanStatus)))
		if req.EstimatedDelivery != nil || req.ActualDelivery != nil {
			updated, uErr := s.repo.UpdateStatusWithDetails(ctx, delivery.ID, cleanStatus, req.EstimatedDelivery, req.ActualDelivery, req.Location, req.Notes)
			if uErr == nil && updated != nil {
				s.broadcastTrackingEvent(ws.EventStatusChanged, delivery.Status, updated, req.Location, req.Notes)
			}
			return updated, uErr
		}
		return delivery, nil
	}

	if err := model.TransitionStatus(delivery.Status, cleanStatus); err != nil {
		s.logger.Warn("Invalid delivery state transition", slog.String("delivery_id", delivery.ID), slog.String("current", string(delivery.Status)), slog.String("target", string(cleanStatus)), slog.Any("error", err))
		var transErr *model.InvalidStateTransitionError
		if errors.As(err, &transErr) {
			return nil, transErr.ToAppError()
		}
		return nil, appErrors.New(appErrors.CodeUnprocessableEntity, err.Error(), http.StatusUnprocessableEntity)
	}

	// If transitioning to DELIVERED and actual_delivery is not specified, record it
	actDelivery := req.ActualDelivery
	if cleanStatus == model.StatusDelivered && actDelivery == nil {
		now := time.Now().UTC()
		actDelivery = &now
	}

	estDelivery := req.EstimatedDelivery
	if estDelivery == nil {
		estDelivery = RecalculateETAForStatus(delivery, cleanStatus, req.Location, time.Now().UTC(), s.etaRules)
	}

	prevStatus := delivery.Status
	s.logger.Info("Processing delivery status update", slog.String("delivery_id", delivery.ID), slog.String("current", string(delivery.Status)), slog.String("target", string(cleanStatus)))
	updated, uErr := s.repo.UpdateStatusWithDetails(ctx, delivery.ID, cleanStatus, estDelivery, actDelivery, req.Location, req.Notes)
	if uErr == nil && updated != nil {
		s.broadcastTrackingEvent(ws.EventStatusChanged, prevStatus, updated, req.Location, req.Notes)
	}
	return updated, uErr
}

func (s *deliveryService) CancelDelivery(ctx context.Context, deliveryID, orderID, reason string) (*model.Delivery, error) {
	cleanDeliveryID := strings.TrimSpace(deliveryID)
	cleanOrderID := strings.TrimSpace(orderID)

	if cleanDeliveryID == "" && cleanOrderID == "" {
		s.logger.Warn("CancelDelivery failed: missing delivery or order id")
		return nil, appErrors.BadRequest("delivery_id or order_id is required for cancellation")
	}

	var delivery *model.Delivery
	var err error

	if cleanDeliveryID != "" {
		delivery, err = s.repo.GetByID(ctx, cleanDeliveryID)
	}
	if (err != nil || delivery == nil) && cleanOrderID != "" {
		delivery, err = s.repo.GetByOrderID(ctx, cleanOrderID)
	}

	if err != nil || delivery == nil {
		s.logger.Warn("CancelDelivery failed: delivery not found", slog.String("delivery_id", cleanDeliveryID), slog.String("order_id", cleanOrderID))
		return nil, appErrors.NotFound("delivery not found for cancellation")
	}

	// Idempotency: if already cancelled, succeed idempotently
	if delivery.Status == model.StatusCancelled {
		s.logger.Info("Delivery is already cancelled (idempotent)", slog.String("delivery_id", delivery.ID))
		return delivery, nil
	}

	// Enforce transition rules: allow cancellation only when current status is CREATED;
	// reject transitions from PICKED_UP, IN_TRANSIT, OUT_FOR_DELIVERY, or terminal states.
	if delivery.Status != model.StatusCreated {
		s.logger.Warn("CancelDelivery rejected: parcel has already transitioned beyond CREATED status",
			slog.String("delivery_id", delivery.ID),
			slog.String("current_status", string(delivery.Status)))
		return nil, appErrors.New(
			appErrors.CodeUnprocessableEntity,
			fmt.Sprintf("cannot cancel delivery: cancellation is only permitted while shipment is in CREATED state prior to pickup (current status: %s)", delivery.Status),
			http.StatusUnprocessableEntity,
		)
	}

	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "Cancelled prior to carrier pickup"
	}

	prevStatus := delivery.Status
	s.logger.Info("Cancelling delivery prior to pickup", slog.String("delivery_id", delivery.ID), slog.String("reason", cleanReason))
	updated, uErr := s.repo.UpdateStatusWithDetails(ctx, delivery.ID, model.StatusCancelled, nil, nil, "", cleanReason)
	if uErr == nil && updated != nil {
		s.broadcastTrackingEvent(ws.EventCancelled, prevStatus, updated, "", cleanReason)
	}
	return updated, uErr
}

func (s *deliveryService) broadcastTrackingEvent(eventType string, prevStatus model.DeliveryStatus, d *model.Delivery, location, notes string) {
	if s.wsHub == nil || d == nil {
		return
	}
	s.wsHub.Broadcast(ws.NewTrackingEvent(eventType, prevStatus, d, location, notes))
}

func (s *deliveryService) CalculateShippingFee(ctx context.Context, req *shipping_fee.CalculationRequest) (*shipping_fee.CalculationResult, error) {
	if s.shippingEngine == nil {
		s.shippingEngine = shipping_fee.NewEngine(shipping_fee.EngineConfig{
			DefaultModel: shipping_fee.ModelWeightBased,
			BaseFlatRate: 50.0,
			Currency:     shipping_fee.DefaultCurrency,
		})
	}
	return s.shippingEngine.Calculate(ctx, req)
}

func (s *deliveryService) generateTrackingNumber(partner string) (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	prefix := "TRK"
	if len(partner) >= 3 {
		prefix = strings.ToUpper(partner[:3])
	}
	return fmt.Sprintf("GC-%s-%s", prefix, strings.ToUpper(hex.EncodeToString(b))), nil
}

func (s *deliveryService) fetchPartnerWarehouses(ctx context.Context, partnerID string) []*model.Warehouse {
	if s.inventoryClient != nil {
		whs, err := s.inventoryClient.GetPartnerWarehouses(ctx, partnerID)
		if err == nil && len(whs) > 0 {
			result := make([]*model.Warehouse, len(whs))
			for i, w := range whs {
				pUUID, _ := uuid.Parse(w.DeliveryPartnerID)
				wUUID, _ := uuid.Parse(w.ID)
				result[i] = &model.Warehouse{
					ID:                wUUID,
					DeliveryPartnerID: pUUID,
					Name:              w.Name,
					Code:              w.Code,
					City:              w.City,
					State:             w.State,
					IsActive:          w.IsActive,
				}
			}
			return result
		}
	}
	if s.repo != nil {
		if pUUID, err := uuid.Parse(partnerID); err == nil {
			if whs, err := s.repo.GetPartnerWarehouses(ctx, pUUID); err == nil && len(whs) > 0 {
				return whs
			}
		}
	}
	return nil
}

func (s *deliveryService) fetchAvailableWarehouses(ctx context.Context) []*model.Warehouse {
	if s.inventoryClient != nil {
		whs, err := s.inventoryClient.GetAvailableWarehouses(ctx)
		if err == nil && len(whs) > 0 {
			result := make([]*model.Warehouse, len(whs))
			for i, w := range whs {
				pUUID, _ := uuid.Parse(w.DeliveryPartnerID)
				wUUID, _ := uuid.Parse(w.ID)
				result[i] = &model.Warehouse{
					ID:                wUUID,
					DeliveryPartnerID: pUUID,
					Name:              w.Name,
					Code:              w.Code,
					City:              w.City,
					State:             w.State,
					IsActive:          w.IsActive,
				}
			}
			return result
		}
	}
	if s.repo != nil {
		if whs, err := s.repo.GetAvailableWarehouses(ctx); err == nil && len(whs) > 0 {
			return whs
		}
	}
	return nil
}

func (s *deliveryService) CreateOrUpdatePartnerProfile(ctx context.Context, profile *model.DeliveryPartnerProfile) error {
	if profile == nil {
		return appErrors.BadRequest("profile is required")
	}
	if profile.PartnerID == uuid.Nil {
		return appErrors.BadRequest("partner_id is required")
	}
	if profile.ApprovalStatus == "" {
		profile.ApprovalStatus = model.ApprovalStatusPending
	}
	return s.repo.CreateOrUpdatePartnerProfile(ctx, profile)
}

func (s *deliveryService) GetPartnerProfile(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}
	profile, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return nil, err
	}
	if profile.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}
	return profile, nil
}

var gstinRegex = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z]{1}[1-9A-Z]{1}Z[0-9A-Z]{1}$`)

func (s *deliveryService) UpdatePartnerProfile(ctx context.Context, partnerID string, companyName, email, contactNumber, gstin *string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		if appErrors.IsNotFound(err) {
			now := time.Now().UTC()
			existing = &model.DeliveryPartnerProfile{
				ID:             uuid.New(),
				PartnerID:      partnerUUID,
				IsActive:       true,
				ApprovalStatus: model.ApprovalStatusPending,
				CreatedAt:      now,
				UpdatedAt:      now,
			}
		} else {
			return nil, err
		}
	} else if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if len(callerID) > 0 && strings.TrimSpace(callerID[0]) != "" {
		caller := strings.TrimSpace(callerID[0])
		if !strings.EqualFold(caller, targetPartner) && !strings.EqualFold(caller, existing.PartnerID.String()) && !strings.EqualFold(caller, existing.ID.String()) {
			return nil, appErrors.Forbidden("forbidden: you can only update your own delivery partner profile")
		}
	}

	if companyName != nil {
		newCompany := strings.TrimSpace(*companyName)
		if existing.CompanyName != newCompany {
			existing.CompanyName = newCompany
			existing.IsGSTINVerified = false
			existing.ApprovalStatus = model.ApprovalStatusPending
			existing.IsActive = false
		}
	}
	if email != nil {
		trimmedEmail := strings.TrimSpace(*email)
		if trimmedEmail == "" {
			return nil, appErrors.BadRequest("email cannot be empty")
		}
		existing.Email = trimmedEmail
	}
	if contactNumber != nil {
		existing.ContactNumber = strings.TrimSpace(*contactNumber)
	}

	if gstin != nil {
		cleanGSTIN := strings.ToUpper(strings.TrimSpace(*gstin))
		if cleanGSTIN != "" && !gstinRegex.MatchString(cleanGSTIN) {
			return nil, appErrors.BadRequest("invalid GSTIN format")
		}
		if cleanGSTIN == "" {
			if existing.GSTIN != nil {
				existing.GSTIN = nil
				existing.IsGSTINVerified = false
				existing.ApprovalStatus = model.ApprovalStatusPending
				existing.IsActive = false
			}
		} else if existing.GSTIN == nil || *existing.GSTIN != cleanGSTIN {
			existing.GSTIN = &cleanGSTIN
			existing.IsGSTINVerified = false
			existing.ApprovalStatus = model.ApprovalStatusPending
			existing.IsActive = false
		}
	}

	existing.UpdatedAt = time.Now().UTC()
	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *deliveryService) VerifyGSTIN(ctx context.Context, partnerID string, gstinStr string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	cleanGSTIN := strings.ToUpper(strings.TrimSpace(gstinStr))

	if targetPartner == "" && cleanGSTIN == "" {
		return nil, appErrors.BadRequest("partner_id or gstin is required")
	}

	var existing *model.DeliveryPartnerProfile
	var err error

	if targetPartner != "" {
		partnerUUID, parseErr := uuid.Parse(targetPartner)
		if parseErr != nil {
			return nil, appErrors.BadRequest("invalid partner_id uuid format")
		}
		existing, err = s.repo.GetPartnerProfile(ctx, partnerUUID)
		if err != nil {
			return nil, err
		}
	} else {
		existing, err = s.repo.GetPartnerProfileByGSTIN(ctx, cleanGSTIN)
		if err != nil {
			return nil, err
		}
	}

	if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if len(callerID) > 0 && strings.TrimSpace(callerID[0]) != "" {
		caller := strings.TrimSpace(callerID[0])
		if !strings.EqualFold(caller, existing.PartnerID.String()) && !strings.EqualFold(caller, existing.ID.String()) {
			return nil, appErrors.Forbidden("forbidden: you can only verify your own delivery partner profile")
		}
	}

	if cleanGSTIN == "" {
		if existing.GSTIN != nil && strings.TrimSpace(*existing.GSTIN) != "" {
			cleanGSTIN = strings.ToUpper(strings.TrimSpace(*existing.GSTIN))
		} else {
			return nil, appErrors.BadRequest("GSTIN is required")
		}
	}

	if !gstinRegex.MatchString(cleanGSTIN) {
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: invalid GSTIN format '%s'", cleanGSTIN))
	}

	if s.gstinClient == nil {
		s.gstinClient = gstinClientPkg.NewGSTINClient(config.LoadEnv().GSTIN)
	}
	if !s.gstinClient.IsEnabled() {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		return nil, appErrors.BadRequest("GSTIN verification is disabled")
	}
	resp, gErr := s.gstinClient.VerifyGSTIN(ctx, cleanGSTIN)
	if gErr != nil {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		if errors.Is(gErr, gstinClientPkg.ErrGSTINVerificationDisabled) {
			return nil, appErrors.BadRequest("GSTIN verification is disabled")
		}
		errStr := strings.ToLower(gErr.Error())
		if strings.Contains(errStr, "not found") || strings.Contains(errStr, "no record") {
			return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: GSTIN '%s' is not found in GST database", cleanGSTIN))
		}
		if strings.Contains(errStr, "invalid credential") || strings.Contains(errStr, "401") || strings.Contains(errStr, "403") || strings.Contains(errStr, "unauthorized") || strings.Contains(errStr, "authentication failed") {
			return nil, appErrors.BadRequest("invalid credential: GSTIN API authentication failed (check server GSTIN_API_KEY)")
		}
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: GSTIN '%s' verification failed: %v", cleanGSTIN, gErr))
	}
	if !resp.Success {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		msg := resp.Message
		if msg == "" {
			msg = resp.Error
		}
		if msg == "" {
			msg = "GSTIN verification failed"
		}
		lowerMsg := strings.ToLower(msg)
		if strings.Contains(lowerMsg, "not found") || strings.Contains(lowerMsg, "no record") {
			return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: GSTIN '%s' is not found in GST database", cleanGSTIN))
		}
		if strings.Contains(lowerMsg, "invalid credential") || strings.Contains(lowerMsg, "401") || strings.Contains(lowerMsg, "unauthorized") || strings.Contains(lowerMsg, "authentication failed") {
			return nil, appErrors.BadRequest("invalid credential: GSTIN API authentication failed")
		}
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: GSTIN '%s' verification failed: %s", cleanGSTIN, msg))
	}
	if resp.Data == nil || !strings.EqualFold(resp.Data.Status, "Active") {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		status := "unknown"
		if resp.Data != nil && resp.Data.Status != "" {
			status = resp.Data.Status
		}
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: GSTIN '%s' is not active (status: %s)", cleanGSTIN, status))
	}
	if strings.EqualFold(resp.Data.BlockStatus, "Blocked") {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: GSTIN '%s' is blocked", cleanGSTIN))
	}

	if strings.TrimSpace(existing.CompanyName) == "" {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		return nil, appErrors.BadRequest("invalid credential: company_name is missing in delivery partner table")
	}

	legalName := strings.TrimSpace(resp.Data.LegalName)
	tradeName := strings.TrimSpace(resp.Data.TradeName)
	registeredName := legalName
	if registeredName == "" {
		registeredName = tradeName
	}
	if registeredName == "" {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		return nil, appErrors.BadRequest("invalid credential: GSTIN registered name is unavailable")
	}

	if !matchCompanyName(existing.CompanyName, legalName, tradeName) {
		existing.IsGSTINVerified = false
		_ = s.repo.CreateOrUpdatePartnerProfile(ctx, existing)
		return nil, appErrors.BadRequest(fmt.Sprintf("invalid credential: company_name '%s' in delivery partner table does not match GSTIN registered name '%s'", existing.CompanyName, registeredName))
	}

	existing.GSTIN = &cleanGSTIN
	existing.IsGSTINVerified = true
	if existing.ApprovalStatus != model.ApprovalStatusApproved {
		existing.ApprovalStatus = model.ApprovalStatusPending
	}
	existing.UpdatedAt = time.Now().UTC()

	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func normalizeCompanyName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		} else {
			sb.WriteRune(' ')
		}
	}
	words := strings.Fields(sb.String())
	filtered := make([]string, 0, len(words))
	for _, w := range words {
		switch w {
		case "private", "pvt", "limited", "ltd", "llp", "inc", "corp", "corporation", "co", "company":
			continue
		default:
			filtered = append(filtered, w)
		}
	}
	return strings.Join(filtered, " ")
}

func matchCompanyName(partnerCompany, legalName, tradeName string) bool {
	normPartner := normalizeCompanyName(partnerCompany)
	if normPartner == "" {
		return false
	}

	normLegal := normalizeCompanyName(legalName)
	if normLegal != "" && normPartner == normLegal {
		return true
	}

	normTrade := normalizeCompanyName(tradeName)
	if normTrade != "" && normPartner == normTrade {
		return true
	}

	return false
}

func (s *deliveryService) ActivatePartner(ctx context.Context, partnerID string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return nil, err
	}
	if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if len(callerID) > 0 && strings.TrimSpace(callerID[0]) != "" {
		caller := strings.TrimSpace(callerID[0])
		if !strings.EqualFold(caller, targetPartner) && !strings.EqualFold(caller, existing.PartnerID.String()) && !strings.EqualFold(caller, existing.ID.String()) {
			return nil, appErrors.Forbidden("forbidden: only the owner delivery partner can activate this profile")
		}
	}

	if existing.ApprovalStatus != model.ApprovalStatusApproved || !existing.IsGSTINVerified {
		return nil, appErrors.BadRequest("cannot activate delivery partner: partner must be approved with verified GSTIN")
	}
	existing.IsActive = true
	existing.DeactivatedAt = nil
	existing.DeactivationReason = nil
	existing.UpdatedAt = time.Now().UTC()

	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *deliveryService) DeactivatePartner(ctx context.Context, partnerID string, reason string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}

	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return nil, appErrors.BadRequest("deactivation reason is required")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return nil, err
	}
	if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if len(callerID) > 0 && strings.TrimSpace(callerID[0]) != "" {
		caller := strings.TrimSpace(callerID[0])
		if !strings.EqualFold(caller, targetPartner) && !strings.EqualFold(caller, existing.PartnerID.String()) && !strings.EqualFold(caller, existing.ID.String()) {
			return nil, appErrors.Forbidden("forbidden: only the owner delivery partner can deactivate this profile")
		}
	}

	now := time.Now().UTC()
	existing.IsActive = false
	existing.DeactivatedAt = &now
	existing.DeactivationReason = &cleanReason
	existing.UpdatedAt = now

	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *deliveryService) DeletePartnerProfile(ctx context.Context, partnerID string, reason string, callerID ...string) error {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return appErrors.BadRequest("invalid partner_id uuid format")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return err
	}
	if existing.DeletedAt != nil {
		return appErrors.NotFound("delivery partner profile not found")
	}

	if len(callerID) > 0 && strings.TrimSpace(callerID[0]) != "" {
		caller := strings.TrimSpace(callerID[0])
		if !strings.EqualFold(caller, targetPartner) && !strings.EqualFold(caller, existing.PartnerID.String()) && !strings.EqualFold(caller, existing.ID.String()) {
			return appErrors.Forbidden("forbidden: you can only delete your own delivery partner profile")
		}
	}

	return s.repo.SoftDeletePartnerProfile(ctx, partnerUUID, time.Now().UTC(), strings.TrimSpace(reason))
}

func (s *deliveryService) ApprovePartner(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return nil, err
	}
	if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if existing.GSTIN == nil || strings.TrimSpace(*existing.GSTIN) == "" || !existing.IsGSTINVerified {
		return nil, appErrors.BadRequest("cannot approve delivery partner: GSTIN must be provided and verified")
	}

	if existing.ApprovalStatus != model.ApprovalStatusPending && existing.ApprovalStatus != model.ApprovalStatusAppealed {
		return nil, appErrors.BadRequest("only profiles in PENDING or APPEALED status can be approved")
	}

	existing.ApprovalStatus = model.ApprovalStatusApproved
	existing.IsGSTINVerified = true
	existing.IsActive = true
	existing.RejectionReason = nil
	existing.UpdatedAt = time.Now().UTC()

	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *deliveryService) RejectPartner(ctx context.Context, partnerID string, reason string) (*model.DeliveryPartnerProfile, error) {
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return nil, appErrors.BadRequest("rejection reason is required")
	}

	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return nil, err
	}
	if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if existing.ApprovalStatus != model.ApprovalStatusPending && existing.ApprovalStatus != model.ApprovalStatusAppealed {
		return nil, appErrors.BadRequest("only profiles in PENDING or APPEALED status can be rejected")
	}

	existing.ApprovalStatus = model.ApprovalStatusRejected
	existing.RejectionReason = &cleanReason
	existing.UpdatedAt = time.Now().UTC()

	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *deliveryService) AppealRejection(ctx context.Context, partnerID string, reason string, callerID ...string) (*model.DeliveryPartnerProfile, error) {
	targetPartner := strings.TrimSpace(partnerID)
	if targetPartner == "" {
		return nil, appErrors.BadRequest("partner_id is required")
	}
	partnerUUID, err := uuid.Parse(targetPartner)
	if err != nil {
		return nil, appErrors.BadRequest("invalid partner_id uuid format")
	}

	existing, err := s.repo.GetPartnerProfile(ctx, partnerUUID)
	if err != nil {
		return nil, err
	}
	if existing.DeletedAt != nil {
		return nil, appErrors.NotFound("delivery partner profile not found")
	}

	if len(callerID) > 0 && strings.TrimSpace(callerID[0]) != "" {
		caller := strings.TrimSpace(callerID[0])
		if !strings.EqualFold(caller, targetPartner) && !strings.EqualFold(caller, existing.PartnerID.String()) && !strings.EqualFold(caller, existing.ID.String()) {
			return nil, appErrors.Forbidden("forbidden: you can only appeal your own profile rejection")
		}
	}

	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return nil, appErrors.BadRequest("appeal reason is required")
	}

	if existing.ApprovalStatus != model.ApprovalStatusRejected {
		return nil, appErrors.BadRequest("only rejected profiles can be appealed")
	}

	now := time.Now().UTC()
	existing.ApprovalStatus = model.ApprovalStatusAppealed
	existing.AppealReason = &cleanReason
	existing.AppealedAt = &now
	existing.UpdatedAt = now

	if err := s.repo.CreateOrUpdatePartnerProfile(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *deliveryService) ListAppealedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error) {
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return s.repo.ListAppealedPartners(ctx, limit, offset)
}

func (s *deliveryService) ListApprovedPartners(ctx context.Context, limit, offset int) ([]*model.DeliveryPartnerProfile, int, error) {
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return s.repo.ListApprovedPartners(ctx, limit, offset)
}

func (s *deliveryService) ProcessExpiredDeactivations(ctx context.Context, retentionPeriod time.Duration) (int, error) {
	if retentionPeriod <= 0 {
		retentionPeriod = 30 * 24 * time.Hour
	}
	cutoff := time.Now().UTC().Add(-retentionPeriod)
	return s.repo.SoftDeleteExpiredDeactivatedPartners(ctx, cutoff)
}

// resolveProvisionalWarehouse selects an available origin warehouse for preliminary transit calculation.
// Checks warehouse availability (is_active) and prioritizes proximity (same-city, then same-state).
func resolveProvisionalWarehouse(warehouses []*model.Warehouse, destCity, destState string) *model.Warehouse {
	if len(warehouses) == 0 {
		return nil
	}
	dCity := strings.TrimSpace(strings.ToLower(destCity))
	dState := strings.TrimSpace(strings.ToLower(destState))

	// Filter for active/available warehouses first
	var activeWarehouses []*model.Warehouse
	for _, w := range warehouses {
		if w.IsActive {
			activeWarehouses = append(activeWarehouses, w)
		}
	}
	if len(activeWarehouses) == 0 {
		activeWarehouses = warehouses
	}

	if dCity != "" {
		for _, w := range activeWarehouses {
			if strings.TrimSpace(strings.ToLower(w.City)) == dCity {
				return w
			}
		}
	}
	if dState != "" {
		for _, w := range activeWarehouses {
			if strings.TrimSpace(strings.ToLower(w.State)) == dState {
				return w
			}
		}
	}
	return activeWarehouses[0]
}

// resolveProvisionalOrigin selects origin city and state from warehouses for backward compatibility.
func resolveProvisionalOrigin(warehouses []*model.Warehouse, destCity, destState string) (string, string) {
	w := resolveProvisionalWarehouse(warehouses, destCity, destState)
	if w == nil {
		return "", ""
	}
	return w.City, w.State
}
