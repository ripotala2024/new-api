-- 记录一次成功完成事件
-- KEYS[1] : 限速键
-- ARGV[1] : max         上限（用于 LTRIM 截断）
-- ARGV[2] : expire_sec  键 TTL（秒）
-- 返回    : 1（恒返回，调用方按 error 路径处理失败）

local key        = KEYS[1]
local max        = tonumber(ARGV[1])
local expire_sec = tonumber(ARGV[2])
local now = tonumber(redis.call('TIME')[1])

redis.call('LPUSH', key, now)
redis.call('LTRIM', key, 0, max - 1)
redis.call('EXPIRE', key, expire_sec)
return 1
