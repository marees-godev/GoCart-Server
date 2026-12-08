CREATE INDEX IF NOT EXISTS idx_orders_unpaid_online_expiry
    ON orders (created_at)
    WHERE order_type = 'ONLINE' AND status IN ('PENDING_PAYMENT', 'PAYMENT_FAILED');
