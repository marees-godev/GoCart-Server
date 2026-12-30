DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'callback_status') THEN
        CREATE TYPE callback_status AS ENUM (
            'PENDING',
            'INITIATED',
            'IN_PROGRESS',
            'COMPLETED',
            'FAILED',
            'CANCELLED'
        );
    END IF;
END
$$;

CREATE TABLE IF NOT EXISTS callback_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    phone_number VARCHAR(20) NOT NULL,
    status callback_status NOT NULL DEFAULT 'PENDING',
    external_call_id VARCHAR(255),
    error_message TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_callback_requests_user_created ON callback_requests (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_callback_requests_status ON callback_requests (status);
CREATE INDEX IF NOT EXISTS idx_callback_requests_external_call_id ON callback_requests (external_call_id);
