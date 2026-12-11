package graphql

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	categorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/category"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/config"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/resolvers"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	grpcPkg "google.golang.org/grpc"
)

type mockCategoryUploadClient struct {
	categorypb.CategoryServiceClient
	lastCreateReq *categorypb.CreateCategoryRequest
}

func (m *mockCategoryUploadClient) CreateCategory(ctx context.Context, in *categorypb.CreateCategoryRequest, opts ...grpcPkg.CallOption) (*categorypb.CreateCategoryResponse, error) {
	m.lastCreateReq = in
	return &categorypb.CreateCategoryResponse{
		Category: &categorypb.Category{
			Id:       "cat-1",
			Name:     in.Name,
			Icon:     "https://cdn.example.com/categories/icons/phone.png",
			IsActive: true,
		},
	}, nil
}

func TestCreateCategoryMultipartUpload(t *testing.T) {
	catClient := &mockCategoryUploadClient{}
	res := resolvers.NewResolver(&grpc.Clients{
		CategoryClient: catClient,
	})
	es, err := NewSchema(res)
	if err != nil {
		t.Fatalf("NewSchema: %v", err)
	}
	h := NewHandler(es, &config.Config{
		AdminAPIKey: "test-admin-key",
		AdminUserID: "admin-1",
	})

	app := fiber.New()
	h.RegisterRoutes(app)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	ops := `{"query":"mutation($input: CreateCategoryInput!) { createCategory(input: $input) { id name icon } }","variables":{"input":{"name":"Phone","iconUpload":null,"description":"Mobile-phones","isActive":true}}}`
	if err := mw.WriteField("operations", ops); err != nil {
		t.Fatalf("write operations: %v", err)
	}
	if err := mw.WriteField("map", `{"0":["variables.input.iconUpload"]}`); err != nil {
		t.Fatalf("write map: %v", err)
	}

	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", `form-data; name="0"; filename="phone.png"`)
	hdr.Set("Content-Type", "image/png")
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write([]byte("fake-png-bytes")); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/graphql", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(HeaderXAdminKey, "test-admin-key")

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, string(respBytes))
	}
	if parsed["errors"] != nil {
		t.Fatalf("unexpected graphql errors: %v", parsed["errors"])
	}
	if catClient.lastCreateReq == nil {
		t.Fatal("expected CreateCategory gRPC call")
	}
	if !strings.HasPrefix(catClient.lastCreateReq.Icon, "data:image/png;base64,") {
		t.Fatalf("expected gRPC Icon to be data URL, got %q", catClient.lastCreateReq.Icon)
	}
}

func TestCreateCategoryMultipartUpload_ReorderedParts(t *testing.T) {
	catClient := &mockCategoryUploadClient{}
	res := resolvers.NewResolver(&grpc.Clients{
		CategoryClient: catClient,
	})
	es, err := NewSchema(res)
	if err != nil {
		t.Fatalf("NewSchema: %v", err)
	}
	h := NewHandler(es, &config.Config{
		AdminAPIKey: "test-admin-key",
		AdminUserID: "admin-1",
	})

	app := fiber.New()
	h.RegisterRoutes(app)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	// Send file and map BEFORE operations to simulate clients that do not preserve spec order
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", `form-data; name="0"; filename="phone.png"`)
	hdr.Set("Content-Type", "image/png")
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatalf("create part: %v", err)
	}
	if _, err := part.Write([]byte("fake-png-bytes")); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := mw.WriteField("map", `{"0":["variables.input.iconUpload"]}`); err != nil {
		t.Fatalf("write map: %v", err)
	}
	ops := `{"query":"mutation($input: CreateCategoryInput!) { createCategory(input: $input) { id name icon } }","variables":{"input":{"name":"Phone","iconUpload":null,"description":"Mobile-phones","isActive":true}}}`
	if err := mw.WriteField("operations", ops); err != nil {
		t.Fatalf("write operations: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/graphql", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(HeaderXAdminKey, "test-admin-key")

	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, string(respBytes))
	}
	if parsed["errors"] != nil {
		t.Fatalf("unexpected graphql errors: %v", parsed["errors"])
	}
	if catClient.lastCreateReq == nil || !strings.HasPrefix(catClient.lastCreateReq.Icon, "data:image/png;base64,") {
		t.Fatalf("expected gRPC Icon to be PNG data URL, got %+v", catClient.lastCreateReq)
	}
}
