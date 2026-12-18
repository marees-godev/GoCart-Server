package routes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
)

// WSFilter identifies the delivery stream requested by a client.
type WSFilter struct {
	OrderID        string
	DeliveryID     string
	TrackingNumber string
}

// DeliveryAuthorizer verifies whether an authenticated user may access a delivery stream.
type DeliveryAuthorizer interface {
	Authorize(ctx context.Context, userCtx *auth.UserContext, filter WSFilter) (int, error)
}

type grpcDeliveryAuthorizer struct {
	clients *gatewayGRPC.Clients
}

func (a *grpcDeliveryAuthorizer) Authorize(ctx context.Context, userCtx *auth.UserContext, filter WSFilter) (int, error) {
	if userCtx == nil {
		return http.StatusUnauthorized, errors.New("unauthorized")
	}

	role := strings.ToUpper(strings.TrimSpace(userCtx.Role))
	if role == auth.RoleAdmin {
		return http.StatusOK, nil
	}

	if a.clients == nil || a.clients.DeliveryClient == nil {
		return http.StatusServiceUnavailable, errors.New("delivery service unavailable")
	}

	del, err := a.fetchDelivery(ctx, filter)
	if err != nil {
		// If delivery is not created yet and the user asked by order_id, verify order ownership.
		if filter.OrderID != "" && a.clients.OrderClient != nil && role != auth.RoleDeliveryPartner {
			ordResp, oErr := a.clients.OrderClient.GetOrder(ctx, &orderpb.GetOrderRequest{Id: filter.OrderID})
			if oErr == nil && ordResp != nil && ordResp.Order != nil {
				if strings.EqualFold(strings.TrimSpace(ordResp.Order.UserId), userCtx.UserID) {
					return http.StatusOK, nil
				}
				return http.StatusForbidden, errors.New("forbidden: order belongs to another user")
			}
		}
		return http.StatusNotFound, errors.New("delivery not found")
	}

	if role == auth.RoleDeliveryPartner {
		if a.isPartnerAssigned(ctx, userCtx, del) {
			return http.StatusOK, nil
		}
		return http.StatusForbidden, errors.New("forbidden: delivery is not assigned to this partner")
	}

	// Customer / User / Merchant: verify order ownership.
	if a.isOrderOwner(ctx, userCtx, del) {
		return http.StatusOK, nil
	}
	return http.StatusForbidden, errors.New("forbidden: not authorized to access this delivery")
}

func (a *grpcDeliveryAuthorizer) fetchDelivery(ctx context.Context, filter WSFilter) (*deliverypb.Delivery, error) {
	switch {
	case filter.OrderID != "":
		resp, err := a.clients.DeliveryClient.GetDeliveryByOrder(ctx, &deliverypb.GetDeliveryByOrderRequest{OrderId: filter.OrderID})
		if err != nil || resp == nil || resp.Delivery == nil {
			return nil, errors.New("delivery not found")
		}
		return resp.Delivery, nil
	case filter.TrackingNumber != "":
		resp, err := a.clients.DeliveryClient.GetDeliveryByTracking(ctx, &deliverypb.GetDeliveryByTrackingRequest{TrackingNumber: filter.TrackingNumber})
		if err != nil || resp == nil || resp.Delivery == nil {
			return nil, errors.New("delivery not found")
		}
		return resp.Delivery, nil
	case filter.DeliveryID != "":
		resp, err := a.clients.DeliveryClient.GetDelivery(ctx, &deliverypb.GetDeliveryRequest{Id: filter.DeliveryID})
		if err != nil || resp == nil || resp.Delivery == nil {
			return nil, errors.New("delivery not found")
		}
		return resp.Delivery, nil
	default:
		return nil, errors.New("delivery identifier is required")
	}
}

func (a *grpcDeliveryAuthorizer) isPartnerAssigned(ctx context.Context, userCtx *auth.UserContext, del *deliverypb.Delivery) bool {
	assigned := strings.TrimSpace(del.DeliveryPartner)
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
	if a.clients.DeliveryClient != nil && partnerID != "" {
		if profResp, err := a.clients.DeliveryClient.GetPartnerProfile(ctx, &deliverypb.GetPartnerProfileRequest{PartnerId: partnerID}); err == nil && profResp != nil && profResp.Profile != nil {
			if cn := strings.TrimSpace(profResp.Profile.CompanyName); cn != "" && strings.EqualFold(assigned, cn) {
				return true
			}
		}
	}
	return false
}

func (a *grpcDeliveryAuthorizer) isOrderOwner(ctx context.Context, userCtx *auth.UserContext, del *deliverypb.Delivery) bool {
	if del.ShippingAddress != "" {
		var addr struct {
			UserID string `json:"user_id"`
		}
		if err := json.Unmarshal([]byte(del.ShippingAddress), &addr); err == nil && strings.TrimSpace(addr.UserID) != "" {
			if strings.EqualFold(strings.TrimSpace(addr.UserID), userCtx.UserID) {
				return true
			}
		}
	}
	if a.clients.OrderClient != nil && strings.TrimSpace(del.OrderId) != "" {
		if ordResp, err := a.clients.OrderClient.GetOrder(ctx, &orderpb.GetOrderRequest{Id: del.OrderId}); err == nil && ordResp != nil && ordResp.Order != nil {
			return strings.EqualFold(strings.TrimSpace(ordResp.Order.UserId), userCtx.UserID)
		}
	}
	return false
}

// DeliveryWSProxy proxies authenticated and authorized client WebSocket connections to the Delivery Service.
type DeliveryWSProxy struct {
	deliveryWSBaseURL string
	jwtSecret         string
	authorizer        DeliveryAuthorizer
	allowedOrigins    []string
	upgrader          websocket.Upgrader
	dialer            *websocket.Dialer
}

// NewDeliveryWSProxy creates a new WebSocket proxy handler for delivery tracking.
func NewDeliveryWSProxy(deliveryWSBaseURL, jwtSecret string, authorizer DeliveryAuthorizer, allowedOrigins ...string) *DeliveryWSProxy {
	var cleanOrigins []string
	for _, o := range allowedOrigins {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			cleanOrigins = append(cleanOrigins, trimmed)
		}
	}
	p := &DeliveryWSProxy{
		deliveryWSBaseURL: strings.TrimRight(strings.TrimSpace(deliveryWSBaseURL), "/"),
		jwtSecret:         jwtSecret,
		authorizer:        authorizer,
		allowedOrigins:    cleanOrigins,
		dialer: &websocket.Dialer{
			HandshakeTimeout: 10 * time.Second,
		},
	}
	p.upgrader = websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		CheckOrigin:     p.checkOrigin,
	}
	return p
}

// RegisterDeliveryWSRoutes mounts delivery tracking WebSocket endpoints on the given ServeMux.
func RegisterDeliveryWSRoutes(mux *http.ServeMux, deliveryWSBaseURL, jwtSecret string, grpcClients *gatewayGRPC.Clients, allowedOrigins ...string) *DeliveryWSProxy {
	proxy := NewDeliveryWSProxy(deliveryWSBaseURL, jwtSecret, &grpcDeliveryAuthorizer{clients: grpcClients}, allowedOrigins...)
	mux.HandleFunc("/ws/deliveries/tracking", proxy.ServeHTTP)
	mux.HandleFunc("/ws/orders/", proxy.ServeHTTP)
	mux.HandleFunc("/ws/deliveries/", proxy.ServeHTTP)
	return proxy
}

func (p *DeliveryWSProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	userCtx, err := p.authenticate(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	filter := extractWSFilter(r)
	if filter.OrderID == "" && filter.DeliveryID == "" && filter.TrackingNumber == "" {
		http.Error(w, "delivery identifier (order_id, delivery_id, or tracking_number) is required", http.StatusBadRequest)
		return
	}

	if p.authorizer == nil {
		http.Error(w, "delivery authorizer unavailable", http.StatusServiceUnavailable)
		return
	}
	if statusCode, authErr := p.authorizer.Authorize(r.Context(), userCtx, filter); authErr != nil {
		http.Error(w, authErr.Error(), statusCode)
		return
	}

	if p.deliveryWSBaseURL == "" {
		http.Error(w, "delivery websocket upstream unavailable", http.StatusServiceUnavailable)
		return
	}

	upstreamURL, err := p.buildUpstreamURL(r)
	if err != nil {
		http.Error(w, "invalid upstream websocket URL", http.StatusBadGateway)
		return
	}

	upstreamHeaders := http.Header{}
	if userCtx.RawToken != "" {
		upstreamHeaders.Set("Authorization", "Bearer "+userCtx.RawToken)
	}

	upstreamConn, _, err := p.dialer.DialContext(r.Context(), upstreamURL, upstreamHeaders)
	if err != nil {
		http.Error(w, "failed to connect to delivery tracking stream", http.StatusBadGateway)
		return
	}
	defer func() { _ = upstreamConn.Close() }()

	clientConn, err := p.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = clientConn.Close() }()

	var writeMu sync.Mutex
	writeClient := func(msgType int, data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = clientConn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return clientConn.WriteMessage(msgType, data)
	}

	done := make(chan struct{})
	var once sync.Once
	closeDone := func() {
		once.Do(func() { close(done) })
	}

	// Upstream -> Client
	go func() {
		defer closeDone()
		for {
			msgType, data, rErr := upstreamConn.ReadMessage()
			if rErr != nil {
				return
			}
			if wErr := writeClient(msgType, data); wErr != nil {
				return
			}
		}
	}()

	// Client -> Upstream (enforces role checks on mutating actions)
	for {
		select {
		case <-done:
			return
		default:
		}
		msgType, data, rErr := clientConn.ReadMessage()
		if rErr != nil {
			closeDone()
			return
		}
		if msgType == websocket.TextMessage && !isAllowedClientAction(userCtx.Role, data) {
			errPayload, _ := json.Marshal(map[string]string{
				"event_type": "delivery.error",
				"code":       "FORBIDDEN",
				"error":      "insufficient permissions to mutate delivery status",
				"timestamp":  time.Now().UTC().Format(time.RFC3339),
			})
			_ = writeClient(websocket.TextMessage, errPayload)
			continue
		}
		_ = upstreamConn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if wErr := upstreamConn.WriteMessage(msgType, data); wErr != nil {
			closeDone()
			return
		}
	}
}

func (p *DeliveryWSProxy) authenticate(r *http.Request) (*auth.UserContext, error) {
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	return auth.ValidateToken(token, p.jwtSecret)
}

func (p *DeliveryWSProxy) checkOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	for _, allowed := range p.allowedOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func (p *DeliveryWSProxy) buildUpstreamURL(r *http.Request) (string, error) {
	u, err := url.Parse(p.deliveryWSBaseURL)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + r.URL.Path

	// Strip sensitive credentials such as token from the forwarded query string.
	q := r.URL.Query()
	q.Del("token")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func extractWSFilter(r *http.Request) WSFilter {
	q := r.URL.Query()
	filter := WSFilter{
		OrderID:        strings.TrimSpace(q.Get("order_id")),
		DeliveryID:     strings.TrimSpace(q.Get("delivery_id")),
		TrackingNumber: strings.TrimSpace(q.Get("tracking_number")),
	}
	path := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(path, "/")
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

func isAllowedClientAction(role string, data []byte) bool {
	var envelope struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return true
	}
	action := strings.ToLower(strings.TrimSpace(envelope.Action))
	if action == "update_status" || action == "cancel" {
		upperRole := strings.ToUpper(strings.TrimSpace(role))
		return upperRole == auth.RoleDeliveryPartner || upperRole == auth.RoleAdmin
	}
	return true
}
