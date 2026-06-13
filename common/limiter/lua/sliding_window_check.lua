-- 仅检查长度与最旧元素是否过期，不消耗配额
-- KEYS[1] : 限速键
-- ARGV[1] : max          最大请求数（0 = 不限制）
-- ARGV[2] : window_sec   窗口长度（秒）
-- ARGV[3] : expire_sec   键 TTL（秒）
-- 返回    : 1 = 可放行 / 0 = 已满未过期

local key        = KEYS[1]
local max        = tonumber(ARGV[1])
local window_sec = tonumber(ARGV[2])
local expire_sec = tonumber(ARGV[3])

if max == 0 then return 1 end

local now = tonumber(redis.call('TIME')[1])
local len = redis.call('LLEN', key)
if len < max then
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

local oldest = tonumber(redis.call('LINDEX', key, -1))
if oldest == nil or (now - oldest) >= window_sec then
    redis.call('EXPIRE', key, expire_sec)
    return 1
end

redis.call('EXPIRE', key, expire_sec)
return 0
