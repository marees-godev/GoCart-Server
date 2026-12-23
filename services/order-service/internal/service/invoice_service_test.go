package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	storepb "github.com/marees-godev/GoCart-Server/contracts/protobuf/store"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockInvoiceRepo struct {
	seq             atomic.Int64
	byID            map[string]*model.Invoice
	byOrderID       map[string]*model.Invoice
	forceDup        bool
	lastOutboxEvent *events.EventEnvelope
	lastOutboxTopic string
}

func newMockInvoiceRepo() *mockInvoiceRepo {
	return &mockInvoiceRepo{
		byID:      make(map[string]*model.Invoice),
		byOrderID: make(map[string]*model.Invoice),
	}
}

func (m *mockInvoiceRepo) NextInvoiceNumber(ctx context.Context) (string, error) {
	n := m.seq.Add(1)
	return fmt.Sprintf("INV-202612-%06d", n), nil
}

func (m *mockInvoiceRepo) CreateInvoice(ctx context.Context, inv *model.Invoice) error {
	if m.forceDup {
		return repository.ErrInvoiceAlreadyExists
	}
	if _, exists := m.byOrderID[inv.OrderID]; exists {
		return repository.ErrInvoiceAlreadyExists
	}
	copyInv := *inv
	copyInv.Items = append([]model.InvoiceItem(nil), inv.Items...)
	m.byID[inv.ID] = &copyInv
	m.byOrderID[inv.OrderID] = &copyInv
	return nil
}

func (m *mockInvoiceRepo) GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error) {
	inv, ok := m.byOrderID[orderID]
	if !ok {
		return nil, repository.ErrInvoiceNotFound
	}
	copyInv := *inv
	copyInv.Items = append([]model.InvoiceItem(nil), inv.Items...)
	return &copyInv, nil
}

func (m *mockInvoiceRepo) GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error) {
	inv, ok := m.byID[id]
	if !ok {
		return nil, repository.ErrInvoiceNotFound
	}
	copyInv := *inv
	copyInv.Items = append([]model.InvoiceItem(nil), inv.Items...)
	return &copyInv, nil
}

func (m *mockInvoiceRepo) GetInvoiceByNumber(ctx context.Context, invoiceNumber string) (*model.Invoice, error) {
	for _, inv := range m.byID {
		if inv.InvoiceNumber == invoiceNumber {
			copyInv := *inv
			return &copyInv, nil
		}
	}
	return nil, repository.ErrInvoiceNotFound
}

func (m *mockInvoiceRepo) UpdateInvoicePDFURL(ctx context.Context, invoiceID, pdfURL string) error {
	return m.UpdateInvoicePDFURLWithOutbox(ctx, invoiceID, pdfURL, nil, "")
}

func (m *mockInvoiceRepo) UpdateInvoicePDFURLWithOutbox(ctx context.Context, invoiceID, pdfURL string, envelope *events.EventEnvelope, topic string) error {
	inv, ok := m.byID[invoiceID]
	if !ok {
		return repository.ErrInvoiceNotFound
	}
	inv.PDFURL = pdfURL
	m.lastOutboxEvent = envelope
	m.lastOutboxTopic = topic
	return nil
}

type mockStorageUploader struct {
	uploadCalls int
	lastKey     string
	lastData    []byte
	lastType    string
	url         string
	err         error
}

func (m *mockStorageUploader) Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error) {
	return "", nil
}

func (m *mockStorageUploader) UploadBytes(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	m.uploadCalls++
	m.lastKey = key
	m.lastData = data
	m.lastType = contentType
	if m.err != nil {
		return "", m.err
	}
	return m.url, nil
}

func (m *mockStorageUploader) Delete(ctx context.Context, key string) error { return nil }
func (m *mockStorageUploader) GetPublicURL(key string) string               { return "" }
func (m *mockStorageUploader) GenerateKey(prefix, filename string) string   { return "" }
func (m *mockStorageUploader) GetPresignedPutURL(ctx context.Context, key string, contentType string, expiry time.Duration) (string, error) {
	return "", nil
}

type mockInvoiceOrderRepo struct {
	orders map[string]*model.Order
}

func (m *mockInvoiceOrderRepo) CreateOrdersWithOutbox(context.Context, []*model.Order, []*events.EventEnvelope, string) error {
	return nil
}
func (m *mockInvoiceOrderRepo) GetOrderByID(ctx context.Context, id string) (*model.Order, error) {
	o, ok := m.orders[id]
	if !ok {
		return nil, repository.ErrOrderNotFound
	}
	return o, nil
}
func (m *mockInvoiceOrderRepo) GetOrdersByIdempotencyKey(context.Context, string) ([]*model.Order, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) ListOrdersByUserID(context.Context, string, int, int) ([]*model.Order, int, error) {
	return nil, 0, nil
}
func (m *mockInvoiceOrderRepo) ListOrdersByStoreID(context.Context, string, string, int, int) ([]*model.Order, int, error) {
	return nil, 0, nil
}
func (m *mockInvoiceOrderRepo) GetStoreOrderAnalytics(context.Context, string, *time.Time, *time.Time) (*dto.StoreOrderAnalytics, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) UpdateOrderStatus(context.Context, string, model.OrderStatus, ...string) (*model.Order, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) UpdateOrderStatusWithOutbox(context.Context, string, model.OrderStatus, *events.EventEnvelope, string, ...string) (*model.Order, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) CancelOrder(context.Context, string, *events.EventEnvelope, string, ...string) (*model.Order, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) ListExpiredUnpaidOrderIDs(context.Context, time.Time, int) ([]string, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) GetOrderStatusHistory(context.Context, string) ([]*model.OrderStatusHistory, error) {
	return nil, nil
}
func (m *mockInvoiceOrderRepo) CreateOrderWithOutbox(context.Context, string, func(context.Context, pgx.Tx) error, *events.EventEnvelope, string) error {
	return nil
}

type mockUserClient struct {
	user *userpb.User
	err  error
}

func (m *mockUserClient) GetUser(ctx context.Context, userID string) (*userpb.User, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.user, nil
}

type mockStoreClient struct {
	store *storepb.Store
	err   error
}

func (m *mockStoreClient) GetStore(ctx context.Context, storeID string) (*storepb.Store, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.store, nil
}

type mockPaymentClient struct {
	payment *paymentpb.Payment
	err     error
}

func (m *mockPaymentClient) GetPaymentByOrderID(ctx context.Context, orderID string) (*paymentpb.Payment, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.payment, nil
}

func TestGenerateInvoice_SuccessAndHistoricalSnapshot(t *testing.T) {
	invRepo := newMockInvoiceRepo()
	orderID := uuid.NewString()
	userID := uuid.NewString()
	storeID := uuid.NewString()

	orderRepo := &mockInvoiceOrderRepo{
		orders: map[string]*model.Order{
			orderID: {
				ID:              orderID,
				OrderNumber:     "ORD-20261214-515493",
				UserID:          userID,
				StoreID:         storeID,
				Subtotal:        2000,
				TaxAmount:       180,
				DiscountAmount:  100,
				ShippingFee:     50,
				PlatformFee:     7,
				TotalAmount:     2137,
				Currency:        "INR",
				PaymentStatus:   model.PaymentStatusPaid,
				Status:          model.OrderStatusPaid,
				OrderType:       model.OrderTypeOnline,
				ShippingAddress: "22c, ss colony, Bengaluru, Karnataka, 111111",
				BillingAddress:  "22c, ss colony, Bengaluru, Karnataka, 111111",
				Items: []model.OrderItem{
					{
						ID:          uuid.NewString(),
						OrderID:     orderID,
						ProductID:   uuid.NewString(),
						VariantID:   uuid.NewString(),
						StoreID:     storeID,
						SKU:         "SHOE-001",
						ProductName: "sprotsshoes",
						Quantity:    2,
						UnitPrice:   1000,
						Tax:         180,
						Discount:    100,
						TotalPrice:  2080,
					},
				},
			},
		},
	}

	userCli := &mockUserClient{
		user: &userpb.User{
			Id:        userID,
			FirstName: "Arun",
			LastName:  "Kumar",
			Email:     "arun@example.com",
			Phone:     "+919999999999",
		},
	}
	storeCli := &mockStoreClient{
		store: &storepb.Store{
			Id:            storeID,
			Name:          "GoCart Sports",
			BusinessEmail: "seller@gocart.in",
			BusinessPhone: "+918888888888",
			Address:       "MG Road, Bengaluru",
			Gstin:         "29ABCDE1234F1Z5",
		},
	}
	payCli := &mockPaymentClient{
		payment: &paymentpb.Payment{
			Id:                   uuid.NewString(),
			OrderId:              orderID,
			PaymentMethod:        "UPI",
			Status:               "SUCCESS",
			GatewayTransactionId: "rzp_tx_12345",
			CreatedAt:            "2026-12-14T09:50:00Z",
			UpdatedAt:            "2026-12-14T10:05:00Z",
		},
	}

	svc := service.NewInvoiceService(
		invRepo,
		orderRepo,
		userCli,
		storeCli,
		payCli,
		5,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)

	inv, err := svc.GenerateInvoice(context.Background(), orderID)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if inv == nil {
		t.Fatal("expected non-nil invoice")
	}

	if inv.InvoiceNumber != "INV-202612-000001" {
		t.Errorf("expected INV-202612-000001, got %s", inv.InvoiceNumber)
	}
	if inv.OrderID != orderID || inv.OrderNumber != "ORD-20261214-515493" {
		t.Errorf("unexpected order association: %s / %s", inv.OrderID, inv.OrderNumber)
	}
	if inv.CustomerName != "Arun Kumar" || inv.CustomerEmail != "arun@example.com" {
		t.Errorf("unexpected customer snapshot: %s / %s", inv.CustomerName, inv.CustomerEmail)
	}
	if inv.SellerName != "GoCart Sports" || inv.SellerGSTIN != "29ABCDE1234F1Z5" {
		t.Errorf("unexpected seller snapshot: %s / %s", inv.SellerName, inv.SellerGSTIN)
	}
	if inv.PaymentMethod != "UPI" || inv.TransactionReference != "rzp_tx_12345" || inv.PaidAt == nil {
		t.Errorf("unexpected payment snapshot: %+v", inv)
	}
	expectedPaidAt, _ := time.Parse(time.RFC3339, "2026-12-14T10:05:00Z")
	if inv.PaidAt == nil || !inv.PaidAt.Equal(expectedPaidAt) {
		t.Errorf("expected PaidAt %v (UpdatedAt), got %v", expectedPaidAt, inv.PaidAt)
	}
	if inv.Status != model.InvoiceStatusIssued || !inv.IsInvoiceGenerated {
		t.Errorf("expected status ISSUED and IsInvoiceGenerated=true, got %s / %v", inv.Status, inv.IsInvoiceGenerated)
	}
	if inv.Subtotal != 2000 || inv.TaxAmount != 180 || inv.DiscountAmount != 100 || inv.TotalAmount != 2137 {
		t.Errorf("unexpected totals: sub=%v tax=%v disc=%v total=%v", inv.Subtotal, inv.TaxAmount, inv.DiscountAmount, inv.TotalAmount)
	}
	if len(inv.Items) != 1 || inv.Items[0].ProductName != "sprotsshoes" || inv.Items[0].Quantity != 2 {
		t.Fatalf("unexpected invoice items: %+v", inv.Items)
	}

	// Mutate source store/order values and verify persisted invoice remains frozen.
	storeCli.store.Name = "Renamed Store"
	orderRepo.orders[orderID].Items[0].ProductName = "Updated Shoe Name"
	fetched, err := svc.GetInvoiceByOrderID(context.Background(), orderID)
	if err != nil {
		t.Fatalf("GetInvoiceByOrderID failed: %v", err)
	}
	if fetched.SellerName != "GoCart Sports" {
		t.Errorf("expected frozen seller name GoCart Sports, got %s", fetched.SellerName)
	}
	if fetched.Items[0].ProductName != "sprotsshoes" {
		t.Errorf("expected frozen product name sprotsshoes, got %s", fetched.Items[0].ProductName)
	}
}

func TestGenerateInvoice_PreventsDuplicates(t *testing.T) {
	invRepo := newMockInvoiceRepo()
	orderID := uuid.NewString()
	userID := uuid.NewString()
	storeID := uuid.NewString()
	orderRepo := &mockInvoiceOrderRepo{
		orders: map[string]*model.Order{
			orderID: {
				ID:            orderID,
				OrderNumber:   "ORD-2",
				UserID:        userID,
				StoreID:       storeID,
				TotalAmount:   500,
				Currency:      "INR",
				PaymentStatus: model.PaymentStatusPaid,
				Status:        model.OrderStatusDelivered,
			},
		},
	}

	userCli := &mockUserClient{user: &userpb.User{Id: userID, FirstName: "Test", Email: "test@example.com"}}
	storeCli := &mockStoreClient{store: &storepb.Store{Id: storeID, Name: "Test Store"}}
	payCli := &mockPaymentClient{payment: &paymentpb.Payment{Id: uuid.NewString(), OrderId: orderID, PaymentMethod: "UPI", Status: "SUCCESS"}}
	svc := service.NewInvoiceService(invRepo, orderRepo, userCli, storeCli, payCli, 5, nil)

	first, err := svc.GenerateInvoice(context.Background(), orderID)
	if err != nil {
		t.Fatalf("first GenerateInvoice failed: %v", err)
	}
	if first == nil || first.InvoiceNumber == "" {
		t.Fatal("expected valid first invoice")
	}

	second, err := svc.GenerateInvoice(context.Background(), orderID)
	if err == nil {
		t.Fatalf("expected conflict error on duplicate GenerateInvoice, got invoice %+v", second)
	}
	if appErr := appErrors.AsAppError(err); appErr == nil || appErr.Code != appErrors.CodeConflict {
		t.Errorf("expected Conflict error, got %v", err)
	}
	if invRepo.seq.Load() != 1 {
		t.Errorf("expected sequence to be 1, got %d", invRepo.seq.Load())
	}
}

func TestGenerateInvoice_RejectsIneligibleOrders(t *testing.T) {
	invRepo := newMockInvoiceRepo()
	unpaidID := uuid.NewString()
	cancelledID := uuid.NewString()
	orderRepo := &mockInvoiceOrderRepo{
		orders: map[string]*model.Order{
			unpaidID: {
				ID:            unpaidID,
				PaymentStatus: model.PaymentStatusPending,
				Status:        model.OrderStatusPendingPayment,
			},
			cancelledID: {
				ID:            cancelledID,
				PaymentStatus: model.PaymentStatusPaid,
				Status:        model.OrderStatusCancelled,
			},
		},
	}

	svc := service.NewInvoiceService(invRepo, orderRepo, nil, nil, nil, 5, nil)

	if _, err := svc.GenerateInvoice(context.Background(), unpaidID); err == nil {
		t.Error("expected error for unpaid order")
	}
	if _, err := svc.GenerateInvoice(context.Background(), cancelledID); err == nil {
		t.Error("expected error for cancelled order")
	}
	if _, err := svc.GenerateInvoice(context.Background(), "not-a-uuid"); err == nil {
		t.Error("expected error for invalid UUID")
	}
	if invRepo.seq.Load() != 0 {
		t.Errorf("expected sequence to remain 0, got %d", invRepo.seq.Load())
	}
}

func TestGenerateInvoice_FailsWhenCustomerOrSellerUnavailable(t *testing.T) {
	orderID := uuid.NewString()
	userID := uuid.NewString()
	storeID := uuid.NewString()
	orderRepo := &mockInvoiceOrderRepo{
		orders: map[string]*model.Order{
			orderID: {
				ID:            orderID,
				OrderNumber:   "ORD-3",
				UserID:        userID,
				StoreID:       storeID,
				TotalAmount:   500,
				Currency:      "INR",
				PaymentStatus: model.PaymentStatusPaid,
				Status:        model.OrderStatusPaid,
			},
		},
	}

	// 1. User service failure must abort invoice creation
	invRepo1 := newMockInvoiceRepo()
	svc1 := service.NewInvoiceService(
		invRepo1,
		orderRepo,
		&mockUserClient{err: errors.New("user service unavailable")},
		&mockStoreClient{store: &storepb.Store{Id: storeID, Name: "Store"}},
		nil,
		5,
		nil,
	)
	if _, err := svc1.GenerateInvoice(context.Background(), orderID); err == nil {
		t.Fatal("expected error when user service fails")
	}
	if invRepo1.seq.Load() != 0 || len(invRepo1.byOrderID) != 0 {
		t.Errorf("expected no invoice or sequence increment on user service failure")
	}

	// 2. Store service failure must abort invoice creation
	invRepo2 := newMockInvoiceRepo()
	svc2 := service.NewInvoiceService(
		invRepo2,
		orderRepo,
		&mockUserClient{user: &userpb.User{Id: userID, FirstName: "Arun"}},
		&mockStoreClient{err: errors.New("store service unavailable")},
		nil,
		5,
		nil,
	)
	if _, err := svc2.GenerateInvoice(context.Background(), orderID); err == nil {
		t.Fatal("expected error when store service fails")
	}
	if invRepo2.seq.Load() != 0 || len(invRepo2.byOrderID) != 0 {
		t.Errorf("expected no invoice or sequence increment on store service failure")
	}

	// 3. Payment service failure for ONLINE order must abort invoice creation
	invRepo3 := newMockInvoiceRepo()
	svc3 := service.NewInvoiceService(
		invRepo3,
		orderRepo,
		&mockUserClient{user: &userpb.User{Id: userID, FirstName: "Arun"}},
		&mockStoreClient{store: &storepb.Store{Id: storeID, Name: "Store"}},
		&mockPaymentClient{err: errors.New("payment service unavailable")},
		5,
		nil,
	)
	if _, err := svc3.GenerateInvoice(context.Background(), orderID); err == nil {
		t.Fatal("expected error when payment service fails for online order")
	}
	if invRepo3.seq.Load() != 0 || len(invRepo3.byOrderID) != 0 {
		t.Errorf("expected no invoice or sequence increment on payment service failure")
	}

	// 4. COD order with payment NotFound falls back cleanly to COD
	codOrderID := uuid.NewString()
	codTime := time.Date(2026, 12, 21, 7, 30, 0, 0, time.UTC)
	orderRepo.orders[codOrderID] = &model.Order{
		ID:            codOrderID,
		OrderNumber:   "ORD-COD-1",
		UserID:        userID,
		StoreID:       storeID,
		TotalAmount:   500,
		Currency:      "INR",
		OrderType:     model.OrderTypeCOD,
		PaymentStatus: model.PaymentStatusPaid,
		Status:        model.OrderStatusDelivered,
		UpdatedAt:     codTime,
	}
	invRepo4 := newMockInvoiceRepo()
	svc4 := service.NewInvoiceService(
		invRepo4,
		orderRepo,
		&mockUserClient{user: &userpb.User{Id: userID, FirstName: "Arun"}},
		&mockStoreClient{store: &storepb.Store{Id: storeID, Name: "Store"}},
		&mockPaymentClient{err: status.Error(codes.NotFound, "payment not found")},
		5,
		nil,
	)
	codInv, err := svc4.GenerateInvoice(context.Background(), codOrderID)
	if err != nil {
		t.Fatalf("expected COD order to succeed on payment NotFound, got %v", err)
	}
	if codInv.PaymentMethod != "COD" {
		t.Errorf("expected PaymentMethod COD, got %s", codInv.PaymentMethod)
	}
	if codInv.PaidAt == nil || !codInv.PaidAt.Equal(codTime) {
		t.Errorf("expected COD PaidAt %v, got %v", codTime, codInv.PaidAt)
	}
}

func TestGenerateInvoicePDF_UploadAndCaching(t *testing.T) {
	invRepo := newMockInvoiceRepo()
	orderID := uuid.NewString()
	userID := uuid.NewString()
	storeID := uuid.NewString()
	orderRepo := &mockInvoiceOrderRepo{
		orders: map[string]*model.Order{
			orderID: {
				ID:            orderID,
				OrderNumber:   "ORD-PDF-1",
				UserID:        userID,
				StoreID:       storeID,
				Subtotal:      1000,
				TotalAmount:   1000,
				Currency:      "INR",
				PaymentStatus: model.PaymentStatusPaid,
				Status:        model.OrderStatusPaid,
				Items: []model.OrderItem{
					{
						ID:          uuid.NewString(),
						OrderID:     orderID,
						ProductID:   uuid.NewString(),
						StoreID:     storeID,
						SKU:         "SKU-1",
						ProductName: "Running Shoes",
						Quantity:    1,
						UnitPrice:   1000,
						TotalPrice:  1000,
					},
				},
			},
		},
	}

	uploader := &mockStorageUploader{
		url: "https://example.supabase.co/storage/v1/object/public/invoices/invoices/" + orderID + "/INV-202612-000001.pdf",
	}
	svc := service.NewInvoiceService(
		invRepo,
		orderRepo,
		&mockUserClient{user: &userpb.User{Id: userID, FirstName: "Arun", Email: "arun@example.com"}},
		&mockStoreClient{store: &storepb.Store{Id: storeID, Name: "GoCart Store"}},
		&mockPaymentClient{payment: &paymentpb.Payment{Id: uuid.NewString(), OrderId: orderID, PaymentMethod: "UPI", Status: "SUCCESS"}},
		5,
		nil,
		uploader,
	)

	inv, err := svc.GenerateInvoice(context.Background(), orderID)
	if err != nil {
		t.Fatalf("GenerateInvoice failed: %v", err)
	}
	expectedURL := uploader.url + "?download=INV-202612-000001.pdf"
	if inv.PDFURL != expectedURL {
		t.Errorf("expected PDFURL %q, got %q", expectedURL, inv.PDFURL)
	}
	if invRepo.lastOutboxEvent == nil || invRepo.lastOutboxEvent.EventType != events.EventTypeInvoiceGenerated || invRepo.lastOutboxTopic != events.TopicInvoiceGenerated {
		t.Errorf("expected InvoiceGenerated outbox event on %s, got %+v / %s", events.TopicInvoiceGenerated, invRepo.lastOutboxEvent, invRepo.lastOutboxTopic)
	}
	if uploader.uploadCalls != 1 || uploader.lastType != "application/pdf" || !strings.HasPrefix(string(uploader.lastData), "%PDF-") {
		t.Errorf("expected 1 valid PDF upload, got calls=%d type=%s", uploader.uploadCalls, uploader.lastType)
	}

	// Second call to GenerateInvoicePDF must reuse cached PDFURL without re-uploading
	cachedInv, err := svc.GenerateInvoicePDF(context.Background(), orderID)
	if err != nil {
		t.Fatalf("GenerateInvoicePDF failed: %v", err)
	}
	if cachedInv.PDFURL != expectedURL || uploader.uploadCalls != 1 {
		t.Errorf("expected cached PDFURL without extra upload, got calls=%d url=%s", uploader.uploadCalls, cachedInv.PDFURL)
	}
}
