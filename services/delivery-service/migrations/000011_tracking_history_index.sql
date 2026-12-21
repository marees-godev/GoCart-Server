CREATE INDEX IF NOT EXISTS idx_delivery_tracking_delivery_id_created_at
    ON delivery_tracking_updates(delivery_id, created_at ASC);
