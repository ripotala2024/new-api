package viewer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// 查询响应进程内缓存：少打主站 TokenSearch / LogStat / LogList。
// 仅存成功 JSON；key 用完整令牌哈希，避免 token_name 伪造读他人数据。

const (
	defaultCacheTTL     = 60 * time.Second
	defaultCacheMaxSize = 1024
)

type cacheEntry struct {
	body     []byte
	expireAt time.Time
}

// responseCache 是线程安全的 TTL map。无后台 GC：Get 惰性过期，Set 顺带淘汰。
type responseCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]cacheEntry
}

func newResponseCache(ttl time.Duration, maxEntries int) *responseCache {
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = defaultCacheMaxSize
	}
	return &responseCache{
		ttl:     ttl,
		max:     maxEntries,
		entries: make(map[string]cacheEntry),
	}
}

// Get 返回未过期的缓存副本。命中时拷贝 body，避免调用方改写 map 内切片。
func (c *responseCache) Get(key string) ([]byte, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expireAt) {
		delete(c.entries, key)
		return nil, false
	}
	out := make([]byte, len(e.body))
	copy(out, e.body)
	return out, true
}

// Set 写入成功响应。超限时先清过期，仍满则删任意一条。
func (c *responseCache) Set(key string, body []byte) {
	if c == nil || key == "" || body == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.entries) >= c.max {
		c.evictExpiredLocked(time.Now())
	}
	if len(c.entries) >= c.max {
		for k := range c.entries {
			delete(c.entries, k)
			break
		}
	}
	stored := make([]byte, len(body))
	copy(stored, body)
	c.entries[key] = cacheEntry{body: stored, expireAt: time.Now().Add(c.ttl)}
}

func (c *responseCache) evictExpiredLocked(now time.Time) {
	for k, e := range c.entries {
		if now.After(e.expireAt) {
			delete(c.entries, k)
		}
	}
}

// tokenHash 对规范化后的完整令牌做 SHA-256 hex，避免 key/日志含明文。
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(normalizeKey(token)))
	return hex.EncodeToString(sum[:])
}

// cacheTimeBucket 把秒级时间戳压到 TTL 对齐的桶，专治前端快捷区间。
//
// 当日/近 N 天每次 resolveRange 都用 now.unix()，endSec（近 N 天时 startSec
// 也）每秒都变。若 key 用原始秒，同 TAB 来回点必然全 MISS。压到与缓存 TTL
// 同宽的桶后，TTL 窗口内同一快捷区间共享 key；0 表示「不设边界」，原样保留。
func cacheTimeBucket(sec int64) int64 {
	if sec <= 0 {
		return 0
	}
	ttlSec := int64(defaultCacheTTL / time.Second)
	if ttlSec <= 0 {
		ttlSec = 60
	}
	return sec - sec%ttlSec
}

func overviewCacheKey(token, station, model string, startSec, endSec int64) string {
	return fmt.Sprintf("overview:v1:%s:%s:%s:%d:%d",
		tokenHash(token), station, model, cacheTimeBucket(startSec), cacheTimeBucket(endSec))
}

// detailCacheKey 是令牌详情的缓存键。
//
// 不含时间与筛选：分组绑定、倍率、模型清单都与时间区间无关，同一令牌在 TTL 内
// 复用同一份。分组元信息与模型清单是全站共享数据，若不缓存，每次进详情页都要
// 让主站算一遍全量定价。
func detailCacheKey(token, station string) string {
	return fmt.Sprintf("detail:v1:%s:%s", tokenHash(token), station)
}

func logsCacheKey(token, station, model string, typ int, startSec, endSec int64, page, pageSize int) string {
	if page < 1 {
		page = 1
	}
	return fmt.Sprintf("logs:v1:%s:%s:%d:%s:%d:%d:%d:%d",
		tokenHash(token), station, typ, model, cacheTimeBucket(startSec), cacheTimeBucket(endSec), page, pageSize)
}
