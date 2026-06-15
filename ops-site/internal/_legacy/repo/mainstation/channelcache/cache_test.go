// ops-site/internal/repo/mainstation/channelcache/cache_test.go
package channelcache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// mockClient 模拟 sqlexecclient.Client
type mockClient struct {
	callCount int
	result    *sqlexecclient.QueryResult
	err       error
}

func (m *mockClient) Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error) {
	m.callCount++
	return m.result, m.err
}

func TestChannelCache_GetEnabled_CacheHit(t *testing.T) {
	mock := &mockClient{
		result: &sqlexecclient.QueryResult{
			Columns: []string{"id", "type", "key", "base_url", "models"},
			Rows: [][]any{
				{float64(1), float64(1), "sk-test", "https://api.openai.com", "gpt-4"},
			},
			RowCount:   1,
			DurationMs: 10,
			Truncated:  false,
		},
	}

	cache := NewChannelCache(mock, 1*time.Second)

	// 第一次调用 - 缓存 miss
	channels1, err := cache.GetEnabled(context.Background())
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	if len(channels1) != 1 {
		t.Errorf("expected 1 channel, got %d", len(channels1))
	}
	if mock.callCount != 1 {
		t.Errorf("expected 1 sqlexec call, got %d", mock.callCount)
	}

	// 第二次调用 - 缓存 hit
	channels2, err := cache.GetEnabled(context.Background())
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if len(channels2) != 1 {
		t.Errorf("expected 1 channel, got %d", len(channels2))
	}
	if mock.callCount != 1 {
		t.Errorf("expected still 1 sqlexec call (cache hit), got %d", mock.callCount)
	}
}

func TestChannelCache_GetEnabled_CacheExpired(t *testing.T) {
	mock := &mockClient{
		result: &sqlexecclient.QueryResult{
			Columns:    []string{"id", "type", "key", "base_url", "models"},
			Rows:       [][]any{{float64(1), float64(1), "sk-test", "https://api.openai.com", "gpt-4"}},
			RowCount:   1,
			DurationMs: 10,
		},
	}

	cache := NewChannelCache(mock, 100*time.Millisecond) // 100ms TTL

	// 第一次调用
	_, err := cache.GetEnabled(context.Background())
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	if mock.callCount != 1 {
		t.Errorf("expected 1 sqlexec call, got %d", mock.callCount)
	}

	// 等待缓存过期
	time.Sleep(150 * time.Millisecond)

	// 第二次调用 - 缓存过期，重新获取
	_, err = cache.GetEnabled(context.Background())
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if mock.callCount != 2 {
		t.Errorf("expected 2 sqlexec calls (cache expired), got %d", mock.callCount)
	}
}

func TestChannelCache_Invalidate(t *testing.T) {
	mock := &mockClient{
		result: &sqlexecclient.QueryResult{
			Columns:    []string{"id", "type", "key", "base_url", "models"},
			Rows:       [][]any{{float64(1), float64(1), "sk-test", "https://api.openai.com", "gpt-4"}},
			RowCount:   1,
			DurationMs: 10,
		},
	}

	cache := NewChannelCache(mock, 10*time.Second) // 10s TTL

	// 第一次调用
	_, err := cache.GetEnabled(context.Background())
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	if mock.callCount != 1 {
		t.Errorf("expected 1 sqlexec call, got %d", mock.callCount)
	}

	// 主动 invalidate
	cache.Invalidate()

	// 第二次调用 - 缓存已失效，重新获取
	_, err = cache.GetEnabled(context.Background())
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if mock.callCount != 2 {
		t.Errorf("expected 2 sqlexec calls (invalidated), got %d", mock.callCount)
	}
}

func TestChannelCache_GetEnabled_Error(t *testing.T) {
	mock := &mockClient{
		err: errors.New("sqlexec error"),
	}

	cache := NewChannelCache(mock, 1*time.Second)

	_, err := cache.GetEnabled(context.Background())
	if err == nil {
		t.Error("expected error, got nil")
	}
	if err.Error() != "sqlexec error" {
		t.Errorf("unexpected error: %v", err)
	}
}
