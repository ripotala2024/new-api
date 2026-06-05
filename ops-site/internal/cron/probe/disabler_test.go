package probe

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
)

// mockAdminClientForDisabler 模拟 AdminClient
type mockAdminClientForDisabler struct {
	disableCalls int
	disableFunc  func(ctx context.Context, channelID int, reason string) error
	mu           sync.Mutex
}

func (m *mockAdminClientForDisabler) DisableChannel(ctx context.Context, channelID int, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.disableCalls++
	if m.disableFunc != nil {
		return m.disableFunc(ctx, channelID, reason)
	}
	return nil
}

// Mock ChannelCache (for Disabler tests)
type mockDisablerChannelCache struct {
	invalidateCalls int
	mu              sync.Mutex
}

func (m *mockDisablerChannelCache) GetEnabled(ctx context.Context) ([]*channelcache.Channel, error) {
	return nil, nil
}

func (m *mockDisablerChannelCache) Invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invalidateCalls++
}

// Mock Auditor
type mockDisablerAuditor struct {
	logs []struct {
		Action     string
		ObjectType string
		ObjectID   string
	}
	mu sync.Mutex
}

func (m *mockDisablerAuditor) Write(ctx context.Context, actor, action, objectType, objectID, beforeJSON, afterJSON, contextJSON string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs = append(m.logs, struct {
		Action     string
		ObjectType string
		ObjectID   string
	}{
		Action:     action,
		ObjectType: objectType,
		ObjectID:   objectID,
	})
	return nil
}

// Mock Alerter
type mockDisablerAlerter struct {
	alerts []alert.Event
	mu     sync.Mutex
}

func (m *mockDisablerAlerter) Send(ctx context.Context, event alert.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.alerts = append(m.alerts, event)
	return nil
}

// TestDisablerSuccess 测试一次成功的禁用操作
func TestDisablerSuccess(t *testing.T) {
	mockClient := &mockAdminClientForDisabler{
		disableFunc: func(ctx context.Context, channelID int, reason string) error {
			return nil // 首次成功
		},
	}
	mockCache := &mockDisablerChannelCache{}
	mockAud := &mockDisablerAuditor{}
	mockAlert := &mockDisablerAlerter{}

	disabler := NewDisabler(mockClient, mockCache, mockAud, mockAlert, 1, 10)
	disabler.Start()
	defer disabler.Shutdown(5 * time.Second)

	// 提交任务
	hit := RuleHit{RuleID: 1, ChannelID: 123, RuleName: "连续失败", Action: "disable"}
	err := disabler.Submit(123, hit)
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}

	// 等待处理完成
	time.Sleep(500 * time.Millisecond)

	// 验证
	mockClient.mu.Lock()
	if mockClient.disableCalls != 1 {
		t.Errorf("Expected 1 DisableChannel call, got %d", mockClient.disableCalls)
	}
	mockClient.mu.Unlock()

	mockAud.mu.Lock()
	if len(mockAud.logs) != 1 || mockAud.logs[0].Action != "disable" {
		t.Errorf("Expected 1 audit log with action=disable, got %v", mockAud.logs)
	}
	mockAud.mu.Unlock()

	mockAlert.mu.Lock()
	if len(mockAlert.alerts) != 1 {
		t.Errorf("Expected 1 alert, got %d", len(mockAlert.alerts))
	}
	mockAlert.mu.Unlock()

	// C4: 成功路径必须失效一次缓存
	mockCache.mu.Lock()
	if mockCache.invalidateCalls != 1 {
		t.Errorf("Expected 1 cache.Invalidate call on success, got %d", mockCache.invalidateCalls)
	}
	mockCache.mu.Unlock()
}
func TestDisablerRetrySuccess(t *testing.T) {
	attempts := 0
	mockClient := &mockAdminClientForDisabler{
		disableFunc: func(ctx context.Context, channelID int, reason string) error {
			attempts++
			if attempts == 1 {
				return errors.New("timeout") // 首次失败
			}
			return nil // 第二次成功
		},
	}
	mockCache := &mockDisablerChannelCache{}
	mockAud := &mockDisablerAuditor{}
	mockAlert := &mockDisablerAlerter{}

	disabler := NewDisabler(mockClient, mockCache, mockAud, mockAlert, 1, 10)
	disabler.Start()
	defer disabler.Shutdown(5 * time.Second)

	// 提交任务
	hit := RuleHit{RuleID: 1, ChannelID: 456, RuleName: "测试重试", Action: "disable"}
	err := disabler.Submit(456, hit)
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}

	// 等待处理完成（需要足够时间等待重试）
	time.Sleep(2 * time.Second)

	// 验证
	mockClient.mu.Lock()
	if mockClient.disableCalls != 2 {
		t.Errorf("Expected 2 DisableChannel calls (1 fail + 1 success), got %d", mockClient.disableCalls)
	}
	mockClient.mu.Unlock()

	mockAud.mu.Lock()
	if len(mockAud.logs) != 1 || mockAud.logs[0].Action != "disable" {
		t.Errorf("Expected audit action=disable (not disable_failed), got %v", mockAud.logs)
	}
	mockAud.mu.Unlock()

	// C4: 重试最终成功也只 invalidate 一次（不在每次重试都失效）
	mockCache.mu.Lock()
	if mockCache.invalidateCalls != 1 {
		t.Errorf("Expected exactly 1 cache.Invalidate after retry-then-success, got %d", mockCache.invalidateCalls)
	}
	mockCache.mu.Unlock()
}
func TestDisablerAllRetryFailed(t *testing.T) {
	mockClient := &mockAdminClientForDisabler{
		disableFunc: func(ctx context.Context, channelID int, reason string) error {
			return errors.New("5xx error") // 始终失败
		},
	}
	mockCache := &mockDisablerChannelCache{}
	mockAud := &mockDisablerAuditor{}
	mockAlert := &mockDisablerAlerter{}

	disabler := NewDisabler(mockClient, mockCache, mockAud, mockAlert, 1, 10)
	disabler.Start()
	defer disabler.Shutdown(10 * time.Second)

	// 提交任务
	hit := RuleHit{RuleID: 1, ChannelID: 789, RuleName: "测试全失败", Action: "disable"}
	err := disabler.Submit(789, hit)
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}

	// 等待处理完成（3 次重试约 7s: 0s + 1s + 2s + 4s）
	time.Sleep(10 * time.Second)

	// 验证
	mockClient.mu.Lock()
	if mockClient.disableCalls != 3 {
		t.Errorf("Expected 3 DisableChannel calls (3 retries), got %d", mockClient.disableCalls)
	}
	mockClient.mu.Unlock()

	mockAud.mu.Lock()
	if len(mockAud.logs) != 1 || mockAud.logs[0].Action != "disable_failed" {
		t.Errorf("Expected audit action=disable_failed, got %v", mockAud.logs)
	}
	mockAud.mu.Unlock()

	mockAlert.mu.Lock()
	if len(mockAlert.alerts) != 1 {
		t.Errorf("Expected 1 alert (disable_failed), got %d", len(mockAlert.alerts))
	}
	if len(mockAlert.alerts) > 0 && mockAlert.alerts[0].Severity != alert.SeverityError {
		t.Errorf("Expected alert severity=error, got %s", mockAlert.alerts[0].Severity)
	}
	mockAlert.mu.Unlock()

	// C4: 全部重试失败时不应失效缓存（不污染缓存状态）
	mockCache.mu.Lock()
	if mockCache.invalidateCalls != 0 {
		t.Errorf("Expected 0 cache.Invalidate call on all-failed, got %d", mockCache.invalidateCalls)
	}
	mockCache.mu.Unlock()
}

// TestDisablerQueueFull 测试队列满处理
func TestDisablerQueueFull(t *testing.T) {
	mockClient := &mockAdminClientForDisabler{
		disableFunc: func(ctx context.Context, channelID int, reason string) error {
			time.Sleep(100 * time.Millisecond) // 慢速处理，让队列填满
			return nil
		},
	}
	mockCache := &mockDisablerChannelCache{}
	mockAud := &mockDisablerAuditor{}
	mockAlert := &mockDisablerAlerter{}

	// 创建小队列（容量 2）
	disabler := NewDisabler(mockClient, mockCache, mockAud, mockAlert, 1, 2)
	disabler.Start()
	defer disabler.Shutdown(5 * time.Second)

	// 填满队列
	hit := RuleHit{RuleID: 1, RuleName: "测试队列", Action: "disable"}
	for i := 0; i < 2; i++ {
		err := disabler.Submit(100+i, hit)
		if err != nil {
			t.Fatalf("Submit %d failed: %v", i, err)
		}
	}

	// 第 3 个提交应该返回 ErrQueueFull
	err := disabler.Submit(999, hit)
	if err != ErrQueueFull {
		t.Errorf("Expected ErrQueueFull, got %v", err)
	}

	// 验证发送了队列满告警
	time.Sleep(200 * time.Millisecond)
	mockAlert.mu.Lock()
	foundQueueFullAlert := false
	for _, a := range mockAlert.alerts {
		if a.DedupKey == "disabler:queue-full" {
			foundQueueFullAlert = true
			break
		}
	}
	mockAlert.mu.Unlock()

	if !foundQueueFullAlert {
		t.Error("Expected queue-full alert, but not found")
	}
}
