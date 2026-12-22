package resolvers

import (
	"context"
	"testing"

	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	grpcPkg "google.golang.org/grpc"
)

type mockOrderForInvoiceTest struct {
	orderpb.OrderServiceClient
	invoice *orderpb.Invoice
}

func (m *mockOrderForInvoiceTest) GenerateInvoice(ctx context.Context, in *orderpb.GenerateInvoiceRequest, opts ...grpcPkg.CallOption) (*orderpb.InvoiceResponse, error) {
	return &orderpb.InvoiceResponse{Invoice: m.invoice}, nil
}

func (m *mockOrderForInvoiceTest) GenerateInvoicePDF(ctx context.Context, in *orderpb.GenerateInvoicePDFRequest, opts ...grpcPkg.CallOption) (*orderpb.InvoiceResponse, error) {
	return &orderpb.InvoiceResponse{Invoice: m.invoice}, nil
}

func (m *mockOrderForInvoiceTest) GetInvoice(ctx context.Context, in *orderpb.GetInvoiceRequest, opts ...grpcPkg.CallOption) (*orderpb.InvoiceResponse, error) {
	return &orderpb.InvoiceResponse{Invoice: m.invoice}, nil
}

func (m *mockOrderForInvoiceTest) GetInvoiceByOrderID(ctx context.Context, in *orderpb.GetInvoiceByOrderIDRequest, opts ...grpcPkg.CallOption) (*orderpb.InvoiceResponse, error) {
	return &orderpb.InvoiceResponse{Invoice: m.invoice}, nil
}

func newInvoiceTestResolver(inv *orderpb.Invoice) *Resolver {
	return NewResolver(&grpc.Clients{
		OrderClient: &mockOrderForInvoiceTest{invoice: inv},
	}, "1.0.0")
}

func TestInvoiceResolvers_GenerateInvoiceAdminOnly(t *testing.T) {
	inv := &orderpb.Invoice{
		Id:                 "inv-1",
		InvoiceNumber:      "INV-202612-000001",
		OrderId:            "ord-1",
		OrderNumber:        "ORD-1",
		UserId:             "user-1",
		StoreId:            "store-1",
		TotalAmount:        2007,
		Currency:           "INR",
		Status:             "ISSUED",
		IsInvoiceGenerated: true,
	}
	r := newInvoiceTestResolver(inv)
	mut := &mutationResolver{Resolver: r}

	// Non-admin customer must be rejected
	customerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "user-1",
		Role:   auth.RoleCustomer,
	})
	if _, err := mut.GenerateInvoice(customerCtx, "ord-1"); err == nil {
		t.Fatal("expected forbidden error for customer calling GenerateInvoice")
	} else if appErr := appErrors.AsAppError(err); appErr == nil || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected Forbidden error, got %v", err)
	}

	// Admin must succeed
	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "admin-1",
		Role:   auth.RoleAdmin,
	})
	res, err := mut.GenerateInvoice(adminCtx, "ord-1")
	if err != nil {
		t.Fatalf("expected admin GenerateInvoice to succeed, got %v", err)
	}
	if res == nil || res.InvoiceNumber != "INV-202612-000001" {
		t.Errorf("unexpected invoice response: %+v", res)
	}
}

func TestInvoiceResolvers_GetByIDAndOrderID(t *testing.T) {
	inv := &orderpb.Invoice{
		Id:            "inv-1",
		InvoiceNumber: "INV-202612-000001",
		OrderId:       "ord-1",
		UserId:        "owner-1",
		StoreId:       "store-1",
		TotalAmount:   2007,
		Currency:      "INR",
		Status:        "ISSUED",
		Items: []*orderpb.InvoiceItem{
			{Id: "ii-1", ProductName: "sprotsshoes", Quantity: 1, UnitPrice: 2000, TotalPrice: 2000},
		},
	}
	r := newInvoiceTestResolver(inv)
	q := &queryResolver{Resolver: r}

	// Owner can fetch by invoice ID and by order ID
	ownerCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "owner-1",
		Role:   auth.RoleCustomer,
	})
	byID, err := q.Invoice(ownerCtx, "inv-1")
	if err != nil {
		t.Fatalf("Invoice by ID failed for owner: %v", err)
	}
	if byID.ID != "inv-1" || len(byID.Items) != 1 {
		t.Errorf("unexpected Invoice by ID result: %+v", byID)
	}

	byOrder, err := q.InvoiceByOrder(ownerCtx, "ord-1")
	if err != nil {
		t.Fatalf("InvoiceByOrder failed for owner: %v", err)
	}
	if byOrder.OrderID != "ord-1" {
		t.Errorf("unexpected InvoiceByOrder result: %+v", byOrder)
	}

	// Different customer must be rejected
	otherCtx := auth.WithUser(context.Background(), &auth.UserContext{
		UserID: "other-user",
		Role:   auth.RoleCustomer,
	})
	if _, err := q.Invoice(otherCtx, "inv-1"); err == nil {
		t.Error("expected Forbidden when another customer queries Invoice")
	}
	if _, err := q.InvoiceByOrder(otherCtx, "ord-1"); err == nil {
		t.Error("expected Forbidden when another customer queries InvoiceByOrder")
	}

	inv.PdfUrl = "https://example.supabase.co/storage/v1/object/public/invoices/ord-1/INV-202612-000001.pdf"
	dlRes, err := q.DownloadInvoice(ownerCtx, "ord-1")
	if err != nil {
		t.Fatalf("DownloadInvoice failed for owner: %v", err)
	}
	if dlRes.PDFURL != inv.PdfUrl || dlRes.InvoiceNumber != inv.InvoiceNumber {
		t.Errorf("unexpected DownloadInvoice result: %+v", dlRes)
	}
	if _, err := q.DownloadInvoice(otherCtx, "ord-1"); err == nil {
		t.Error("expected Forbidden when another customer calls DownloadInvoice")
	}
}
