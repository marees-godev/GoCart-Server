CREATE TABLE IF NOT EXISTS default_policies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    policy_type store_policy_type NOT NULL UNIQUE,
    content TEXT NOT NULL,
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_default_policies_policy_type
    ON default_policies (policy_type);
