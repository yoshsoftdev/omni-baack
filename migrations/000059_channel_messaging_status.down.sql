ALTER TABLE channels
    DROP COLUMN IF EXISTS messaging_status_updated_at,
    DROP COLUMN IF EXISTS messaging_status_reason,
    DROP COLUMN IF EXISTS messaging_status;
