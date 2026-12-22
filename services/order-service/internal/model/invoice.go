package model

import "time"

type InvoiceStatus string

const (
	InvoiceStatusIssued InvoiceStatus = "ISSUED"
	InvoiceStatusVoid   InvoiceStatus = "VOID"
)

func (s InvoiceStatus) IsValid() bool {
	return s == InvoiceStatusIssued || s == InvoiceStatusVoid
}

// IsOrderEligibleForInvoice returns true only when payment is completed and the order is not cancelled or failed.
func IsOrderEligibleForInvoice(o *Order) bool {
	if o == nil {
		return false
	}
	if o.Status == OrderStatusCancelled || o.Status == OrderStatusPaymentFailed {
		return false
	}
	return o.PaymentStatus == PaymentStatusPaid
}

type Invoice struct {
	ID                   string        `json:"id" db:"id"`
	InvoiceNumber        string        `json:"invoice_number" db:"invoice_number"`
	OrderID              string        `json:"order_id" db:"order_id"`
	OrderNumber          string        `json:"order_number" db:"order_number"`
	UserID               string        `json:"user_id" db:"user_id"`
	StoreID              string        `json:"store_id" db:"store_id"`
	CustomerName         string        `json:"customer_name" db:"customer_name"`
	CustomerEmail        string        `json:"customer_email" db:"customer_email"`
	CustomerPhone        string        `json:"customer_phone" db:"customer_phone"`
	BillingAddress       string        `json:"billing_address" db:"billing_address"`
	ShippingAddress      string        `json:"shipping_address" db:"shipping_address"`
	SellerName           string        `json:"seller_name" db:"seller_name"`
	SellerEmail          string        `json:"seller_email" db:"seller_email"`
	SellerPhone          string        `json:"seller_phone" db:"seller_phone"`
	SellerAddress        string        `json:"seller_address" db:"seller_address"`
	SellerGSTIN          string        `json:"seller_gstin" db:"seller_gstin"`
	Subtotal             float64       `json:"subtotal" db:"subtotal"`
	TaxAmount            float64       `json:"tax_amount" db:"tax_amount"`
	DiscountAmount       float64       `json:"discount_amount" db:"discount_amount"`
	ShippingFee          float64       `json:"shipping_fee" db:"shipping_fee"`
	PlatformFee          float64       `json:"platform_fee" db:"platform_fee"`
	TotalAmount          float64       `json:"total_amount" db:"total_amount"`
	Currency             string        `json:"currency" db:"currency"`
	PaymentID            string        `json:"payment_id" db:"payment_id"`
	PaymentMethod        string        `json:"payment_method" db:"payment_method"`
	PaymentStatus        string        `json:"payment_status" db:"payment_status"`
	TransactionReference string        `json:"transaction_reference" db:"transaction_reference"`
	PaidAt               *time.Time    `json:"paid_at,omitempty" db:"paid_at"`
	Status               InvoiceStatus `json:"status" db:"status"`
	IsInvoiceGenerated   bool          `json:"is_invoice_generated" db:"is_invoice_generated"`
	PDFURL               string        `json:"pdf_url" db:"pdf_url"`
	IssuedAt             time.Time     `json:"issued_at" db:"issued_at"`
	Items                []InvoiceItem `json:"items,omitempty" db:"-"`
	CreatedAt            time.Time     `json:"created_at" db:"created_at"`
	UpdatedAt            time.Time     `json:"updated_at" db:"updated_at"`
}

type InvoiceItem struct {
	ID             string  `json:"id" db:"id"`
	InvoiceID      string  `json:"invoice_id" db:"invoice_id"`
	OrderItemID    string  `json:"order_item_id" db:"order_item_id"`
	ProductID      string  `json:"product_id" db:"product_id"`
	VariantID      string  `json:"variant_id,omitempty" db:"variant_id"`
	SKU            string  `json:"sku" db:"sku"`
	ProductName    string  `json:"product_name" db:"product_name"`
	Quantity       int     `json:"quantity" db:"quantity"`
	UnitPrice      float64 `json:"unit_price" db:"unit_price"`
	TaxAmount      float64 `json:"tax_amount" db:"tax_amount"`
	DiscountAmount float64 `json:"discount_amount" db:"discount_amount"`
	TotalPrice     float64 `json:"total_price" db:"total_price"`
}
