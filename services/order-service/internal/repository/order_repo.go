package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	"github.com/marees-godev/GoCart-Server/pkg/database"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
)

var (
	ErrOrderNotFound = errors.New("order not found")
)

type OrderRepository interface {
	CreateOrdersWithOutbox(
		ctx context.Context,
		orders []*model.Order,
		envelopes []*events.EventEnvelope,
		topic string,
	) error
	GetOrderByID(ctx context.Context, id string) (*model.Order, error)
	GetOrdersByIdempotencyKey(ctx context.Context, idempotencyKey string) ([]*model.Order, error)
	ListOrdersByUserID(ctx context.Context, userID string, limit, offset int) ([]*model.Order, int, error)
	ListOrdersByStoreID(ctx context.Context, storeID, status string, limit, offset int) ([]*model.Order, int, error)
	GetStoreOrderAnalytics(ctx context.Context, storeID string, startDate, endDate *time.Time) (*dto.StoreOrderAnalytics, error)
	UpdateOrderStatus(ctx context.Context, id string, status model.OrderStatus, reason ...string) (*model.Order, error)
	UpdateOrderStatusWithOutbox(ctx context.Context, id string, status model.OrderStatus, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error)
	CancelOrder(ctx context.Context, id string, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error)
	ListExpiredUnpaidOrderIDs(ctx context.Context, cutoff time.Time, limit int) ([]string, error)
	GetOrderStatusHistory(ctx context.Context, orderID string) ([]*model.OrderStatusHistory, error)
	CreateOrderWithOutbox(
		ctx context.Context,
		orderID string,
		insertOrder func(ctx context.Context, tx pgx.Tx) error,
		envelope *events.EventEnvelope,
		topic string,
	) error
}

type OrderRepo struct {
	db          *database.DB
	outboxStore *outbox.Store
}

func NewOrderRepo(db *database.DB, outboxStore *outbox.Store) *OrderRepo {
	return &OrderRepo{db: db, outboxStore: outboxStore}
}

func (r *OrderRepo) CreateOrdersWithOutbox(
	ctx context.Context,
	orders []*model.Order,
	envelopes []*events.EventEnvelope,
	topic string,
) error {
	return r.db.WithTransaction(ctx, func(tx pgx.Tx) error {
		for _, order := range orders {
			insertOrderQuery := `
				INSERT INTO orders (
					id, order_number, parent_order_id, user_id, store_id,
					subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
					currency, payment_status, status, order_type, shipping_address, billing_address,
					shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at
				) VALUES (
					$1, $2, $3, $4, $5,
					$6, $7, $8, $9, $10, $11,
					$12, $13, $14, $15, $16,
					$17, $18, $19, $20, $21, $22
				)`

			var parentID any
			if order.ParentOrderID != nil && *order.ParentOrderID != "" {
				parentID = *order.ParentOrderID
			}
			var shipAddrID any
			if order.ShippingAddressID != nil && *order.ShippingAddressID != "" {
				shipAddrID = *order.ShippingAddressID
			}
			var billAddrID any
			if order.BillingAddressID != nil && *order.BillingAddressID != "" {
				billAddrID = *order.BillingAddressID
			}
			var idempKey any
			if order.IdempotencyKey != nil && *order.IdempotencyKey != "" {
				idempKey = *order.IdempotencyKey
			}

			shippingJSON := strings.TrimSpace(order.ShippingAddress)
			if shippingJSON == "" {
				shippingJSON = "{}"
			} else if !json.Valid([]byte(shippingJSON)) {
				b, _ := json.Marshal(map[string]string{"address": shippingJSON})
				shippingJSON = string(b)
			}
			billingJSON := strings.TrimSpace(order.BillingAddress)
			if billingJSON == "" {
				billingJSON = "{}"
			} else if !json.Valid([]byte(billingJSON)) {
				b, _ := json.Marshal(map[string]string{"address": billingJSON})
				billingJSON = string(b)
			}

			_, err := tx.Exec(ctx, insertOrderQuery,
				order.ID, order.OrderNumber, parentID, order.UserID, order.StoreID,
				order.Subtotal, order.TaxAmount, order.PlatformFee, order.ShippingFee, order.DiscountAmount, order.TotalAmount,
				order.Currency, string(order.PaymentStatus), string(order.Status), string(model.NormalizeOrderType(string(order.OrderType))), shippingJSON, billingJSON,
				shipAddrID, billAddrID, idempKey, order.CreatedAt, order.UpdatedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to insert order %s: %w", order.ID, err)
			}

			insertItemQuery := `
				INSERT INTO order_items (
					id, order_id, product_id, variant_id, store_id, sku,
					product_name, quantity, unit_price, tax, discount, total_price
				) VALUES (
					$1, $2, $3, $4, $5, $6,
					$7, $8, $9, $10, $11, $12
				)`

			for _, item := range order.Items {
				var variantID *string
				if strings.TrimSpace(item.VariantID) != "" {
					v := strings.TrimSpace(item.VariantID)
					variantID = &v
				}
				_, err := tx.Exec(ctx, insertItemQuery,
					item.ID, item.OrderID, item.ProductID, variantID, item.StoreID, item.SKU,
					item.ProductName, item.Quantity, item.UnitPrice, item.Tax, item.Discount, item.TotalPrice,
				)
				if err != nil {
					return fmt.Errorf("failed to insert order item %s for order %s: %w", item.ID, order.ID, err)
				}
			}

			insertHistoryQuery := `
				INSERT INTO order_status_history (
					order_id, from_status, to_status, reason, changed_by, created_at
				) VALUES ($1, NULL, $2, $3, $4, $5)`

			_, err = tx.Exec(ctx, insertHistoryQuery,
				order.ID, string(order.Status), "Order created", order.UserID, order.CreatedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to insert initial order status history for order %s: %w", order.ID, err)
			}
		}

		for _, env := range envelopes {
			payload, err := env.Marshal()
			if err != nil {
				return fmt.Errorf("failed to marshal outbox event: %w", err)
			}

			evtTopic := topic
			if env.EventType == events.EventTypeProductPurchased {
				evtTopic = events.TopicCustomerActivity
			}

			evt := &outbox.Event{
				AggregateType: "order",
				AggregateID:   env.AggregateID,
				EventType:     env.EventType,
				Payload:       payload,
				Topic:         evtTopic,
			}

			if err := r.outboxStore.Insert(ctx, tx, evt); err != nil {
				return fmt.Errorf("failed to insert outbox event: %w", err)
			}
		}

		return nil
	})
}

func (r *OrderRepo) CreateOrderWithOutbox(
	ctx context.Context,
	orderID string,
	insertOrder func(ctx context.Context, tx pgx.Tx) error,
	envelope *events.EventEnvelope,
	topic string,
) error {
	return r.db.WithTransaction(ctx, func(tx pgx.Tx) error {
		if err := insertOrder(ctx, tx); err != nil {
			return err
		}

		payload, err := envelope.Marshal()
		if err != nil {
			return err
		}

		evt := &outbox.Event{
			AggregateType: "order",
			AggregateID:   orderID,
			EventType:     envelope.EventType,
			Payload:       payload,
			Topic:         topic,
		}

		return r.outboxStore.Insert(ctx, tx, evt)
	})
}

func (r *OrderRepo) GetOrderByID(ctx context.Context, id string) (*model.Order, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrOrderNotFound
	}

	var query string
	if _, err := uuid.Parse(id); err == nil {
		query = `
			SELECT 
				id, order_number, parent_order_id, user_id, store_id,
				subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
				currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
				shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at
			FROM orders
			WHERE id = $1 OR parent_order_id = $1
			ORDER BY created_at ASC
			LIMIT 1`
	} else {
		query = `
			SELECT 
				id, order_number, parent_order_id, user_id, store_id,
				subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
				currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
				shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at
			FROM orders
			WHERE order_number = $1
			LIMIT 1`
	}

	var o model.Order
	var parentID, shipAddrID, billAddrID, idempKey *string
	var shipAddrStr, billAddrStr *string

	err := r.db.Pool.QueryRow(ctx, query, id).Scan(
		&o.ID, &o.OrderNumber, &parentID, &o.UserID, &o.StoreID,
		&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
		&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
		&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrderNotFound
		}
		return nil, fmt.Errorf("failed to query order: %w", err)
	}

	o.ParentOrderID = parentID
	o.ShippingAddressID = shipAddrID
	o.BillingAddressID = billAddrID
	o.IdempotencyKey = idempKey
	if shipAddrStr != nil {
		o.ShippingAddress = *shipAddrStr
	}
	if billAddrStr != nil {
		o.BillingAddress = *billAddrStr
	}

	items, err := r.getItemsByOrderID(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	o.Items = items

	return &o, nil
}

func (r *OrderRepo) GetOrdersByIdempotencyKey(ctx context.Context, idempotencyKey string) ([]*model.Order, error) {
	query := `
		SELECT id, parent_order_id, user_id
		FROM orders
		WHERE idempotency_key = $1`

	var orderID string
	var parentID *string
	var userID string
	err := r.db.Pool.QueryRow(ctx, query, idempotencyKey).Scan(&orderID, &parentID, &userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrderNotFound
		}
		return nil, fmt.Errorf("failed to query order by idempotency key: %w", err)
	}

	if parentID != nil && *parentID != "" {
		ordersQuery := `
			SELECT 
				id, order_number, parent_order_id, user_id, store_id,
				subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
				currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
				shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at
			FROM orders
			WHERE parent_order_id = $1
			ORDER BY created_at ASC`

		rows, err := r.db.Pool.Query(ctx, ordersQuery, *parentID)
		if err != nil {
			return nil, fmt.Errorf("failed to query orders by parent_order_id: %w", err)
		}
		defer rows.Close()

		orders := make([]*model.Order, 0)
		for rows.Next() {
			var o model.Order
			var pID, shipAddrID, billAddrID, idempKey *string
			var shipAddrStr, billAddrStr *string

			if err := rows.Scan(
				&o.ID, &o.OrderNumber, &pID, &o.UserID, &o.StoreID,
				&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
				&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
				&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
			); err != nil {
				return nil, fmt.Errorf("failed to scan order row: %w", err)
			}

			o.ParentOrderID = pID
			o.ShippingAddressID = shipAddrID
			o.BillingAddressID = billAddrID
			o.IdempotencyKey = idempKey
			if shipAddrStr != nil {
				o.ShippingAddress = *shipAddrStr
			}
			if billAddrStr != nil {
				o.BillingAddress = *billAddrStr
			}
			orders = append(orders, &o)
		}

		for _, o := range orders {
			items, err := r.getItemsByOrderID(ctx, o.ID)
			if err != nil {
				return nil, err
			}
			o.Items = items
		}

		if len(orders) > 0 {
			return orders, nil
		}
	}

	singleOrder, err := r.GetOrderByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	return []*model.Order{singleOrder}, nil
}

func (r *OrderRepo) ListOrdersByUserID(ctx context.Context, userID string, limit, offset int) ([]*model.Order, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	countQuery := `SELECT COUNT(*) FROM orders WHERE user_id = $1`
	var total int
	if err := r.db.Pool.QueryRow(ctx, countQuery, userID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count orders for user: %w", err)
	}

	query := `
		SELECT 
			id, order_number, parent_order_id, user_id, store_id,
			subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
			currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
			shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at
		FROM orders
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3`

	rows, err := r.db.Pool.Query(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query orders for user: %w", err)
	}
	defer rows.Close()

	orders := make([]*model.Order, 0)
	for rows.Next() {
		var o model.Order
		var parentID, shipAddrID, billAddrID, idempKey *string
		var shipAddrStr, billAddrStr *string

		if err := rows.Scan(
			&o.ID, &o.OrderNumber, &parentID, &o.UserID, &o.StoreID,
			&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
			&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
			&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("failed to scan order row: %w", err)
		}

		o.ParentOrderID = parentID
		o.ShippingAddressID = shipAddrID
		o.BillingAddressID = billAddrID
		o.IdempotencyKey = idempKey
		if shipAddrStr != nil {
			o.ShippingAddress = *shipAddrStr
		}
		if billAddrStr != nil {
			o.BillingAddress = *billAddrStr
		}
		orders = append(orders, &o)
	}

	for _, o := range orders {
		items, err := r.getItemsByOrderID(ctx, o.ID)
		if err != nil {
			return nil, 0, err
		}
		o.Items = items
	}

	return orders, total, nil
}

func (r *OrderRepo) ListOrdersByStoreID(ctx context.Context, storeID, status string, limit, offset int) ([]*model.Order, int, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	whereClause := `(o.store_id = $1 OR EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id AND oi.store_id = $1))`
	args := []any{storeID}
	if strings.TrimSpace(status) != "" {
		whereClause += ` AND o.status = $2::order_status`
		args = append(args, strings.TrimSpace(status))
	}

	countQuery := `SELECT COUNT(*) FROM orders o WHERE ` + whereClause
	var total int
	if err := r.db.Pool.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count orders for store: %w", err)
	}

	limitIdx := len(args) + 1
	offsetIdx := len(args) + 2
	query := fmt.Sprintf(`
		SELECT
			o.id, o.order_number, o.parent_order_id, o.user_id, COALESCE(o.store_id::text, ''),
			o.subtotal, o.tax_amount, o.platform_fee, o.shipping_fee, o.discount_amount, o.total_amount,
			o.currency, o.payment_status, o.status, o.order_type, o.shipping_address::text, o.billing_address::text,
			o.shipping_address_id, o.billing_address_id, o.idempotency_key, o.created_at, o.updated_at
		FROM orders o
		WHERE %s
		ORDER BY o.created_at DESC
		LIMIT $%d OFFSET $%d`, whereClause, limitIdx, offsetIdx)

	queryArgs := append(args, limit, offset)
	rows, err := r.db.Pool.Query(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query orders for store: %w", err)
	}
	defer rows.Close()

	orders := make([]*model.Order, 0)
	for rows.Next() {
		var o model.Order
		var parentID, shipAddrID, billAddrID, idempKey *string
		var shipAddrStr, billAddrStr *string

		if err := rows.Scan(
			&o.ID, &o.OrderNumber, &parentID, &o.UserID, &o.StoreID,
			&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
			&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
			&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("failed to scan store order row: %w", err)
		}

		o.ParentOrderID = parentID
		o.ShippingAddressID = shipAddrID
		o.BillingAddressID = billAddrID
		o.IdempotencyKey = idempKey
		if shipAddrStr != nil {
			o.ShippingAddress = *shipAddrStr
		}
		if billAddrStr != nil {
			o.BillingAddress = *billAddrStr
		}
		orders = append(orders, &o)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating store order rows: %w", err)
	}

	for _, o := range orders {
		items, err := r.getItemsByOrderID(ctx, o.ID)
		if err != nil {
			return nil, 0, err
		}
		o.Items = items
	}

	return orders, total, nil
}

func (r *OrderRepo) GetStoreOrderAnalytics(ctx context.Context, storeID string, startDate, endDate *time.Time) (*dto.StoreOrderAnalytics, error) {
	whereClause := `(o.store_id = $1 OR EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id AND oi.store_id = $1))`
	args := []any{storeID}
	if startDate != nil {
		args = append(args, *startDate)
		whereClause += fmt.Sprintf(` AND o.created_at >= $%d`, len(args))
	}
	if endDate != nil {
		args = append(args, *endDate)
		whereClause += fmt.Sprintf(` AND o.created_at <= $%d`, len(args))
	}

	const successfulSaleCond = `o.status NOT IN ('CREATED', 'PENDING_PAYMENT', 'PAYMENT_FAILED', 'CANCELLED', 'RETURNED', 'REFUNDED')
		AND o.payment_status NOT IN ('FAILED', 'REFUNDED')
		AND (o.payment_status = 'PAID' OR o.status IN ('PAID', 'CONFIRMED', 'PROCESSING', 'SHIPPED', 'OUT_FOR_DELIVERY', 'DELIVERED'))`

	summaryQuery := fmt.Sprintf(`
		SELECT
			COUNT(*)::int AS total_orders,
			COUNT(*) FILTER (WHERE o.status = 'DELIVERED')::int AS completed_orders,
			COUNT(*) FILTER (WHERE o.status = 'CANCELLED')::int AS cancelled_orders,
			COUNT(*) FILTER (WHERE o.status IN ('CREATED', 'PENDING_PAYMENT', 'PAID', 'CONFIRMED', 'PROCESSING', 'SHIPPED', 'OUT_FOR_DELIVERY'))::int AS pending_orders,
			COALESCE(SUM(CASE WHEN %s THEN COALESCE(store_items.store_revenue, 0) ELSE 0 END), 0)::float8 AS total_revenue,
			COALESCE(AVG(CASE WHEN %s THEN store_items.store_revenue END), 0)::float8 AS avg_order_value
		FROM orders o
		LEFT JOIN LATERAL (
			SELECT SUM(oi.total_price) AS store_revenue
			FROM order_items oi
			WHERE oi.order_id = o.id AND oi.store_id = $1
		) store_items ON TRUE
		WHERE %s`, successfulSaleCond, successfulSaleCond, whereClause)

	analytics := &dto.StoreOrderAnalytics{
		StoreID:        storeID,
		OrdersByStatus: make([]dto.OrderStatusCount, 0),
		TopProducts:    make([]dto.TopSellingProduct, 0),
		SalesTrends:    make([]dto.SalesTrendPoint, 0),
		ProductSales:   make([]dto.TopSellingProduct, 0),
	}

	if err := r.db.Pool.QueryRow(ctx, summaryQuery, args...).Scan(
		&analytics.TotalOrders,
		&analytics.CompletedOrders,
		&analytics.CancelledOrders,
		&analytics.PendingOrders,
		&analytics.TotalRevenue,
		&analytics.AverageOrderValue,
	); err != nil {
		return nil, fmt.Errorf("failed to query store order analytics summary: %w", err)
	}

	statusQuery := fmt.Sprintf(`
		SELECT o.status::text, COUNT(*)::int
		FROM orders o
		WHERE %s
		GROUP BY o.status
		ORDER BY COUNT(*) DESC`, whereClause)
	statusRows, err := r.db.Pool.Query(ctx, statusQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query store order status breakdown: %w", err)
	}
	defer statusRows.Close()
	for statusRows.Next() {
		var sc dto.OrderStatusCount
		if err := statusRows.Scan(&sc.Status, &sc.Count); err != nil {
			return nil, fmt.Errorf("failed to scan order status count: %w", err)
		}
		analytics.OrdersByStatus = append(analytics.OrdersByStatus, sc)
	}

	itemWhere := fmt.Sprintf(`oi.store_id = $1 AND %s`, successfulSaleCond)
	itemArgs := []any{storeID}
	if startDate != nil {
		itemArgs = append(itemArgs, *startDate)
		itemWhere += fmt.Sprintf(` AND o.created_at >= $%d`, len(itemArgs))
	}
	if endDate != nil {
		itemArgs = append(itemArgs, *endDate)
		itemWhere += fmt.Sprintf(` AND o.created_at <= $%d`, len(itemArgs))
	}

	topQuery := fmt.Sprintf(`
		SELECT
			oi.product_id::text,
			COALESCE(MAX(oi.product_name), ''),
			COALESCE(SUM(oi.quantity), 0)::int,
			COALESCE(SUM(oi.total_price), 0)::float8
		FROM order_items oi
		JOIN orders o ON o.id = oi.order_id
		WHERE %s
		GROUP BY oi.product_id
		ORDER BY SUM(oi.total_price) DESC`, itemWhere)
	topRows, err := r.db.Pool.Query(ctx, topQuery, itemArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to query top selling products: %w", err)
	}
	defer topRows.Close()
	for topRows.Next() {
		var tp dto.TopSellingProduct
		if err := topRows.Scan(&tp.ProductID, &tp.ProductName, &tp.TotalQuantity, &tp.TotalRevenue); err != nil {
			return nil, fmt.Errorf("failed to scan top selling product: %w", err)
		}
		analytics.ProductSales = append(analytics.ProductSales, tp)
		if len(analytics.TopProducts) < 10 {
			analytics.TopProducts = append(analytics.TopProducts, tp)
		}
	}

	trendQuery := fmt.Sprintf(`
		SELECT
			TO_CHAR((o.created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD') AS sale_date,
			COUNT(*)::int AS orders_count,
			COALESCE(SUM(CASE WHEN %s THEN COALESCE(store_items.store_revenue, 0) ELSE 0 END), 0)::float8 AS revenue
		FROM orders o
		LEFT JOIN LATERAL (
			SELECT SUM(oi.total_price) AS store_revenue
			FROM order_items oi
			WHERE oi.order_id = o.id AND oi.store_id = $1
		) store_items ON TRUE
		WHERE %s
		GROUP BY (o.created_at AT TIME ZONE 'UTC')::date
		ORDER BY (o.created_at AT TIME ZONE 'UTC')::date ASC`, successfulSaleCond, whereClause)
	trendRows, err := r.db.Pool.Query(ctx, trendQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query store sales trends: %w", err)
	}
	defer trendRows.Close()
	for trendRows.Next() {
		var pt dto.SalesTrendPoint
		if err := trendRows.Scan(&pt.Date, &pt.Orders, &pt.Revenue); err != nil {
			return nil, fmt.Errorf("failed to scan sales trend point: %w", err)
		}
		analytics.SalesTrends = append(analytics.SalesTrends, pt)
	}

	return analytics, nil
}

func (r *OrderRepo) UpdateOrderStatus(ctx context.Context, id string, status model.OrderStatus, reason ...string) (*model.Order, error) {
	return r.UpdateOrderStatusWithOutbox(ctx, id, status, nil, "", reason...)
}

func (r *OrderRepo) UpdateOrderStatusWithOutbox(
	ctx context.Context,
	id string,
	status model.OrderStatus,
	envelope *events.EventEnvelope,
	topic string,
	reason ...string,
) (*model.Order, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrOrderNotFound
	}

	var updatedOrder *model.Order
	reasonText := ""
	if len(reason) > 0 {
		reasonText = reason[0]
	}

	err := r.db.WithTransaction(ctx, func(tx pgx.Tx) error {
		var selectQuery string
		if _, err := uuid.Parse(id); err == nil {
			selectQuery = `
				SELECT id, status, payment_status, order_type, parent_order_id
				FROM orders
				WHERE id = $1 OR parent_order_id = $1
				ORDER BY created_at ASC
				LIMIT 1
				FOR UPDATE`
		} else {
			selectQuery = `
				SELECT id, status, payment_status, order_type, parent_order_id
				FROM orders
				WHERE order_number = $1
				LIMIT 1
				FOR UPDATE`
		}

		var targetID string
		var currentStatus model.OrderStatus
		var paymentStatus model.PaymentStatus
		var orderType model.OrderType
		var parentOrderID *string
		err := tx.QueryRow(ctx, selectQuery, id).Scan(&targetID, &currentStatus, &paymentStatus, &orderType, &parentOrderID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrOrderNotFound
			}
			return fmt.Errorf("failed to lock order for update: %w", err)
		}

		newPaymentStatus := paymentStatus
		switch status {
		case model.OrderStatusPaid:
			newPaymentStatus = model.PaymentStatusPaid
		case model.OrderStatusConfirmed:
			if orderType != model.OrderTypeCOD {
				newPaymentStatus = model.PaymentStatusPaid
			}
		case model.OrderStatusPaymentFailed:
			newPaymentStatus = model.PaymentStatusFailed
		case model.OrderStatusRefunded:
			newPaymentStatus = model.PaymentStatusRefunded
		case model.OrderStatusPendingPayment:
			newPaymentStatus = model.PaymentStatusPending
		}

		if currentStatus == status && paymentStatus == newPaymentStatus {
			var o model.Order
			var parentID, shipAddrID, billAddrID, idempKey *string
			var shipAddrStr, billAddrStr *string
			readQuery := `
				SELECT id, order_number, parent_order_id, user_id, store_id,
					subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
					currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
					shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at
				FROM orders WHERE id = $1`
			err = tx.QueryRow(ctx, readQuery, targetID).Scan(
				&o.ID, &o.OrderNumber, &parentID, &o.UserID, &o.StoreID,
				&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
				&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
				&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to read order: %w", err)
			}
			o.ParentOrderID = parentID
			o.ShippingAddressID = shipAddrID
			o.BillingAddressID = billAddrID
			o.IdempotencyKey = idempKey
			if shipAddrStr != nil {
				o.ShippingAddress = *shipAddrStr
			}
			if billAddrStr != nil {
				o.BillingAddress = *billAddrStr
			}
			updatedOrder = &o
			return nil
		}

		if !model.IsValidTransition(currentStatus, status) {
			return appErrors.BadRequest(fmt.Sprintf("invalid order status transition from %s to %s", currentStatus, status))
		}

		if status == model.OrderStatusConfirmed {
			if orderType != model.OrderTypeCOD && paymentStatus != model.PaymentStatusPaid {
				return appErrors.FailedPrecondition(fmt.Sprintf("cannot confirm order: payment status must be PAID (current payment status: %s)", paymentStatus))
			}
		}

		query := `
			UPDATE orders
			SET status = $1, payment_status = $2, updated_at = NOW()
			WHERE id = $3
			RETURNING 
				id, order_number, parent_order_id, user_id, store_id,
				subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
				currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
				shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at`

		var o model.Order
		var parentID, shipAddrID, billAddrID, idempKey *string
		var shipAddrStr, billAddrStr *string

		err = tx.QueryRow(ctx, query, string(status), string(newPaymentStatus), targetID).Scan(
			&o.ID, &o.OrderNumber, &parentID, &o.UserID, &o.StoreID,
			&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
			&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
			&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("failed to update order status: %w", err)
		}

		if parentOrderID != nil && *parentOrderID != "" {
			_, _ = tx.Exec(ctx, `
				UPDATE orders
				SET status = $1, payment_status = $2, updated_at = NOW()
				WHERE (parent_order_id = $3 OR id = $3) AND id != $4`,
				string(status), string(newPaymentStatus), *parentOrderID, targetID,
			)
		} else {
			_, _ = tx.Exec(ctx, `
				UPDATE orders
				SET status = $1, payment_status = $2, updated_at = NOW()
				WHERE parent_order_id = $3`,
				string(status), string(newPaymentStatus), targetID,
			)
		}

		o.ParentOrderID = parentID
		o.ShippingAddressID = shipAddrID
		o.BillingAddressID = billAddrID
		o.IdempotencyKey = idempKey
		if shipAddrStr != nil {
			o.ShippingAddress = *shipAddrStr
		}
		if billAddrStr != nil {
			o.BillingAddress = *billAddrStr
		}

		historyQuery := `
			INSERT INTO order_status_history (
				order_id, from_status, to_status, reason, created_at
			) VALUES ($1, $2, $3, $4, NOW())`

		var rVal any
		if reasonText != "" {
			rVal = reasonText
		}

		if _, err := tx.Exec(ctx, historyQuery, targetID, string(currentStatus), string(status), rVal); err != nil {
			return fmt.Errorf("failed to insert order status history: %w", err)
		}

		if envelope != nil && r.outboxStore != nil {
			payload, err := envelope.Marshal()
			if err != nil {
				return fmt.Errorf("failed to marshal order status outbox event: %w", err)
			}
			evt := &outbox.Event{
				AggregateType: "order",
				AggregateID:   targetID,
				EventType:     envelope.EventType,
				Payload:       payload,
				Topic:         topic,
			}
			if err := r.outboxStore.Insert(ctx, tx, evt); err != nil {
				return fmt.Errorf("failed to insert order status outbox event: %w", err)
			}
		}

		updatedOrder = &o
		return nil
	})
	if err != nil {
		return nil, err
	}

	items, err := r.getItemsByOrderID(ctx, updatedOrder.ID)
	if err != nil {
		return nil, err
	}
	updatedOrder.Items = items

	return updatedOrder, nil
}

func (r *OrderRepo) getItemsByOrderID(ctx context.Context, orderID string) ([]model.OrderItem, error) {
	query := `
		SELECT id, order_id, product_id, COALESCE(variant_id::text, ''), store_id, sku, product_name, quantity, unit_price, tax, discount, total_price
		FROM order_items
		WHERE order_id = $1`

	rows, err := r.db.Pool.Query(ctx, query, orderID)
	if err != nil {
		return nil, fmt.Errorf("failed to query order items: %w", err)
	}
	defer rows.Close()

	items := make([]model.OrderItem, 0)
	for rows.Next() {
		var it model.OrderItem
		if err := rows.Scan(
			&it.ID, &it.OrderID, &it.ProductID, &it.VariantID, &it.StoreID, &it.SKU,
			&it.ProductName, &it.Quantity, &it.UnitPrice, &it.Tax, &it.Discount, &it.TotalPrice,
		); err != nil {
			return nil, fmt.Errorf("failed to scan order item row: %w", err)
		}
		items = append(items, it)
	}
	return items, nil
}

func (r *OrderRepo) CancelOrder(ctx context.Context, id string, envelope *events.EventEnvelope, topic string, reason ...string) (*model.Order, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrOrderNotFound
	}

	var updatedOrder *model.Order
	reasonText := ""
	if len(reason) > 0 {
		reasonText = reason[0]
	}

	err := r.db.WithTransaction(ctx, func(tx pgx.Tx) error {
		var selectQuery string
		if _, err := uuid.Parse(id); err == nil {
			selectQuery = `
				SELECT id, status, parent_order_id
				FROM orders
				WHERE id = $1 OR parent_order_id = $1
				ORDER BY created_at ASC
				LIMIT 1
				FOR UPDATE`
		} else {
			selectQuery = `
				SELECT id, status, parent_order_id
				FROM orders
				WHERE order_number = $1
				LIMIT 1
				FOR UPDATE`
		}

		var targetID string
		var currentStatus model.OrderStatus
		var parentOrderID *string
		err := tx.QueryRow(ctx, selectQuery, id).Scan(&targetID, &currentStatus, &parentOrderID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrOrderNotFound
			}
			return fmt.Errorf("failed to lock order for cancellation: %w", err)
		}

		if currentStatus == model.OrderStatusCancelled {
			return appErrors.BadRequest("order is already cancelled")
		}
		if !model.CanCancel(currentStatus) {
			return appErrors.BadRequest(fmt.Sprintf("cannot cancel order in %s status", currentStatus))
		}

		query := `
			UPDATE orders
			SET status = $1, updated_at = NOW()
			WHERE id = $2
			RETURNING 
				id, order_number, parent_order_id, user_id, store_id,
				subtotal, tax_amount, platform_fee, shipping_fee, discount_amount, total_amount,
				currency, payment_status, status, order_type, shipping_address::text, billing_address::text,
				shipping_address_id, billing_address_id, idempotency_key, created_at, updated_at`

		var o model.Order
		var parentID, shipAddrID, billAddrID, idempKey *string
		var shipAddrStr, billAddrStr *string

		err = tx.QueryRow(ctx, query, string(model.OrderStatusCancelled), targetID).Scan(
			&o.ID, &o.OrderNumber, &parentID, &o.UserID, &o.StoreID,
			&o.Subtotal, &o.TaxAmount, &o.PlatformFee, &o.ShippingFee, &o.DiscountAmount, &o.TotalAmount,
			&o.Currency, &o.PaymentStatus, &o.Status, &o.OrderType, &shipAddrStr, &billAddrStr,
			&shipAddrID, &billAddrID, &idempKey, &o.CreatedAt, &o.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("failed to cancel order: %w", err)
		}

		if parentOrderID != nil && *parentOrderID != "" {
			_, _ = tx.Exec(ctx, `
				UPDATE orders
				SET status = $1, updated_at = NOW()
				WHERE parent_order_id = $2 AND id != $3`,
				string(model.OrderStatusCancelled), *parentOrderID, targetID,
			)
		}

		o.ParentOrderID = parentID
		o.ShippingAddressID = shipAddrID
		o.BillingAddressID = billAddrID
		o.IdempotencyKey = idempKey
		if shipAddrStr != nil {
			o.ShippingAddress = *shipAddrStr
		}
		if billAddrStr != nil {
			o.BillingAddress = *billAddrStr
		}

		historyQuery := `
			INSERT INTO order_status_history (
				order_id, from_status, to_status, reason, created_at
			) VALUES ($1, $2, $3, $4, NOW())`

		var rVal any
		if reasonText != "" {
			rVal = reasonText
		}

		if _, err := tx.Exec(ctx, historyQuery, targetID, string(currentStatus), string(model.OrderStatusCancelled), rVal); err != nil {
			return fmt.Errorf("failed to insert order status history for cancel: %w", err)
		}

		if envelope != nil && r.outboxStore != nil {
			payload, err := envelope.Marshal()
			if err != nil {
				return fmt.Errorf("failed to marshal cancellation outbox event: %w", err)
			}
			evt := &outbox.Event{
				AggregateType: "order",
				AggregateID:   targetID,
				EventType:     envelope.EventType,
				Payload:       payload,
				Topic:         topic,
			}
			if err := r.outboxStore.Insert(ctx, tx, evt); err != nil {
				return fmt.Errorf("failed to insert cancellation outbox event: %w", err)
			}
		}

		updatedOrder = &o
		return nil
	})
	if err != nil {
		return nil, err
	}

	items, err := r.getItemsByOrderID(ctx, updatedOrder.ID)
	if err != nil {
		return nil, err
	}
	updatedOrder.Items = items

	return updatedOrder, nil
}

func (r *OrderRepo) GetOrderStatusHistory(ctx context.Context, orderID string) ([]*model.OrderStatusHistory, error) {
	query := `
		SELECT id, order_id, from_status, to_status, COALESCE(reason, ''), COALESCE(changed_by, ''), created_at
		FROM order_status_history
		WHERE order_id = $1
		ORDER BY created_at ASC`

	rows, err := r.db.Pool.Query(ctx, query, orderID)
	if err != nil {
		return nil, fmt.Errorf("failed to query order status history: %w", err)
	}
	defer rows.Close()

	history := make([]*model.OrderStatusHistory, 0)
	for rows.Next() {
		var h model.OrderStatusHistory
		var fromStatus *string
		if err := rows.Scan(
			&h.ID, &h.OrderID, &fromStatus, &h.ToStatus, &h.Reason, &h.ChangedBy, &h.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan order status history row: %w", err)
		}
		if fromStatus != nil {
			fs := model.OrderStatus(*fromStatus)
			h.FromStatus = &fs
		}
		history = append(history, &h)
	}

	return history, nil
}

func (r *OrderRepo) ListExpiredUnpaidOrderIDs(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 100
	}
	query := `
		SELECT id
		FROM orders
		WHERE order_type = 'ONLINE'
		  AND status IN ('PENDING_PAYMENT', 'PAYMENT_FAILED')
		  AND created_at <= $1
		ORDER BY created_at ASC
		LIMIT $2`

	rows, err := r.db.Pool.Query(ctx, query, cutoff, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to list expired unpaid orders: %w", err)
	}
	defer rows.Close()

	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan expired order id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}
