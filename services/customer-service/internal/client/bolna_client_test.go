package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBolnaClient_TriggerOutboundCall_Success(t *testing.T) {
	var gotAuth string
	var gotReq bolnaCallRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/call" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"execution_id":"exec-123","status":"queued"}`))
	}))
	defer srv.Close()

	c := NewBolnaClient(srv.URL, "bn-test-secret", "agent-1", 5*time.Second)
	execID, err := c.TriggerOutboundCall(context.Background(), "+919876543210", map[string]string{"callback_id": "cb-1"})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if execID != "exec-123" {
		t.Fatalf("expected exec-123, got %q", execID)
	}
	if gotAuth != "Bearer bn-test-secret" {
		t.Fatalf("unexpected auth header %q", gotAuth)
	}
	if gotReq.AgentID != "agent-1" || gotReq.RecipientPhoneNumber != "+919876543210" {
		t.Fatalf("unexpected payload %+v", gotReq)
	}
}

func TestBolnaClient_TriggerOutboundCall_MissingConfig(t *testing.T) {
	c := NewBolnaClient("https://api.bolna.ai", "", "", 5*time.Second)
	if _, err := c.TriggerOutboundCall(context.Background(), "+919876543210", nil); err == nil {
		t.Fatal("expected error when credentials are missing")
	}
}

func TestBolnaClient_TriggerOutboundCall_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"unverified number"}`))
	}))
	defer srv.Close()

	c := NewBolnaClient(srv.URL, "bn-test-secret", "agent-1", 5*time.Second)
	if _, err := c.TriggerOutboundCall(context.Background(), "+919876543210", nil); err == nil {
		t.Fatal("expected error on 400 response")
	}
}
