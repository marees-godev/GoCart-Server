DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'store_policy_type') THEN
        CREATE TYPE store_policy_type AS ENUM (
            'RETURN_POLICY',
            'REFUND_POLICY',
            'CANCELLATION_POLICY',
            'SHIPPING_POLICY',
            'PRIVACY_POLICY',
            'TERMS_AND_CONDITIONS'
        );
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS store_policies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id UUID NOT NULL REFERENCES stores(id) ON DELETE CASCADE,
    policy_type store_policy_type NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_store_policies_store_id
    ON store_policies (store_id);

CREATE UNIQUE INDEX IF NOT EXISTS uq_store_policies_store_type
    ON store_policies (store_id, policy_type);
