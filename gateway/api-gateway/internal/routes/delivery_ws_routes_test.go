package routes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/routes"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
)

type mockDeliveryAuthorizer struct {
	ownerID   string
	partnerID string
}

func (m *mockDeliveryAuthorizer) Authorize(_ context.Context, userCtx *auth.UserContext, filter routes.WSFilter) (int, error) {
	if filter.OrderID == "" && filter.DeliveryID == "" && filter.TrackingNumber == "" {
		return http.StatusBadRequest, errors.New("identifier required")
	}
	role := strings.ToUpper(strings.TrimSpace(userCtx.Role))
	if role == auth.RoleAdmin {
		return http.StatusOK, nil
	}
	if role == auth.RoleDeliveryPartner {
		if userCtx.PartnerID == m.partnerID || userCtx.UserID == m.partnerID {
			return http.StatusOK, nil
		}
		return http.StatusForbidden, errors.New("forbidden: partner not assigned")
	}
	if userCtx.UserID == m.ownerID {
		return http.StatusOK, nil
	}
	return http.StatusForbidden, errors.New("forbidden: not order owner")
}

func TestDeliveryWSProxy_AuthAuthorizationAndTokenStripping(t *testing.T) {
	const jwtSecret = "test-ws-secret"

	var receivedUpstreamQuery string
	var receivedAuthHeader string

	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedUpstreamQuery = r.URL.RawQuery
		receivedAuthHeader = r.Header.Get("Authorization")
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
	proxy := routes.NewDeliveryWSProxy(upstreamWSURL, jwtSecret, &mockDeliveryAuthorizer{
		ownerID:   "cust-1",
		partnerID: "partner-1",
	}, "http://localhost:3000")
	mux.HandleFunc("/ws/deliveries/tracking", proxy.ServeHTTP)
	mux.HandleFunc("/ws/orders/", proxy.ServeHTTP)
	mux.HandleFunc("/ws/deliveries/", proxy.ServeHTTP)

	gw := httptest.NewServer(mux)
	defer gw.Close()

	gwBase := "ws" + strings.TrimPrefix(gw.URL, "http")
	gwWSURL := gwBase + "/ws/orders/order-123/tracking"

	// 1. Unauthenticated connection must be rejected with 401
	_, resp, err := websocket.DefaultDialer.Dial(gwWSURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got err=%v resp=%v", err, resp)
	}

	// 2. Empty identifier (/ws/deliveries/tracking) must be rejected with 400
	custToken, _ := auth.GenerateToken(auth.UserContext{UserID: "cust-1", Role: auth.RoleCustomer}, jwtSecret, time.Hour)
	_, resp, err = websocket.DefaultDialer.Dial(gwBase+"/ws/deliveries/tracking?token="+custToken, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for empty filter, got err=%v resp=%v", err, resp)
	}

	// 3. Unauthorized customer (non-owner) must be rejected with 403
	otherCustToken, _ := auth.GenerateToken(auth.UserContext{UserID: "cust-other", Role: auth.RoleCustomer}, jwtSecret, time.Hour)
	_, resp, err = websocket.DefaultDialer.Dial(gwWSURL+"?token="+otherCustToken, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for non-owner customer, got err=%v resp=%v", err, resp)
	}

	// 4. Untrusted Origin must be rejected with 403
	_, resp, err = websocket.DefaultDialer.Dial(gwWSURL, http.Header{
		"Authorization": []string{"Bearer " + custToken},
		"Origin":        []string{"https://evil.example.com"},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for untrusted origin, got err=%v resp=%v", err, resp)
	}

	// 5. Authorized owner customer can connect, token query param is stripped from upstream URL,
	//    and customer cannot mutate status.
	custConn, _, err := websocket.DefaultDialer.Dial(gwWSURL+"?token="+custToken+"&foo=bar", nil)
	if err != nil {
		t.Fatalf("customer websocket dial failed: %v", err)
	}
	defer func() { _ = custConn.Close() }()

	if strings.Contains(receivedUpstreamQuery, "token=") {
		t.Fatalf("expected token query param to be stripped, got %q", receivedUpstreamQuery)
	}
	if receivedUpstreamQuery != "foo=bar" {
		t.Fatalf("expected non-sensitive query param foo=bar to be preserved, got %q", receivedUpstreamQuery)
	}
	if receivedAuthHeader != "Bearer "+custToken {
		t.Fatalf("expected Authorization header to be forwarded, got %q", receivedAuthHeader)
	}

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

	// 6. Assigned delivery partner can send update_status through the gateway proxy
	partnerToken, _ := auth.GenerateToken(auth.UserContext{
		UserID:    "partner-1",
		PartnerID: "partner-1",
		Role:      auth.RoleDeliveryPartner,
	}, jwtSecret, time.Hour)

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+partnerToken)
	partnerConn, _, err := websocket.DefaultDialer.Dial(gwWSURL, headers)
	if err != nil {
		t.Fatalf("partner websocket dial failed: %v", err)
	}
	defer func() { _ = partnerConn.Close() }()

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
