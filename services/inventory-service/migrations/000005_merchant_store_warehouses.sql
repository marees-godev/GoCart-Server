ALTER TABLE warehouses
    ALTER COLUMN delivery_partner_id DROP NOT NULL;

ALTER TABLE warehouses
    ADD COLUMN IF NOT EXISTS store_id UUID;

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_warehouses_owner') THEN
        ALTER TABLE warehouses DROP CONSTRAINT chk_warehouses_owner;
    END IF;
    ALTER TABLE warehouses
        ADD CONSTRAINT chk_warehouses_owner
        CHECK ((delivery_partner_id IS NOT NULL) <> (store_id IS NOT NULL));
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS uq_warehouses_store_code
    ON warehouses (store_id, code)
    WHERE store_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_warehouses_store_id
    ON warehouses (store_id)
    WHERE store_id IS NOT NULL;
