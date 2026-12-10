package dto

import (
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
)

type CreateOrderItemInput struct {
	ProductID string  `json:"product_id"`
	VariantID string  `json:"variant_id,omitempty"`
	StoreID   string  `json:"store_id"`
	Quantity  int     `json:"quantity"`
	UnitPrice float64 `json:"unit_price"`
}

type CreateOrderInput struct {
	UserID            string                 `json:"user_id"`
	CartID            string                 `json:"cart_id"`
	ShippingAddress   string                 `json:"shipping_address"`
	ShippingAddressID string                 `json:"shipping_address_id"`
	BillingAddressID  string                 `json:"billing_address_id"`
	Currency          string                 `json:"currency"`
	OrderType         string                 `json:"order_type,omitempty"`
	IdempotencyKey    string                 `json:"idempotency_key"`
	PlatformFee       float64                `json:"platform_fee"`
	ShippingFee       float64                `json:"shipping_fee"`
	DiscountAmount    float64                `json:"discount_amount"`
	Items             []CreateOrderItemInput `json:"items,omitempty"`
}

type CreateOrderResult struct {
	PrimaryOrder  *model.Order   `json:"primary_order"`
	Orders        []*model.Order `json:"orders"`
	ParentOrderID string         `json:"parent_order_id"`
}

type ListOrdersInput struct {
	UserID string `json:"user_id"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

type ListOrdersResult struct {
	Orders []*model.Order `json:"orders"`
	Total  int            `json:"total"`
}

type ListStoreOrdersInput struct {
	StoreID string `json:"store_id"`
	Status  string `json:"status"`
	Limit   int    `json:"limit"`
	Offset  int    `json:"offset"`
}

type GetStoreOrderAnalyticsInput struct {
	StoreID   string `json:"store_id"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
}

type OrderStatusCount struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

type TopSellingProduct struct {
	ProductID     string  `json:"product_id"`
	ProductName   string  `json:"product_name"`
	TotalQuantity int     `json:"total_quantity"`
	TotalRevenue  float64 `json:"total_revenue"`
}

type SalesTrendPoint struct {
	Date    string  `json:"date"`
	Orders  int     `json:"orders"`
	Revenue float64 `json:"revenue"`
}

type StoreOrderAnalytics struct {
	StoreID           string              `json:"store_id"`
	TotalOrders       int                 `json:"total_orders"`
	CompletedOrders   int                 `json:"completed_orders"`
	CancelledOrders   int                 `json:"cancelled_orders"`
	PendingOrders     int                 `json:"pending_orders"`
	TotalRevenue      float64             `json:"total_revenue"`
	AverageOrderValue float64             `json:"average_order_value"`
	OrdersByStatus    []OrderStatusCount  `json:"orders_by_status"`
	TopProducts       []TopSellingProduct `json:"top_products"`
	SalesTrends       []SalesTrendPoint   `json:"sales_trends"`
	ProductSales      []TopSellingProduct `json:"product_sales"`
}
