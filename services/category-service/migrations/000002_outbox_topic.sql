ALTER TABLE outbox_events
    ADD COLUMN IF NOT EXISTS topic VARCHAR(255) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_category_outbox_pending_created
    ON outbox_events (created_at ASC)
    WHERE status = 'PENDING';
