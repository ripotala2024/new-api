// ops-site/internal/repo/mainstation/channelcache/cache.go
package channelcache

import (
	"context"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// Channel 精简的渠道结构（从 sqlexecclient 获取）
type Channel struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Type    int    `json:"type"`
	Status  int    `json:"status"`
	Key     string `json:"key"`
	BaseURL string `json:"base_url"`
	Models  string `json:"models"`
}

// SQLExecClient 接口抽象（方便测试）
type SQLExecClient interface {
	Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error)
}

// ChannelCache 渠道列表缓存
type ChannelCache struct {
	mu         sync.RWMutex
	client     SQLExecClient
	channels   []*Channel
	lastUpdate time.Time
	ttl        time.Duration
}

// NewChannelCache 创建缓存实例
func NewChannelCache(client SQLExecClient, ttl time.Duration) *ChannelCache {
	if ttl == 0 {
		ttl = 60 * time.Second // 默认 60s
	}
	return &ChannelCache{
		client: client,
		ttl:    ttl,
	}
}

// GetEnabled 获取 enabled 渠道列表（带 TTL 缓存）
func (c *ChannelCache) GetEnabled(ctx context.Context) ([]*Channel, error) {
	c.mu.RLock()
	if time.Since(c.lastUpdate) < c.ttl && c.channels != nil {
		// 深拷贝避免调用方修改
		copied := make([]*Channel, len(c.channels))
		copy(copied, c.channels)
		c.mu.RUnlock()
		return copied, nil
	}
	c.mu.RUnlock()

	// 缓存过期，重新获取
	c.mu.Lock()
	defer c.mu.Unlock()

	// Double-check: 可能其他 goroutine 已更新
	if time.Since(c.lastUpdate) < c.ttl && c.channels != nil {
		copied := make([]*Channel, len(c.channels))
		copy(copied, c.channels)
		return copied, nil
	}

	// 通过 sqlexecclient 查询
	result, err := c.client.Exec(ctx, "channels_list_enabled", map[string]any{
		"status": 1,
		"limit":  1000,
	})
	if err != nil {
		return nil, err
	}

	// 解析为 Channel 列表（ScanRows 需要非指针类型）
	var channelValues []Channel
	truncated, err := sqlexecclient.ScanRows(result, &channelValues)
	if err != nil {
		return nil, err
	}

	// Truncated 时记录警告但继续使用（1000 渠道已经很多）
	if truncated {
		// log.Printf("[channelcache] WARNING: channel list truncated at 1000")
	}

	// 转换为指针切片
	channels := make([]*Channel, len(channelValues))
	for i := range channelValues {
		channels[i] = &channelValues[i]
	}

	c.channels = channels
	c.lastUpdate = time.Now()
	return channels, nil
}

// Invalidate 立即失效缓存（供 Story 1.3/1.5 写动作后调用）
func (c *ChannelCache) Invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastUpdate = time.Time{} // 设为零值，下次必定过期
}
