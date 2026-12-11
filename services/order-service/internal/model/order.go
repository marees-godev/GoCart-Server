package model

import (
	"strings"
	"time"
)

type OrderStatus string

const (
	OrderStatusCreated         OrderStatus = "CREATED"
	OrderStatusPendingPayment  OrderStatus = "PENDING_PAYMENT"
	OrderStatusPaid            OrderStatus = "PAID"
	OrderStatusConfirmed       OrderStatus = "CONFIRMED"
	OrderStatusProcessing      OrderStatus = "PROCESSING"
	OrderStatusShipped         OrderStatus = "SHIPPED"
	OrderStatusOutForDelivery  OrderStatus = "OUT_FOR_DELIVERY"
	OrderStatusDelivered       OrderStatus = "DELIVERED"
	OrderStatusPaymentFailed   OrderStatus = "PAYMENT_FAILED"
	OrderStatusCancelled       OrderStatus = "CANCELLED"
	OrderStatusReturnRequested OrderStatus = "RETURN_REQUESTED"
	OrderStatusReturned        OrderStatus = "RETURNED"
	OrderStatusRefunded        OrderStatus = "REFUNDED"
)

func (s OrderStatus) IsValid() bool {
	switch s {
	case OrderStatusCreated,
		OrderStatusPendingPayment,
		OrderStatusPaid,
		OrderStatusConfirmed,
		OrderStatusProcessing,
		OrderStatusShipped,
		OrderStatusOutForDelivery,
		OrderStatusDelivered,
		OrderStatusPaymentFailed,
		OrderStatusCancelled,
		OrderStatusReturnRequested,
		OrderStatusReturned,
		OrderStatusRefunded:
		return true
	default:
		return false
	}
}

var ValidStateTransitions = map[OrderStatus][]OrderStatus{
	OrderStatusCreated: {
		OrderStatusPendingPayment,
		OrderStatusPaid,
		OrderStatusConfirmed,
		OrderStatusPaymentFailed,
		OrderStatusCancelled,
	},
	OrderStatusPendingPayment: {
		OrderStatusPaid,
		OrderStatusPaymentFailed,
		OrderStatusCancelled,
	},
	OrderStatusPaymentFailed: {
		OrderStatusPendingPayment,
		OrderStatusPaid,
		OrderStatusCancelled,
	},
	OrderStatusPaid: {
		OrderStatusConfirmed,
		OrderStatusProcessing,
		OrderStatusShipped,
		OrderStatusOutForDelivery,
		OrderStatusDelivered,
		OrderStatusCancelled,
	},
	OrderStatusConfirmed: {
		OrderStatusProcessing,
		OrderStatusShipped,
		OrderStatusOutForDelivery,
		OrderStatusDelivered,
		OrderStatusCancelled,
	},
	OrderStatusProcessing: {
		OrderStatusShipped,
		OrderStatusOutForDelivery,
		OrderStatusDelivered,
		OrderStatusCancelled,
	},
	OrderStatusShipped: {
		OrderStatusOutForDelivery,
		OrderStatusDelivered,
		OrderStatusCancelled,
	},
	OrderStatusOutForDelivery: {
		OrderStatusDelivered,
		OrderStatusCancelled,
	},
	OrderStatusDelivered: {
		OrderStatusReturnRequested,
	},
	OrderStatusReturnRequested: {
		OrderStatusReturned,
		OrderStatusRefunded,
	},
	OrderStatusReturned: {
		OrderStatusRefunded,
	},
}

func IsValidTransition(current, next OrderStatus) bool {
	if !current.IsValid() || !next.IsValid() {
		return false
	}
	if current == next {
		return true
	}
	allowed, exists := ValidStateTransitions[current]
	if !exists {
		return false
	}
	for _, s := range allowed {
		if s == next {
			return true
		}
	}
	return false
}

func CanCancel(current OrderStatus) bool {
	switch current {
	case OrderStatusCreated,
		OrderStatusPendingPayment,
		OrderStatusPaymentFailed,
		OrderStatusPaid,
		OrderStatusConfirmed,
		OrderStatusProcessing:
		return true
	default:
		return false
	}
}

func CanMerchantCancel(current OrderStatus, paymentStatus ...PaymentStatus) bool {
	ps := PaymentStatusPending
	if len(paymentStatus) > 0 {
		ps = paymentStatus[0]
	}
	return CanMerchantCancelOrder(current, ps)
}

func CanMerchantCancelOrder(status OrderStatus, paymentStatus PaymentStatus) bool {
	if status == OrderStatusConfirmed ||
		status == OrderStatusProcessing ||
		status == OrderStatusShipped ||
		status == OrderStatusOutForDelivery ||
		status == OrderStatusDelivered ||
		status == OrderStatusCancelled {
		return false
	}
	return paymentStatus == PaymentStatusPaid || status == OrderStatusPaid
}

type OrderStatusHistory struct {
	ID         string       `json:"id" db:"id"`
	OrderID    string       `json:"order_id" db:"order_id"`
	FromStatus *OrderStatus `json:"from_status,omitempty" db:"from_status"`
	ToStatus   OrderStatus  `json:"to_status" db:"to_status"`
	Reason     string       `json:"reason,omitempty" db:"reason"`
	ChangedBy  string       `json:"changed_by,omitempty" db:"changed_by"`
	CreatedAt  time.Time    `json:"created_at" db:"created_at"`
}

type PaymentStatus string

const (
	PaymentStatusPending  PaymentStatus = "PENDING"
	PaymentStatusPaid     PaymentStatus = "PAID"
	PaymentStatusFailed   PaymentStatus = "FAILED"
	PaymentStatusRefunded PaymentStatus = "REFUNDED"
)

func (p PaymentStatus) IsValid() bool {
	switch p {
	case PaymentStatusPending, PaymentStatusPaid, PaymentStatusFailed, PaymentStatusRefunded:
		return true
	default:
		return false
	}
}

type OrderType string

const (
	OrderTypeOnline OrderType = "ONLINE"
	OrderTypeCOD    OrderType = "COD"
)

func (t OrderType) IsValid() bool {
	return t == OrderTypeOnline || t == OrderTypeCOD
}

func NormalizeOrderType(raw string) OrderType {
	switch OrderType(strings.ToUpper(strings.TrimSpace(raw))) {
	case OrderTypeCOD:
		return OrderTypeCOD
	default:
		return OrderTypeOnline
	}
}

type Order struct {
	ID                string        `json:"id" db:"id"`
	OrderNumber       string        `json:"order_number" db:"order_number"`
	ParentOrderID     *string       `json:"parent_order_id,omitempty" db:"parent_order_id"`
	UserID            string        `json:"user_id" db:"user_id"`
	StoreID           string        `json:"store_id" db:"store_id"`
	Subtotal          float64       `json:"subtotal" db:"subtotal"`
	TaxAmount         float64       `json:"tax_amount" db:"tax_amount"`
	PlatformFee       float64       `json:"platform_fee" db:"platform_fee"`
	ShippingFee       float64       `json:"shipping_fee" db:"shipping_fee"`
	DiscountAmount    float64       `json:"discount_amount" db:"discount_amount"`
	TotalAmount       float64       `json:"total_amount" db:"total_amount"`
	Currency          string        `json:"currency" db:"currency"`
	PaymentStatus     PaymentStatus `json:"payment_status" db:"payment_status"`
	Status            OrderStatus   `json:"status" db:"status"`
	OrderType         OrderType     `json:"order_type" db:"order_type"`
	ShippingAddress   string        `json:"shipping_address,omitempty" db:"shipping_address"`
	BillingAddress    string        `json:"billing_address,omitempty" db:"billing_address"`
	ShippingAddressID *string       `json:"shipping_address_id,omitempty" db:"shipping_address_id"`
	BillingAddressID  *string       `json:"billing_address_id,omitempty" db:"billing_address_id"`
	IdempotencyKey    *string       `json:"idempotency_key,omitempty" db:"idempotency_key"`
	Items             []OrderItem   `json:"items,omitempty" db:"-"`
	CreatedAt         time.Time     `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at" db:"updated_at"`
}

type OrderItem struct {
	ID          string  `json:"id" db:"id"`
	OrderID     string  `json:"order_id" db:"order_id"`
	ProductID   string  `json:"product_id" db:"product_id"`
	VariantID   string  `json:"variant_id,omitempty" db:"variant_id"`
	StoreID     string  `json:"store_id" db:"store_id"`
	SKU         string  `json:"sku" db:"sku"`
	ProductName string  `json:"product_name" db:"product_name"`
	Quantity    int     `json:"quantity" db:"quantity"`
	UnitPrice   float64 `json:"unit_price" db:"unit_price"`
	Tax         float64 `json:"tax" db:"tax"`
	Discount    float64 `json:"discount" db:"discount"`
	TotalPrice  float64 `json:"total_price" db:"total_price"`
}
