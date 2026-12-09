CREATE TABLE IF NOT EXISTS pending_object_deletions (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v7(),
    storage_key TEXT NOT NULL UNIQUE,
    attempts INT NOT NULL DEFAULT 0,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    next_retry_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_pending_object_deletions_next_retry
    ON pending_object_deletions (next_retry_at, attempts);
