package pdf_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/pdf"
)

func TestGenerateInvoicePDF_Success(t *testing.T) {
	paidAt := time.Date(2026, 12, 19, 12, 15, 0, 0, time.UTC)
	inv := &model.Invoice{
		ID:                   "inv-1",
		InvoiceNumber:        "INV-202612-000001",
		OrderID:              "ord-1",
		OrderNumber:          "ORD-20261214-515493",
		CustomerName:         "Arun Kumar",
		CustomerEmail:        "arun@example.com",
		CustomerPhone:        "+919999999999",
		BillingAddress:       "22c, ss colony, Bengaluru, Karnataka, 111111",
		ShippingAddress:      "22c, ss colony, Bengaluru, Karnataka, 111111",
		SellerName:           "GoCart Sports",
		SellerEmail:          "seller@gocart.in",
		SellerPhone:          "+918888888888",
		SellerAddress:        "MG Road, Bengaluru",
		SellerGSTIN:          "29ABCDE1234F1Z5",
		Subtotal:             2000,
		TaxAmount:            180,
		DiscountAmount:       100,
		ShippingFee:          50,
		PlatformFee:          7,
		TotalAmount:          2137,
		Currency:             "INR",
		PaymentMethod:        "UPI",
		PaymentStatus:        "SUCCESS",
		TransactionReference: "rzp_tx_12345",
		PaidAt:               &paidAt,
		Status:               model.InvoiceStatusIssued,
		IssuedAt:             paidAt,
		Items: []model.InvoiceItem{
			{
				SKU:            "SHOE-001",
				ProductName:    "sprotsshoes",
				Quantity:       2,
				UnitPrice:      1000,
				DiscountAmount: 100,
				TaxAmount:      180,
				TotalPrice:     2080,
			},
		},
	}

	data, err := pdf.GenerateInvoicePDF(inv)
	if err != nil {
		t.Fatalf("expected PDF generation to succeed, got error: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatalf("expected valid PDF header %%PDF-, got %q", string(data[:min(len(data), 16)]))
	}
	if len(data) < 500 {
		t.Errorf("expected non-trivial PDF size, got %d bytes", len(data))
	}
}

func TestGenerateInvoicePDF_ValidationErrors(t *testing.T) {
	if _, err := pdf.GenerateInvoicePDF(nil); err == nil {
		t.Error("expected error for nil invoice")
	}
	if _, err := pdf.GenerateInvoicePDF(&model.Invoice{}); err == nil {
		t.Error("expected error for invoice without invoice_number")
	}
}
