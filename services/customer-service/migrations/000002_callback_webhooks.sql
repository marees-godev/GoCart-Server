ALTER TYPE callback_status ADD VALUE IF NOT EXISTS 'REQUESTED';
ALTER TYPE callback_status ADD VALUE IF NOT EXISTS 'INITIATING';
ALTER TYPE callback_status ADD VALUE IF NOT EXISTS 'RINGING';
ALTER TYPE callback_status ADD VALUE IF NOT EXISTS 'NO_ANSWER';
ALTER TYPE callback_status ADD VALUE IF NOT EXISTS 'BUSY';

CREATE TABLE IF NOT EXISTS callback_webhook_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    callback_id UUID NOT NULL REFERENCES callback_requests(id) ON DELETE CASCADE,
    external_call_id VARCHAR(255) NOT NULL,
    event_status callback_status NOT NULL,
    raw_status VARCHAR(64) NOT NULL,
    termination_reason TEXT,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_callback_webhook_events_call_status UNIQUE (external_call_id, event_status)
);

CREATE INDEX IF NOT EXISTS idx_callback_webhook_events_callback_id ON callback_webhook_events (callback_id);
