DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'order_type') THEN
        CREATE TYPE order_type AS ENUM ('ONLINE', 'COD');
    END IF;
END $$;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS order_type order_type NOT NULL DEFAULT 'ONLINE'::order_type;

ALTER TABLE orders
    DROP CONSTRAINT IF EXISTS chk_orders_confirmed_requires_paid;

ALTER TABLE orders 
    ADD CONSTRAINT chk_orders_confirmed_requires_paid
    CHECK (status != 'CONFIRMED' OR order_type = 'COD'::order_type OR payment_status IN ('PAID', 'REFUNDED'));