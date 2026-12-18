package ws

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
)

const (
	EventSnapshot      = "delivery.snapshot"
	EventCreated       = "delivery.created"
	EventStatusChanged = "delivery.status_changed"
	EventCancelled     = "delivery.cancelled"
	EventError         = "delivery.error"
	EventPong          = "pong"
)

// Filter restricts which delivery events a WebSocket client receives.
// Empty fields act as wildcards.
type Filter struct {
	OrderID        string
	DeliveryID     string
	TrackingNumber string
}

// TrackingEvent is the JSON payload pushed to WebSocket subscribers.
type TrackingEvent struct {
	EventType         string                       `json:"event_type"`
	DeliveryID        string                       `json:"delivery_id,omitempty"`
	OrderID           string                       `json:"order_id,omitempty"`
	TrackingNumber    string                       `json:"tracking_number,omitempty"`
	DeliveryPartner   string                       `json:"delivery_partner,omitempty"`
	PreviousStatus    model.DeliveryStatus         `json:"previous_status,omitempty"`
	Status            model.DeliveryStatus         `json:"status,omitempty"`
	Location          string                       `json:"location,omitempty"`
	Notes             string                       `json:"notes,omitempty"`
	EstimatedDelivery *string                      `json:"estimated_delivery,omitempty"`
	ActualDelivery    *string                      `json:"actual_delivery,omitempty"`
	TrackingUpdates   []dto.TrackingUpdateResponse `json:"tracking_updates,omitempty"`
	CreatedAt         string                       `json:"created_at,omitempty"`
	UpdatedAt         string                       `json:"updated_at,omitempty"`
	Timestamp         string                       `json:"timestamp"`
	Code              string                       `json:"code,omitempty"`
	Error             string                       `json:"error,omitempty"`
}

// NewTrackingEvent builds a TrackingEvent from a Delivery domain model.
func NewTrackingEvent(eventType string, prevStatus model.DeliveryStatus, d *model.Delivery, location, notes string) TrackingEvent {
	evt := TrackingEvent{
		EventType:      eventType,
		PreviousStatus: prevStatus,
		Location:       strings.TrimSpace(location),
		Notes:          strings.TrimSpace(notes),
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
	}
	if d == nil {
		return evt
	}
	resp := dto.FromDelivery(d)
	evt.DeliveryID = resp.ID
	evt.OrderID = resp.OrderID
	evt.TrackingNumber = resp.TrackingNumber
	evt.DeliveryPartner = resp.DeliveryPartner
	evt.Status = resp.Status
	evt.EstimatedDelivery = resp.EstimatedDelivery
	evt.ActualDelivery = resp.ActualDelivery
	evt.TrackingUpdates = resp.TrackingUpdates
	evt.CreatedAt = resp.CreatedAt
	evt.UpdatedAt = resp.UpdatedAt
	if evt.Location == "" && evt.Notes == "" && len(resp.TrackingUpdates) > 0 {
		last := resp.TrackingUpdates[len(resp.TrackingUpdates)-1]
		evt.Location = last.Location
		evt.Notes = last.Notes
	}
	return evt
}

// Client represents a connected WebSocket subscriber.
type Client struct {
	filter Filter
	send   chan []byte
}

// Hub manages WebSocket subscriptions and broadcasts delivery tracking updates.
type Hub struct {
	mu      sync.RWMutex
	clients map[*Client]struct{}
}

// NewHub creates a new delivery tracking WebSocket hub.
func NewHub() *Hub {
	return &Hub{
		clients: make(map[*Client]struct{}),
	}
}

// Subscribe registers a new client with the given filter.
func (h *Hub) Subscribe(filter Filter) (*Client, <-chan []byte) {
	c := &Client{
		filter: Filter{
			OrderID:        strings.TrimSpace(filter.OrderID),
			DeliveryID:     strings.TrimSpace(filter.DeliveryID),
			TrackingNumber: strings.TrimSpace(filter.TrackingNumber),
		},
		send: make(chan []byte, 64),
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c, c.send
}

// Unsubscribe removes a client and closes its send channel.
func (h *Hub) Unsubscribe(c *Client) {
	if c == nil {
		return
	}
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
	h.mu.Unlock()
}

// ClientCount returns the number of active WebSocket subscribers.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// Broadcast serializes the event and delivers it to all matching subscribers.
// Slow consumers whose send buffer is full are disconnected so they can reconnect and resync.
func (h *Hub) Broadcast(event TrackingEvent) {
	if event.Timestamp == "" {
		event.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return
	}

	var slowClients []*Client

	h.mu.RLock()
	for c := range h.clients {
		if !matchesFilter(c.filter, event) {
			continue
		}
		select {
		case c.send <- payload:
		default:
			slowClients = append(slowClients, c)
		}
	}
	h.mu.RUnlock()

	if len(slowClients) > 0 {
		h.mu.Lock()
		for _, c := range slowClients {
			if _, ok := h.clients[c]; ok {
				delete(h.clients, c)
				close(c.send)
			}
		}
		h.mu.Unlock()
	}
}

func matchesFilter(f Filter, evt TrackingEvent) bool {
	if f.OrderID != "" && !strings.EqualFold(f.OrderID, evt.OrderID) {
		return false
	}
	if f.DeliveryID != "" && !strings.EqualFold(f.DeliveryID, evt.DeliveryID) {
		return false
	}
	if f.TrackingNumber != "" && !strings.EqualFold(f.TrackingNumber, evt.TrackingNumber) {
		return false
	}
	return true
}
