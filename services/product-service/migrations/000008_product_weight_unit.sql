-- 000008_product_weight_unit.sql
-- Add explicit weight_unit ENUM column to products for kg/gram clarity.

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'weight_unit') THEN
        CREATE TYPE weight_unit AS ENUM ('KG', 'GRAM');
    END IF;
END $$;

ALTER TABLE products
    ADD COLUMN IF NOT EXISTS weight_unit weight_unit NOT NULL DEFAULT 'KG';
