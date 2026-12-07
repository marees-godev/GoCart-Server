CREATE TABLE IF NOT EXISTS recent_searches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID,
    session_id VARCHAR(255),
    search_query TEXT NOT NULL,
    searched_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_recent_searches_owner CHECK (
        user_id IS NOT NULL OR (session_id IS NOT NULL AND session_id <> '')
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_recent_searches_user_query
    ON recent_searches(user_id, search_query)
    WHERE user_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_recent_searches_session_query
    ON recent_searches(session_id, search_query)
    WHERE session_id IS NOT NULL AND user_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_recent_searches_user_searched_at
    ON recent_searches(user_id, searched_at DESC)
    WHERE user_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_recent_searches_session_searched_at
    ON recent_searches(session_id, searched_at DESC)
    WHERE session_id IS NOT NULL AND user_id IS NULL;
