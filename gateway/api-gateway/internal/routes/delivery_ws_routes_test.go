package routes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/routes"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
)

func TestDeliveryWSProxy_AuthAndRoleEnforcement(t *testing.T) {
	const jwtSecret = "test-ws-secret"

	// Mock upstream delivery-service WebSocket server
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		_ = conn.WriteJSON(map[string]any{
			"event_type": "delivery.snapshot",
			"order_id":   "order-123",
			"status":     "CREATED",
		})

		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(mt, msg)
		}
	}))
	defer upstream.Close()

	upstreamWSURL := "ws" + strings.TrimPrefix(upstream.URL, "http")

	mux := http.NewServeMux()
	routes.RegisterDeliveryWSRoutes(mux, upstreamWSURL, jwtSecret)
	gw := httptest.NewServer(mux)
	defer gw.Close()

	gwWSURL := "ws" + strings.TrimPrefix(gw.URL, "http") + "/ws/orders/order-123/tracking"

	// 1. Unauthenticated connection must be rejected with 401
	_, resp, err := websocket.DefaultDialer.Dial(gwWSURL, nil)
	if err == nil {
		t.Fatal("expected unauthenticated websocket dial to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %v", resp)
	}

	// 2. Customer can connect and receive snapshot, but cannot mutate status
	custToken, err := auth.GenerateToken(auth.UserContext{
		UserID: "cust-1",
		Role:   auth.RoleCustomer,
	}, jwtSecret, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	custConn, _, err := websocket.DefaultDialer.Dial(gwWSURL+"?token="+custToken, nil)
	if err != nil {
		t.Fatalf("customer websocket dial failed: %v", err)
	}
	defer func() { _ = custConn.Close() }()

	_ = custConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, snapBytes, err := custConn.ReadMessage()
	if err != nil {
		t.Fatalf("failed to read snapshot: %v", err)
	}
	var snap map[string]any
	if err := json.Unmarshal(snapBytes, &snap); err != nil {
		t.Fatalf("unmarshal snapshot failed: %v", err)
	}
	if snap["event_type"] != "delivery.snapshot" {
		t.Fatalf("expected delivery.snapshot, got %v", snap["event_type"])
	}

	if err := custConn.WriteJSON(map[string]string{
		"action": "update_status",
		"status": "PICKED_UP",
	}); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	_ = custConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, errBytes, err := custConn.ReadMessage()
	if err != nil {
		t.Fatalf("failed to read forbidden response: %v", err)
	}
	var errMsg map[string]any
	if err := json.Unmarshal(errBytes, &errMsg); err != nil {
		t.Fatalf("unmarshal error failed: %v", err)
	}
	if errMsg["code"] != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN error for customer update_status, got %v", errMsg)
	}

	// 3. Delivery partner can send update_status through the gateway proxy
	partnerToken, err := auth.GenerateToken(auth.UserContext{
		UserID: "partner-1",
		Role:   auth.RoleDeliveryPartner,
	}, jwtSecret, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+partnerToken)
	partnerConn, _, err := websocket.DefaultDialer.Dial(gwWSURL, headers)
	if err != nil {
		t.Fatalf("partner websocket dial failed: %v", err)
	}
	defer func() { _ = partnerConn.Close() }()

	// Drain snapshot
	_ = partnerConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := partnerConn.ReadMessage(); err != nil {
		t.Fatalf("failed to read partner snapshot: %v", err)
	}

	if err := partnerConn.WriteJSON(map[string]string{
		"action": "update_status",
		"status": "PICKED_UP",
	}); err != nil {
		t.Fatalf("partner write failed: %v", err)
	}

	_ = partnerConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, echoBytes, err := partnerConn.ReadMessage()
	if err != nil {
		t.Fatalf("failed to read echoed update: %v", err)
	}
	var echoed map[string]string
	if err := json.Unmarshal(echoBytes, &echoed); err != nil {
		t.Fatalf("unmarshal echo failed: %v", err)
	}
	if echoed["action"] != "update_status" || echoed["status"] != "PICKED_UP" {
		t.Fatalf("unexpected echoed payload: %+v", echoed)
	}
}
