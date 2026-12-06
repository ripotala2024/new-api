-- Run only against an identified database snapshot from the private pre-upgrade main.
-- Never use the numeric code alone to identify a provider on an upgraded or mixed database.

SELECT CASE
    WHEN EXISTS (SELECT 1 FROM channels WHERE type = 59)
      OR EXISTS (
          SELECT 1 FROM tasks
          WHERE platform = '59'
            AND (status IS NULL OR UPPER(TRIM(status)) NOT IN ('SUCCESS', 'FAILURE'))
      )
    THEN 'BLOCKED_LEGACY_TYPE_59'
    WHEN EXISTS (SELECT 1 FROM tasks WHERE platform = '59')
    THEN 'VERIFY_LEGACY_TASK_ARCHIVE'
    ELSE 'CLEAR_LEGACY_TYPE_59'
END AS upgrade_gate;

SELECT id AS channel_id, status AS channel_status
FROM channels
WHERE type = 59
ORDER BY id;

SELECT channel_id, status AS task_status, COUNT(*) AS task_count
FROM tasks
WHERE platform = '59'
GROUP BY channel_id, status
ORDER BY channel_id, status;
