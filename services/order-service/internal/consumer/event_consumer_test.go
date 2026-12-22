package consumer_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/consumer"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/service"
)

type mockConsumerRepo struct {
	orders          map[string]*model.Order
	outboxEnvelopes []*events.EventEnvelope
	outboxTopic     string
}

func newMockConsumerRepo() *mockConsumerRepo {
	return &mockConsumerRepo{
		orders:          make(map[string]*model.Order),
		outboxEnvelopes: make([]*events.EventEnvelope, 0),
	}
}

func (m *mockConsumerRepo) CreateOrdersWithOutbox(ctx context.Context, orders []*model.Order, envelopes []*events.EventEnvelope, topic string) error {
	for _, o := range orders {
		m.orders[o.ID] = o
	}
	m.outboxEnvelopes = append(m.outboxEnvelopes, envelopes...)
	m.outboxTopic = topic
	return nil
}

func (m *mockConsumerRepo) GetOrderByID(ctx context.Context, id string) (*model.Order, error) {
	o, ok := m.orders[id]
	if !ok {
		return nil, repository.ErrOrderNotFound
	}
	cp := *o
	return &cp, nil
}

func (m *mockConsumerRepo) GetOrdersByIdempotencyKey(ctx context.Context, idempotencyKey string) ([]*model.Order, error) {
	return nil, nil
}

func (m *mockConsumerRepo) ListOrdersByUserID(ctx context.Context, userID string, limit, offset int) ([]*model.Order, int, error) {
	return nil, 0, nil
}

func (m *mockConsumerRepo) ListOrdersByStoreID(ctx context.Context, storeID, status string, limit, offset int) ([]*model.Order, int, error) {
	return nil, 0, nil
}

func (m *mockConsumerRepo) GetStoreOrderAnalytics(ctx context.Context, storeID string, startDate, endDate *time.Time) (*dto.StoreOrderAnalytics, error) {
	return &dto.StoreOrderAnalytics{StoreID: storeID}, nil
}

func (m *mockConsumerRepo) UpdateOrderStatus(ctx context.Context, id string, status model.OrderStatus, reason ...string) (*model.Order, error) {
	return m.UpdateOrderStatusWithOutbox(ctx, id, status, nil, "", reason...)
}

func (m *mockConsumerRepo) UpdateOrderStatusWithOutbox(ctx context.Context, id string, status model.OrderStatus, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error) {
	o, ok := m.orders[id]
	if !ok {
		return nil, repository.ErrOrderNotFound
	}
	if o.Status == status {
		cp := *o
		return &cp, nil
	}
	o.Status = status
	switch status {
	case model.OrderStatusConfirmed, model.OrderStatusPaid:
		o.PaymentStatus = model.PaymentStatusPaid
	case model.OrderStatusPaymentFailed:
		o.PaymentStatus = model.PaymentStatusFailed
	}
	o.UpdatedAt = time.Now().UTC()

	if envelope != nil {
		m.outboxEnvelopes = append(m.outboxEnvelopes, envelope)
		m.outboxTopic = topic
	}
	cp := *o
	return &cp, nil
}

func (m *mockConsumerRepo) CancelOrder(ctx context.Context, id string, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error) {
	return nil, nil
}

func (m *mockConsumerRepo) GetOrderStatusHistory(ctx context.Context, orderID string) ([]*model.OrderStatusHistory, error) {
	return []*model.OrderStatusHistory{}, nil
}

func (m *mockConsumerRepo) ListExpiredUnpaidOrderIDs(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	ids := make([]string, 0)
	for id, o := range m.orders {
		if o.OrderType != model.OrderTypeCOD &&
			(o.Status == model.OrderStatusPendingPayment || o.Status == model.OrderStatusPaymentFailed) &&
			!o.CreatedAt.After(cutoff) {
			ids = append(ids, id)
			if limit > 0 && len(ids) >= limit {
				break
			}
		}
	}
	return ids, nil
}

func (m *mockConsumerRepo) CreateOrderWithOutbox(ctx context.Context, orderID string, insertOrder func(ctx context.Context, tx pgx.Tx) error, envelope *events.EventEnvelope, topic string) error {
	return nil
}

func setupConsumerTest() (*consumer.OrderEventConsumer, *mockConsumerRepo, service.OrderService) {
	repo := newMockConsumerRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)
	c := consumer.NewOrderEventConsumer(svc)
	return c, repo, svc
}

func TestOrderEventConsumer_PaymentSuccessful_ConfirmsOrder(t *testing.T) {
	c, repo, _ := setupConsumerTest()
	orderID := uuid.New().String()
	repo.orders[orderID] = &model.Order{
		ID:            orderID,
		UserID:        uuid.New().String(),
		Status:        model.OrderStatusCreated,
		PaymentStatus: model.PaymentStatusPending,
		TotalAmount:   150.00,
		Currency:      "USD",
	}

	payload := events.PaymentSuccessfulEvent{
		PaymentID:     uuid.New().String(),
		OrderID:       orderID,
		UserID:        repo.orders[orderID].UserID,
		Amount:        150.00,
		Currency:      "USD",
		PaymentMethod: "CREDIT_CARD",
		PaidAt:        time.Now().UTC(),
	}

	env, err := events.NewEventEnvelopeWithAggregate(events.EventTypePaymentSuccessful, "payment-service", payload.PaymentID, payload)
	if err != nil {
		t.Fatalf("failed to create envelope: %v", err)
	}
	env.CorrelationID = "corr-test-123"

	if err := c.HandleEvent(context.Background(), env); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}

	order := repo.orders[orderID]
	if order.Status != model.OrderStatusPaid {
		t.Errorf("expected order status PAID, got %s", order.Status)
	}
	if order.PaymentStatus != model.PaymentStatusPaid {
		t.Errorf("expected payment status PAID, got %s", order.PaymentStatus)
	}

	// Verify outbox has OrderPaymentConfirmed event requesting merchant confirmation
	if len(repo.outboxEnvelopes) != 1 {
		t.Fatalf("expected 1 outbox envelope, got %d", len(repo.outboxEnvelopes))
	}
	outboxEnv := repo.outboxEnvelopes[0]
	if outboxEnv.EventType != events.EventTypeOrderPaymentConfirmed {
		t.Errorf("expected outbox event type OrderPaymentConfirmed, got %s", outboxEnv.EventType)
	}
	if outboxEnv.CorrelationID != "corr-test-123" {
		t.Errorf("expected correlation ID corr-test-123, got %s", outboxEnv.CorrelationID)
	}
	if repo.outboxTopic != events.TopicOrderPaymentConfirmed {
		t.Errorf("expected topic %s, got %s", events.TopicOrderPaymentConfirmed, repo.outboxTopic)
	}

	// Test Idempotency: duplicate event does not recreate or duplicate state changes
	if err := c.HandleEvent(context.Background(), env); err != nil {
		t.Fatalf("duplicate HandleEvent failed: %v", err)
	}
	if len(repo.outboxEnvelopes) != 1 {
		t.Errorf("expected outbox envelopes to remain 1 after duplicate event, got %d", len(repo.outboxEnvelopes))
	}
}

func TestOrderEventConsumer_PaymentFailed_UpdatesOrderStatus(t *testing.T) {
	c, repo, _ := setupConsumerTest()
	orderID := uuid.New().String()
	repo.orders[orderID] = &model.Order{
		ID:            orderID,
		UserID:        uuid.New().String(),
		Status:        model.OrderStatusCreated,
		PaymentStatus: model.PaymentStatusPending,
		TotalAmount:   200.00,
		Currency:      "USD",
	}

	payload := events.PaymentFailedEvent{
		PaymentID: uuid.New().String(),
		OrderID:   orderID,
		UserID:    repo.orders[orderID].UserID,
		Amount:    200.00,
		Reason:    "insufficient funds",
		FailedAt:  time.Now().UTC(),
	}

	env, err := events.NewEventEnvelopeWithAggregate(events.EventTypePaymentFailed, "payment-service", payload.PaymentID, payload)
	if err != nil {
		t.Fatalf("failed to create envelope: %v", err)
	}
	env.CorrelationID = "corr-fail-456"

	if err := c.HandleEvent(context.Background(), env); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}

	order := repo.orders[orderID]
	if order.Status != model.OrderStatusPaymentFailed {
		t.Errorf("expected order status PAYMENT_FAILED, got %s", order.Status)
	}
	if order.PaymentStatus != model.PaymentStatusFailed {
		t.Errorf("expected payment status FAILED, got %s", order.PaymentStatus)
	}

	// Verify outbox envelope recorded OrderPaymentFailed event
	if len(repo.outboxEnvelopes) != 1 {
		t.Fatalf("expected 1 outbox envelope, got %d", len(repo.outboxEnvelopes))
	}
	outboxEnv := repo.outboxEnvelopes[0]
	if outboxEnv.EventType != events.EventTypeOrderPaymentFailed {
		t.Errorf("expected outbox event_type %s, got %s", events.EventTypeOrderPaymentFailed, outboxEnv.EventType)
	}
	if repo.outboxTopic != events.TopicOrderPaymentFailed {
		t.Errorf("expected outbox topic %s, got %s", events.TopicOrderPaymentFailed, repo.outboxTopic)
	}

	// Test Idempotency: duplicate event does not error and outbox is not duplicated
	if err := c.HandleEvent(context.Background(), env); err != nil {
		t.Fatalf("duplicate PaymentFailed HandleEvent failed: %v", err)
	}
	if order.Status != model.OrderStatusPaymentFailed {
		t.Errorf("expected order status to remain PAYMENT_FAILED, got %s", order.Status)
	}
	if len(repo.outboxEnvelopes) != 1 {
		t.Errorf("expected outbox envelopes to remain 1 after duplicate, got %d", len(repo.outboxEnvelopes))
	}
}

func TestOrderEventConsumer_MalformedPayload_ReturnsError(t *testing.T) {
	c, _, _ := setupConsumerTest()
	env := &events.EventEnvelope{
		EventType: events.EventTypePaymentSuccessful,
		Data:      []byte(`{invalid-json`),
	}

	err := c.HandleEvent(context.Background(), env)
	if err == nil {
		t.Errorf("expected error for malformed payload, got nil")
	}
}

func TestOrderEventConsumer_NilEnvelope_ReturnsError(t *testing.T) {
	c, _, _ := setupConsumerTest()
	err := c.HandleEvent(context.Background(), nil)
	if err == nil {
		t.Errorf("expected error for nil envelope, got nil")
	}
}

func TestOrderEventConsumer_UnknownEvent_IgnoredCleanly(t *testing.T) {
	c, _, _ := setupConsumerTest()
	env := &events.EventEnvelope{
		EventType: "UnknownEvent",
		Data:      []byte(`{}`),
	}

	err := c.HandleEvent(context.Background(), env)
	if err != nil {
		t.Errorf("expected unknown event to be ignored cleanly, got error: %v", err)
	}
}

func TestOrderEventConsumer_DeliveryStatusChanged_Cancelled(t *testing.T) {
	c, repo, _ := setupConsumerTest()
	orderID := uuid.New().String()
	repo.orders[orderID] = &model.Order{
		ID:            orderID,
		UserID:        uuid.New().String(),
		Status:        model.OrderStatusConfirmed,
		PaymentStatus: model.PaymentStatusPaid,
		TotalAmount:   100.00,
	}

	payload := events.DeliveryStatusChangedEvent{
		DeliveryID: uuid.New().String(),
		OrderID:    orderID,
		NewStatus:  "CANCELLED",
	}
	env, err := events.NewEventEnvelopeWithAggregate(events.EventTypeDeliveryStatusChanged, "delivery-service", payload.DeliveryID, payload)
	if err != nil {
		t.Fatalf("failed to create envelope: %v", err)
	}

	if err := c.HandleEvent(context.Background(), env); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}

	if repo.orders[orderID].Status != model.OrderStatusCancelled {
		t.Errorf("expected order status CANCELLED, got %s", repo.orders[orderID].Status)
	}
}

func TestOrderEventConsumer_DeliveryStatusChanged_Progression(t *testing.T) {
	c, repo, _ := setupConsumerTest()
	orderID := uuid.New().String()
	repo.orders[orderID] = &model.Order{
		ID:            orderID,
		UserID:        uuid.New().String(),
		Status:        model.OrderStatusConfirmed,
		PaymentStatus: model.PaymentStatusPaid,
		TotalAmount:   100.00,
	}

	// 1. PICKED_UP -> SHIPPED
	p1 := events.DeliveryStatusChangedEvent{DeliveryID: "del-1", OrderID: orderID, NewStatus: "PICKED_UP"}
	env1, _ := events.NewEventEnvelopeWithAggregate(events.EventTypeDeliveryStatusChanged, "delivery-service", "del-1", p1)
	if err := c.HandleEvent(context.Background(), env1); err != nil {
		t.Fatalf("HandleEvent PICKED_UP failed: %v", err)
	}
	if repo.orders[orderID].Status != model.OrderStatusShipped {
		t.Errorf("expected SHIPPED, got %s", repo.orders[orderID].Status)
	}

	// 2. OUT_FOR_DELIVERY -> OUT_FOR_DELIVERY
	p2 := events.DeliveryStatusChangedEvent{DeliveryID: "del-1", OrderID: orderID, NewStatus: "OUT_FOR_DELIVERY"}
	env2, _ := events.NewEventEnvelopeWithAggregate(events.EventTypeDeliveryStatusChanged, "delivery-service", "del-1", p2)
	if err := c.HandleEvent(context.Background(), env2); err != nil {
		t.Fatalf("HandleEvent OUT_FOR_DELIVERY failed: %v", err)
	}
	if repo.orders[orderID].Status != model.OrderStatusOutForDelivery {
		t.Errorf("expected OUT_FOR_DELIVERY, got %s", repo.orders[orderID].Status)
	}

	// 3. DELIVERED -> DELIVERED
	p3 := events.DeliveryStatusChangedEvent{DeliveryID: "del-1", OrderID: orderID, NewStatus: "DELIVERED"}
	env3, _ := events.NewEventEnvelopeWithAggregate(events.EventTypeDeliveryStatusChanged, "delivery-service", "del-1", p3)
	if err := c.HandleEvent(context.Background(), env3); err != nil {
		t.Fatalf("HandleEvent DELIVERED failed: %v", err)
	}
	if repo.orders[orderID].Status != model.OrderStatusDelivered {
		t.Errorf("expected DELIVERED, got %s", repo.orders[orderID].Status)
	}
}

func TestOrderEventConsumer_PaymentEvents_NonRetryableNotFoundAcknowledged(t *testing.T) {
	c, _, _ := setupConsumerTest()
	ctx := context.Background()

	// 1. PaymentSuccessful for nonexistent order
	paySuccPayload := events.PaymentSuccessfulEvent{
		PaymentID: "pay-nf-1",
		OrderID:   "nonexistent-order-1",
		UserID:    "usr-1",
		Amount:    100.0,
		Currency:  "USD",
	}
	succEnv, err := events.NewEventEnvelopeWithAggregate(events.EventTypePaymentSuccessful, "payment-service", "pay-nf-1", paySuccPayload)
	if err != nil {
		t.Fatalf("failed to create envelope: %v", err)
	}

	if err := c.HandleEvent(ctx, succEnv); err != nil {
		t.Errorf("expected missing order on PaymentSuccessful to be acknowledged without error, got: %v", err)
	}

	// 2. PaymentFailed for nonexistent order
	payFailPayload := events.PaymentFailedEvent{
		PaymentID: "pay-nf-2",
		OrderID:   "nonexistent-order-2",
		UserID:    "usr-2",
		Amount:    100.0,
		Reason:    "insufficient funds",
	}
	failEnv, err := events.NewEventEnvelopeWithAggregate(events.EventTypePaymentFailed, "payment-service", "pay-nf-2", payFailPayload)
	if err != nil {
		t.Fatalf("failed to create envelope: %v", err)
	}

	if err := c.HandleEvent(ctx, failEnv); err != nil {
		t.Errorf("expected missing order on PaymentFailed to be acknowledged without error, got: %v", err)
	}
}

type mockInvoiceService struct {
	generatedOrderIDs []string
	err               error
}

func (m *mockInvoiceService) GenerateInvoice(ctx context.Context, orderID string) (*model.Invoice, error) {
	m.generatedOrderIDs = append(m.generatedOrderIDs, orderID)
	if m.err != nil {
		return nil, m.err
	}
	return &model.Invoice{OrderID: orderID, InvoiceNumber: "INV-202612-000001"}, nil
}

func (m *mockInvoiceService) GenerateInvoicePDF(ctx context.Context, orderID string) (*model.Invoice, error) {
	return m.GenerateInvoice(ctx, orderID)
}

func (m *mockInvoiceService) GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error) {
	return nil, nil
}

func (m *mockInvoiceService) GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error) {
	return nil, nil
}

func TestOrderEventConsumer_OrderPaymentConfirmed_GeneratesInvoice(t *testing.T) {
	ctx := context.Background()
	invSvc := &mockInvoiceService{}
	c := consumer.NewOrderEventConsumer(nil, invSvc)

	payload := events.OrderPaymentConfirmedEvent{
		OrderID:       "ord-paid-123",
		OrderNumber:   "ORD-123",
		UserID:        "usr-1",
		StoreID:       "str-1",
		TotalAmount:   250.0,
		Currency:      "INR",
		PaymentStatus: "PAID",
	}
	env, err := events.NewEventEnvelopeWithAggregate(events.EventTypeOrderPaymentConfirmed, "order-service", payload.OrderID, payload)
	if err != nil {
		t.Fatalf("failed to create envelope: %v", err)
	}

	if err := c.HandleEvent(ctx, env); err != nil {
		t.Fatalf("HandleEvent returned unexpected error: %v", err)
	}
	if len(invSvc.generatedOrderIDs) != 1 || invSvc.generatedOrderIDs[0] != "ord-paid-123" {
		t.Errorf("expected GenerateInvoice to be called for ord-paid-123, got %v", invSvc.generatedOrderIDs)
	}
}
