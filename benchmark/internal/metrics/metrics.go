package metrics

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/influxdata/tdigest"
)

const tdigestCompression = 100.0

type ModelStats struct {
	Total      int64
	Success    int64
	Failed     int64
	StreamReqs int64

	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64

	// 暴露给 server 时调用 P50/P95/P99 即可
	latencyTd *tdigest.TDigest

	ErrorByKind map[string]int64
}

func newModelStats() *ModelStats {
	return &ModelStats{
		latencyTd:   tdigest.NewWithCompression(tdigestCompression),
		ErrorByKind: map[string]int64{},
	}
}

type bucket struct {
	tsSec       int64
	reqCount    int64
	totalTokens int64
}

type Aggregator struct {
	mu      sync.RWMutex
	now     func() time.Time
	models  map[string]*ModelStats
	buckets map[string][]bucket // model -> 最近 N 桶（每秒一桶）
}

func NewAggregator(now func() time.Time) *Aggregator {
	if now == nil {
		now = time.Now
	}
	return &Aggregator{
		now:     now,
		models:  map[string]*ModelStats{},
		buckets: map[string][]bucket{},
	}
}

const maxBuckets = 600 // 最多保留 10 分钟（每秒桶）

func (a *Aggregator) Observe(r store.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ms := a.models[r.Model]
	if ms == nil {
		ms = newModelStats()
		a.models[r.Model] = ms
	}
	ms.Total++
	if r.Success {
		ms.Success++
	} else {
		ms.Failed++
		if r.ErrorKind != "" {
			ms.ErrorByKind[r.ErrorKind]++
		}
	}
	if r.Stream {
		ms.StreamReqs++
	}
	ms.PromptTokens += r.PromptTokens
	ms.CompletionTokens += r.CompletionTokens
	ms.TotalTokens += r.TotalTokens
	if r.LatencyMs > 0 {
		ms.latencyTd.Add(float64(r.LatencyMs), 1)
	}

	tsSec := r.CreatedAt / 1000
	bs := a.buckets[r.Model]
	if n := len(bs); n > 0 && bs[n-1].tsSec == tsSec {
		bs[n-1].reqCount++
		bs[n-1].totalTokens += r.TotalTokens
	} else {
		bs = append(bs, bucket{tsSec: tsSec, reqCount: 1, totalTokens: r.TotalTokens})
		if len(bs) > maxBuckets {
			bs = bs[len(bs)-maxBuckets:]
		}
	}
	a.buckets[r.Model] = bs
}

func (a *Aggregator) Snapshot() map[string]ModelSnapshot {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make(map[string]ModelSnapshot, len(a.models))
	for k, v := range a.models {
		ek := make(map[string]int64, len(v.ErrorByKind))
		for kk, vv := range v.ErrorByKind {
			ek[kk] = vv
		}
		out[k] = ModelSnapshot{
			Total: v.Total, Success: v.Success, Failed: v.Failed, StreamReqs: v.StreamReqs,
			PromptTokens: v.PromptTokens, CompletionTokens: v.CompletionTokens, TotalTokens: v.TotalTokens,
			P50LatencyMs: int64(v.latencyTd.Quantile(0.5)),
			P95LatencyMs: int64(v.latencyTd.Quantile(0.95)),
			P99LatencyMs: int64(v.latencyTd.Quantile(0.99)),
			ErrorByKind:  ek,
		}
	}
	return out
}

type ModelSnapshot struct {
	Total            int64            `json:"total"`
	Success          int64            `json:"success"`
	Failed           int64            `json:"failed"`
	StreamReqs       int64            `json:"stream_reqs"`
	PromptTokens     int64            `json:"prompt_tokens"`
	CompletionTokens int64            `json:"completion_tokens"`
	TotalTokens      int64            `json:"total_tokens"`
	P50LatencyMs     int64            `json:"p50_latency_ms"`
	P95LatencyMs     int64            `json:"p95_latency_ms"`
	P99LatencyMs     int64            `json:"p99_latency_ms"`
	ErrorByKind      map[string]int64 `json:"error_by_kind"`
}

type TimeseriesPoint struct {
	TsSec       int64 `json:"ts"`
	ReqCount    int64 `json:"req"`
	TotalTokens int64 `json:"tokens"`
}

func (a *Aggregator) Timeseries(model string, sinceSec int64) []TimeseriesPoint {
	a.mu.RLock()
	defer a.mu.RUnlock()
	bs := a.buckets[model]
	out := make([]TimeseriesPoint, 0, len(bs))
	for _, b := range bs {
		if b.tsSec < sinceSec {
			continue
		}
		out = append(out, TimeseriesPoint{TsSec: b.tsSec, ReqCount: b.reqCount, TotalTokens: b.totalTokens})
	}
	return out
}
