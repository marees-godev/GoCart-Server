package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/marees-godev/GoCart-Server/contracts/events"
	"github.com/marees-godev/GoCart-Server/pkg/database"
	"github.com/marees-godev/GoCart-Server/pkg/outbox"
	"github.com/marees-godev/GoCart-Server/services/order-service/internal/model"
)

var (
	ErrInvoiceNotFound      = errors.New("invoice not found")
	ErrInvoiceAlreadyExists = errors.New("invoice already exists for order")
)

type InvoiceRepository interface {
	NextInvoiceNumber(ctx context.Context) (string, error)
	CreateInvoice(ctx context.Context, inv *model.Invoice) error
	GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error)
	GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error)
	GetInvoiceByNumber(ctx context.Context, invoiceNumber string) (*model.Invoice, error)
	UpdateInvoicePDFURL(ctx context.Context, invoiceID, pdfURL string) error
	UpdateInvoicePDFURLWithOutbox(ctx context.Context, invoiceID, pdfURL string, envelope *events.EventEnvelope, topic string) error
}

type InvoiceRepo struct {
	db          *database.DB
	outboxStore *outbox.Store
}

func NewInvoiceRepo(db *database.DB, outboxStore ...*outbox.Store) *InvoiceRepo {
	var os *outbox.Store
	if len(outboxStore) > 0 {
		os = outboxStore[0]
	}
	return &InvoiceRepo{db: db, outboxStore: os}
}

func (r *InvoiceRepo) NextInvoiceNumber(ctx context.Context) (string, error) {
	var seq int64
	if err := r.db.Pool.QueryRow(ctx, `SELECT nextval('invoice_number_seq')`).Scan(&seq); err != nil {
		return "", fmt.Errorf("next invoice sequence: %w", err)
	}
	return fmt.Sprintf("INV-%s-%06d", time.Now().UTC().Format("200601"), seq), nil
}

func (r *InvoiceRepo) CreateInvoice(ctx context.Context, inv *model.Invoice) error {
	err := r.db.WithTransaction(ctx, func(tx pgx.Tx) error {
		insertInvoiceQuery := `
			INSERT INTO invoices (
				id, invoice_number, order_id, order_number, user_id, store_id,
				customer_name, customer_email, customer_phone, billing_address, shipping_address,
				seller_name, seller_email, seller_phone, seller_address, seller_gstin,
				subtotal, tax_amount, discount_amount, shipping_fee, platform_fee, total_amount, currency,
				payment_id, payment_method, payment_status, transaction_reference, paid_at,
				status, is_invoice_generated, pdf_url, issued_at, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, $9, $10, $11,
				$12, $13, $14, $15, $16,
				$17, $18, $19, $20, $21, $22, $23,
				$24, $25, $26, $27, $28,
				$29, $30, $31, $32, $33, $34
			)`

		_, err := tx.Exec(ctx, insertInvoiceQuery,
			inv.ID, inv.InvoiceNumber, inv.OrderID, inv.OrderNumber, inv.UserID, inv.StoreID,
			inv.CustomerName, inv.CustomerEmail, inv.CustomerPhone, inv.BillingAddress, inv.ShippingAddress,
			inv.SellerName, inv.SellerEmail, inv.SellerPhone, inv.SellerAddress, inv.SellerGSTIN,
			inv.Subtotal, inv.TaxAmount, inv.DiscountAmount, inv.ShippingFee, inv.PlatformFee, inv.TotalAmount, inv.Currency,
			inv.PaymentID, inv.PaymentMethod, inv.PaymentStatus, inv.TransactionReference, inv.PaidAt,
			inv.Status, inv.IsInvoiceGenerated, inv.PDFURL, inv.IssuedAt, inv.CreatedAt, inv.UpdatedAt,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrInvoiceAlreadyExists
			}
			return fmt.Errorf("insert invoice: %w", err)
		}

		insertItemQuery := `
			INSERT INTO invoice_items (
				id, invoice_id, order_item_id, product_id, variant_id,
				sku, product_name, quantity, unit_price, tax_amount, discount_amount, total_price
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`

		for _, item := range inv.Items {
			_, err := tx.Exec(ctx, insertItemQuery,
				item.ID, inv.ID, item.OrderItemID, item.ProductID, item.VariantID,
				item.SKU, item.ProductName, item.Quantity, item.UnitPrice,
				item.TaxAmount, item.DiscountAmount, item.TotalPrice,
			)
			if err != nil {
				return fmt.Errorf("insert invoice item: %w", err)
			}
		}

		return nil
	})
	return err
}

func (r *InvoiceRepo) GetInvoiceByOrderID(ctx context.Context, orderID string) (*model.Invoice, error) {
	return r.getInvoiceByColumn(ctx, "order_id", orderID)
}

func (r *InvoiceRepo) GetInvoiceByID(ctx context.Context, id string) (*model.Invoice, error) {
	return r.getInvoiceByColumn(ctx, "id", id)
}

func (r *InvoiceRepo) GetInvoiceByNumber(ctx context.Context, invoiceNumber string) (*model.Invoice, error) {
	return r.getInvoiceByColumn(ctx, "invoice_number", invoiceNumber)
}

func (r *InvoiceRepo) getInvoiceByColumn(ctx context.Context, column, value string) (*model.Invoice, error) {
	query := fmt.Sprintf(`
		SELECT
			id, invoice_number, order_id, order_number, user_id, store_id,
			customer_name, customer_email, customer_phone, billing_address, shipping_address,
			seller_name, seller_email, seller_phone, seller_address, seller_gstin,
			subtotal, tax_amount, discount_amount, shipping_fee, platform_fee, total_amount, currency,
			payment_id, payment_method, payment_status, transaction_reference, paid_at,
			status, is_invoice_generated, pdf_url, issued_at, created_at, updated_at
		FROM invoices
		WHERE %s = $1`, column)

	var inv model.Invoice
	err := r.db.Pool.QueryRow(ctx, query, value).Scan(
		&inv.ID, &inv.InvoiceNumber, &inv.OrderID, &inv.OrderNumber, &inv.UserID, &inv.StoreID,
		&inv.CustomerName, &inv.CustomerEmail, &inv.CustomerPhone, &inv.BillingAddress, &inv.ShippingAddress,
		&inv.SellerName, &inv.SellerEmail, &inv.SellerPhone, &inv.SellerAddress, &inv.SellerGSTIN,
		&inv.Subtotal, &inv.TaxAmount, &inv.DiscountAmount, &inv.ShippingFee, &inv.PlatformFee, &inv.TotalAmount, &inv.Currency,
		&inv.PaymentID, &inv.PaymentMethod, &inv.PaymentStatus, &inv.TransactionReference, &inv.PaidAt,
		&inv.Status, &inv.IsInvoiceGenerated, &inv.PDFURL, &inv.IssuedAt, &inv.CreatedAt, &inv.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvoiceNotFound
		}
		return nil, fmt.Errorf("query invoice by %s: %w", column, err)
	}

	items, err := r.getInvoiceItems(ctx, inv.ID)
	if err != nil {
		return nil, err
	}
	inv.Items = items
	return &inv, nil
}

func (r *InvoiceRepo) UpdateInvoicePDFURL(ctx context.Context, invoiceID, pdfURL string) error {
	return r.UpdateInvoicePDFURLWithOutbox(ctx, invoiceID, pdfURL, nil, "")
}

func (r *InvoiceRepo) UpdateInvoicePDFURLWithOutbox(ctx context.Context, invoiceID, pdfURL string, envelope *events.EventEnvelope, topic string) error {
	return r.db.WithTransaction(ctx, func(tx pgx.Tx) error {
		query := `
			UPDATE invoices
			SET pdf_url = $2, updated_at = $3
			WHERE id = $1`
		tag, err := tx.Exec(ctx, query, invoiceID, pdfURL, time.Now().UTC())
		if err != nil {
			return fmt.Errorf("update invoice pdf_url: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrInvoiceNotFound
		}

		if envelope != nil && r.outboxStore != nil {
			payload, err := envelope.Marshal()
			if err != nil {
				return fmt.Errorf("marshal invoice outbox event: %w", err)
			}
			evt := &outbox.Event{
				AggregateType: "invoice",
				AggregateID:   envelope.AggregateID,
				EventType:     envelope.EventType,
				Payload:       payload,
				Topic:         topic,
			}
			if err := r.outboxStore.Insert(ctx, tx, evt); err != nil {
				return fmt.Errorf("insert invoice outbox event: %w", err)
			}
		}
		return nil
	})
}

func (r *InvoiceRepo) getInvoiceItems(ctx context.Context, invoiceID string) ([]model.InvoiceItem, error) {
	query := `
		SELECT
			id, invoice_id, order_item_id, product_id, variant_id,
			sku, product_name, quantity, unit_price, tax_amount, discount_amount, total_price
		FROM invoice_items
		WHERE invoice_id = $1
		ORDER BY id ASC`

	rows, err := r.db.Pool.Query(ctx, query, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("query invoice items: %w", err)
	}
	defer rows.Close()

	var items []model.InvoiceItem
	for rows.Next() {
		var it model.InvoiceItem
		if err := rows.Scan(
			&it.ID, &it.InvoiceID, &it.OrderItemID, &it.ProductID, &it.VariantID,
			&it.SKU, &it.ProductName, &it.Quantity, &it.UnitPrice,
			&it.TaxAmount, &it.DiscountAmount, &it.TotalPrice,
		); err != nil {
			return nil, fmt.Errorf("scan invoice item: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate invoice items: %w", err)
	}
	return items, nil
}
