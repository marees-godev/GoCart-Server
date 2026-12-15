package service_test

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	cartpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/cart"
	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	productpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/product"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/repository"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Mock Order Repository
type mockOrderRepo struct {
	mu              sync.RWMutex
	orders          map[string]*model.Order
	history         map[string][]*model.OrderStatusHistory
	outboxEnvelopes []*events.EventEnvelope
	outboxTopic     string
}

func newMockOrderRepo() *mockOrderRepo {
	return &mockOrderRepo{
		orders:          make(map[string]*model.Order),
		history:         make(map[string][]*model.OrderStatusHistory),
		outboxEnvelopes: make([]*events.EventEnvelope, 0),
	}
}

func (m *mockOrderRepo) CreateOrdersWithOutbox(
	ctx context.Context,
	orders []*model.Order,
	envelopes []*events.EventEnvelope,
	topic string,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range orders {
		cp := *o
		cp.Items = make([]model.OrderItem, len(o.Items))
		copy(cp.Items, o.Items)
		m.orders[o.ID] = &cp

		m.history[o.ID] = append(m.history[o.ID], &model.OrderStatusHistory{
			ID:        uuid.New().String(),
			OrderID:   o.ID,
			ToStatus:  o.Status,
			Reason:    "Order created",
			ChangedBy: o.UserID,
			CreatedAt: o.CreatedAt,
		})
	}
	m.outboxEnvelopes = append(m.outboxEnvelopes, envelopes...)
	m.outboxTopic = topic
	return nil
}

func (m *mockOrderRepo) GetOrderByID(ctx context.Context, id string) (*model.Order, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	o, ok := m.orders[id]
	if !ok {
		return nil, repository.ErrOrderNotFound
	}
	cp := *o
	cp.Items = make([]model.OrderItem, len(o.Items))
	copy(cp.Items, o.Items)
	return &cp, nil
}

func (m *mockOrderRepo) GetOrdersByIdempotencyKey(ctx context.Context, idempotencyKey string) ([]*model.Order, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var matchingPrimary *model.Order
	for _, o := range m.orders {
		if o.IdempotencyKey != nil && *o.IdempotencyKey == idempotencyKey {
			matchingPrimary = o
			break
		}
	}
	if matchingPrimary == nil {
		return nil, repository.ErrOrderNotFound
	}

	res := make([]*model.Order, 0)
	if matchingPrimary.ParentOrderID != nil && *matchingPrimary.ParentOrderID != "" {
		for _, o := range m.orders {
			if o.ParentOrderID != nil && *o.ParentOrderID == *matchingPrimary.ParentOrderID {
				cp := *o
				cp.Items = make([]model.OrderItem, len(o.Items))
				copy(cp.Items, o.Items)
				res = append(res, &cp)
			}
		}
		if len(res) > 0 {
			return res, nil
		}
	}

	cp := *matchingPrimary
	cp.Items = make([]model.OrderItem, len(matchingPrimary.Items))
	copy(cp.Items, matchingPrimary.Items)
	return []*model.Order{&cp}, nil
}

func (m *mockOrderRepo) ListOrdersByUserID(ctx context.Context, userID string, limit, offset int) ([]*model.Order, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]*model.Order, 0)
	for _, o := range m.orders {
		if o.UserID == userID {
			cp := *o
			cp.Items = make([]model.OrderItem, len(o.Items))
			copy(cp.Items, o.Items)
			res = append(res, &cp)
		}
	}
	total := len(res)
	if offset > total {
		return []*model.Order{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return res[offset:end], total, nil
}

func (m *mockOrderRepo) ListOrdersByStoreID(ctx context.Context, storeID, status string, limit, offset int) ([]*model.Order, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	res := make([]*model.Order, 0)
	for _, o := range m.orders {
		matchesStore := o.StoreID == storeID
		if !matchesStore {
			for _, it := range o.Items {
				if it.StoreID == storeID {
					matchesStore = true
					break
				}
			}
		}
		if matchesStore && (status == "" || string(o.Status) == status) {
			cp := *o
			cp.Items = make([]model.OrderItem, len(o.Items))
			copy(cp.Items, o.Items)
			res = append(res, &cp)
		}
	}
	sort.Slice(res, func(i, j int) bool {
		if !res[i].CreatedAt.Equal(res[j].CreatedAt) {
			return res[i].CreatedAt.After(res[j].CreatedAt)
		}
		return res[i].ID < res[j].ID
	})
	total := len(res)
	if offset >= total {
		return []*model.Order{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return res[offset:end], total, nil
}

func (m *mockOrderRepo) GetStoreOrderAnalytics(ctx context.Context, storeID string, startDate, endDate *time.Time) (*dto.StoreOrderAnalytics, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	analytics := &dto.StoreOrderAnalytics{
		StoreID:        storeID,
		OrdersByStatus: make([]dto.OrderStatusCount, 0),
		TopProducts:    make([]dto.TopSellingProduct, 0),
		SalesTrends:    make([]dto.SalesTrendPoint, 0),
	}
	statusCounts := make(map[string]int)
	trendMap := make(map[string]*dto.SalesTrendPoint)
	paidCount := 0

	for _, o := range m.orders {
		if o.StoreID != storeID {
			continue
		}
		if startDate != nil && o.CreatedAt.Before(*startDate) {
			continue
		}
		if endDate != nil && o.CreatedAt.After(*endDate) {
			continue
		}
		analytics.TotalOrders++
		statusCounts[string(o.Status)]++
		switch o.Status {
		case model.OrderStatusDelivered:
			analytics.CompletedOrders++
		case model.OrderStatusCancelled:
			analytics.CancelledOrders++
		default:
			analytics.PendingOrders++
		}

		day := o.CreatedAt.UTC().Format("2006-01-02")
		pt, ok := trendMap[day]
		if !ok {
			pt = &dto.SalesTrendPoint{Date: day}
			trendMap[day] = pt
		}
		pt.Orders++
		if o.PaymentStatus == model.PaymentStatusPaid || o.Status == model.OrderStatusDelivered || o.Status == model.OrderStatusPaid {
			analytics.TotalRevenue += o.TotalAmount
			pt.Revenue += o.TotalAmount
			paidCount++
		}
	}
	if paidCount > 0 {
		analytics.AverageOrderValue = analytics.TotalRevenue / float64(paidCount)
	}
	for st, cnt := range statusCounts {
		analytics.OrdersByStatus = append(analytics.OrdersByStatus, dto.OrderStatusCount{Status: st, Count: cnt})
	}
	for _, pt := range trendMap {
		analytics.SalesTrends = append(analytics.SalesTrends, *pt)
	}
	return analytics, nil
}

func (m *mockOrderRepo) UpdateOrderStatus(ctx context.Context, id string, orderStatus model.OrderStatus, reason ...string) (*model.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return nil, repository.ErrOrderNotFound
	}
	prev := o.Status
	o.Status = orderStatus
	switch orderStatus {
	case model.OrderStatusConfirmed, model.OrderStatusPaid:
		o.PaymentStatus = model.PaymentStatusPaid
	case model.OrderStatusPaymentFailed:
		o.PaymentStatus = model.PaymentStatusFailed
	case model.OrderStatusRefunded:
		o.PaymentStatus = model.PaymentStatusRefunded
	case model.OrderStatusPendingPayment:
		o.PaymentStatus = model.PaymentStatusPending
	}
	o.UpdatedAt = time.Now().UTC()

	rText := ""
	if len(reason) > 0 {
		rText = reason[0]
	}

	m.history[id] = append(m.history[id], &model.OrderStatusHistory{
		ID:         uuid.New().String(),
		OrderID:    id,
		FromStatus: &prev,
		ToStatus:   orderStatus,
		Reason:     rText,
		CreatedAt:  o.UpdatedAt,
	})

	cp := *o
	cp.Items = make([]model.OrderItem, len(o.Items))
	copy(cp.Items, o.Items)
	return &cp, nil
}

func (m *mockOrderRepo) UpdateOrderStatusWithOutbox(ctx context.Context, id string, orderStatus model.OrderStatus, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error) {
	if envelope != nil {
		m.mu.Lock()
		m.outboxEnvelopes = append(m.outboxEnvelopes, envelope)
		m.outboxTopic = topic
		m.mu.Unlock()
	}
	return m.UpdateOrderStatus(ctx, id, orderStatus, reason...)
}

func (m *mockOrderRepo) CancelOrder(ctx context.Context, id string, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.orders[id]
	if !ok {
		return nil, repository.ErrOrderNotFound
	}
	prev := o.Status
	o.Status = model.OrderStatusCancelled
	o.UpdatedAt = time.Now().UTC()
	if envelope != nil {
		m.outboxEnvelopes = append(m.outboxEnvelopes, envelope)
		m.outboxTopic = topic
	}

	rText := ""
	if len(reason) > 0 {
		rText = reason[0]
	}

	m.history[id] = append(m.history[id], &model.OrderStatusHistory{
		ID:         uuid.New().String(),
		OrderID:    id,
		FromStatus: &prev,
		ToStatus:   model.OrderStatusCancelled,
		Reason:     rText,
		CreatedAt:  o.UpdatedAt,
	})

	cp := *o
	cp.Items = make([]model.OrderItem, len(o.Items))
	copy(cp.Items, o.Items)
	return &cp, nil
}

func (m *mockOrderRepo) GetOrderStatusHistory(ctx context.Context, orderID string) ([]*model.OrderStatusHistory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list, ok := m.history[orderID]
	if !ok {
		return []*model.OrderStatusHistory{}, nil
	}
	cp := make([]*model.OrderStatusHistory, len(list))
	copy(cp, list)
	return cp, nil
}

func (m *mockOrderRepo) ListExpiredUnpaidOrderIDs(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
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

func (m *mockOrderRepo) CreateOrderWithOutbox(
	ctx context.Context,
	orderID string,
	insertOrder func(ctx context.Context, tx pgx.Tx) error,
	envelope *events.EventEnvelope,
	topic string,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outboxEnvelopes = append(m.outboxEnvelopes, envelope)
	m.outboxTopic = topic
	return nil
}

// Mock Cart Client
type mockCartClient struct {
	mu         sync.RWMutex
	carts      map[string]*cartpb.Cart
	clearCalls []string
	err        error
}

func (m *mockCartClient) GetCart(ctx context.Context, userID string) (*cartpb.Cart, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	c, ok := m.carts[userID]
	if !ok {
		return nil, status.Error(codes.NotFound, "cart not found")
	}
	return c, nil
}

func (m *mockCartClient) ClearCart(ctx context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearCalls = append(m.clearCalls, userID)
	return nil
}

// Mock Product Client
type mockProductClient struct {
	mu       sync.RWMutex
	products map[string]*productpb.Product
	err      error
}

func (m *mockProductClient) GetProduct(ctx context.Context, productID string) (*productpb.Product, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	p, ok := m.products[productID]
	if !ok {
		return nil, status.Error(codes.NotFound, "product not found")
	}
	return p, nil
}

// Mock Inventory Client
type mockInventoryClient struct {
	mu           sync.RWMutex
	stocks       map[string]*inventorypb.StockItem
	reservations map[string][]*inventorypb.ReservationItem
	err          error
	reserveErr   error
}

func (m *mockInventoryClient) GetStock(ctx context.Context, productID, variantID string) (*inventorypb.StockItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.err != nil {
		return nil, m.err
	}
	var s *inventorypb.StockItem
	var ok bool
	if variantID != "" {
		s, ok = m.stocks[productID+":"+variantID]
	}
	if !ok {
		s, ok = m.stocks[productID]
	}
	if !ok {
		return nil, status.Error(codes.NotFound, "stock not found")
	}
	return &inventorypb.StockItem{
		ProductId:         s.ProductId,
		AvailableQuantity: s.AvailableQuantity,
		ReservedQuantity:  s.ReservedQuantity,
	}, nil
}

func (m *mockInventoryClient) ReserveStock(ctx context.Context, orderID string, items []*inventorypb.ReservationItem, expirationMinutes int32) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reserveErr != nil {
		return "", m.reserveErr
	}
	if m.reservations == nil {
		m.reservations = make(map[string][]*inventorypb.ReservationItem)
	}
	if _, exists := m.reservations[orderID]; exists {
		return "res-" + orderID, nil
	}
	lookupStock := func(productID, variantID string) (*inventorypb.StockItem, bool) {
		if variantID != "" {
			if st, ok := m.stocks[productID+":"+variantID]; ok {
				return st, true
			}
		}
		st, ok := m.stocks[productID]
		return st, ok
	}
	for _, it := range items {
		st, ok := lookupStock(it.ProductId, it.VariantId)
		if !ok {
			return "", appErrors.Conflict("product not found in inventory")
		}
		if st.AvailableQuantity < it.Quantity {
			return "", appErrors.Conflict("insufficient stock")
		}
	}
	for _, it := range items {
		st, _ := lookupStock(it.ProductId, it.VariantId)
		st.AvailableQuantity -= it.Quantity
		st.ReservedQuantity += it.Quantity
	}
	m.reservations[orderID] = items
	return "res-" + orderID, nil
}

func (m *mockInventoryClient) ReleaseStock(ctx context.Context, orderID, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	items, exists := m.reservations[orderID]
	if !exists {
		return nil
	}
	for _, it := range items {
		if st, ok := m.stocks[it.ProductId]; ok {
			st.AvailableQuantity += it.Quantity
			if st.ReservedQuantity >= it.Quantity {
				st.ReservedQuantity -= it.Quantity
			}
		}
	}
	delete(m.reservations, orderID)
	return nil
}

func TestOrderService_CreateOrder_SingleStore_Success(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	userID := uuid.New().String()
	storeID := uuid.New().String()
	prod1ID := uuid.New().String()
	prod2ID := uuid.New().String()

	cartClient := &mockCartClient{
		carts: map[string]*cartpb.Cart{
			userID: {
				Id:     "cart-1",
				UserId: userID,
				Items: []*cartpb.CartItem{
					{
						Id:        "item-1",
						ProductId: prod1ID,
						StoreId:   storeID,
						Quantity:  2,
						UnitPrice: 10.00, // untrusted cart price
					},
					{
						Id:        "item-2",
						ProductId: prod2ID,
						StoreId:   storeID,
						Quantity:  1,
						UnitPrice: 15.00, // untrusted cart price
					},
				},
			},
		},
	}

	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prod1ID: {
				Id:      prod1ID,
				StoreId: storeID,
				Sku:     "SKU-SHIRT-01",
				Name:    "Cotton Shirt",
				Price:   25.00, // authoritative price
				Tax:     10.00, // 10% tax
				Status:  "PUBLISHED",
			},
			prod2ID: {
				Id:      prod2ID,
				StoreId: storeID,
				Sku:     "SKU-PANTS-01",
				Name:    "Denim Jeans",
				Price:   50.00, // authoritative price
				Tax:     5.00,  // 5% tax
				Status:  "IN_STOCK",
			},
		},
	}

	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prod1ID: {ProductId: prod1ID, AvailableQuantity: 10},
			prod2ID: {ProductId: prod2ID, AvailableQuantity: 5},
		},
	}

	svc := service.NewOrderService(repo, cartClient, prodClient, invClient, nil, 5, nil)

	shippingAddr := "123 Main St, New York, NY 10001"
	shipAddrID := uuid.New().String()
	billAddrID := uuid.New().String()

	result, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:            userID,
		IdempotencyKey:    uuid.New().String(),
		ShippingAddress:   shippingAddr,
		ShippingAddressID: shipAddrID,
		BillingAddressID:  billAddrID,
		ShippingFee:       15.00,
		DiscountAmount:    5.00,
		Currency:          "USD",
	})

	if err != nil {
		t.Fatalf("expected CreateOrder to succeed, got %v", err)
	}

	if result == nil || result.PrimaryOrder == nil {
		t.Fatalf("expected non-nil primary order")
	}

	order := result.PrimaryOrder
	if order.Status != model.OrderStatusPendingPayment {
		t.Errorf("expected order status PENDING_PAYMENT, got %s", order.Status)
	}
	if order.PaymentStatus != model.PaymentStatusPending {
		t.Errorf("expected payment status PENDING, got %s", order.PaymentStatus)
	}
	if order.UserID != userID {
		t.Errorf("expected user_id %s, got %s", userID, order.UserID)
	}
	if order.StoreID != storeID {
		t.Errorf("expected store_id %s, got %s", storeID, order.StoreID)
	}
	if order.ParentOrderID == nil || *order.ParentOrderID == "" {
		t.Errorf("expected valid parent_order_id, got nil or empty")
	}
	if order.ParentOrderID != nil && *order.ParentOrderID != result.ParentOrderID {
		t.Errorf("expected parent_order_id match, got %s vs %s", *order.ParentOrderID, result.ParentOrderID)
	}

	// Calculations:
	// item 1: 2 * 25.00 = 50.00 subtotal, tax 10% = 5.00
	// item 2: 1 * 50.00 = 50.00 subtotal, tax 5% = 2.50
	// subtotal = 100.00
	// tax_amount = 7.50
	// shipping_fee = 15.00
	// discount = 5.00
	// total = 100.00 + 7.50 + 7.00 + 15.00 - 5.00 = 124.50
	if order.Subtotal != 100.00 {
		t.Errorf("expected subtotal 100.00, got %.2f", order.Subtotal)
	}
	if order.TaxAmount != 7.50 {
		t.Errorf("expected tax_amount 7.50, got %.2f", order.TaxAmount)
	}
	if order.PlatformFee != 7.00 {
		t.Errorf("expected platform_fee 7.00, got %.2f", order.PlatformFee)
	}
	if order.ShippingFee != 15.00 {
		t.Errorf("expected shipping_fee 15.00, got %.2f", order.ShippingFee)
	}
	if order.DiscountAmount != 5.00 {
		t.Errorf("expected discount_amount 5.00, got %.2f", order.DiscountAmount)
	}
	if order.TotalAmount != 124.50 {
		t.Errorf("expected total_amount 124.50, got %.2f", order.TotalAmount)
	}

	// Verify snapshots in order items
	if len(order.Items) != 2 {
		t.Fatalf("expected 2 order items, got %d", len(order.Items))
	}
	for _, it := range order.Items {
		if it.ProductID == prod1ID {
			if it.UnitPrice != 25.00 {
				t.Errorf("expected item 1 unit price 25.00, got %.2f", it.UnitPrice)
			}
			if it.ProductName != "Cotton Shirt" {
				t.Errorf("expected snapshot name Cotton Shirt, got %s", it.ProductName)
			}
			if it.SKU != "SKU-SHIRT-01" {
				t.Errorf("expected snapshot SKU SKU-SHIRT-01, got %s", it.SKU)
			}
		}
	}

	// Verify outbox events: 1 OrderCreated + 2 ProductPurchased
	if len(repo.outboxEnvelopes) != 3 {
		t.Fatalf("expected 3 outbox events (1 OrderCreated + 2 ProductPurchased), got %d", len(repo.outboxEnvelopes))
	}
	if repo.outboxTopic != events.TopicOrderCreated {
		t.Errorf("expected outbox topic %s, got %s", events.TopicOrderCreated, repo.outboxTopic)
	}
	if repo.outboxEnvelopes[0].EventType != events.EventTypeOrderCreated {
		t.Errorf("expected EventType OrderCreated, got %s", repo.outboxEnvelopes[0].EventType)
	}
	if repo.outboxEnvelopes[0].AggregateID != order.ID {
		t.Errorf("expected AggregateID %s, got %s", order.ID, repo.outboxEnvelopes[0].AggregateID)
	}
}

func TestOrderService_CreateOrder_MultiStoreSplit(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	userID := uuid.New().String()
	storeA := uuid.New().String()
	storeB := uuid.New().String()
	prodA1 := uuid.New().String()
	prodA2 := uuid.New().String()
	prodB1 := uuid.New().String()

	cartClient := &mockCartClient{
		carts: map[string]*cartpb.Cart{
			userID: {
				Id:     "cart-multi",
				UserId: userID,
				Items: []*cartpb.CartItem{
					{ProductId: prodA1, StoreId: storeA, Quantity: 2},
					{ProductId: prodA2, StoreId: storeA, Quantity: 1},
					{ProductId: prodB1, StoreId: storeB, Quantity: 3},
				},
			},
		},
	}

	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodA1: {Id: prodA1, StoreId: storeA, Sku: "SKU-A1", Name: "Prod A1", Price: 10.00, Status: "PUBLISHED"},
			prodA2: {Id: prodA2, StoreId: storeA, Sku: "SKU-A2", Name: "Prod A2", Price: 20.00, Status: "PUBLISHED"},
			prodB1: {Id: prodB1, StoreId: storeB, Sku: "SKU-B1", Name: "Prod B1", Price: 30.00, Status: "PUBLISHED"},
		},
	}

	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodA1: {ProductId: prodA1, AvailableQuantity: 10},
			prodA2: {ProductId: prodA2, AvailableQuantity: 10},
			prodB1: {ProductId: prodB1, AvailableQuantity: 10},
		},
	}

	svc := service.NewOrderService(repo, cartClient, prodClient, invClient, nil, 5, nil)

	result, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "456 Market St, San Francisco, CA",
		ShippingFee:     20.00, // $10 per store
	})

	if err != nil {
		t.Fatalf("expected CreateOrder to succeed for multi-store cart, got %v", err)
	}

	if len(result.Orders) != 2 {
		t.Fatalf("expected 2 split orders for 2 distinct stores, got %d", len(result.Orders))
	}

	if result.ParentOrderID == "" {
		t.Fatalf("expected common parent_order_id, got empty")
	}

	// Verify both orders share the exact same parent_order_id
	var storeAOrder, storeBOrder *model.Order
	for _, o := range result.Orders {
		if o.ParentOrderID == nil || *o.ParentOrderID != result.ParentOrderID {
			t.Errorf("order %s does not share parent_order_id %s", o.ID, result.ParentOrderID)
		}
		if o.Status != model.OrderStatusPendingPayment {
			t.Errorf("expected status PENDING_PAYMENT, got %s", o.Status)
		}
		switch o.StoreID {
		case storeA:
			storeAOrder = o
		case storeB:
			storeBOrder = o
		}
	}

	if storeAOrder == nil || storeBOrder == nil {
		t.Fatalf("expected orders for both storeA and storeB, got nil")
	}

	// Store A: 2 * 10 + 1 * 20 = 40.00 subtotal, shipping = 10.00, total = 50.00
	if storeAOrder.Subtotal != 40.00 {
		t.Errorf("expected Store A subtotal 40.00, got %.2f", storeAOrder.Subtotal)
	}
	if storeAOrder.ShippingFee != 10.00 {
		t.Errorf("expected Store A shipping_fee 10.00, got %.2f", storeAOrder.ShippingFee)
	}
	if len(storeAOrder.Items) != 2 {
		t.Errorf("expected Store A to have 2 items, got %d", len(storeAOrder.Items))
	}

	// Store B: 3 * 30 = 90.00 subtotal, shipping = 10.00, total = 100.00
	if storeBOrder.Subtotal != 90.00 {
		t.Errorf("expected Store B subtotal 90.00, got %.2f", storeBOrder.Subtotal)
	}
	if storeBOrder.ShippingFee != 10.00 {
		t.Errorf("expected Store B shipping_fee 10.00, got %.2f", storeBOrder.ShippingFee)
	}
	if len(storeBOrder.Items) != 1 {
		t.Errorf("expected Store B to have 1 item, got %d", len(storeBOrder.Items))
	}

	// Verify 2 OrderCreated + 3 ProductPurchased outbox events persisted
	if len(repo.outboxEnvelopes) != 5 {
		t.Fatalf("expected 5 outbox events (2 OrderCreated + 3 ProductPurchased), got %d", len(repo.outboxEnvelopes))
	}
}

func TestOrderService_CreateOrder_AuthoritativePriceEnforced(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	userID := uuid.New().String()
	storeID := uuid.New().String()
	prodID := uuid.New().String()

	// Client passes item with forged price of 1.00
	input := dto.CreateOrderInput{
		UserID:          userID,
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "789 Broadway, NYC",
		Items: []dto.CreateOrderItemInput{
			{
				ProductID: prodID,
				StoreID:   storeID,
				Quantity:  2,
				UnitPrice: 1.00, // manipulated price
			},
		},
	}

	// Authoritative price is 99.99
	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodID: {
				Id:      prodID,
				StoreId: storeID,
				Sku:     "AUTH-SKU",
				Name:    "Expensive Item",
				Price:   99.99,
				Status:  "PUBLISHED",
			},
		},
	}

	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodID: {ProductId: prodID, AvailableQuantity: 10},
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

	result, err := svc.CreateOrder(ctx, input)
	if err != nil {
		t.Fatalf("expected CreateOrder to succeed, got %v", err)
	}

	order := result.PrimaryOrder
	if order.Subtotal != 199.98 {
		t.Errorf("expected authoritative subtotal 199.98, got %.2f (price manipulation was not blocked!)", order.Subtotal)
	}
	if order.Items[0].UnitPrice != 99.99 {
		t.Errorf("expected item unit price 99.99, got %.2f", order.Items[0].UnitPrice)
	}
}

func TestOrderService_CreateOrder_EmptyCartRejected(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	userID := uuid.New().String()

	cartClient := &mockCartClient{
		carts: map[string]*cartpb.Cart{
			userID: {Id: "c-empty", UserId: userID, Items: []*cartpb.CartItem{}},
		},
	}

	svc := service.NewOrderService(repo, cartClient, nil, nil, nil, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Street",
	})

	if err == nil {
		t.Fatalf("expected empty cart to be rejected, got nil error")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BAD_REQUEST code, got %v", err)
	}
}

func TestOrderService_CreateOrder_InvalidUserRejected(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	// Missing user_id
	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          "",
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Street",
	})
	if err == nil {
		t.Fatalf("expected missing user_id to fail")
	}

	// Non-UUID user_id
	_, err = svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          "not-a-valid-uuid",
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Street",
	})
	if err == nil {
		t.Fatalf("expected non-UUID user_id to fail")
	}
}

func TestOrderService_CreateOrder_MissingAddressRejected(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:         uuid.New().String(),
		IdempotencyKey: uuid.New().String(),
	})
	if err == nil {
		t.Fatalf("expected missing address to fail")
	}
}

func TestOrderService_CreateOrder_InsufficientStockRejected(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	userID := uuid.New().String()
	prodID := uuid.New().String()
	storeID := uuid.New().String()

	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodID: {Id: prodID, StoreId: storeID, Price: 10.00, Status: "PUBLISHED"},
		},
	}

	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodID: {ProductId: prodID, AvailableQuantity: 2}, // only 2 available
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, nil, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Main St",
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodID, StoreID: storeID, Quantity: 5}, // requesting 5
		},
	})

	if err == nil {
		t.Fatalf("expected insufficient stock to be rejected, got nil error")
	}
	if !appErrors.IsConflict(err) {
		t.Errorf("expected Conflict error for insufficient stock, got %v", err)
	}
}

func TestOrderService_CreateOrder_InactiveProductRejected(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	userID := uuid.New().String()
	prodID := uuid.New().String()
	storeID := uuid.New().String()

	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodID: {Id: prodID, StoreId: storeID, Price: 10.00, Status: "DRAFT"}, // not active
		},
	}

	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodID: {ProductId: prodID, AvailableQuantity: 10},
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, nil, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Main St",
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodID, StoreID: storeID, Quantity: 1},
		},
	})

	if err == nil {
		t.Fatalf("expected inactive product to be rejected, got nil error")
	}
}

func TestOrderService_GetOrder_And_UpdateStatus(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	orderID := uuid.New().String()
	repo.orders[orderID] = &model.Order{
		ID:          orderID,
		OrderNumber: "ORD-TEST-001",
		UserID:      uuid.New().String(),
		StoreID:     uuid.New().String(),
		Status:      model.OrderStatusCreated,
		TotalAmount: 100.00,
		Items:       []model.OrderItem{},
	}

	// 1. GetOrder
	order, err := svc.GetOrder(ctx, orderID)
	if err != nil {
		t.Fatalf("failed to get order: %v", err)
	}
	if order.ID != orderID {
		t.Errorf("expected order id %s, got %s", orderID, order.ID)
	}

	// 2. Valid UpdateOrderStatus: CREATED -> PENDING_PAYMENT
	updated, err := svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusPendingPayment)
	if err != nil {
		t.Fatalf("failed to update order status: %v", err)
	}
	if updated.Status != model.OrderStatusPendingPayment {
		t.Errorf("expected PENDING_PAYMENT status, got %s", updated.Status)
	}

	// 3. Invalid transition: PENDING_PAYMENT -> DELIVERED (skipping states is rejected)
	_, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusDelivered)
	if err == nil {
		t.Fatalf("expected invalid transition to DELIVERED to be rejected")
	}

	// 4. Update with unknown status
	_, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatus("UNKNOWN_STATUS"))
	if err == nil {
		t.Fatalf("expected error on unknown status")
	}
}

func TestOrderService_GetOrder_Authorization(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	ownerID := uuid.New().String()
	otherUserID := uuid.New().String()
	orderID := uuid.New().String()

	repo.orders[orderID] = &model.Order{
		ID:          orderID,
		UserID:      ownerID,
		StoreID:     uuid.New().String(),
		Status:      model.OrderStatusCreated,
		TotalAmount: 50.00,
	}

	// 1. Owner can get own order
	ord, err := svc.GetOrder(ctx, orderID, ownerID)
	if err != nil {
		t.Fatalf("expected owner to be able to get order, got %v", err)
	}
	if ord.ID != orderID {
		t.Errorf("expected order id %s, got %s", orderID, ord.ID)
	}

	// 2. Different user receives Forbidden error
	_, err = svc.GetOrder(ctx, orderID, otherUserID)
	if err == nil {
		t.Fatalf("expected different user to be forbidden, got nil error")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN error code, got %v", err)
	}
}

func TestOrderService_CancelOrder(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	ownerID := uuid.New().String()
	otherUserID := uuid.New().String()
	orderID := uuid.New().String()

	repo.orders[orderID] = &model.Order{
		ID:          orderID,
		UserID:      ownerID,
		StoreID:     uuid.New().String(),
		Status:      model.OrderStatusCreated,
		TotalAmount: 50.00,
	}

	// 1. Unauthorized cancellation by different user
	_, err := svc.CancelOrder(ctx, orderID, otherUserID, "Reason")
	if err == nil {
		t.Fatalf("expected different user cancellation to fail with forbidden")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN error code, got %v", err)
	}

	// 2. Successful cancellation by owner
	cancelled, err := svc.CancelOrder(ctx, orderID, ownerID, "Changed mind")
	if err != nil {
		t.Fatalf("expected cancellation to succeed, got %v", err)
	}
	if cancelled.Status != model.OrderStatusCancelled {
		t.Errorf("expected CANCELLED status, got %s", cancelled.Status)
	}

	// 3. Cancelling already cancelled order should fail
	_, err = svc.CancelOrder(ctx, orderID, ownerID, "Cancel again")
	if err == nil {
		t.Fatalf("expected cancelling already cancelled order to fail")
	}

	// 4. Shipped order cannot be cancelled
	shippedOrderID := uuid.New().String()
	repo.orders[shippedOrderID] = &model.Order{
		ID:          shippedOrderID,
		UserID:      ownerID,
		Status:      model.OrderStatusShipped,
		TotalAmount: 50.00,
	}
	_, err = svc.CancelOrder(ctx, shippedOrderID, ownerID, "Cancel shipped")
	if err == nil {
		t.Fatalf("expected cancelling shipped order to fail")
	}

	// 5. Admin cannot cancel order (not even admin has right to cancel)
	adminOrderID := uuid.New().String()
	repo.orders[adminOrderID] = &model.Order{
		ID:          adminOrderID,
		UserID:      ownerID,
		Status:      model.OrderStatusCreated,
		TotalAmount: 50.00,
	}
	adminCtx := auth.WithUser(context.Background(), &auth.UserContext{UserID: "admin-123", Role: "ADMIN"})
	_, err = svc.CancelOrder(adminCtx, adminOrderID, "admin-123", "Admin cancel")
	if err == nil {
		t.Fatalf("expected admin cancellation to fail with forbidden")
	}
	appErr = appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeForbidden {
		t.Errorf("expected FORBIDDEN error code for admin cancel, got %v", err)
	}
}

func TestOrderService_CreateOrder_MissingIdempotencyKey(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          uuid.New().String(),
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Main St",
		// IdempotencyKey omitted
	})
	if err == nil {
		t.Fatalf("expected missing idempotency key to be rejected")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeBadRequest {
		t.Errorf("expected BAD_REQUEST code for missing idempotency key, got %v", err)
	}
}

func TestOrderService_CreateOrder_Idempotency_DuplicateRequest(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	userID := uuid.New().String()
	otherUserID := uuid.New().String()
	prodID := uuid.New().String()
	storeID := uuid.New().String()
	idempKey := "idemp-key-" + uuid.New().String()

	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodID: {Id: prodID, StoreId: storeID, Price: 25.00, Status: "PUBLISHED"},
		},
	}
	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodID: {ProductId: prodID, AvailableQuantity: 20},
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

	input := dto.CreateOrderInput{
		UserID:          userID,
		IdempotencyKey:  idempKey,
		ShippingAddress: "100 Pine St, Seattle, WA",
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodID, StoreID: storeID, Quantity: 2},
		},
	}

	// 1. First order creation request: succeeds
	res1, err := svc.CreateOrder(ctx, input)
	if err != nil {
		t.Fatalf("expected first CreateOrder to succeed, got %v", err)
	}
	if res1 == nil || res1.PrimaryOrder == nil {
		t.Fatalf("expected non-nil primary order on first request")
	}
	firstOrderID := res1.PrimaryOrder.ID

	// Verify exactly 1 order in repository
	if len(repo.orders) != 1 {
		t.Fatalf("expected 1 order in repo, got %d", len(repo.orders))
	}

	// 2. Duplicate order creation request with same idempotency key: succeeds idempotently
	res2, err := svc.CreateOrder(ctx, input)
	if err != nil {
		t.Fatalf("expected duplicate CreateOrder to succeed idempotently, got %v", err)
	}
	if res2 == nil || res2.PrimaryOrder == nil {
		t.Fatalf("expected non-nil primary order on duplicate request")
	}
	if res2.PrimaryOrder.ID != firstOrderID {
		t.Errorf("expected duplicate request to return original order id %s, got %s", firstOrderID, res2.PrimaryOrder.ID)
	}

	// Crucial check: verify NO duplicate orders were created
	if len(repo.orders) != 1 {
		t.Errorf("expected still exactly 1 order in repository after duplicate request, got %d", len(repo.orders))
	}

	// 3. Duplicate idempotency key used by a different user: rejected with Conflict
	inputDiffUser := input
	inputDiffUser.UserID = otherUserID
	_, err = svc.CreateOrder(ctx, inputDiffUser)
	if err == nil {
		t.Fatalf("expected duplicate idempotency key by different user to fail with Conflict")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeConflict {
		t.Errorf("expected Conflict error code, got %v", err)
	}
}

func TestOrderService_OrderStateMachine_Transitions(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	orderID := uuid.New().String()
	repo.orders[orderID] = &model.Order{
		ID:          orderID,
		OrderNumber: "ORD-STATE-001",
		UserID:      uuid.New().String(),
		StoreID:     uuid.New().String(),
		Status:      model.OrderStatusCreated,
		TotalAmount: 150.00,
	}

	// 1. CREATED -> PENDING_PAYMENT
	o, err := svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusPendingPayment)
	if err != nil {
		t.Fatalf("expected transition CREATED -> PENDING_PAYMENT to succeed: %v", err)
	}
	if o.Status != model.OrderStatusPendingPayment {
		t.Errorf("expected PENDING_PAYMENT, got %s", o.Status)
	}

	// 2. Invalid backward or skipping transition: PENDING_PAYMENT -> SHIPPED (rejected!)
	_, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusShipped)
	if err == nil {
		t.Fatalf("expected PENDING_PAYMENT -> SHIPPED to be rejected as invalid transition")
	}

	// 3. PENDING_PAYMENT -> PAID
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusPaid)
	if err != nil {
		t.Fatalf("expected transition PENDING_PAYMENT -> PAID to succeed: %v", err)
	}
	if o.Status != model.OrderStatusPaid {
		t.Errorf("expected PAID, got %s", o.Status)
	}

	// 4. PAID -> CONFIRMED
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusConfirmed)
	if err != nil {
		t.Fatalf("expected transition PAID -> CONFIRMED to succeed: %v", err)
	}
	if o.Status != model.OrderStatusConfirmed {
		t.Errorf("expected CONFIRMED, got %s", o.Status)
	}

	// 5. CONFIRMED -> PROCESSING
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusProcessing)
	if err != nil {
		t.Fatalf("expected transition CONFIRMED -> PROCESSING to succeed: %v", err)
	}
	if o.Status != model.OrderStatusProcessing {
		t.Errorf("expected PROCESSING, got %s", o.Status)
	}

	// 6. PROCESSING -> SHIPPED
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusShipped)
	if err != nil {
		t.Fatalf("expected transition PROCESSING -> SHIPPED to succeed: %v", err)
	}
	if o.Status != model.OrderStatusShipped {
		t.Errorf("expected SHIPPED, got %s", o.Status)
	}

	// 7. SHIPPED -> OUT_FOR_DELIVERY
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusOutForDelivery)
	if err != nil {
		t.Fatalf("expected transition SHIPPED -> OUT_FOR_DELIVERY to succeed: %v", err)
	}
	if o.Status != model.OrderStatusOutForDelivery {
		t.Errorf("expected OUT_FOR_DELIVERY, got %s", o.Status)
	}

	// 8. OUT_FOR_DELIVERY -> DELIVERED
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusDelivered)
	if err != nil {
		t.Fatalf("expected transition OUT_FOR_DELIVERY -> DELIVERED to succeed: %v", err)
	}
	if o.Status != model.OrderStatusDelivered {
		t.Errorf("expected DELIVERED, got %s", o.Status)
	}

	// 9. DELIVERED -> RETURN_REQUESTED
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusReturnRequested)
	if err != nil {
		t.Fatalf("expected transition DELIVERED -> RETURN_REQUESTED to succeed: %v", err)
	}
	if o.Status != model.OrderStatusReturnRequested {
		t.Errorf("expected RETURN_REQUESTED, got %s", o.Status)
	}

	// 10. RETURN_REQUESTED -> RETURNED
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusReturned)
	if err != nil {
		t.Fatalf("expected transition RETURN_REQUESTED -> RETURNED to succeed: %v", err)
	}
	if o.Status != model.OrderStatusReturned {
		t.Errorf("expected RETURNED, got %s", o.Status)
	}

	// 11. RETURNED -> REFUNDED
	o, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusRefunded)
	if err != nil {
		t.Fatalf("expected transition RETURNED -> REFUNDED to succeed: %v", err)
	}
	if o.Status != model.OrderStatusRefunded {
		t.Errorf("expected REFUNDED, got %s", o.Status)
	}

	// 12. Terminal state: REFUNDED cannot transition to anything
	_, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusDelivered)
	if err == nil {
		t.Fatalf("expected transition from terminal REFUNDED to be rejected")
	}

	// 13. Test failure path: PENDING_PAYMENT -> PAYMENT_FAILED
	failedOrderID := uuid.New().String()
	repo.orders[failedOrderID] = &model.Order{
		ID:          failedOrderID,
		Status:      model.OrderStatusPendingPayment,
		TotalAmount: 80.00,
	}
	failedOrd, err := svc.UpdateOrderStatus(ctx, failedOrderID, model.OrderStatusPaymentFailed)
	if err != nil {
		t.Fatalf("expected PENDING_PAYMENT -> PAYMENT_FAILED to succeed: %v", err)
	}
	if failedOrd.Status != model.OrderStatusPaymentFailed {
		t.Errorf("expected PAYMENT_FAILED, got %s", failedOrd.Status)
	}
}

func TestOrderService_Cancellation_BeforeAndAfterShipment(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	userID := uuid.New().String()

	// 1. Cancellation before shipment must succeed for all pre-shipment states
	preShipmentStates := []model.OrderStatus{
		model.OrderStatusCreated,
		model.OrderStatusPendingPayment,
		model.OrderStatusPaid,
		model.OrderStatusConfirmed,
		model.OrderStatusProcessing,
	}

	for _, st := range preShipmentStates {
		ordID := uuid.New().String()
		repo.orders[ordID] = &model.Order{
			ID:          ordID,
			UserID:      userID,
			Status:      st,
			TotalAmount: 50.00,
		}

		cancelled, err := svc.CancelOrder(ctx, ordID, userID, "Customer request before shipment")
		if err != nil {
			t.Errorf("expected cancellation from %s to succeed, got %v", st, err)
			continue
		}
		if cancelled.Status != model.OrderStatusCancelled {
			t.Errorf("expected CANCELLED status, got %s", cancelled.Status)
		}
	}

	// 2. Cancellation at or after shipment must be REJECTED
	postShipmentStates := []model.OrderStatus{
		model.OrderStatusShipped,
		model.OrderStatusOutForDelivery,
		model.OrderStatusDelivered,
		model.OrderStatusReturnRequested,
		model.OrderStatusReturned,
		model.OrderStatusRefunded,
	}

	for _, st := range postShipmentStates {
		ordID := uuid.New().String()
		repo.orders[ordID] = &model.Order{
			ID:          ordID,
			UserID:      userID,
			Status:      st,
			TotalAmount: 50.00,
		}

		_, err := svc.CancelOrder(ctx, ordID, userID, "Customer cancel attempt")
		if err == nil {
			t.Errorf("expected cancellation from %s to be rejected, but it succeeded", st)
		}
		appErr := appErrors.AsAppError(err)
		if appErr == nil || appErr.Code != appErrors.CodeBadRequest {
			t.Errorf("expected BAD_REQUEST for cancellation from %s, got %v", st, err)
		}
	}
}

func TestOrderService_OrderStatusHistory_Traceable(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	userID := uuid.New().String()
	orderID := uuid.New().String()

	repo.orders[orderID] = &model.Order{
		ID:          orderID,
		UserID:      userID,
		Status:      model.OrderStatusCreated,
		TotalAmount: 75.00,
		CreatedAt:   time.Now().UTC(),
	}

	// Record initial CREATED history
	repo.history[orderID] = append(repo.history[orderID], &model.OrderStatusHistory{
		ID:        uuid.New().String(),
		OrderID:   orderID,
		ToStatus:  model.OrderStatusCreated,
		Reason:    "Order created",
		ChangedBy: userID,
		CreatedAt: time.Now().UTC(),
	})

	// Transition 1: CREATED -> PENDING_PAYMENT
	_, err := svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusPendingPayment, "Payment pending redirect")
	if err != nil {
		t.Fatalf("failed transition to PENDING_PAYMENT: %v", err)
	}

	// Transition 2: PENDING_PAYMENT -> PAID
	_, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusPaid, "Gateway webhook payment success")
	if err != nil {
		t.Fatalf("failed transition to PAID: %v", err)
	}

	// Transition 3: PAID -> CONFIRMED
	_, err = svc.UpdateOrderStatus(ctx, orderID, model.OrderStatusConfirmed, "Merchant accepted order")
	if err != nil {
		t.Fatalf("failed transition to CONFIRMED: %v", err)
	}

	// Fetch status history
	history, err := svc.GetOrderStatusHistory(ctx, orderID)
	if err != nil {
		t.Fatalf("failed to retrieve status history: %v", err)
	}

	// Verify all transitions are traceable
	if len(history) != 4 {
		t.Fatalf("expected 4 status history entries, got %d", len(history))
	}

	expectedTransitions := []struct {
		from *model.OrderStatus
		to   model.OrderStatus
	}{
		{from: nil, to: model.OrderStatusCreated},
		{from: ptr(model.OrderStatusCreated), to: model.OrderStatusPendingPayment},
		{from: ptr(model.OrderStatusPendingPayment), to: model.OrderStatusPaid},
		{from: ptr(model.OrderStatusPaid), to: model.OrderStatusConfirmed},
	}

	for i, exp := range expectedTransitions {
		entry := history[i]
		if entry.ToStatus != exp.to {
			t.Errorf("entry %d: expected to_status %s, got %s", i, exp.to, entry.ToStatus)
		}
		if exp.from == nil {
			if entry.FromStatus != nil {
				t.Errorf("entry %d: expected nil from_status, got %s", i, *entry.FromStatus)
			}
		} else {
			if entry.FromStatus == nil || *entry.FromStatus != *exp.from {
				t.Errorf("entry %d: expected from_status %v, got %v", i, exp.from, entry.FromStatus)
			}
		}
	}
}

func ptr[T any](v T) *T {
	return &v
}



type mockDeliveryClient struct {
	calculateShippingFeeFunc func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error)
}

func (m *mockDeliveryClient) CalculateShippingFee(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
	if m.calculateShippingFeeFunc != nil {
		return m.calculateShippingFeeFunc(ctx, req)
	}
	return &deliverypb.CalculateShippingFeeResponse{ShippingFee: 0}, nil
}

func TestOrderService_CreateOrder_CalculatesShippingFeeViaDeliveryClient(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	prodID := uuid.New().String()
	storeID := uuid.New().String()
	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodID: {
				Id:      prodID,
				Name:    "Heavy Package",
				Price:   200.0,
				Status:  "ACTIVE",
				StoreId: storeID,
				Weight:  1.5,
			},
		},
	}
	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodID: {ProductId: prodID, AvailableQuantity: 10},
		},
	}

	var calledWithItems []*deliverypb.ShippingItem
	delClient := &mockDeliveryClient{
		calculateShippingFeeFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
			calledWithItems = req.Items
			return &deliverypb.CalculateShippingFeeResponse{
				ShippingFee:      65.0,
				Currency:         "INR",
				Zone:             "INTRA_CITY",
				TotalWeightGrams: 1500,
			}, nil
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, delClient, 5, nil)

	res, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          uuid.New().String(),
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: `{"city":"Chennai","state":"Tamil Nadu","postal_code":"600001"}`,
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodID, Quantity: 1},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder failed: %v", err)
	}

	if len(calledWithItems) != 1 {
		t.Fatalf("expected delivery client to be called with 1 item, got %d", len(calledWithItems))
	}
	if calledWithItems[0].WeightGrams != 1500 {
		t.Errorf("expected weight_grams 1500, got %v", calledWithItems[0].WeightGrams)
	}

	if res.PrimaryOrder.ShippingFee != 40.0 {
		t.Errorf("expected primary order shipping fee 40.0, got %v", res.PrimaryOrder.ShippingFee)
	}
}

func TestOrderService_CreateOrder_ExplicitWeightUnits_GramAndKg(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	prodGramID := uuid.New().String()
	prodKgID := uuid.New().String()
	storeID := uuid.New().String()
	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodGramID: {
				Id:         prodGramID,
				Name:       "Light Spice Packet",
				Price:      10.0,
				StoreId:    storeID,
				Status:     "PUBLISHED",
				Weight:     30.0,
				WeightUnit: "GRAM",
			},
			prodKgID: {
				Id:         prodKgID,
				Name:       "Heavy Dumbbell",
				Price:      200.0,
				StoreId:    storeID,
				Status:     "PUBLISHED",
				Weight:     60.0,
				WeightUnit: "KG",
			},
		},
	}

	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodGramID: {ProductId: prodGramID, AvailableQuantity: 10},
			prodKgID:   {ProductId: prodKgID, AvailableQuantity: 10},
		},
	}

	var calledWithItems []*deliverypb.ShippingItem
	delClient := &mockDeliveryClient{
		calculateShippingFeeFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
			calledWithItems = req.Items
			return &deliverypb.CalculateShippingFeeResponse{
				ShippingFee:      120.0,
				Currency:         "INR",
				Zone:             "INTRA_CITY",
				TotalWeightGrams: 60030,
			}, nil
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, delClient, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          uuid.New().String(),
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: `{"city":"Chennai","state":"Tamil Nadu","postal_code":"600001"}`,
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodGramID, Quantity: 1},
			{ProductID: prodKgID, Quantity: 1},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder failed: %v", err)
	}

	if len(calledWithItems) != 2 {
		t.Fatalf("expected 2 shipping items, got %d", len(calledWithItems))
	}
	if calledWithItems[0].WeightGrams != 30.0 {
		t.Errorf("expected GRAM product weight_grams 30.0, got %v", calledWithItems[0].WeightGrams)
	}
	if calledWithItems[1].WeightGrams != 60000.0 {
		t.Errorf("expected KG product weight_grams 60000.0, got %v", calledWithItems[1].WeightGrams)
	}
}

func TestOrderService_CreateOrder_NilDeliveryClient_FailsWhenShippingRequired(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	prodID := uuid.New().String()
	storeID := uuid.New().String()
	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodID: {
				Id:      prodID,
				Name:    "Test Product",
				Price:   100.0,
				Status:  "ACTIVE",
				StoreId: storeID,
				Weight:  1.0,
			},
		},
	}
	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodID: {ProductId: prodID, AvailableQuantity: 10},
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, nil, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          uuid.New().String(),
		IdempotencyKey:  uuid.New().String(),
		ShippingAddress: "123 Main St, Chennai",
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodID, StoreID: storeID, Quantity: 1},
		},
	})
	if err == nil {
		t.Fatalf("expected error when deliveryClient is nil and shipping fee is not provided")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeServiceUnavailable {
		t.Errorf("expected SERVICE_UNAVAILABLE error code, got %v", err)
	}
	if len(repo.orders) != 0 {
		t.Errorf("expected 0 persisted orders, got %d", len(repo.orders))
	}
}

func TestOrderService_CreateOrder_DeliveryCalculationFailures(t *testing.T) {
	tests := []struct {
		name         string
		calcFunc     func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error)
		expectedCode string
	}{
		{
			name: "delivery service gRPC unavailable",
			calcFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
				return nil, status.Error(codes.Unavailable, "delivery service down")
			},
			expectedCode: appErrors.CodeServiceUnavailable,
		},
		{
			name: "delivery service gRPC deadline exceeded",
			calcFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
				return nil, status.Error(codes.DeadlineExceeded, "timed out")
			},
			expectedCode: appErrors.CodeServiceUnavailable,
		},
		{
			name: "delivery service internal error",
			calcFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
				return nil, errors.New("shipping rate lookup failed")
			},
			expectedCode: appErrors.CodeInternalError,
		},
		{
			name: "delivery service nil response",
			calcFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
				return nil, nil
			},
			expectedCode: appErrors.CodeInternalError,
		},
		{
			name: "delivery service negative shipping fee",
			calcFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
				return &deliverypb.CalculateShippingFeeResponse{ShippingFee: -10.0}, nil
			},
			expectedCode: appErrors.CodeInternalError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			repo := newMockOrderRepo()

			prodID := uuid.New().String()
			storeID := uuid.New().String()
			prodClient := &mockProductClient{
				products: map[string]*productpb.Product{
					prodID: {
						Id:      prodID,
						Name:    "Test Product",
						Price:   100.0,
						Status:  "ACTIVE",
						StoreId: storeID,
						Weight:  1.0,
					},
				},
			}
			invClient := &mockInventoryClient{
				stocks: map[string]*inventorypb.StockItem{
					prodID: {ProductId: prodID, AvailableQuantity: 10},
				},
			}
			delClient := &mockDeliveryClient{
				calculateShippingFeeFunc: tt.calcFunc,
			}

			svc := service.NewOrderService(repo, nil, prodClient, invClient, delClient, 5, nil)

			_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
				UserID:          uuid.New().String(),
				IdempotencyKey:  uuid.New().String(),
				ShippingAddress: `{"city":"Chennai","state":"Tamil Nadu","postal_code":"600001"}`,
				Items: []dto.CreateOrderItemInput{
					{ProductID: prodID, StoreID: storeID, Quantity: 1},
				},
			})
			if err == nil {
				t.Fatalf("expected CreateOrder to fail, got nil")
			}
			appErr := appErrors.AsAppError(err)
			if appErr == nil || appErr.Code != tt.expectedCode {
				t.Errorf("expected error code %s, got %v", tt.expectedCode, err)
			}
			if len(repo.orders) != 0 {
				t.Errorf("expected 0 persisted orders, got %d", len(repo.orders))
			}
			if len(repo.outboxEnvelopes) != 0 {
				t.Errorf("expected 0 outbox envelopes, got %d", len(repo.outboxEnvelopes))
			}
		})
	}
}

func TestOrderService_CreateOrder_MultiStore_DeliveryFailureAbortsAll(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()

	storeA := uuid.New().String()
	storeB := uuid.New().String()
	prodA := uuid.New().String()
	prodB := uuid.New().String()

	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			prodA: {Id: prodA, StoreId: storeA, Price: 50.0, Status: "PUBLISHED", Weight: 1.0},
			prodB: {Id: prodB, StoreId: storeB, Price: 75.0, Status: "PUBLISHED", Weight: 2.0},
		},
	}
	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			prodA: {ProductId: prodA, AvailableQuantity: 10},
			prodB: {ProductId: prodB, AvailableQuantity: 10},
		},
	}

	callCount := 0
	delClient := &mockDeliveryClient{
		calculateShippingFeeFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
			callCount++
			if callCount == 1 {
				return &deliverypb.CalculateShippingFeeResponse{ShippingFee: 40.0}, nil
			}
			return nil, status.Error(codes.Unavailable, "delivery service unavailable on second store")
		},
	}

	svc := service.NewOrderService(repo, nil, prodClient, invClient, delClient, 5, nil)

	_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:            uuid.New().String(),
		IdempotencyKey:    uuid.New().String(),
		ShippingAddressID: uuid.New().String(),
		Items: []dto.CreateOrderItemInput{
			{ProductID: prodA, StoreID: storeA, Quantity: 1},
			{ProductID: prodB, StoreID: storeB, Quantity: 1},
		},
	})
	if err == nil {
		t.Fatalf("expected error when second store shipping fee calculation fails")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeServiceUnavailable {
		t.Errorf("expected SERVICE_UNAVAILABLE error code, got %v", err)
	}
	if len(repo.orders) != 0 {
		t.Errorf("expected 0 orders persisted when multi-store delivery calculation fails, got %d", len(repo.orders))
	}
	if len(repo.outboxEnvelopes) != 0 {
		t.Errorf("expected 0 outbox events persisted, got %d", len(repo.outboxEnvelopes))
	}
}

func TestOrderService_CreateOrder_PlatformFeeAndShippingThresholds(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name                string
		unitPrice           float64
		quantity            int
		expectedSubtotal    float64
		expectedPlatformFee float64
		expectedShippingFee float64
		expectedTotalAmount float64
	}{
		{
			name:                "Below 500 charges 40 shipping fee and 7 platform fee",
			unitPrice:           350.00,
			quantity:            1,
			expectedSubtotal:    350.00,
			expectedPlatformFee: 7.00,
			expectedShippingFee: 40.00,
			expectedTotalAmount: 397.00,
		},
		{
			name:                "Exactly 500 unlocks free shipping (0) and charges 7 platform fee",
			unitPrice:           250.00,
			quantity:            2,
			expectedSubtotal:    500.00,
			expectedPlatformFee: 7.00,
			expectedShippingFee: 0.00,
			expectedTotalAmount: 507.00,
		},
		{
			name:                "Above 500 unlocks free shipping (0) and charges 7 platform fee",
			unitPrice:           350.00,
			quantity:            2,
			expectedSubtotal:    700.00,
			expectedPlatformFee: 7.00,
			expectedShippingFee: 0.00,
			expectedTotalAmount: 707.00,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newMockOrderRepo()
			prodID := uuid.New().String()
			storeID := uuid.New().String()

			prodClient := &mockProductClient{
				products: map[string]*productpb.Product{
					prodID: {
						Id:      prodID,
						Name:    "Test Item",
						Price:   tt.unitPrice,
						Status:  "ACTIVE",
						StoreId: storeID,
					},
				},
			}
			invClient := &mockInventoryClient{
				stocks: map[string]*inventorypb.StockItem{
					prodID: {ProductId: prodID, AvailableQuantity: 100},
				},
			}

			delClient := &mockDeliveryClient{
				calculateShippingFeeFunc: func(ctx context.Context, req *deliverypb.CalculateShippingFeeRequest) (*deliverypb.CalculateShippingFeeResponse, error) {
					return &deliverypb.CalculateShippingFeeResponse{ShippingFee: 40.0}, nil
				},
			}

			svc := service.NewOrderService(repo, nil, prodClient, invClient, delClient, 5, nil)

			res, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
				UserID:          uuid.New().String(),
				IdempotencyKey:  uuid.New().String(),
				ShippingAddress: "123 Main St, Bangalore",
				Items: []dto.CreateOrderItemInput{
					{ProductID: prodID, StoreID: storeID, Quantity: tt.quantity},
				},
			})
			if err != nil {
				t.Fatalf("CreateOrder failed: %v", err)
			}

			order := res.PrimaryOrder
			if order.Subtotal != tt.expectedSubtotal {
				t.Errorf("expected subtotal %.2f, got %.2f", tt.expectedSubtotal, order.Subtotal)
			}
			if order.PlatformFee != tt.expectedPlatformFee {
				t.Errorf("expected platform fee %.2f, got %.2f", tt.expectedPlatformFee, order.PlatformFee)
			}
			if order.ShippingFee != tt.expectedShippingFee {
				t.Errorf("expected shipping fee %.2f, got %.2f", tt.expectedShippingFee, order.ShippingFee)
			}
			if order.TotalAmount != tt.expectedTotalAmount {
				t.Errorf("expected total amount %.2f, got %.2f", tt.expectedTotalAmount, order.TotalAmount)
			}
		})
	}
}

func TestOrderService_MerchantConfirmationAndCancellationLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	customerID := uuid.New().String()
	merchantID := uuid.New().String()
	merchantCtx := auth.WithUser(ctx, &auth.UserContext{UserID: merchantID, Role: "MERCHANT"})

	// 1. Order in PENDING_PAYMENT status cannot be confirmed by merchant (fails with FAILED_PRECONDITION)
	unpaidOrderID := uuid.New().String()
	repo.orders[unpaidOrderID] = &model.Order{
		ID:            unpaidOrderID,
		UserID:        customerID,
		StoreID:       uuid.New().String(),
		Status:        model.OrderStatusPendingPayment,
		PaymentStatus: model.PaymentStatusPending,
		TotalAmount:   100.00,
	}

	_, err := svc.UpdateOrderStatus(merchantCtx, unpaidOrderID, model.OrderStatusConfirmed)
	if err == nil {
		t.Fatalf("expected confirming unpaid order to fail")
	}
	appErr := appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION for unpaid order confirmation, got %v", err)
	}

	// 2. Order in PAID status can be confirmed by merchant
	paidOrderID := uuid.New().String()
	repo.orders[paidOrderID] = &model.Order{
		ID:            paidOrderID,
		UserID:        customerID,
		StoreID:       uuid.New().String(),
		Status:        model.OrderStatusPaid,
		PaymentStatus: model.PaymentStatusPaid,
		TotalAmount:   100.00,
	}

	confirmedOrder, err := svc.UpdateOrderStatus(merchantCtx, paidOrderID, model.OrderStatusConfirmed)
	if err != nil {
		t.Fatalf("expected confirming paid order to succeed, got %v", err)
	}
	if confirmedOrder.Status != model.OrderStatusConfirmed {
		t.Errorf("expected status CONFIRMED, got %s", confirmedOrder.Status)
	}

	// 3. Merchant CAN cancel order before confirmation (e.g. while in PAID status)
	paidOrderToCancelID := uuid.New().String()
	repo.orders[paidOrderToCancelID] = &model.Order{
		ID:            paidOrderToCancelID,
		UserID:        customerID,
		StoreID:       uuid.New().String(),
		Status:        model.OrderStatusPaid,
		PaymentStatus: model.PaymentStatusPaid,
		TotalAmount:   100.00,
	}

	cancelledOrder, err := svc.CancelOrder(merchantCtx, paidOrderToCancelID, merchantID, "Out of stock prior to confirmation")
	if err != nil {
		t.Fatalf("expected merchant cancellation before confirmation to succeed, got %v", err)
	}
	if cancelledOrder.Status != model.OrderStatusCancelled {
		t.Errorf("expected status CANCELLED, got %s", cancelledOrder.Status)
	}

	// 4. Merchant CANNOT cancel order once confirmed (fails with FAILED_PRECONDITION)
	_, err = svc.CancelOrder(merchantCtx, paidOrderID, merchantID, "Merchant wants to cancel after confirmation")
	if err == nil {
		t.Fatalf("expected merchant cancellation after confirmation to fail")
	}
	appErr = appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION for post-confirmation cancellation, got %v", err)
	}

	// 5. Merchant CANNOT cancel order if it is unpaid/pending (merchants can only cancel paid orders before confirmation)
	_, err = svc.CancelOrder(merchantCtx, unpaidOrderID, merchantID, "Merchant wants to cancel unpaid order")
	if err == nil {
		t.Fatalf("expected merchant cancellation of unpaid order to fail")
	}
	appErr = appErrors.AsAppError(err)
	if appErr == nil || appErr.Code != appErrors.CodeFailedPrecondition {
		t.Fatalf("expected FAILED_PRECONDITION for unpaid order cancellation by merchant, got %v", err)
	}
}

func TestListStoreOrders_RetrievalFilteringAndPagination(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	storeA := uuid.NewString()
	storeB := uuid.NewString()
	buyer1 := uuid.NewString()
	buyer2 := uuid.NewString()
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	ord1 := &model.Order{
		ID:              uuid.NewString(),
		OrderNumber:     "ORD-1001",
		UserID:          buyer1,
		StoreID:         storeA,
		Status:          model.OrderStatusPaid,
		PaymentStatus:   model.PaymentStatusPaid,
		OrderType:       model.OrderTypeOnline,
		TotalAmount:     150.0,
		ShippingAddress: `{"city":"Austin","contact_number":"+15551112222"}`,
		Items: []model.OrderItem{
			{ID: uuid.NewString(), ProductID: "prod-1", StoreID: storeA, ProductName: "Item 1", Quantity: 2, UnitPrice: 75.0, TotalPrice: 150.0},
		},
		CreatedAt: baseTime,
	}
	ord2 := &model.Order{
		ID:              uuid.NewString(),
		OrderNumber:     "ORD-1002",
		UserID:          buyer2,
		StoreID:         storeA,
		Status:          model.OrderStatusConfirmed,
		PaymentStatus:   model.PaymentStatusPaid,
		OrderType:       model.OrderTypeCOD,
		TotalAmount:     90.0,
		ShippingAddress: `{"city":"Dallas"}`,
		Items: []model.OrderItem{
			{ID: uuid.NewString(), ProductID: "prod-2", StoreID: storeA, ProductName: "Item 2", Quantity: 1, UnitPrice: 90.0, TotalPrice: 90.0},
		},
		CreatedAt: baseTime.Add(1 * time.Hour),
	}
	ord3 := &model.Order{
		ID:              uuid.NewString(),
		OrderNumber:     "ORD-1003",
		UserID:          buyer1,
		StoreID:         storeA,
		Status:          model.OrderStatusPaid,
		PaymentStatus:   model.PaymentStatusPaid,
		OrderType:       model.OrderTypeOnline,
		TotalAmount:     220.0,
		ShippingAddress: `{"city":"Houston"}`,
		Items: []model.OrderItem{
			{ID: uuid.NewString(), ProductID: "prod-3", StoreID: storeA, ProductName: "Item 3", Quantity: 1, UnitPrice: 220.0, TotalPrice: 220.0},
		},
		CreatedAt: baseTime.Add(2 * time.Hour),
	}
	ordOtherStore := &model.Order{
		ID:            uuid.NewString(),
		OrderNumber:   "ORD-2001",
		UserID:        buyer1,
		StoreID:       storeB,
		Status:        model.OrderStatusPaid,
		PaymentStatus: model.PaymentStatusPaid,
		OrderType:     model.OrderTypeOnline,
		TotalAmount:   300.0,
		CreatedAt:     baseTime.Add(3 * time.Hour),
	}

	repo.orders[ord1.ID] = ord1
	repo.orders[ord2.ID] = ord2
	repo.orders[ord3.ID] = ord3
	repo.orders[ordOtherStore.ID] = ordOtherStore

	// 1. Validation: missing or invalid store_id
	if _, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: ""}); err == nil {
		t.Fatal("expected error for empty store_id")
	}
	if _, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: "not-a-uuid"}); err == nil {
		t.Fatal("expected error for invalid store_id UUID")
	}
	if _, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: storeA, Status: "INVALID_STATUS"}); err == nil {
		t.Fatal("expected error for invalid order status")
	}

	// 2. Retrieve all orders for storeA (excludes storeB)
	allRes, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: storeA})
	if err != nil {
		t.Fatalf("ListStoreOrders failed: %v", err)
	}
	if allRes.Total != 3 || len(allRes.Orders) != 3 {
		t.Fatalf("expected 3 orders for storeA, got total=%d len=%d", allRes.Total, len(allRes.Orders))
	}
	for _, o := range allRes.Orders {
		if o.StoreID != storeA {
			t.Errorf("expected order store_id %s, got %s", storeA, o.StoreID)
		}
	}

	// 3. Status filtering (including lowercase normalization)
	paidRes, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: storeA, Status: "paid"})
	if err != nil {
		t.Fatalf("ListStoreOrders with lowercase status failed: %v", err)
	}
	if paidRes.Total != 2 || len(paidRes.Orders) != 2 {
		t.Fatalf("expected 2 PAID orders for storeA, got total=%d len=%d", paidRes.Total, len(paidRes.Orders))
	}

	// 4. Pagination (limit & offset)
	page1, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: storeA, Limit: 2, Offset: 0})
	if err != nil {
		t.Fatalf("page 1 failed: %v", err)
	}
	if page1.Total != 3 || len(page1.Orders) != 2 {
		t.Fatalf("expected total=3, len=2 on page 1, got total=%d len=%d", page1.Total, len(page1.Orders))
	}
	page2, err := svc.ListStoreOrders(ctx, dto.ListStoreOrdersInput{StoreID: storeA, Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("page 2 failed: %v", err)
	}
	if page2.Total != 3 || len(page2.Orders) != 1 {
		t.Fatalf("expected total=3, len=1 on page 2, got total=%d len=%d", page2.Total, len(page2.Orders))
	}
	if page2.Orders[0].ID != ord1.ID {
		t.Errorf("expected oldest order %s on page 2, got %s", ord1.ID, page2.Orders[0].ID)
	}

	// 5. Existing ListOrders (listMyOrders) remains unaffected
	myRes, err := svc.ListOrders(ctx, dto.ListOrdersInput{UserID: buyer1, Limit: 10, Offset: 0})
	if err != nil {
		t.Fatalf("ListOrders failed: %v", err)
	}
	if myRes.Total != 3 || len(myRes.Orders) != 3 {
		t.Fatalf("expected 3 orders for buyer1 across stores, got total=%d len=%d", myRes.Total, len(myRes.Orders))
	}
}

func TestOrderService_Issue1_OnlinePendingCartDeferral_COD_And_Expiry(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New().String()
	storeID := uuid.New().String()
	productID := uuid.New().String()

	repo := newMockOrderRepo()
	cartClient := &mockCartClient{
		carts: map[string]*cartpb.Cart{
			userID: {
				Id:     "cart-issue1",
				UserId: userID,
				Items: []*cartpb.CartItem{
					{ProductId: productID, StoreId: storeID, Quantity: 1, UnitPrice: 100.0},
				},
			},
		},
	}
	prodClient := &mockProductClient{
		products: map[string]*productpb.Product{
			productID: {
				Id: productID, StoreId: storeID, Sku: "SKU-I1", Name: "Widget",
				Price: 100.0, Tax: 10.0, Status: "PUBLISHED",
			},
		},
	}
	invClient := &mockInventoryClient{
		stocks: map[string]*inventorypb.StockItem{
			productID: {ProductId: productID, AvailableQuantity: 10},
		},
	}

	svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

	// 1. Online order starts in PENDING_PAYMENT and does NOT clear cart immediately.
	onlineRes, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		ShippingAddress: "123 Main St",
		OrderType:       "ONLINE",
		IdempotencyKey:  "idemp-online-1",
	})
	if err != nil {
		t.Fatalf("CreateOrder online failed: %v", err)
	}
	onlineOrder := onlineRes.PrimaryOrder
	if onlineOrder.Status != model.OrderStatusPendingPayment {
		t.Fatalf("expected online order status PENDING_PAYMENT, got %s", onlineOrder.Status)
	}
	if len(cartClient.clearCalls) != 0 {
		t.Fatalf("expected cart NOT to be cleared before online payment confirmation, got %d clear calls", len(cartClient.clearCalls))
	}

	// Unpaid online order cannot transition to PROCESSING or CONFIRMED.
	if _, err := svc.UpdateOrderStatus(ctx, onlineOrder.ID, model.OrderStatusProcessing); err == nil {
		t.Fatal("expected unpaid online order transition to PROCESSING to fail")
	}

	// 2. Payment success transitions order to PAID and clears cart.
	if _, err := svc.HandlePaymentSuccessful(ctx, &events.PaymentSuccessfulEvent{
		OrderID:   onlineOrder.ID,
		PaymentID: "pay-1",
	}, "corr-1", "trace-1"); err != nil {
		t.Fatalf("HandlePaymentSuccessful failed: %v", err)
	}
	if len(cartClient.clearCalls) != 1 {
		t.Fatalf("expected cart to be cleared after HandlePaymentSuccessful, got %d clear calls", len(cartClient.clearCalls))
	}

	// 3. COD order starts in CONFIRMED with PENDING payment_status and clears cart immediately.
	codRes, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		ShippingAddress: "123 Main St",
		OrderType:       "COD",
		IdempotencyKey:  "idemp-cod-1",
	})
	if err != nil {
		t.Fatalf("CreateOrder COD failed: %v", err)
	}
	codOrder := codRes.PrimaryOrder
	if codOrder.Status != model.OrderStatusConfirmed || codOrder.OrderType != model.OrderTypeCOD || codOrder.PaymentStatus != model.PaymentStatusPending {
		t.Fatalf("expected COD order CONFIRMED with PENDING payment, got status=%s type=%s payment=%s", codOrder.Status, codOrder.OrderType, codOrder.PaymentStatus)
	}
	if len(cartClient.clearCalls) != 2 {
		t.Fatalf("expected COD order creation to clear cart immediately, got %d clear calls", len(cartClient.clearCalls))
	}

	// 4. Stale unpaid online order is expired & cancelled, while COD order is untouched.
	staleOnline, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
		UserID:          userID,
		ShippingAddress: "123 Main St",
		OrderType:       "ONLINE",
		IdempotencyKey:  "idemp-online-stale",
	})
	if err != nil {
		t.Fatalf("CreateOrder stale online failed: %v", err)
	}
	repo.mu.Lock()
	repo.orders[staleOnline.PrimaryOrder.ID].CreatedAt = time.Now().UTC().Add(-30 * time.Minute)
	repo.mu.Unlock()

	expiredCount, err := svc.ExpireUnpaidOrders(ctx, 15*time.Minute)
	if err != nil || expiredCount != 1 {
		t.Fatalf("expected 1 expired unpaid online order, got count=%d err=%v", expiredCount, err)
	}
	expiredOrd, _ := repo.GetOrderByID(ctx, staleOnline.PrimaryOrder.ID)
	if expiredOrd.Status != model.OrderStatusCancelled {
		t.Fatalf("expected expired online order to be CANCELLED, got %s", expiredOrd.Status)
	}
}

type mockOrderPaymentClient struct {
	payments map[string]*paymentpb.Payment
	err      error
}

func (m *mockOrderPaymentClient) GetPaymentByOrderID(ctx context.Context, orderID string) (*paymentpb.Payment, error) {
	if m.err != nil {
		return nil, m.err
	}
	p, ok := m.payments[orderID]
	if !ok {
		return nil, status.Error(codes.NotFound, "payment not found")
	}
	return p, nil
}

func TestOrderService_ExpireUnpaidOrders_SkipsAlreadyPaidOrder(t *testing.T) {
	ctx := context.Background()
	repo := newMockOrderRepo()
	orderID := uuid.New().String()
	userID := uuid.New().String()

	repo.orders[orderID] = &model.Order{
		ID:            orderID,
		OrderNumber:   "ORD-PAID-STALE",
		UserID:        userID,
		StoreID:       uuid.New().String(),
		OrderType:     model.OrderTypeOnline,
		Status:        model.OrderStatusPendingPayment,
		PaymentStatus: model.PaymentStatusPending,
		TotalAmount:   250.0,
		Currency:      "INR",
		CreatedAt:     time.Now().UTC().Add(-30 * time.Minute),
	}

	payClient := &mockOrderPaymentClient{
		payments: map[string]*paymentpb.Payment{
			orderID: {Id: "pmt-success-1", OrderId: orderID, Status: "SUCCESS"},
		},
	}

	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil, payClient)

	expiredCount, err := svc.ExpireUnpaidOrders(ctx, 15*time.Minute)
	if err != nil {
		t.Fatalf("ExpireUnpaidOrders returned unexpected error: %v", err)
	}
	if expiredCount != 0 {
		t.Fatalf("expected 0 expired orders when payment already succeeded, got %d", expiredCount)
	}
	ord, _ := repo.GetOrderByID(ctx, orderID)
	if ord.Status != model.OrderStatusPaid || ord.PaymentStatus != model.PaymentStatusPaid {
		t.Fatalf("expected order to be synced to PAID instead of cancelled, got status=%s payment=%s", ord.Status, ord.PaymentStatus)
	}
}

func TestOrderService_Issue2_3_StockReservationRollbackAndConcurrency(t *testing.T) {
	ctx := context.Background()
	storeA := uuid.New().String()
	storeB := uuid.New().String()
	prod1 := uuid.New().String()
	prod2 := uuid.New().String()

	t.Run("rejects order beyond available stock with CONFLICT", func(t *testing.T) {
		userID := uuid.New().String()
		repo := newMockOrderRepo()
		cartClient := &mockCartClient{
			carts: map[string]*cartpb.Cart{
				userID: {
					Id: "c1", UserId: userID,
					Items: []*cartpb.CartItem{{ProductId: prod1, StoreId: storeA, Quantity: 3, UnitPrice: 50}},
				},
			},
		}
		prodClient := &mockProductClient{
			products: map[string]*productpb.Product{
				prod1: {Id: prod1, StoreId: storeA, Sku: "S1", Name: "P1", Price: 50, Status: "PUBLISHED"},
			},
		}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prod1: {ProductId: prod1, AvailableQuantity: 1},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
			UserID: userID, ShippingAddress: "123 St", OrderType: "ONLINE", IdempotencyKey: "k-over",
		})
		if err == nil {
			t.Fatal("expected insufficient stock error, got nil")
		}
		if appErr := appErrors.AsAppError(err); appErr == nil || appErr.Code != appErrors.CodeConflict {
			t.Fatalf("expected CONFLICT error, got %v", err)
		}
		if invClient.stocks[prod1].AvailableQuantity != 1 {
			t.Fatalf("expected stock to remain 1, got %d", invClient.stocks[prod1].AvailableQuantity)
		}
	})

	t.Run("multi-store rollback releases first store reservation when second store fails", func(t *testing.T) {
		userID := uuid.New().String()
		repo := newMockOrderRepo()
		cartClient := &mockCartClient{
			carts: map[string]*cartpb.Cart{
				userID: {
					Id: "c2", UserId: userID,
					Items: []*cartpb.CartItem{
						{ProductId: prod1, StoreId: storeA, Quantity: 2, UnitPrice: 50},
						{ProductId: prod2, StoreId: storeB, Quantity: 2, UnitPrice: 50},
					},
				},
			},
		}
		prodClient := &mockProductClient{
			products: map[string]*productpb.Product{
				prod1: {Id: prod1, StoreId: storeA, Sku: "S1", Name: "P1", Price: 50, Status: "PUBLISHED"},
				prod2: {Id: prod2, StoreId: storeB, Sku: "S2", Name: "P2", Price: 50, Status: "PUBLISHED"},
			},
		}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prod1: {ProductId: prod1, AvailableQuantity: 5},
				prod2: {ProductId: prod2, AvailableQuantity: 1},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		if _, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
			UserID: userID, ShippingAddress: "123 St", OrderType: "ONLINE", IdempotencyKey: "k-ms-fail",
		}); err == nil {
			t.Fatal("expected multi-store order to fail when storeB lacks stock")
		}
		if invClient.stocks[prod1].AvailableQuantity != 5 || invClient.stocks[prod1].ReservedQuantity != 0 {
			t.Fatalf("expected storeA stock to roll back to available=5 reserved=0, got %+v", invClient.stocks[prod1])
		}
	})

	t.Run("concurrent orders cannot oversell single available item", func(t *testing.T) {
		repo := newMockOrderRepo()
		cartClient := &mockCartClient{carts: map[string]*cartpb.Cart{}}
		prodClient := &mockProductClient{
			products: map[string]*productpb.Product{
				prod1: {Id: prod1, StoreId: storeA, Sku: "S1", Name: "Limited", Price: 100, Status: "PUBLISHED"},
			},
		}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prod1: {ProductId: prod1, AvailableQuantity: 1},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		const workers = 5
		uids := make([]string, workers)
		for i := 0; i < workers; i++ {
			uid := uuid.New().String()
			uids[i] = uid
			cartClient.carts[uid] = &cartpb.Cart{
				Id: "cart-" + uid, UserId: uid,
				Items: []*cartpb.CartItem{{ProductId: prod1, StoreId: storeA, Quantity: 1, UnitPrice: 100}},
			}
		}

		var wg sync.WaitGroup
		results := make(chan error, workers)
		for _, u := range uids {
			wg.Add(1)
			go func(u string) {
				defer wg.Done()
				_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
					UserID: u, ShippingAddress: "123 St", OrderType: "ONLINE", IdempotencyKey: "k-" + u,
				})
				results <- err
			}(u)
		}
		wg.Wait()
		close(results)

		var successes, failures int
		for err := range results {
			if err == nil {
				successes++
			} else {
				failures++
			}
		}
		if successes != 1 || failures != workers-1 {
			t.Fatalf("expected 1 success and %d failures, got successes=%d failures=%d", workers-1, successes, failures)
		}
		if invClient.stocks[prod1].AvailableQuantity != 0 || invClient.stocks[prod1].ReservedQuantity != 1 {
			t.Fatalf("expected available=0 reserved=1, got %+v", invClient.stocks[prod1])
		}
	})

	t.Run("passes variant_id to inventory ReserveStock", func(t *testing.T) {
		repo := newMockOrderRepo()
		userID := uuid.New().String()
		storeID := uuid.New().String()
		prodID := uuid.New().String()
		variantID := uuid.New().String()

		cartClient := &mockCartClient{
			carts: map[string]*cartpb.Cart{
				userID: {
					Id: "cart-" + userID, UserId: userID,
					Items: []*cartpb.CartItem{{ProductId: prodID, VariantId: variantID, StoreId: storeID, Quantity: 2, UnitPrice: 100}},
				},
			},
		}
		prodClient := &mockProductClient{
			products: map[string]*productpb.Product{
				prodID: {
					Id: prodID, StoreId: storeID, Sku: "SKU-VAR", Name: "Variant Tee", Price: 100, Status: "PUBLISHED",
					Variants: []*productpb.ProductVariant{{Id: variantID, ProductId: prodID, Sku: "SKU-VAR", Price: 100, Status: "IN_STOCK"}},
				},
			},
		}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prodID: {ProductId: prodID, VariantId: variantID, AvailableQuantity: 5},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		res, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
			UserID: userID, ShippingAddress: "123 St", OrderType: "ONLINE", IdempotencyKey: "var-" + userID,
		})
		if err != nil {
			t.Fatalf("CreateOrder failed: %v", err)
		}
		reserved := invClient.reservations[res.PrimaryOrder.ID]
		if len(reserved) != 1 || reserved[0].GetVariantId() != variantID {
			t.Fatalf("expected VariantId=%s passed to ReserveStock, got %+v", variantID, reserved)
		}
	})
}

func TestOrderService_GetStoreOrderAnalytics_DateFilteringAndSalesTrends(t *testing.T) {
	repo := newMockOrderRepo()
	svc := service.NewOrderService(repo, nil, nil, nil, nil, 5, nil)

	storeID := uuid.NewString()
	otherStoreID := uuid.NewString()
	day1 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)

	repo.orders["o1"] = &model.Order{ID: "o1", StoreID: storeID, Status: model.OrderStatusDelivered, PaymentStatus: model.PaymentStatusPaid, TotalAmount: 100, CreatedAt: day1}
	repo.orders["o2"] = &model.Order{ID: "o2", StoreID: storeID, Status: model.OrderStatusPaid, PaymentStatus: model.PaymentStatusPaid, TotalAmount: 200, CreatedAt: day2}
	repo.orders["o3"] = &model.Order{ID: "o3", StoreID: otherStoreID, Status: model.OrderStatusDelivered, PaymentStatus: model.PaymentStatusPaid, TotalAmount: 999, CreatedAt: day2}

	// Unfiltered store-scoped analytics
	all, err := svc.GetStoreOrderAnalytics(context.Background(), dto.GetStoreOrderAnalyticsInput{StoreID: storeID})
	if err != nil {
		t.Fatalf("GetStoreOrderAnalytics failed: %v", err)
	}
	if all.TotalOrders != 2 || all.TotalRevenue != 300 || all.AverageOrderValue != 150 || len(all.SalesTrends) != 2 {
		t.Fatalf("unexpected unfiltered analytics: %+v", all)
	}

	// Date-filtered (2026-12-09 only) excludes day1 and otherStoreID
	filtered, err := svc.GetStoreOrderAnalytics(context.Background(), dto.GetStoreOrderAnalyticsInput{
		StoreID:   storeID,
		StartDate: "2026-12-09",
		EndDate:   "2026-12-09",
	})
	if err != nil {
		t.Fatalf("date-filtered GetStoreOrderAnalytics failed: %v", err)
	}
	if filtered.TotalOrders != 1 || filtered.TotalRevenue != 200 || len(filtered.SalesTrends) != 1 || filtered.SalesTrends[0].Date != "2026-12-09" {
		t.Fatalf("unexpected date-filtered analytics: %+v", filtered)
	}

	// Invalid date range & invalid store ID
	if _, err := svc.GetStoreOrderAnalytics(context.Background(), dto.GetStoreOrderAnalyticsInput{StoreID: "bad-uuid"}); err == nil {
		t.Fatal("expected error for invalid store_id")
	}
	if _, err := svc.GetStoreOrderAnalytics(context.Background(), dto.GetStoreOrderAnalyticsInput{StoreID: storeID, StartDate: "2026-12-10", EndDate: "2026-12-09"}); err == nil {
		t.Fatal("expected error when end_date < start_date")
	}
}

func TestOrderService_CreateOrder_VariantInventoryAndPricing(t *testing.T) {
	ctx := context.Background()
	storeID := uuid.New().String()
	prodID := uuid.New().String()
	varAvailableID := uuid.New().String()
	varOOSID := uuid.New().String()

	makeBaseProduct := func() *productpb.Product {
		return &productpb.Product{
			Id:      prodID,
			StoreId: storeID,
			Sku:     "PARENT-SKU",
			Name:    "T-Shirt",
			Price:   100,
			Status:  "OUT_OF_STOCK",
			Variants: []*productpb.ProductVariant{
				{Id: varAvailableID, ProductId: prodID, Sku: "SHIRT-BLU-L", Price: 149.5, Status: "IN_STOCK"},
				{Id: varOOSID, ProductId: prodID, Sku: "SHIRT-RED-M", Price: 129.5, Status: "IN_STOCK"},
			},
		}
	}

	t.Run("variant with stock succeeds even when parent product status is OUT_OF_STOCK", func(t *testing.T) {
		uid := uuid.New().String()
		repo := newMockOrderRepo()
		cartClient := &mockCartClient{
			carts: map[string]*cartpb.Cart{
				uid: {
					Id: "cart-1", UserId: uid,
					Items: []*cartpb.CartItem{{ProductId: prodID, VariantId: varAvailableID, StoreId: storeID, Quantity: 2, UnitPrice: 149.5}},
				},
			},
		}
		prodClient := &mockProductClient{products: map[string]*productpb.Product{prodID: makeBaseProduct()}}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prodID + ":" + varAvailableID: {ProductId: prodID, VariantId: varAvailableID, AvailableQuantity: 40},
				prodID + ":" + varOOSID:       {ProductId: prodID, VariantId: varOOSID, AvailableQuantity: 0},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		res, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
			UserID: uid, ShippingAddress: "123 St", OrderType: "COD", IdempotencyKey: "k-var-ok",
		})
		if err != nil {
			t.Fatalf("expected variant order to succeed, got error: %v", err)
		}
		item := res.PrimaryOrder.Items[0]
		if item.VariantID != varAvailableID || item.SKU != "SHIRT-BLU-L" || item.UnitPrice != 149.5 {
			t.Fatalf("expected variant item fields (variant=%s, sku=SHIRT-BLU-L, price=149.5), got %+v", varAvailableID, item)
		}
	})

	t.Run("insufficient stock on selected variant fails even when sibling variant has stock", func(t *testing.T) {
		uid := uuid.New().String()
		repo := newMockOrderRepo()
		cartClient := &mockCartClient{
			carts: map[string]*cartpb.Cart{
				uid: {
					Id: "cart-2", UserId: uid,
					Items: []*cartpb.CartItem{{ProductId: prodID, VariantId: varOOSID, StoreId: storeID, Quantity: 1, UnitPrice: 129.5}},
				},
			},
		}
		prodClient := &mockProductClient{products: map[string]*productpb.Product{prodID: makeBaseProduct()}}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prodID + ":" + varAvailableID: {ProductId: prodID, VariantId: varAvailableID, AvailableQuantity: 40},
				prodID + ":" + varOOSID:       {ProductId: prodID, VariantId: varOOSID, AvailableQuantity: 0},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
			UserID: uid, ShippingAddress: "123 St", OrderType: "COD", IdempotencyKey: "k-var-oos",
		})
		if err == nil {
			t.Fatal("expected insufficient stock error for out-of-stock variant, got nil")
		}
	})

	t.Run("missing variantId for product with variants returns BadRequest", func(t *testing.T) {
		uid := uuid.New().String()
		repo := newMockOrderRepo()
		cartClient := &mockCartClient{
			carts: map[string]*cartpb.Cart{
				uid: {
					Id: "cart-3", UserId: uid,
					Items: []*cartpb.CartItem{{ProductId: prodID, StoreId: storeID, Quantity: 1, UnitPrice: 100}},
				},
			},
		}
		prodClient := &mockProductClient{products: map[string]*productpb.Product{prodID: makeBaseProduct()}}
		invClient := &mockInventoryClient{
			stocks: map[string]*inventorypb.StockItem{
				prodID: {ProductId: prodID, AvailableQuantity: 40},
			},
		}
		svc := service.NewOrderService(repo, cartClient, prodClient, invClient, &mockDeliveryClient{}, 5, nil)

		_, err := svc.CreateOrder(ctx, dto.CreateOrderInput{
			UserID: uid, ShippingAddress: "123 St", OrderType: "COD", IdempotencyKey: "k-var-missing",
		})
		if err == nil {
			t.Fatal("expected BadRequest when variantId is missing for varianted product, got nil")
		}
	})
}
