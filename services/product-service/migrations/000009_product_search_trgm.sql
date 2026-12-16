-- 000009_product_search_trgm.sql
-- Enable pg_trgm for typo-tolerant search and add trigram + deterministic pagination indexes.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS idx_products_name_trgm ON products USING GIN (LOWER(name) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_products_brand_trgm ON products USING GIN (LOWER(brand) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_products_created_at_id ON products (created_at DESC, id ASC);
