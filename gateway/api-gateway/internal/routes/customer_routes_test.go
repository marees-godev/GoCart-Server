package routes

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	customerpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/customer"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"google.golang.org/grpc"
)

type stubCustomerWebhookClient struct {
	customerpb.CustomerServiceClient
	lastReq *customerpb.ProcessBolnaWebhookRequest
	resp    *customerpb.ProcessBolnaWebhookResponse
}

func (s *stubCustomerWebhookClient) ProcessBolnaWebhook(_ context.Context, in *customerpb.ProcessBolnaWebhookRequest, _ ...grpc.CallOption) (*customerpb.ProcessBolnaWebhookResponse, error) {
	s.lastReq = in
	return s.resp, nil
}

func TestBolnaWebhook_RejectsInvalidSecretAndQueryToken(t *testing.T) {
	app := fiber.New()
	clients := gatewayGRPC.NewClientsWithServices(nil, customerpb.CustomerServiceClient(&stubCustomerWebhookClient{}))
	RegisterCustomerRoutes(app, clients, "my-secret")

	req := httptest.NewRequest(http.MethodPost, "/webhooks/bolna", bytes.NewBufferString(`{"id":"exec-1","status":"ringing"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-bolna-secret", "wrong")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	reqQuery := httptest.NewRequest(http.MethodPost, "/webhooks/bolna?token=my-secret", bytes.NewBufferString(`{"id":"exec-1","status":"ringing"}`))
	reqQuery.Header.Set("Content-Type", "application/json")

	respQuery, err := app.Test(reqQuery)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if respQuery.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for query token, got %d", respQuery.StatusCode)
	}
}

func TestBolnaWebhook_Returns503OnUnknownCall(t *testing.T) {
	stub := &stubCustomerWebhookClient{
		resp: &customerpb.ProcessBolnaWebhookResponse{
			UnknownCall: true,
		},
	}
	app := fiber.New()
	clients := gatewayGRPC.NewClientsWithServices(nil, customerpb.CustomerServiceClient(stub))
	RegisterCustomerRoutes(app, clients, "my-secret")

	req := httptest.NewRequest(http.MethodPost, "/webhooks/bolna", bytes.NewBufferString(`{"id":"exec-early","status":"initiated"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-bolna-secret", "my-secret")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", resp.StatusCode)
	}
}

func TestBolnaWebhook_ForwardsValidEvent(t *testing.T) {
	stub := &stubCustomerWebhookClient{
		resp: &customerpb.ProcessBolnaWebhookResponse{
			Processed: true,
			Status:    "COMPLETED",
		},
	}
	app := fiber.New()
	clients := gatewayGRPC.NewClientsWithServices(nil, customerpb.CustomerServiceClient(stub))
	RegisterCustomerRoutes(app, clients, "my-secret")

	req := httptest.NewRequest(http.MethodPost, "/webhooks/bolna", bytes.NewBufferString(`{"id":"exec-99","status":"completed","termination_reason":"user_hangup"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-bolna-secret", "my-secret")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if stub.lastReq == nil || stub.lastReq.ExternalCallId != "exec-99" || stub.lastReq.Status != "completed" {
		t.Fatalf("unexpected forwarded request: %+v", stub.lastReq)
	}
}
