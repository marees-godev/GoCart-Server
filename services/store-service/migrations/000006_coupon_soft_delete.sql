ALTER TABLE store_coupons
    ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

UPDATE store_coupons
SET expires_at = COALESCE(expires_at, created_at + INTERVAL '30 days')
WHERE expires_at IS NULL;

ALTER TABLE store_coupons
    ALTER COLUMN expires_at SET NOT NULL;

DROP INDEX IF EXISTS uq_store_coupons_store_code;
CREATE UNIQUE INDEX IF NOT EXISTS uq_store_coupons_store_code
    ON store_coupons (store_id, UPPER(code))
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_store_coupons_deleted_at
    ON store_coupons (deleted_at)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_store_coupons_expires_at
    ON store_coupons (expires_at)
    WHERE deleted_at IS NULL;
