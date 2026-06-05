// ops-site/internal/cron/probe/job_test.go
package probe

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// mockProber 模拟探活器（固定延迟）
type mockProber struct {
	delay time.Duration
}

func (m *mockProber) Probe(ctx context.Context, channel *channelcache.Channel) ProbeResult {
	time.Sleep(m.delay)
	return ProbeResult{
		Endpoint:     "http://mock/v1/models",
		HTTPStatus:   200,
		DurationMs:   int(m.delay.Milliseconds()),
		MetadataJSON: `{"data":[{"id":"gpt-4"}]}`,
	}
}

// mockChannelCache 模拟渠道缓存
type mockChannelCache struct {
	channels []*channelcache.Channel
}

func (m *mockChannelCache) GetEnabled(ctx context.Context) ([]*channelcache.Channel, error) {
	return m.channels, nil
}

func (m *mockChannelCache) Invalidate() {}

// mockProbeRepo 模拟探活仓储（内存存储）
type mockProbeRepo struct {
	mu      sync.Mutex
	records []*models.ProbeHistory
}

func (m *mockProbeRepo) Insert(ctx context.Context, p *models.ProbeHistory) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, p)
	return nil
}

func (m *mockProbeRepo) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.records)
}

func (m *mockProbeRepo) GetRecords() []*models.ProbeHistory {
	m.mu.Lock()
	defer m.mu.Unlock()
	copied := make([]*models.ProbeHistory, len(m.records))
	copy(copied, m.records)
	return copied
}

// TestProbeJob_Tick_100Channels_WithinOneMinute 测试 100 渠道并发探活
func TestProbeJob_Tick_100Channels_WithinOneMinute(t *testing.T) {
	// 构造 100 个渠道
	channels := make([]*channelcache.Channel, 100)
	for i := 0; i < 100; i++ {
		channels[i] = &channelcache.Channel{
			ID:      i + 1,
			Type:    1,
			Key:     "test-key",
			BaseURL: "http://mock",
		}
	}

	cache := &mockChannelCache{channels: channels}
	prober := &mockProber{delay: 100 * time.Millisecond} // 每次探活 100ms
	repo := &mockProbeRepo{}

	job := NewProbeJob(cache, prober, repo, 32, nil, nil) // nil evaluator, nil disabler (测试不关心规则评估和禁用)

	// 执行探活
	start := time.Now()
	err := job.Tick(context.Background())
	duration := time.Since(start)

	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}

	// 验证耗时 < 60s（理论上 100 渠道 / 32 并发 * 100ms ≈ 320ms）
	if duration > 60*time.Second {
		t.Errorf("Tick took %v, expected < 60s", duration)
	}

	// 验证记录数 = 100
	count := repo.Count()
	if count != 100 {
		t.Errorf("expected 100 records, got %d", count)
	}

	// 验证所有记录 source=auto
	records := repo.GetRecords()
	for _, r := range records {
		if r.Source != "auto" {
			t.Errorf("expected source='auto', got '%s'", r.Source)
		}
	}

	t.Logf("Tick completed 100 channels in %v", duration)
}

// TestProbeJob_Tick_EmptyChannels 测试无渠道时的行为
func TestProbeJob_Tick_EmptyChannels(t *testing.T) {
	cache := &mockChannelCache{channels: []*channelcache.Channel{}}
	prober := &mockProber{delay: 100 * time.Millisecond}
	repo := &mockProbeRepo{}

	job := NewProbeJob(cache, prober, repo, 32, nil, nil) // nil evaluator, nil disabler

	err := job.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}

	if repo.Count() != 0 {
		t.Errorf("expected 0 records, got %d", repo.Count())
	}
}
