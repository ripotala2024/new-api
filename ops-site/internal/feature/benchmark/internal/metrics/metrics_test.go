package metrics

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
)

func TestAggregator_BasicCounters(t *testing.T) {
	a := NewAggregator(time.Now)
	now := time.Now().UnixMilli()
	for i := 0; i < 10; i++ {
		a.Observe(store.Request{Model: "m", Success: true, LatencyMs: int64(100 + i*10), TotalTokens: 1000, PromptTokens: 800, CompletionTokens: 200, CreatedAt: now})
	}
	a.Observe(store.Request{Model: "m", Success: false, ErrorKind: "5xx", CreatedAt: now})
	snap := a.Snapshot()
	m := snap["m"]
	if m.Total != 11 || m.Success != 10 || m.Failed != 1 {
		t.Errorf("counts %+v", m)
	}
	if m.TotalTokens != 10000 {
		t.Errorf("tokens %d", m.TotalTokens)
	}
	if m.P50LatencyMs < 100 || m.P50LatencyMs > 200 {
		t.Errorf("p50 = %d", m.P50LatencyMs)
	}
	if m.ErrorByKind["5xx"] != 1 {
		t.Errorf("err kind = %v", m.ErrorByKind)
	}
}

func TestAggregator_Timeseries(t *testing.T) {
	a := NewAggregator(time.Now)
	base := int64(1700000000)
	for i := 0; i < 5; i++ {
		a.Observe(store.Request{Model: "m", Success: true, TotalTokens: 100, CreatedAt: (base + int64(i)) * 1000})
	}
	pts := a.Timeseries("m", base)
	if len(pts) != 5 {
		t.Errorf("points = %d", len(pts))
	}
	if pts[0].TotalTokens != 100 {
		t.Errorf("first %+v", pts[0])
	}
}

// 已取消（用户主动停止 / 调度回收）独立计数：
// - 不计入 Total / Failed / 成功率分母
// - 不进 ErrorByKind（避免变成红色 pill）
func TestAggregator_CanceledIsolated(t *testing.T) {
	a := NewAggregator(time.Now)
	now := time.Now().UnixMilli()
	a.Observe(store.Request{Model: "m", Success: true, LatencyMs: 100, TotalTokens: 50, CreatedAt: now})
	a.Observe(store.Request{Model: "m", Success: false, ErrorKind: "5xx", CreatedAt: now})
	for i := 0; i < 8; i++ {
		a.Observe(store.Request{Model: "m", Success: false, ErrorKind: "canceled", ErrorMsg: "canceled", CreatedAt: now})
	}
	snap := a.Snapshot()
	m := snap["m"]
	if m.Total != 2 {
		t.Errorf("Total should exclude canceled, got %d", m.Total)
	}
	if m.Success != 1 || m.Failed != 1 {
		t.Errorf("S/F = %d/%d, want 1/1", m.Success, m.Failed)
	}
	if m.Canceled != 8 {
		t.Errorf("Canceled = %d, want 8", m.Canceled)
	}
	if _, ok := m.ErrorByKind["canceled"]; ok {
		t.Errorf("canceled must not appear in ErrorByKind: %v", m.ErrorByKind)
	}
	if m.ErrorByKind["5xx"] != 1 {
		t.Errorf("ErrorByKind[5xx] = %d, want 1", m.ErrorByKind["5xx"])
	}
}

// 模拟 RunIterator：把预设 events 流式回放给 Aggregator。
type fakeRunIter struct {
	events []store.Request
}

func (f *fakeRunIter) IterateRun(runID string, fn func(store.Request) error) error {
	for _, r := range f.events {
		if r.RunID != runID {
			continue
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return nil
}

// Rehydrate：把指定 run 的 events 回放进 Aggregator，
// 重启不丢累计——这是"持久化 run_id"的核心收益。
func TestAggregator_Rehydrate(t *testing.T) {
	now := time.Now().UnixMilli()
	it := &fakeRunIter{events: []store.Request{
		{RunID: "r1", Model: "m", Success: true, LatencyMs: 100, PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30, CreatedAt: now},
		{RunID: "r1", Model: "m", Success: true, LatencyMs: 200, PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30, CreatedAt: now + 1000},
		{RunID: "r1", Model: "m", Success: false, ErrorKind: "5xx", CreatedAt: now + 2000},
		{RunID: "r1", Model: "m", Success: false, ErrorKind: "canceled", CreatedAt: now + 3000},
		{RunID: "r2", Model: "m", Success: true, LatencyMs: 50, TotalTokens: 5, CreatedAt: now}, // 不属于 r1，应被忽略
	}}
	a := NewAggregator(time.Now)
	n, err := a.Rehydrate(it, "r1")
	if err != nil {
		t.Fatalf("rehydrate: %v", err)
	}
	if n != 4 {
		t.Errorf("回灌条数 = %d, want 4", n)
	}
	m := a.Snapshot()["m"]
	if m.Total != 3 || m.Success != 2 || m.Failed != 1 || m.Canceled != 1 {
		t.Errorf("counts = %+v", m)
	}
	if m.TotalTokens != 60 {
		t.Errorf("TotalTokens = %d, want 60", m.TotalTokens)
	}
	if m.ErrorByKind["5xx"] != 1 {
		t.Errorf("ErrorByKind[5xx] = %d", m.ErrorByKind["5xx"])
	}
}

// nil iterator / 空 runID 不应崩溃，返回 0 条
func TestAggregator_Rehydrate_NoOp(t *testing.T) {
	a := NewAggregator(time.Now)
	n, err := a.Rehydrate(nil, "r1")
	if err != nil || n != 0 {
		t.Errorf("nil it: n=%d err=%v", n, err)
	}
	n, err = a.Rehydrate(&fakeRunIter{}, "")
	if err != nil || n != 0 {
		t.Errorf("empty runID: n=%d err=%v", n, err)
	}
}
