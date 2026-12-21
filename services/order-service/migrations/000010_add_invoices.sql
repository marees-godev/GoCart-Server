DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'invoice_status') THEN
        CREATE TYPE invoice_status AS ENUM (
            'ISSUED',
            'VOID'
        );
    END IF;
END $$;

CREATE SEQUENCE IF NOT EXISTS invoice_number_seq START 1;

CREATE TABLE IF NOT EXISTS invoices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_number VARCHAR(50) NOT NULL UNIQUE,
    order_id UUID NOT NULL UNIQUE REFERENCES orders(id) ON DELETE RESTRICT,
    order_number VARCHAR(50) NOT NULL,
    user_id UUID NOT NULL,
    store_id UUID NOT NULL,
    customer_name VARCHAR(255) NOT NULL DEFAULT '',
    customer_email VARCHAR(255) NOT NULL DEFAULT '',
    customer_phone VARCHAR(50) NOT NULL DEFAULT '',
    billing_address TEXT NOT NULL DEFAULT '',
    shipping_address TEXT NOT NULL DEFAULT '',
    seller_name VARCHAR(255) NOT NULL DEFAULT '',
    seller_email VARCHAR(255) NOT NULL DEFAULT '',
    seller_phone VARCHAR(50) NOT NULL DEFAULT '',
    seller_address TEXT NOT NULL DEFAULT '',
    seller_gstin VARCHAR(50) NOT NULL DEFAULT '',
    subtotal DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (subtotal >= 0),
    tax_amount DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (tax_amount >= 0),
    discount_amount DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (discount_amount >= 0),
    shipping_fee DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (shipping_fee >= 0),
    platform_fee DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (platform_fee >= 0),
    total_amount DECIMAL(12,2) NOT NULL CHECK (total_amount >= 0),
    currency VARCHAR(3) NOT NULL DEFAULT 'INR',
    payment_id VARCHAR(100) NOT NULL DEFAULT '',
    payment_method VARCHAR(50) NOT NULL DEFAULT '',
    payment_status VARCHAR(50) NOT NULL DEFAULT '',
    transaction_reference VARCHAR(255) NOT NULL DEFAULT '',
    paid_at TIMESTAMPTZ,
    status invoice_status NOT NULL DEFAULT 'ISSUED',
    issued_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS invoice_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id UUID NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
    order_item_id UUID NOT NULL,
    product_id UUID NOT NULL,
    variant_id VARCHAR(100) NOT NULL DEFAULT '',
    sku VARCHAR(100) NOT NULL,
    product_name VARCHAR(255) NOT NULL,
    quantity INT NOT NULL CHECK (quantity > 0),
    unit_price DECIMAL(12,2) NOT NULL CHECK (unit_price >= 0),
    tax_amount DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (tax_amount >= 0),
    discount_amount DECIMAL(12,2) NOT NULL DEFAULT 0.00 CHECK (discount_amount >= 0),
    total_price DECIMAL(12,2) NOT NULL CHECK (total_price >= 0)
);

CREATE INDEX IF NOT EXISTS idx_invoices_order_id ON invoices(order_id);
CREATE INDEX IF NOT EXISTS idx_invoices_user_id ON invoices(user_id);
CREATE INDEX IF NOT EXISTS idx_invoices_store_id ON invoices(store_id);
CREATE INDEX IF NOT EXISTS idx_invoices_invoice_number ON invoices(invoice_number);
CREATE INDEX IF NOT EXISTS idx_invoice_items_invoice_id ON invoice_items(invoice_id);

ALTER TABLE invoices
    ADD COLUMN IF NOT EXISTS is_invoice_generated BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE invoices
SET is_invoice_generated = TRUE
WHERE status = 'ISSUED' AND is_invoice_generated = FALSE;