-- Run on an identified private pre-upgrade snapshot or its rehearsed migration copy.
-- The output is an inventory, not authorization to update by numeric code alone.

SELECT CASE
    WHEN (channel_inventory.old_count > 0 OR task_inventory.old_count > 0)
         AND (channel_inventory.new_count > 0 OR task_inventory.new_count > 0)
    THEN 'BLOCKED_MIXED_QINIU_TYPES'
    WHEN channel_inventory.old_count > 0 OR task_inventory.old_unfinished_count > 0
    THEN 'BLOCKED_LEGACY_TYPE_59'
    WHEN task_inventory.old_count > 0
    THEN 'VERIFY_LEGACY_TASK_ARCHIVE'
    WHEN channel_inventory.new_count > 0 OR task_inventory.new_count > 0
    THEN 'VERIFY_MIGRATED_TYPE_659'
    ELSE 'CLEAR_LEGACY_TYPE_59'
END AS upgrade_gate
FROM (
    SELECT COUNT(CASE WHEN type = 59 THEN 1 END) AS old_count,
           COUNT(CASE WHEN type = 659 THEN 1 END) AS new_count
    FROM channels
    WHERE type IN (59, 659)
) AS channel_inventory
CROSS JOIN (
    SELECT COUNT(CASE WHEN platform = '59' THEN 1 END) AS old_count,
           COUNT(CASE WHEN platform = '659' THEN 1 END) AS new_count,
           COUNT(CASE WHEN platform = '59'
                       AND (status IS NULL OR UPPER(TRIM(status)) NOT IN ('SUCCESS', 'FAILURE'))
                      THEN 1 END) AS old_unfinished_count
    FROM tasks
    WHERE platform IN ('59', '659')
) AS task_inventory;

SELECT type AS channel_type, id AS channel_id, status AS channel_status
FROM channels
WHERE type IN (59, 659)
ORDER BY type, id;

SELECT tasks.platform, tasks.channel_id, channels.type AS current_channel_type,
       tasks.status AS task_status, COUNT(*) AS task_count
FROM tasks
LEFT JOIN channels ON channels.id = tasks.channel_id
WHERE tasks.platform IN ('59', '659')
GROUP BY tasks.platform, tasks.channel_id, channels.type, tasks.status
ORDER BY tasks.platform, tasks.channel_id, CASE WHEN tasks.status IS NULL THEN 0 ELSE 1 END, tasks.status;
