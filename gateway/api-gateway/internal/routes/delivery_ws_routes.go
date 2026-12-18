package routes

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
)

// DeliveryWSProxy proxies authenticated client WebSocket connections to the Delivery Service.
type DeliveryWSProxy struct {
	deliveryWSBaseURL string
	jwtSecret         string
	upgrader          websocket.Upgrader
	dialer            *websocket.Dialer
}

// NewDeliveryWSProxy creates a new WebSocket proxy handler for delivery tracking.
func NewDeliveryWSProxy(deliveryWSBaseURL, jwtSecret string) *DeliveryWSProxy {
	return &DeliveryWSProxy{
		deliveryWSBaseURL: strings.TrimRight(strings.TrimSpace(deliveryWSBaseURL), "/"),
		jwtSecret:         jwtSecret,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				return true
			},
		},
		dialer: &websocket.Dialer{
			HandshakeTimeout: 10 * time.Second,
		},
	}
}

// RegisterDeliveryWSRoutes mounts delivery tracking WebSocket endpoints on the given ServeMux.
func RegisterDeliveryWSRoutes(mux *http.ServeMux, deliveryWSBaseURL, jwtSecret string) *DeliveryWSProxy {
	proxy := NewDeliveryWSProxy(deliveryWSBaseURL, jwtSecret)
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

	if p.deliveryWSBaseURL == "" {
		http.Error(w, "delivery websocket upstream unavailable", http.StatusServiceUnavailable)
		return
	}

	upstreamURL, err := p.buildUpstreamURL(r)
	if err != nil {
		http.Error(w, "invalid upstream websocket URL", http.StatusBadGateway)
		return
	}

	upstreamConn, _, err := p.dialer.DialContext(r.Context(), upstreamURL, nil)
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

func (p *DeliveryWSProxy) buildUpstreamURL(r *http.Request) (string, error) {
	u, err := url.Parse(p.deliveryWSBaseURL)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + r.URL.Path
	u.RawQuery = r.URL.RawQuery
	return u.String(), nil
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
