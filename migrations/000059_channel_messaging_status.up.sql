-- Whether Meta currently lets this channel send (from health_status or a 131031/368 failure).
ALTER TABLE channels
    ADD COLUMN IF NOT EXISTS messaging_status TEXT NOT NULL DEFAULT 'available'
        CHECK (messaging_status IN ('available', 'limited', 'blocked')),
    ADD COLUMN IF NOT EXISTS messaging_status_reason TEXT,
    ADD COLUMN IF NOT EXISTS messaging_status_updated_at TIMESTAMPTZ;
