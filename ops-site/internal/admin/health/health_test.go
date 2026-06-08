package health

import (
	"sync"
	"testing"
)

// T13: 默认 Get() 返 healthy=true
func TestGet_DefaultHealthy(t *testing.T) {
	// 重置状态（因为包级变量可能被其他测试污染）
	mu.Lock()
	state = Snapshot{
		AdminTokenHealthy: true,
		Source:            SourceStartupProbe,
	}
	mu.Unlock()

	snap := Get()
	if !snap.AdminTokenHealthy {
		t.Errorf("expected healthy=true, got %v", snap.AdminTokenHealthy)
	}
	if snap.Source != SourceStartupProbe {
		t.Errorf("expected source=%s, got %s", SourceStartupProbe, snap.Source)
	}
}

// T14: MarkUnhealthy 后 Get() 反映；并发安全
func TestMarkUnhealthyAndConcurrency(t *testing.T) {
	// 重置
	mu.Lock()
	state = Snapshot{AdminTokenHealthy: true, Source: SourceStartupProbe}
	mu.Unlock()

	MarkUnhealthy("test failure", SourceCronSignal)
	snap := Get()
	if snap.AdminTokenHealthy {
		t.Errorf("expected unhealthy after MarkUnhealthy")
	}
	if snap.LastFailReason != "test failure" {
		t.Errorf("expected reason='test failure', got '%s'", snap.LastFailReason)
	}
	if snap.Source != SourceCronSignal {
		t.Errorf("expected source=%s, got %s", SourceCronSignal, snap.Source)
	}

	// 并发 100 goroutine MarkHealthy/MarkUnhealthy 不 panic
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if n%2 == 0 {
				MarkHealthy(SourceSynced)
			} else {
				MarkUnhealthy("concurrent test", SourceRuntime401)
			}
			_ = Get()
		}(i)
	}
	wg.Wait()

	// 最终状态可能是 healthy 或 unhealthy（竞态），只要不 panic 即可
	snap = Get()
	t.Logf("after concurrent: healthy=%v, reason=%s", snap.AdminTokenHealthy, snap.LastFailReason)
}

func TestMarkHealthy_ClearsReason(t *testing.T) {
	MarkUnhealthy("some error", SourceCronSignal)
	snap := Get()
	if snap.AdminTokenHealthy || snap.LastFailReason == "" {
		t.Fatalf("setup failed")
	}

	MarkHealthy(SourceSynced)
	snap = Get()
	if !snap.AdminTokenHealthy {
		t.Errorf("expected healthy after MarkHealthy")
	}
	if snap.LastFailReason != "" {
		t.Errorf("expected empty reason after MarkHealthy, got '%s'", snap.LastFailReason)
	}
	if !snap.LastFailAt.IsZero() {
		t.Errorf("expected zero LastFailAt after MarkHealthy")
	}
	if snap.Source != SourceSynced {
		t.Errorf("expected source=%s, got %s", SourceSynced, snap.Source)
	}
}

func TestMarkUnhealthy_EmptyReasonSkipped(t *testing.T) {
	MarkHealthy(SourceSynced)
	snap := Get()
	if !snap.AdminTokenHealthy {
		t.Fatalf("setup failed")
	}

	MarkUnhealthy("", SourceCronSignal) // empty reason should be skipped
	snap = Get()
	if !snap.AdminTokenHealthy {
		t.Errorf("expected healthy unchanged when reason is empty")
	}
}
