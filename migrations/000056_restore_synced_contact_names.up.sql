-- Repair: the coexistence history import overwrote synced contact names with the phone number.
-- Restore names from the stored contact-sync events, only where the current value is just the phone,
-- so names a user typed are never touched. Same rules as channelsync.mergeContact.
WITH synced AS (
    SELECT DISTINCT ON (team_id, regexp_replace(phone_number, '[^0-9]', '', 'g'))
        team_id,
        regexp_replace(phone_number, '[^0-9]', '', 'g') AS digits,
        NULLIF(btrim(full_name), '') AS full_name,
        COALESCE(NULLIF(btrim(first_name), ''), NULLIF(btrim(full_name), '')) AS customer_name
    FROM channel_sync_contact_events
    WHERE action <> 'remove'
      AND COALESCE(btrim(full_name), btrim(first_name), '') <> ''
    ORDER BY team_id, regexp_replace(phone_number, '[^0-9]', '', 'g'), created_at DESC
)
UPDATE contacts c
SET contact_name = CASE
        WHEN s.full_name IS NOT NULL
         AND (btrim(COALESCE(c.contact_name, '')) = ''
              OR regexp_replace(c.contact_name, '[^0-9]', '', 'g') = s.digits)
        THEN s.full_name ELSE c.contact_name END,
    customer_name = CASE
        WHEN btrim(COALESCE(c.customer_name, '')) = ''
          OR regexp_replace(c.customer_name, '[^0-9]', '', 'g') = s.digits
        THEN s.customer_name ELSE c.customer_name END,
    updated_at = NOW()
FROM synced s
WHERE c.team_id = s.team_id
  AND regexp_replace(COALESCE(c.phone, ''), '[^0-9]', '', 'g') = s.digits
  AND s.digits <> ''
  AND (btrim(COALESCE(c.customer_name, '')) = ''
       OR regexp_replace(c.customer_name, '[^0-9]', '', 'g') = s.digits
       OR (s.full_name IS NOT NULL
           AND (btrim(COALESCE(c.contact_name, '')) = ''
                OR regexp_replace(c.contact_name, '[^0-9]', '', 'g') = s.digits)));
