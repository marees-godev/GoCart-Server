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
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = 30 * time.Second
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

// Handler upgrades HTTP connections to WebSockets for live delivery tracking.
type Handler struct {
	hub      *Hub
	service  TrackingService
	logger   *slog.Logger
	upgrader websocket.Upgrader
}

// NewHandler constructs a new WebSocket Handler.
func NewHandler(hub *Hub, svc TrackingService, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		hub:     hub,
		service: svc,
		logger:  logger,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				return true
			},
		},
	}
}

// RegisterRoutes mounts the delivery tracking WebSocket endpoints on the given ServeMux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/ws/deliveries/tracking", h.ServeHTTP)
	mux.HandleFunc("/ws/orders/", h.ServeHTTP)
	mux.HandleFunc("/ws/deliveries/", h.ServeHTTP)
}

// ServeHTTP handles WebSocket upgrades for:
//   - /ws/orders/{orderId}/tracking
//   - /ws/deliveries/{trackingNumber}/tracking
//   - /ws/deliveries/tracking?order_id=...&delivery_id=...&tracking_number=...
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	filter := extractFilterFromRequest(r)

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

	// Send initial snapshot if a specific delivery identifier was provided.
	if snap, ok := h.fetchSnapshot(r.Context(), filter); ok {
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
	h.readPump(r.Context(), conn, filter, directSend, done)
}

func (h *Handler) readPump(ctx context.Context, conn *websocket.Conn, defaultFilter Filter, directSend chan<- []byte, done chan struct{}) {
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
			h.sendError(directSend, appErrors.CodeBadRequest, "invalid JSON message")
			continue
		}

		h.handleClientMessage(ctx, defaultFilter, msg, directSend)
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

func (h *Handler) handleClientMessage(ctx context.Context, defaultFilter Filter, msg ClientMessage, directSend chan<- []byte) {
	action := strings.ToLower(strings.TrimSpace(msg.Action))
	switch action {
	case "ping":
		b, err := json.Marshal(TrackingEvent{
			EventType: EventPong,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
		})
		if err == nil {
			trySend(directSend, b)
		}

	case "get_tracking":
		f := Filter{
			OrderID:        firstNonEmpty(msg.OrderID, defaultFilter.OrderID),
			DeliveryID:     firstNonEmpty(msg.DeliveryID, defaultFilter.DeliveryID),
			TrackingNumber: firstNonEmpty(msg.TrackingNumber, defaultFilter.TrackingNumber),
		}
		if snap, ok := h.fetchSnapshot(ctx, f); ok {
			if b, err := json.Marshal(snap); err == nil {
				trySend(directSend, b)
			}
		} else {
			h.sendError(directSend, appErrors.CodeNotFound, "delivery not found")
		}

	case "update_status":
		if h.service == nil {
			h.sendError(directSend, appErrors.CodeInternalError, "delivery service unavailable")
			return
		}
		req := &dto.DeliveryStatusUpdateRequest{
			DeliveryID:        firstNonEmpty(msg.DeliveryID, defaultFilter.DeliveryID),
			OrderID:           firstNonEmpty(msg.OrderID, defaultFilter.OrderID),
			TrackingNumber:    firstNonEmpty(msg.TrackingNumber, defaultFilter.TrackingNumber),
			Status:            msg.Status,
			Location:          msg.Location,
			Notes:             msg.Notes,
			EstimatedDelivery: msg.EstimatedDelivery,
			ActualDelivery:    msg.ActualDelivery,
		}
		if _, err := h.service.ProcessStatusUpdate(ctx, req); err != nil {
			h.sendAppError(directSend, err)
		}

	case "cancel":
		if h.service == nil {
			h.sendError(directSend, appErrors.CodeInternalError, "delivery service unavailable")
			return
		}
		deliveryID := firstNonEmpty(msg.DeliveryID, defaultFilter.DeliveryID)
		orderID := firstNonEmpty(msg.OrderID, defaultFilter.OrderID)
		if _, err := h.service.CancelDelivery(ctx, deliveryID, orderID, msg.Reason); err != nil {
			h.sendAppError(directSend, err)
		}

	default:
		h.sendError(directSend, appErrors.CodeBadRequest, "unsupported action: "+msg.Action)
	}
}

func (h *Handler) fetchSnapshot(ctx context.Context, f Filter) (TrackingEvent, bool) {
	if h.service == nil {
		return TrackingEvent{}, false
	}
	var d *model.Delivery
	var err error
	switch {
	case f.OrderID != "":
		d, err = h.service.GetDeliveryByOrderID(ctx, f.OrderID)
	case f.TrackingNumber != "":
		d, err = h.service.GetDeliveryByTrackingNumber(ctx, f.TrackingNumber)
	case f.DeliveryID != "":
		d, err = h.service.GetDeliveryByID(ctx, f.DeliveryID)
	default:
		return TrackingEvent{}, false
	}
	if err != nil || d == nil {
		return TrackingEvent{}, false
	}
	return NewTrackingEvent(EventSnapshot, "", d, "", ""), true
}

func (h *Handler) sendAppError(directSend chan<- []byte, err error) {
	var transErr *model.InvalidStateTransitionError
	if errors.As(err, &transErr) {
		h.sendError(directSend, appErrors.CodeUnprocessableEntity, transErr.Error())
		return
	}
	if appErr := appErrors.AsAppError(err); appErr != nil {
		h.sendError(directSend, appErr.Code, appErr.Message)
		return
	}
	h.sendError(directSend, appErrors.CodeInternalError, err.Error())
}

func (h *Handler) sendError(directSend chan<- []byte, code, message string) {
	b, err := json.Marshal(TrackingEvent{
		EventType: EventError,
		Code:      code,
		Error:     message,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err == nil {
		trySend(directSend, b)
	}
}

func trySend(ch chan<- []byte, msg []byte) {
	select {
	case ch <- msg:
	default:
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
