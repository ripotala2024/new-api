-- Add unique constraint to portal_link to prevent duplicate (name, url) pairs
-- Prevents audit-failure double-write bug (review finding #1)

CREATE UNIQUE INDEX IF NOT EXISTS idx_portal_link_name_url_unique ON portal_link(name, url);
