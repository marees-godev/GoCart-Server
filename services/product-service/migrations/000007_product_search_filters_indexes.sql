-- 000007_product_search_filters_indexes.sql
-- Add sales_count column and indexes to optimize product search filtering, sorting, and facets.

ALTER TABLE products
    ADD COLUMN IF NOT EXISTS sales_count INT NOT NULL DEFAULT 0 CHECK (sales_count >= 0);

CREATE INDEX IF NOT EXISTS idx_products_brand_lower ON products(LOWER(brand));
CREATE INDEX IF NOT EXISTS idx_products_price ON products(price);
CREATE INDEX IF NOT EXISTS idx_products_avg_rating ON products(avg_rating);
CREATE INDEX IF NOT EXISTS idx_products_sales_count ON products(sales_count DESC);
CREATE INDEX IF NOT EXISTS idx_product_variants_attributes_gin ON product_variants USING GIN (attributes);
