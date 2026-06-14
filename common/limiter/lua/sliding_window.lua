-- 原子滑动窗口限速
-- KEYS[1] : 限速键（list 结构，与现有键格式 100% 兼容）
-- ARGV[1] : max         最大请求数
-- ARGV[2] : window_sec  窗口长度（秒）
-- ARGV[3] : expire_sec  键 TTL（秒）
-- 返回    : 1 = 允许 / 0 = 拒绝

local key        = KEYS[1]
local max        = tonumber(ARGV[1])
local window_sec = tonumber(ARGV[2])
local expire_sec = tonumber(ARGV[3])

local now = tonumber(redis.call('TIME')[1])
local len = redis.call('LLEN', key)

if len < max then
    redis.call('LPUSH', key, now)
    redis.call('LTRIM', key, 0, max - 1)
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

local oldest_raw = redis.call('LINDEX', key, -1)
local oldest = tonumber(oldest_raw)

-- 旧版本写入的字符串时间戳 → tonumber == nil → 视为窗口已过期
if oldest == nil or (now - oldest) >= window_sec then
    redis.call('LPUSH', key, now)
    redis.call('LTRIM', key, 0, max - 1)
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

redis.call('EXPIRE', key, expire_sec)
return 0
