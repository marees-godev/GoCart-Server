package routes

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockWebhookPaymentClient struct {
	paymentpb.PaymentServiceClient
	called      bool
	lastPayload []byte
	resp        *paymentpb.HandleRazorpayWebhookResponse
	err         error
}

func (m *mockWebhookPaymentClient) HandleRazorpayWebhook(ctx context.Context, in *paymentpb.HandleRazorpayWebhookRequest, opts ...grpc.CallOption) (*paymentpb.HandleRazorpayWebhookResponse, error) {
	m.called = true
	m.lastPayload = in.GetPayload()
	return m.resp, m.err
}

func signWebhookPayload(body, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(body))
	return hex.EncodeToString(h.Sum(nil))
}

func TestRegisterPaymentRoutes_ValidSignatureCallsGRPC(t *testing.T) {
	secret := "test_webhook_secret"
	mockClient := &mockWebhookPaymentClient{
		resp: &paymentpb.HandleRazorpayWebhookResponse{
			Success: true,
			Message: "webhook processed successfully",
		},
	}

	app := fiber.New()
	RegisterPaymentRoutes(app, mockClient, secret)

	rawPayload := `{"id":"evt_1","event":"payment.captured","payload":{"payment":{"entity":{"id":"pay_1"}}}}`
	req := httptest.NewRequest(http.MethodPost, "/webhooks/razorpay", strings.NewReader(rawPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Razorpay-Signature", signWebhookPayload(rawPayload, secret))

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if !mockClient.called {
		t.Fatal("expected HandleRazorpayWebhook gRPC to be called")
	}
	if string(mockClient.lastPayload) != rawPayload {
		t.Fatalf("expected exact raw payload %q, got %q", rawPayload, string(mockClient.lastPayload))
	}
}

func TestRegisterPaymentRoutes_InvalidSignatureAndErrorMapping(t *testing.T) {
	secret := "test_webhook_secret"
	mockClient := &mockWebhookPaymentClient{}

	app := fiber.New()
	RegisterPaymentRoutes(app, mockClient, secret)

	// Invalid signature -> 400, gRPC not called
	reqBadSig := httptest.NewRequest(http.MethodPost, "/webhooks/razorpay", strings.NewReader(`{"id":"evt_1"}`))
	reqBadSig.Header.Set("Content-Type", "application/json")
	reqBadSig.Header.Set("X-Razorpay-Signature", "wrong_sig")
	respBadSig, err := app.Test(reqBadSig)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if respBadSig.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid signature, got %d", respBadSig.StatusCode)
	}
	if mockClient.called {
		t.Fatal("expected gRPC NOT to be called on invalid signature")
	}

	// Valid signature + gRPC NotFound -> 404
	mockClient.err = status.Error(codes.NotFound, "payment record not found for webhook event")
	body := `{"id":"evt_missing","event":"payment.captured"}`
	reqNotFound := httptest.NewRequest(http.MethodPost, "/webhooks/payment", strings.NewReader(body))
	reqNotFound.Header.Set("Content-Type", "application/json")
	reqNotFound.Header.Set("X-Razorpay-Signature", signWebhookPayload(body, secret))
	respNotFound, err := app.Test(reqNotFound)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if respNotFound.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for gRPC NotFound, got %d", respNotFound.StatusCode)
	}

	// Nil payment client -> 503
	appNil := fiber.New()
	RegisterPaymentRoutes(appNil, nil, secret)
	reqNil := httptest.NewRequest(http.MethodPost, "/webhooks/razorpay", strings.NewReader(body))
	reqNil.Header.Set("Content-Type", "application/json")
	reqNil.Header.Set("X-Razorpay-Signature", signWebhookPayload(body, secret))
	respNil, err := appNil.Test(reqNil)
	if err != nil {
		t.Fatalf("appNil.Test failed: %v", err)
	}
	if respNil.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when paymentClient is nil, got %d", respNil.StatusCode)
	}
}
