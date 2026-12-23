package tests

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	orderpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/order"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/handler"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/service"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type inMemInvoiceRepo struct {
	mu           sync.RWMutex
	seq          atomic.Int64
	byID         map[string]*model.Invoice
	byOrderID    map[string]*model.Invoice
	byNumber     map[string]*model.Invoice
	outboxEvents []*events.EventEnvelope
	outboxTopics []string
}

func newInMemInvoiceRepo() *inMemInvoiceRepo {
	return &inMemInvoiceRepo{
		byID:      make(map[string]*model.Invoice),
		byOrderID: make(map[string]*model.Invoice),
		byNumber:  make(map[string]*model.Invoice),
	}
}

func (m *inMemInvoiceRepo) NextInvoiceNumber(ctx context.Context) (string, error) {
	n := m.seq.Add(1)
	return fmt.Sprintf("INV-202612-%06d", n), nil
}

func (m *inMemInvoiceRepo) CreateInvoice(ctx context.Context, inv *model.Invoice) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.byOrderID[inv.OrderID]; exists {
		return repository.ErrInvoiceAlreadyExists
	}
	cp := *inv
	cp.Items = append([]model.InvoiceItem(nil), inv.Items...)
	m.byID[inv.ID] = &cp
	m.byOrderID[inv.OrderID] = &cp
	m.byNumber[inv.InvoiceNumber] = &cp
	return nil
}

func (m *inMemInvoiceRepo) GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inv, ok := m.byOrderID[orderID]
	if !ok {
		return nil, repository.ErrInvoiceNotFound
	}
	cp := *inv
	cp.Items = append([]model.InvoiceItem(nil), inv.Items...)
	return &cp, nil
}

func (m *inMemInvoiceRepo) GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inv, ok := m.byID[id]
	if !ok {
		return nil, repository.ErrInvoiceNotFound
	}
	cp := *inv
	cp.Items = append([]model.InvoiceItem(nil), inv.Items...)
	return &cp, nil
}

func (m *inMemInvoiceRepo) GetInvoiceByNumber(ctx context.Context, invoiceNumber string) (*model.Invoice, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inv, ok := m.byNumber[invoiceNumber]
	if !ok {
		return nil, repository.ErrInvoiceNotFound
	}
	cp := *inv
	cp.Items = append([]model.InvoiceItem(nil), inv.Items...)
	return &cp, nil
}

func (m *inMemInvoiceRepo) UpdateInvoicePDFURL(ctx context.Context, invoiceID, pdfURL string) error {
	return m.UpdateInvoicePDFURLWithOutbox(ctx, invoiceID, pdfURL, nil, "")
}

func (m *inMemInvoiceRepo) UpdateInvoicePDFURLWithOutbox(ctx context.Context, invoiceID, pdfURL string, envelope *events.EventEnvelope, topic string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.byID[invoiceID]
	if !ok {
		return repository.ErrInvoiceNotFound
	}
	inv.PDFURL = pdfURL
	if envelope != nil {
		m.outboxEvents = append(m.outboxEvents, envelope)
		m.outboxTopics = append(m.outboxTopics, topic)
	}
	return nil
}

type inMemInvoiceUserClient struct {
	users map[string]*userpb.User
}

func (c *inMemInvoiceUserClient) GetUser(ctx context.Context, userID string) (*userpb.User, error) {
	u, ok := c.users[userID]
	if !ok {
		return nil, status.Error(codes.NotFound, "user not found")
	}
	return u, nil
}

type inMemInvoiceStoreClient struct {
	stores map[string]*storepb.Store
}

func (c *inMemInvoiceStoreClient) GetStore(ctx context.Context, storeID string) (*storepb.Store, error) {
	s, ok := c.stores[storeID]
	if !ok {
		return nil, status.Error(codes.NotFound, "store not found")
	}
	return s, nil
}

type inMemInvoicePaymentClient struct {
	paymentsByOrder map[string]*paymentpb.Payment
}

func (c *inMemInvoicePaymentClient) GetPaymentByOrderID(ctx context.Context, orderID string) (*paymentpb.Payment, error) {
	p, ok := c.paymentsByOrder[orderID]
	if !ok {
		return nil, status.Error(codes.NotFound, "payment not found")
	}
	return p, nil
}

type inMemInvoiceStorage struct {
	mu      sync.Mutex
	uploads map[string][]byte
}

func (s *inMemInvoiceStorage) Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error) {
	return "", nil
}

func (s *inMemInvoiceStorage) UploadBytes(ctx context.Context, objectKey string, data []byte, contentType string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uploads == nil {
		s.uploads = make(map[string][]byte)
	}
	s.uploads[objectKey] = append([]byte(nil), data...)
	return "https://storage.example.com/order-bucket/" + objectKey, nil
}

func (s *inMemInvoiceStorage) Delete(ctx context.Context, key string) error { return nil }
func (s *inMemInvoiceStorage) GetPublicURL(key string) string               { return "" }
func (s *inMemInvoiceStorage) GenerateKey(prefix, filename string) string   { return "" }
func (s *inMemInvoiceStorage) GetPresignedPutURL(ctx context.Context, key string, contentType string, expiry time.Duration) (string, error) {
	return "", nil
}

func (s *inMemInvoiceStorage) uploadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uploads)
}

func setupInvoiceIntegrationServer(t *testing.T) (
	orderpb.OrderServiceClient,
	*inMemOrderRepo,
	*inMemInvoiceRepo,
	*inMemInvoiceUserClient,
	*inMemInvoiceStoreClient,
	*inMemInvoicePaymentClient,
	*inMemInvoiceStorage,
	func(),
) {
	t.Helper()

	orderRepo := newInMemOrderRepo()
	invRepo := newInMemInvoiceRepo()
	userClient := &inMemInvoiceUserClient{users: make(map[string]*userpb.User)}
	storeClient := &inMemInvoiceStoreClient{stores: make(map[string]*storepb.Store)}
	paymentClient := &inMemInvoicePaymentClient{paymentsByOrder: make(map[string]*paymentpb.Payment)}
	storageClient := &inMemInvoiceStorage{}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	orderSvc := service.NewOrderService(orderRepo, nil, nil, nil, nil, 5, log)
	invoiceSvc := service.NewInvoiceService(invRepo, orderRepo, userClient, storeClient, paymentClient, 5, log, storageClient)
	grpcHandler := handler.NewOrderGRPCHandler(orderSvc, log, invoiceSvc)

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	orderpb.RegisterOrderServiceServer(srv, grpcHandler)

	go func() {
		_ = srv.Serve(lis)
	}()

	conn, err := grpc.NewClient(
		"passthrough://bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("failed to dial bufnet: %v", err)
	}

	cleanup := func() {
		_ = conn.Close()
		srv.Stop()
		_ = lis.Close()
	}

	return orderpb.NewOrderServiceClient(conn), orderRepo, invRepo, userClient, storeClient, paymentClient, storageClient, cleanup
}

func TestOrderService_InvoiceIntegration_GRPC(t *testing.T) {
	client, orderRepo, invRepo, userClient, storeClient, paymentClient, storageClient, cleanup := setupInvoiceIntegrationServer(t)
	defer cleanup()

	ctx := context.Background()
	userID := uuid.NewString()
	storeID := uuid.NewString()
	paidOrderID := uuid.NewString()
	unpaidOrderID := uuid.NewString()

	userClient.users[userID] = &userpb.User{
		Id:        userID,
		FirstName: "Alice",
		LastName:  "Buyer",
		Email:     "alice@example.com",
		Phone:     "+91 9876543210",
	}
	storeClient.stores[storeID] = &storepb.Store{
		Id:            storeID,
		Name:          "Super Audio Hub",
		BusinessEmail: "seller@example.com",
		BusinessPhone: "+1 555 123 4567",
		Address:       "123 Test Street",
	}
	paymentClient.paymentsByOrder[paidOrderID] = &paymentpb.Payment{
		Id:                   uuid.NewString(),
		OrderId:              paidOrderID,
		PaymentMethod:        "UPI",
		Status:               "SUCCESS",
		GatewayTransactionId: "pay_test_12345",
		CreatedAt:            time.Now().UTC().Format(time.RFC3339),
		UpdatedAt:            time.Now().UTC().Format(time.RFC3339),
	}

	now := time.Now().UTC()
	paidOrder := &model.Order{
		ID:              paidOrderID,
		OrderNumber:     "ORD-20261223-0001",
		UserID:          userID,
		StoreID:         storeID,
		Status:          model.OrderStatusPaid,
		PaymentStatus:   model.PaymentStatusPaid,
		OrderType:       model.OrderTypeOnline,
		Subtotal:        1000,
		TaxAmount:       50,
		ShippingFee:     40,
		PlatformFee:     10,
		TotalAmount:     1100,
		Currency:        "INR",
		BillingAddress:  "22C SS Colony, Madurai, Tamil Nadu, 625010, India",
		ShippingAddress: "22C SS Colony, Madurai, Tamil Nadu, 625010, India",
		Items: []model.OrderItem{
			{
				ID:          uuid.NewString(),
				OrderID:     paidOrderID,
				ProductID:   uuid.NewString(),
				ProductName: "Wireless Headphones",
				SKU:         "WH-100",
				Quantity:    1,
				UnitPrice:   1000,
				TotalPrice:  1000,
			},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	unpaidOrder := &model.Order{
		ID:            unpaidOrderID,
		OrderNumber:   "ORD-20261223-0002",
		UserID:        userID,
		StoreID:       storeID,
		Status:        model.OrderStatusPendingPayment,
		PaymentStatus: model.PaymentStatusPending,
		OrderType:     model.OrderTypeOnline,
		TotalAmount:   500,
		Currency:      "INR",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	_ = orderRepo.CreateOrdersWithOutbox(ctx, []*model.Order{paidOrder, unpaidOrder}, nil, "")

	// 1. Unpaid order must be rejected with FailedPrecondition
	if _, err := client.GenerateInvoice(ctx, &orderpb.GenerateInvoiceRequest{OrderId: unpaidOrderID}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("expected FailedPrecondition for unpaid order, got: %v", err)
	}

	// 2. GenerateInvoice for paid order succeeds, uploads PDF, appends ?download=..., and emits outbox event
	genResp, err := client.GenerateInvoice(ctx, &orderpb.GenerateInvoiceRequest{OrderId: paidOrderID})
	if err != nil {
		t.Fatalf("GenerateInvoice failed: %v", err)
	}
	inv := genResp.GetInvoice()
	if inv == nil || inv.GetInvoiceNumber() != "INV-202612-000001" {
		t.Fatalf("unexpected generated invoice: %+v", inv)
	}
	expectedSuffix := "?download=INV-202612-000001.pdf"
	if !strings.HasSuffix(inv.GetPdfUrl(), expectedSuffix) {
		t.Fatalf("expected pdf_url to end with %q, got %q", expectedSuffix, inv.GetPdfUrl())
	}
	if storageClient.uploadCount() != 1 {
		t.Fatalf("expected 1 uploaded PDF, got %d", storageClient.uploadCount())
	}
	for _, data := range storageClient.uploads {
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			t.Fatalf("expected valid PDF bytes, got prefix %q", string(data[:min(8, len(data))]))
		}
	}
	if len(invRepo.outboxEvents) != 1 || invRepo.outboxEvents[0].EventType != events.EventTypeInvoiceGenerated || invRepo.outboxTopics[0] != events.TopicInvoiceGenerated {
		t.Fatalf("expected 1 InvoiceGenerated outbox event on %s, got %+v", events.TopicInvoiceGenerated, invRepo.outboxEvents)
	}

	// 3. Duplicate GenerateInvoice must return AlreadyExists
	if _, err := client.GenerateInvoice(ctx, &orderpb.GenerateInvoiceRequest{OrderId: paidOrderID}); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("expected AlreadyExists on duplicate GenerateInvoice, got: %v", err)
	}

	// 4. GetInvoice & GetInvoiceByOrderID over gRPC
	byIDResp, err := client.GetInvoice(ctx, &orderpb.GetInvoiceRequest{Id: inv.GetId()})
	if err != nil || byIDResp.GetInvoice().GetId() != inv.GetId() || len(byIDResp.GetInvoice().GetItems()) != 1 {
		t.Fatalf("GetInvoice failed or mismatched: resp=%+v err=%v", byIDResp, err)
	}
	byOrderResp, err := client.GetInvoiceByOrderID(ctx, &orderpb.GetInvoiceByOrderIDRequest{OrderId: paidOrderID})
	if err != nil || byOrderResp.GetInvoice().GetInvoiceNumber() != inv.GetInvoiceNumber() {
		t.Fatalf("GetInvoiceByOrderID failed or mismatched: resp=%+v err=%v", byOrderResp, err)
	}

	// 5. GenerateInvoicePDF returns cached URL without re-uploading when already present
	pdfResp, err := client.GenerateInvoicePDF(ctx, &orderpb.GenerateInvoicePDFRequest{OrderId: paidOrderID})
	if err != nil || pdfResp.GetInvoice().GetPdfUrl() != inv.GetPdfUrl() {
		t.Fatalf("GenerateInvoicePDF failed: resp=%+v err=%v", pdfResp, err)
	}
	if storageClient.uploadCount() != 1 {
		t.Fatalf("expected cached PDF (still 1 upload), got %d", storageClient.uploadCount())
	}

	// 6. Missing invoice returns NotFound
	if _, err := client.GetInvoice(ctx, &orderpb.GetInvoiceRequest{Id: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound for missing invoice ID, got: %v", err)
	}
	if _, err := client.GetInvoiceByOrderID(ctx, &orderpb.GetInvoiceByOrderIDRequest{OrderId: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound for missing order ID, got: %v", err)
	}
}
