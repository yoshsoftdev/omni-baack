-- Why Meta rejected an outbound message (from statuses[].errors[]), shown in the inbox.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS failure_reason TEXT;
