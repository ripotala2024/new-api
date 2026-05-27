package metrics

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/store"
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
