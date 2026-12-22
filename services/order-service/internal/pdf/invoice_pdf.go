package pdf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/go-pdf/fpdf"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
)

// GenerateInvoicePDF renders a persisted Invoice into an A4 PDF byte slice.
func GenerateInvoicePDF(inv *model.Invoice) ([]byte, error) {
	if inv == nil {
		return nil, errors.New("invoice cannot be nil")
	}
	if strings.TrimSpace(inv.InvoiceNumber) == "" {
		return nil, errors.New("invoice_number is required")
	}

	doc := fpdf.New("P", "mm", "A4", "")
	doc.SetMargins(15, 15, 15)
	doc.SetAutoPageBreak(true, 18)
	doc.AddPage()

	drawHeader(doc, inv)
	drawPartyBoxes(doc, inv)
	drawItemsTable(doc, inv)
	drawTotals(doc, inv)
	drawPaymentSection(doc, inv)
	drawFooter(doc)

	if err := doc.Error(); err != nil {
		return nil, fmt.Errorf("failed to generate invoice PDF: %w", err)
	}

	var buf bytes.Buffer
	if err := doc.Output(&buf); err != nil {
		return nil, fmt.Errorf("failed to write invoice PDF output: %w", err)
	}
	return buf.Bytes(), nil
}

func drawHeader(doc *fpdf.Fpdf, inv *model.Invoice) {
	doc.SetTextColor(22, 163, 74)
	doc.SetFont("Helvetica", "B", 22)
	doc.SetXY(15, 15)
	doc.CellFormat(80, 10, "gocart.", "", 0, "L", false, 0, "")

	doc.SetTextColor(17, 24, 39)
	doc.SetFont("Helvetica", "B", 16)
	doc.SetXY(110, 15)
	doc.CellFormat(85, 7, "TAX INVOICE", "", 1, "R", false, 0, "")

	doc.SetFont("Helvetica", "", 8.5)
	doc.SetTextColor(107, 114, 128)
	doc.SetX(110)
	doc.CellFormat(85, 4.5, "(Original for Recipient)", "", 1, "R", false, 0, "")

	doc.SetFont("Helvetica", "", 9)
	doc.SetTextColor(75, 85, 99)
	doc.SetX(110)
	doc.CellFormat(85, 5, "Invoice #: "+inv.InvoiceNumber, "", 1, "R", false, 0, "")
	doc.SetX(110)
	doc.CellFormat(85, 5, "Invoice Date: "+inv.IssuedAt.UTC().Format("02 Jan 2006"), "", 1, "R", false, 0, "")
	doc.SetX(110)
	doc.CellFormat(85, 5, "Order #: "+inv.OrderNumber, "", 1, "R", false, 0, "")

	y := doc.GetY() + 3
	doc.SetDrawColor(229, 231, 235)
	doc.Line(15, y, 195, y)
	doc.SetY(y + 5)
}

func drawPartyBoxes(doc *fpdf.Fpdf, inv *model.Invoice) {
	startY := doc.GetY()
	boxW := 87.0

	sellerLines := compactLines(
		inv.SellerName,
		formatAddress(inv.SellerAddress),
		prefixIfNonEmpty("GSTIN: ", inv.SellerGSTIN),
		prefixIfNonEmpty("Email: ", inv.SellerEmail),
		prefixIfNonEmpty("Phone: ", inv.SellerPhone),
	)
	customerLines := compactLines(
		inv.CustomerName,
		prefixIfNonEmpty("Billing: ", formatAddress(inv.BillingAddress)),
		prefixIfNonEmpty("Shipping: ", formatAddress(inv.ShippingAddress)),
		prefixIfNonEmpty("Email: ", inv.CustomerEmail),
		prefixIfNonEmpty("Phone: ", inv.CustomerPhone),
	)

	doc.SetFillColor(249, 250, 251)
	doc.SetDrawColor(229, 231, 235)

	leftX := 15.0
	rightX := 15.0 + boxW + 6.0
	headerH := 6.5
	padX := 3.0

	// Left box header + padded body
	doc.SetXY(leftX, startY)
	doc.SetFont("Helvetica", "B", 8.5)
	doc.SetTextColor(107, 114, 128)
	doc.CellFormat(boxW, headerH, "   SOLD BY (SELLER)", "LTR", 2, "L", true, 0, "")
	doc.SetFont("Helvetica", "", 8.5)
	doc.SetTextColor(31, 41, 55)
	doc.SetXY(leftX+padX, startY+headerH+2)
	doc.MultiCell(boxW-(padX*2), 4.5, strings.Join(sellerLines, "\n"), "", "L", false)
	leftEndY := doc.GetY() + 2

	// Right box header + padded body
	doc.SetXY(rightX, startY)
	doc.SetFont("Helvetica", "B", 8.5)
	doc.SetTextColor(107, 114, 128)
	doc.CellFormat(boxW, headerH, "   BILLING & SHIPPING TO", "LTR", 2, "L", true, 0, "")
	doc.SetFont("Helvetica", "", 8.5)
	doc.SetTextColor(31, 41, 55)
	doc.SetXY(rightX+padX, startY+headerH+2)
	doc.MultiCell(boxW-(padX*2), 4.5, strings.Join(customerLines, "\n"), "", "L", false)
	rightEndY := doc.GetY() + 2

	endY := leftEndY
	if rightEndY > endY {
		endY = rightEndY
	}
	boxH := endY - startY
	doc.Rect(leftX, startY, boxW, boxH, "D")
	doc.Rect(rightX, startY, boxW, boxH, "D")
	doc.SetY(endY + 6)
}

func drawItemsTable(doc *fpdf.Fpdf, inv *model.Invoice) {
	colWidths := []float64{10, 68, 14, 22, 22, 20, 24}
	headers := []string{"#", "Product / SKU", "Qty", "Unit Price", "Discount", "Tax", "Total"}
	aligns := []string{"C", "L", "C", "R", "R", "R", "R"}

	doc.SetFillColor(243, 244, 246)
	doc.SetDrawColor(209, 213, 219)
	doc.SetTextColor(17, 24, 39)
	doc.SetFont("Helvetica", "B", 8.5)

	for i, h := range headers {
		doc.CellFormat(colWidths[i], 7, h, "1", 0, aligns[i], true, 0, "")
	}
	doc.Ln(-1)

	doc.SetFont("Helvetica", "", 8.5)
	doc.SetTextColor(31, 41, 55)
	for idx, it := range inv.Items {
		label := it.ProductName
		if it.SKU != "" {
			label = fmt.Sprintf("%s (SKU: %s)", it.ProductName, it.SKU)
		}
		if len(label) > 42 {
			label = label[:39] + "..."
		}
		row := []string{
			fmt.Sprintf("%d", idx+1),
			label,
			fmt.Sprintf("%d", it.Quantity),
			fmt.Sprintf("%.2f", it.UnitPrice),
			fmt.Sprintf("%.2f", it.DiscountAmount),
			fmt.Sprintf("%.2f", it.TaxAmount),
			fmt.Sprintf("%.2f", it.TotalPrice),
		}
		for i, val := range row {
			doc.CellFormat(colWidths[i], 7, val, "1", 0, aligns[i], false, 0, "")
		}
		doc.Ln(-1)
	}
	doc.Ln(4)
}

func drawTotals(doc *fpdf.Fpdf, inv *model.Invoice) {
	curr := strings.TrimSpace(inv.Currency)
	if curr == "" {
		curr = "INR"
	}

	rows := []struct {
		label string
		val   string
	}{
		{"Subtotal:", fmt.Sprintf("%s %.2f", curr, inv.Subtotal)},
		{"Discount:", fmt.Sprintf("-%s %.2f", curr, inv.DiscountAmount)},
		{"Tax:", fmt.Sprintf("%s %.2f", curr, inv.TaxAmount)},
		{"Shipping Fee:", fmt.Sprintf("%s %.2f", curr, inv.ShippingFee)},
		{"Platform Fee:", fmt.Sprintf("%s %.2f", curr, inv.PlatformFee)},
	}

	doc.SetFont("Helvetica", "", 9)
	doc.SetTextColor(55, 65, 81)
	for _, r := range rows {
		doc.SetX(120)
		doc.CellFormat(40, 5.5, r.label, "", 0, "R", false, 0, "")
		doc.CellFormat(35, 5.5, r.val, "", 1, "R", false, 0, "")
	}

	doc.SetX(120)
	doc.SetFillColor(236, 253, 245)
	doc.SetDrawColor(167, 243, 208)
	doc.SetTextColor(22, 163, 74)
	doc.SetFont("Helvetica", "B", 10)
	doc.CellFormat(40, 8, "GRAND TOTAL:", "TB", 0, "R", true, 0, "")
	doc.CellFormat(35, 8, fmt.Sprintf("%s %.2f", curr, inv.TotalAmount), "TB", 1, "R", true, 0, "")
	doc.Ln(6)
}

func drawPaymentSection(doc *fpdf.Fpdf, inv *model.Invoice) {
	paidAt := "N/A"
	if inv.PaidAt != nil {
		paidAt = inv.PaidAt.UTC().Format("02 Jan 2006, 15:04 UTC")
	}
	parts := compactLines(
		prefixIfNonEmpty("Method: ", inv.PaymentMethod),
		prefixIfNonEmpty("Status: ", inv.PaymentStatus),
		prefixIfNonEmpty("Ref: ", inv.TransactionReference),
		"Paid: "+paidAt,
	)

	doc.SetFillColor(249, 250, 251)
	doc.SetDrawColor(229, 231, 235)
	doc.SetFont("Helvetica", "B", 8.5)
	doc.SetTextColor(107, 114, 128)
	doc.CellFormat(180, 6, "  PAYMENT DETAILS", "LTR", 1, "L", true, 0, "")
	doc.SetFont("Helvetica", "", 8.5)
	doc.SetTextColor(31, 41, 55)
	doc.CellFormat(180, 7, "  "+strings.Join(parts, "   |   "), "LBR", 1, "L", false, 0, "")
	doc.Ln(6)
}

func drawFooter(doc *fpdf.Fpdf) {
	doc.SetFont("Helvetica", "I", 8.5)
	doc.SetTextColor(107, 114, 128)
	doc.CellFormat(180, 6, "This is a computer-generated invoice. Thank you for shopping with GoCart!", "", 1, "C", false, 0, "")
}

func formatAddress(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]any
		if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
			keys := []string{"address_line", "street", "city", "state", "postal_code", "pincode", "country"}
			var parts []string
			for _, k := range keys {
				if v, ok := m[k]; ok && v != nil {
					if s := strings.TrimSpace(fmt.Sprintf("%v", v)); s != "" {
						parts = append(parts, s)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, ", ")
			}
		}
	}
	return trimmed
}

func compactLines(lines ...string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if t := strings.TrimSpace(l); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func prefixIfNonEmpty(prefix, val string) string {
	if strings.TrimSpace(val) == "" {
		return ""
	}
	return prefix + strings.TrimSpace(val)
}
