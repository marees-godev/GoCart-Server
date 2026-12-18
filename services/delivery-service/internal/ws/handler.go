package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = 30 * time.Second
	sendWait       = 200 * time.Millisecond
	maxMessageSize = 64 * 1024
)

// TrackingService defines the delivery operations used by the WebSocket handler.
type TrackingService interface {
	GetDeliveryByOrderID(ctx context.Context, orderID string) (*model.Delivery, error)
	GetDeliveryByTrackingNumber(ctx context.Context, trackingNumber string) (*model.Delivery, error)
	GetDeliveryByID(ctx context.Context, id string) (*model.Delivery, error)
	ProcessStatusUpdate(ctx context.Context, req *dto.DeliveryStatusUpdateRequest) (*model.Delivery, error)
	CancelDelivery(ctx context.Context, deliveryID, orderID, reason string) (*model.Delivery, error)
}

type partnerProfileLookup interface {
	GetPartnerProfile(ctx context.Context, partnerID string) (*model.DeliveryPartnerProfile, error)
}

// ClientMessage represents an incoming command sent by a WebSocket client.
type ClientMessage struct {
	Action            string               `json:"action"`
	DeliveryID        string               `json:"delivery_id,omitempty"`
	OrderID           string               `json:"order_id,omitempty"`
	TrackingNumber    string               `json:"tracking_number,omitempty"`
	Status            model.DeliveryStatus `json:"status,omitempty"`
	Location          string               `json:"location,omitempty"`
	Notes             string               `json:"notes,omitempty"`
	EstimatedDelivery *time.Time           `json:"estimated_delivery,omitempty"`
	ActualDelivery    *time.Time           `json:"actual_delivery,omitempty"`
	Reason            string               `json:"reason,omitempty"`
}

// Handler upgrades authenticated and authorized HTTP connections to WebSockets for live delivery tracking.
type Handler struct {
	hub            *Hub
	service        TrackingService
	logger         *slog.Logger
	jwtSecret      string
	allowedOrigins []string
	upgrader       websocket.Upgrader
}

// NewHandler constructs a new WebSocket Handler with JWT auth and origin validation.
func NewHandler(hub *Hub, svc TrackingService, logger *slog.Logger, jwtSecret string, allowedOrigins ...string) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Handler{
		hub:            hub,
		service:        svc,
		logger:         logger,
		jwtSecret:      strings.TrimSpace(jwtSecret),
		allowedOrigins: normalizeOrigins(allowedOrigins),
	}
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		CheckOrigin:     h.checkOrigin,
	}
	return h
}

// RegisterRoutes mounts the delivery tracking WebSocket endpoints on the given ServeMux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/ws/deliveries/tracking", h.ServeHTTP)
	mux.HandleFunc("/ws/orders/", h.ServeHTTP)
	mux.HandleFunc("/ws/deliveries/", h.ServeHTTP)
}

// ServeHTTP authenticates the caller, validates the delivery identifier and resource access,
// and upgrades the connection for:
//   - /ws/orders/{orderId}/tracking
//   - /ws/deliveries/{trackingNumber}/tracking
//   - /ws/deliveries/tracking?order_id=...&delivery_id=...&tracking_number=...
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.jwtSecret == "" {
		http.Error(w, "websocket authentication is not configured", http.StatusInternalServerError)
		return
	}

	userCtx, err := h.authenticate(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	filter := extractFilterFromRequest(r)
	if filter.OrderID == "" && filter.DeliveryID == "" && filter.TrackingNumber == "" {
		http.Error(w, "delivery identifier (order_id, delivery_id, or tracking_number) is required", http.StatusBadRequest)
		return
	}

	delivery, statusCode, authErr := h.authorizeDeliveryAccess(r.Context(), userCtx, filter)
	if authErr != nil {
		http.Error(w, authErr.Error(), statusCode)
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Warn("WebSocket upgrade failed", slog.Any("error", err))
		return
	}

	client, sendCh := h.hub.Subscribe(filter)
	defer func() {
		h.hub.Unsubscribe(client)
		_ = conn.Close()
	}()

	if delivery != nil {
		snap := NewTrackingEvent(EventSnapshot, "", delivery, "", "")
		if b, mErr := json.Marshal(snap); mErr == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
			if wErr := conn.WriteMessage(websocket.TextMessage, b); wErr != nil {
				return
			}
		}
	}

	done := make(chan struct{})
	directSend := make(chan []byte, 16)

	go h.writePump(conn, sendCh, directSend, done)
	h.readPump(r.Context(), conn, userCtx, filter, directSend, done)
}

func (h *Handler) authenticate(r *http.Request) (*auth.UserContext, error) {
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	return auth.ValidateToken(token, h.jwtSecret)
}

func (h *Handler) checkOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Non-browser clients (Postman, curl, server-to-server proxy) omit Origin.
		return true
	}
	for _, allowed := range h.allowedOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func (h *Handler) authorizeDeliveryAccess(ctx context.Context, userCtx *auth.UserContext, filter Filter) (*model.Delivery, int, error) {
	if userCtx == nil {
		return nil, http.StatusUnauthorized, errors.New("unauthorized")
	}

	role := strings.ToUpper(strings.TrimSpace(userCtx.Role))
	if h.service == nil {
		if role == auth.RoleAdmin {
			return nil, http.StatusOK, nil
		}
		return nil, http.StatusServiceUnavailable, errors.New("delivery service unavailable")
	}

	d, err := h.lookupDelivery(ctx, filter)
	if err != nil {
		if appErrors.IsNotFound(err) {
			if role == auth.RoleAdmin {
				return nil, http.StatusOK, nil
			}
			return nil, http.StatusNotFound, errors.New("delivery not found")
		}
		return nil, http.StatusInternalServerError, errors.New("failed to verify delivery access")
	}

	if err := h.checkEntitlement(ctx, userCtx, d); err != nil {
		return nil, http.StatusForbidden, err
	}
	return d, http.StatusOK, nil
}

func (h *Handler) checkEntitlement(ctx context.Context, userCtx *auth.UserContext, d *model.Delivery) error {
	role := strings.ToUpper(strings.TrimSpace(userCtx.Role))
	switch role {
	case auth.RoleAdmin:
		return nil
	case auth.RoleDeliveryPartner:
		if h.isPartnerAssigned(ctx, userCtx, d) {
			return nil
		}
		return errors.New("forbidden: delivery is not assigned to this partner")
	default:
		ownerID := strings.TrimSpace(d.ShippingAddress.UserID)
		if ownerID != "" && (strings.EqualFold(ownerID, userCtx.UserID) || (userCtx.CustomerID != "" && strings.EqualFold(ownerID, userCtx.CustomerID))) {
			return nil
		}
		return errors.New("forbidden: not authorized to access this delivery")
	}
}

func (h *Handler) isPartnerAssigned(ctx context.Context, userCtx *auth.UserContext, d *model.Delivery) bool {
	if d == nil {
		return false
	}
	assigned := strings.TrimSpace(d.DeliveryPartner)
	if assigned == "" {
		return false
	}
	partnerID := strings.TrimSpace(userCtx.PartnerID)
	if partnerID == "" {
		partnerID = strings.TrimSpace(userCtx.UserID)
	}
	if partnerID != "" && strings.EqualFold(assigned, partnerID) {
		return true
	}
	if userCtx.UserID != "" && strings.EqualFold(assigned, userCtx.UserID) {
		return true
	}
	if lookup, ok := h.service.(partnerProfileLookup); ok && partnerID != "" {
		if prof, err := lookup.GetPartnerProfile(ctx, partnerID); err == nil && prof != nil {
			if strings.TrimSpace(prof.CompanyName) != "" && strings.EqualFold(assigned, strings.TrimSpace(prof.CompanyName)) {
				return true
			}
		}
	}
	return false
}

func (h *Handler) lookupDelivery(ctx context.Context, f Filter) (*model.Delivery, error) {
	switch {
	case f.OrderID != "":
		return h.service.GetDeliveryByOrderID(ctx, f.OrderID)
	case f.TrackingNumber != "":
		return h.service.GetDeliveryByTrackingNumber(ctx, f.TrackingNumber)
	case f.DeliveryID != "":
		return h.service.GetDeliveryByID(ctx, f.DeliveryID)
	default:
		return nil, appErrors.BadRequest("delivery identifier is required")
	}
}

func (h *Handler) readPump(ctx context.Context, conn *websocket.Conn, userCtx *auth.UserContext, defaultFilter Filter, directSend chan<- []byte, done chan struct{}) {
	defer close(done)

	conn.SetReadLimit(maxMessageSize)
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				h.logger.Debug("WebSocket read closed unexpectedly", slog.Any("error", err))
			}
			return
		}

		var msg ClientMessage
		if uErr := json.Unmarshal(msgBytes, &msg); uErr != nil {
			if !h.sendError(directSend, appErrors.CodeBadRequest, "invalid JSON message") {
				return
			}
			continue
		}

		if !h.handleClientMessage(ctx, userCtx, defaultFilter, msg, directSend) {
			return
		}
	}
}

func (h *Handler) writePump(conn *websocket.Conn, hubSend <-chan []byte, directSend <-chan []byte, done <-chan struct{}) {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case msg, ok := <-hubSend:
			if !ok {
				_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
				_ = conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := writeText(conn, msg); err != nil {
				return
			}
		case msg := <-directSend:
			if err := writeText(conn, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func writeText(conn *websocket.Conn, msg []byte) error {
	_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
	return conn.WriteMessage(websocket.TextMessage, msg)
}

func (h *Handler) handleClientMessage(ctx context.Context, userCtx *auth.UserContext, defaultFilter Filter, msg ClientMessage, directSend chan<- []byte) bool {
	action := strings.ToLower(strings.TrimSpace(msg.Action))
	switch action {
	case "ping":
		b, err := json.Marshal(TrackingEvent{
			EventType: EventPong,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
		if err == nil {
			return h.trySend(directSend, b)
		}
		return true

	case "get_tracking":
		f := Filter{
			OrderID:        firstNonEmpty(msg.OrderID, defaultFilter.OrderID),
			DeliveryID:     firstNonEmpty(msg.DeliveryID, defaultFilter.DeliveryID),
			TrackingNumber: firstNonEmpty(msg.TrackingNumber, defaultFilter.TrackingNumber),
		}
		d, _, authErr := h.authorizeDeliveryAccess(ctx, userCtx, f)
		if authErr != nil {
			return h.sendAppError(directSend, appErrors.Forbidden(authErr.Error()))
		}
		if d == nil {
			return h.sendError(directSend, appErrors.CodeNotFound, "delivery not found")
		}
		if b, err := json.Marshal(NewTrackingEvent(EventSnapshot, "", d, "", "")); err == nil {
			return h.trySend(directSend, b)
		}
		return true

	case "update_status":
		if h.service == nil {
			return h.sendError(directSend, appErrors.CodeInternalError, "delivery service unavailable")
		}
		role := strings.ToUpper(strings.TrimSpace(userCtx.Role))
		if role != auth.RoleDeliveryPartner && role != auth.RoleAdmin {
			return h.sendError(directSend, appErrors.CodeForbidden, "insufficient permissions to mutate delivery status")
		}
		f := Filter{
			DeliveryID:     firstNonEmpty(msg.DeliveryID, defaultFilter.DeliveryID),
			OrderID:        firstNonEmpty(msg.OrderID, defaultFilter.OrderID),
			TrackingNumber: firstNonEmpty(msg.TrackingNumber, defaultFilter.TrackingNumber),
		}
		if _, _, authErr := h.authorizeDeliveryAccess(ctx, userCtx, f); authErr != nil {
			return h.sendError(directSend, appErrors.CodeForbidden, authErr.Error())
		}
		req := &dto.DeliveryStatusUpdateRequest{
			DeliveryID:        f.DeliveryID,
			OrderID:           f.OrderID,
			TrackingNumber:    f.TrackingNumber,
			Status:            msg.Status,
			Location:          msg.Location,
			Notes:             msg.Notes,
			EstimatedDelivery: msg.EstimatedDelivery,
			ActualDelivery:    msg.ActualDelivery,
		}
		if _, err := h.service.ProcessStatusUpdate(ctx, req); err != nil {
			return h.sendAppError(directSend, err)
		}
		return true

	case "cancel":
		if h.service == nil {
			return h.sendError(directSend, appErrors.CodeInternalError, "delivery service unavailable")
		}
		role := strings.ToUpper(strings.TrimSpace(userCtx.Role))
		if role != auth.RoleDeliveryPartner && role != auth.RoleAdmin {
			return h.sendError(directSend, appErrors.CodeForbidden, "insufficient permissions to cancel delivery")
		}
		f := Filter{
			DeliveryID:     firstNonEmpty(msg.DeliveryID, defaultFilter.DeliveryID),
			OrderID:        firstNonEmpty(msg.OrderID, defaultFilter.OrderID),
			TrackingNumber: firstNonEmpty(msg.TrackingNumber, defaultFilter.TrackingNumber),
		}
		if _, _, authErr := h.authorizeDeliveryAccess(ctx, userCtx, f); authErr != nil {
			return h.sendError(directSend, appErrors.CodeForbidden, authErr.Error())
		}
		if _, err := h.service.CancelDelivery(ctx, f.DeliveryID, f.OrderID, msg.Reason); err != nil {
			return h.sendAppError(directSend, err)
		}
		return true

	default:
		return h.sendError(directSend, appErrors.CodeBadRequest, "unsupported action: "+msg.Action)
	}
}

func (h *Handler) sendAppError(directSend chan<- []byte, err error) bool {
	var transErr *model.InvalidStateTransitionError
	if errors.As(err, &transErr) {
		return h.sendError(directSend, appErrors.CodeUnprocessableEntity, transErr.Error())
	}
	if appErr := appErrors.AsAppError(err); appErr != nil {
		return h.sendError(directSend, appErr.Code, appErr.Message)
	}
	return h.sendError(directSend, appErrors.CodeInternalError, err.Error())
}

func (h *Handler) sendError(directSend chan<- []byte, code, message string) bool {
	b, err := json.Marshal(TrackingEvent{
		EventType: EventError,
		Code:      code,
		Error:     message,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err == nil {
		return h.trySend(directSend, b)
	}
	return true
}

func (h *Handler) trySend(ch chan<- []byte, msg []byte) bool {
	timer := time.NewTimer(sendWait)
	defer timer.Stop()
	select {
	case ch <- msg:
		return true
	case <-timer.C:
		h.logger.Warn("WebSocket direct send buffer full; closing connection for client resync")
		return false
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func normalizeOrigins(origins []string) []string {
	var out []string
	for _, o := range origins {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func extractFilterFromRequest(r *http.Request) Filter {
	q := r.URL.Query()
	filter := Filter{
		OrderID:        strings.TrimSpace(q.Get("order_id")),
		DeliveryID:     strings.TrimSpace(q.Get("delivery_id")),
		TrackingNumber: strings.TrimSpace(q.Get("tracking_number")),
	}

	path := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(path, "/")
	// Expected: ws/orders/{orderId}/tracking or ws/deliveries/{trackingNumber}/tracking
	if len(parts) == 4 && parts[0] == "ws" && parts[3] == "tracking" {
		switch parts[1] {
		case "orders":
			if filter.OrderID == "" {
				filter.OrderID = strings.TrimSpace(parts[2])
			}
		case "deliveries":
			if filter.TrackingNumber == "" {
				filter.TrackingNumber = strings.TrimSpace(parts[2])
			}
		}
	}
	return filter
}
