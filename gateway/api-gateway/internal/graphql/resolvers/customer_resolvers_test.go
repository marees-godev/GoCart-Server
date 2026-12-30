package resolvers

import (
	"context"
	"testing"

	customerpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/customer"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	"google.golang.org/grpc"
)

type stubCustomerClient struct {
	customerpb.CustomerServiceClient
	lastReq *customerpb.RequestCallbackRequest
	resp    *customerpb.RequestCallbackResponse
	err     error
}

func (s *stubCustomerClient) RequestCallback(_ context.Context, in *customerpb.RequestCallbackRequest, _ ...grpc.CallOption) (*customerpb.RequestCallbackResponse, error) {
	s.lastReq = in
	return s.resp, s.err
}

func TestRequestCallback_RequiresAuth(t *testing.T) {
	stub := &stubCustomerClient{}
	clients := gatewayGRPC.NewClientsWithServices(nil, customerpb.CustomerServiceClient(stub))
	r := &mutationResolver{NewResolver(clients)}

	phone := "+919876543210"
	_, err := r.RequestCallback(context.Background(), &model.CallbackInput{
		PhoneNumber: &phone,
	})
	if err == nil {
		t.Fatal("expected unauthorized error when user is not in context")
	}
}

func TestRequestCallback_ForwardsAuthenticatedUser(t *testing.T) {
	stub := &stubCustomerClient{
		resp: &customerpb.RequestCallbackResponse{
			CallbackId: "cb-123",
			Status:     "INITIATED",
			Message:    "Callback request accepted.",
		},
	}
	clients := gatewayGRPC.NewClientsWithServices(nil, customerpb.CustomerServiceClient(stub))
	r := &mutationResolver{NewResolver(clients)}

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "user-123",
		Role:   "CUSTOMER",
	})
	phone := "+919876543210"
	resp, err := r.RequestCallback(ctx, &model.CallbackInput{
		PhoneNumber: &phone,
	})
	if err != nil {
		t.Fatalf("expected nil err, got %v", err)
	}
	if resp.CallbackID != "cb-123" || resp.Status != model.CallbackStatusInitiated {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if stub.lastReq == nil || stub.lastReq.UserId != "user-123" || stub.lastReq.PhoneNumber != "+919876543210" {
		t.Fatalf("unexpected forwarded request: %+v", stub.lastReq)
	}
}

func TestRequestCallback_AllowsOptionalPhoneNumber(t *testing.T) {
	stub := &stubCustomerClient{
		resp: &customerpb.RequestCallbackResponse{
			CallbackId: "cb-124",
			Status:     "INITIATED",
			Message:    "Callback request accepted.",
		},
	}
	clients := gatewayGRPC.NewClientsWithServices(nil, customerpb.CustomerServiceClient(stub))
	r := &mutationResolver{NewResolver(clients)}

	ctx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "user-123",
		Role:   "CUSTOMER",
	})
	resp, err := r.RequestCallback(ctx, nil)
	if err != nil {
		t.Fatalf("expected nil err, got %v", err)
	}
	if resp.CallbackID != "cb-124" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if stub.lastReq == nil || stub.lastReq.PhoneNumber != "" {
		t.Fatalf("expected empty phone number for profile fallback, got %+v", stub.lastReq)
	}
}
