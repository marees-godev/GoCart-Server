ALTER TABLE order_items ADD COLUMN IF NOT EXISTS variant_id UUID;
CREATE INDEX IF NOT EXISTS idx_order_items_variant_id ON order_items(variant_id);
