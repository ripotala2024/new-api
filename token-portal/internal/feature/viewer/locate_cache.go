package viewer

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/token-portal/internal/upstream"
)

// 令牌定位缓存：省掉重复的 /api/token/all/search。
//
// # 为什么需要它
//
// 每个需要令牌的接口都得先 locate 一次才拿得到 token_name + username 作过滤
// 条件。主站给该端点挂了 SearchRateLimit（默认 10 次/60 秒），且它按「认证
// 用户 id」计数 —— 门户所有用户共用同一个管理员 SK，于是整站挤在一个计数器
// 里。用户稍多就必然 429。
//
// # 与既有安全约定的关系
//
// viewer.go 的 locate 注释写明：刻意不缓存「令牌 → 身份」映射，因为凭前端
// 回传的 token_name + username 直接返回，等于把校验交给客户端 —— 猜中这两个
// 值远比猜中完整令牌容易。
//
// 本缓存不违反那条约定的实质，因为键是**完整令牌的 SHA-256**：命中的前提是
// 请求方已经持有完整令牌，伪造门槛没有降低。前端回传的 station 仍只作提示，
// 命中后依然校验站点存在。
//
// 真正的代价是另一件事：主站不再逐次参与验证，令牌被禁用/删除后，门户在 TTL
// 内仍会放行。故 TTL 取分钟级而非小时级，把吊销延迟压在可接受范围。
//
// # 缓存了什么、没缓存什么
//
// 只缓存身份字段（id / name / username / user_id / group 等）用于跳过站点
// 遍历。额度、状态这些会变的值虽然一并存着，但调用方必须自行判断能不能用：
// 概览要展示实时余额，故命中后仍回源；日志与详情只需要身份字段，可直接用。
// 见 locateCached 的 needFresh 参数。

const (
	// defaultLocateTTL 是令牌定位缓存的存活时间。
	//
	// 5 分钟是权衡结果：足以让一次会话内的连续操作（登录 → 概览 → 翻页 →
	// 详情）只打一次 search，同时把令牌吊销后的放行窗口限制在 5 分钟内。
	// 调大能进一步省配额，但吊销延迟会同比变长。
	defaultLocateTTL = 5 * time.Minute

	// defaultLocateMaxSize 是缓存条目上限。每条只存一个 TokenRow，
	// 4096 条约几 MB，足够覆盖数百活跃用户。
	defaultLocateMaxSize = 4096
)

type locateEntry struct {
	stationID string
	token     upstream.TokenRow
	expireAt  time.Time
}

// locateCache 是线程安全的 TTL map，结构与 responseCache 一致：
// Get 惰性过期，Set 顺带淘汰，无后台 GC。
//
// 不复用 responseCache：那个存的是已序列化的 JSON body，这里要存结构体，
// 每次经 JSON 往返既浪费又会丢类型。
type locateCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]locateEntry
}

func newLocateCache(ttl time.Duration, maxEntries int) *locateCache {
	if ttl <= 0 {
		ttl = defaultLocateTTL
	}
	if maxEntries <= 0 {
		maxEntries = defaultLocateMaxSize
	}
	return &locateCache{
		ttl:     ttl,
		max:     maxEntries,
		entries: make(map[string]locateEntry),
	}
}

// Get 返回未过期的定位结果。键是完整令牌哈希，不含站点 ——
// 一个令牌只属于一个站，站点 id 是缓存的值而非键的一部分。
func (c *locateCache) Get(token string) (string, upstream.TokenRow, bool) {
	if c == nil {
		return "", upstream.TokenRow{}, false
	}
	key := tokenHash(token)
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.entries[key]
	if !ok {
		return "", upstream.TokenRow{}, false
	}
	if time.Now().After(e.expireAt) {
		delete(c.entries, key)
		return "", upstream.TokenRow{}, false
	}
	return e.stationID, e.token, true
}

func (c *locateCache) Set(token, stationID string, row upstream.TokenRow) {
	if c == nil || stationID == "" {
		return
	}
	key := tokenHash(token)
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
	c.entries[key] = locateEntry{
		stationID: stationID,
		token:     row,
		expireAt:  time.Now().Add(c.ttl),
	}
}

// Invalidate 主动失效一个令牌的定位缓存。
//
// 用在「缓存说令牌存在，但拿它去查后续接口却发现令牌已失效」的场合：
// 不清掉的话，用户会在整个 TTL 内反复看到同一个错误。
func (c *locateCache) Invalidate(token string) {
	if c == nil {
		return
	}
	key := tokenHash(token)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *locateCache) evictExpiredLocked(now time.Time) {
	for k, e := range c.entries {
		if now.After(e.expireAt) {
			delete(c.entries, k)
		}
	}
}
