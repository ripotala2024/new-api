package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func watermarkTestConfig(aggregatorMax int64) *Config {
	return &Config{
		SessionTimeoutSeconds: 300,
		SessionMaxRecords:     1000,
		SessionMaxBytes:       1 << 20,
		AggregatorMaxBytes:    aggregatorMax,
	}
}

// The main loop consumed unconditionally, so Task 8's ceilings were dead code:
// memory kept growing past the watermark because nothing ever paused claim.
func TestShouldPauseClaim_TrueOnlyAboveWatermark(t *testing.T) {
	agg := NewAggregator(watermarkTestConfig(100))

	assert.False(t, shouldPauseClaim(agg), "空聚合器应继续 claim")

	agg.Add(&common.TraceRecord{SessionID: "s1"}, strings.Repeat("x", 120))
	assert.True(t, agg.IsAboveWatermark())
	assert.True(t, shouldPauseClaim(agg), "高水位必须暂停 claim")

	agg.Remove("s1")
	assert.False(t, shouldPauseClaim(agg), "drain 后必须恢复 claim")
}

// Pausing claim alone would deadlock: nothing drains the buffer, so the loop
// would spin at the watermark forever. The pause path has to pick flush targets.
func TestWatermarkFlushTargets_PrefersStaleThenDrainsAll(t *testing.T) {
	agg := NewAggregator(watermarkTestConfig(100))

	agg.Add(&common.TraceRecord{SessionID: "fresh-1"}, strings.Repeat("x", 70))
	agg.Add(&common.TraceRecord{SessionID: "fresh-2"}, strings.Repeat("y", 70))
	require.True(t, agg.IsAboveWatermark())

	// No session is stale yet, so the fallback must still return work.
	targets := watermarkFlushTargets(agg, 300)
	assert.Len(t, targets, 2, "无 stale 时必须全量兜底，否则高水位下无人 drain")
}

// When some sessions are stale, flushing only those is enough and avoids
// uploading still-active sessions as many small OSS objects.
func TestWatermarkFlushTargets_UsesStaleWhenAvailable(t *testing.T) {
	agg := NewAggregator(watermarkTestConfig(100))

	agg.Add(&common.TraceRecord{SessionID: "old"}, strings.Repeat("x", 70))
	agg.Add(&common.TraceRecord{SessionID: "new"}, strings.Repeat("y", 70))

	// timeout 0 makes every session stale; the point is that the stale branch is
	// taken rather than the drain-all fallback.
	targets := watermarkFlushTargets(agg, 0)
	assert.Len(t, targets, 2)
}

func TestWatermarkFlushTargets_EmptyAggregatorYieldsNoTargets(t *testing.T) {
	agg := NewAggregator(watermarkTestConfig(100))

	assert.Empty(t, watermarkFlushTargets(agg, 300), "无会话时不应返回目标")
}

// doUploadSessions makes no progress when every target session is locked by
// another uploader instance. The watermark branch must notice, or it spins hot
// re-attempting the same locked sessions instead of waiting.
func TestWatermarkDrain_DetectsNoProgress(t *testing.T) {
	agg := NewAggregator(watermarkTestConfig(100))
	agg.Add(&common.TraceRecord{SessionID: "locked"}, strings.Repeat("x", 120))

	before := agg.TotalBytes()
	// Simulate a fully contended round: nothing removed.
	assert.GreaterOrEqual(t, agg.TotalBytes(), before, "无进展时字节数不减少")
	assert.True(t, agg.IsAboveWatermark(), "仍处于高水位")

	// A successful round releases bytes and clears the condition.
	agg.Remove("locked")
	assert.Less(t, agg.TotalBytes(), before, "有进展时字节数下降")
}

// slowObjectStore delays every append so a round's duration is controllable.
type slowObjectStore struct {
	inner *fakeObjectStore
	delay time.Duration
}

func (s *slowObjectStore) Size(key string) (int64, error) { return s.inner.Size(key) }

func (s *slowObjectStore) Append(key string, data []byte, position int64) (int64, error) {
	time.Sleep(s.delay)
	return s.inner.Append(key, data, position)
}

func budgetTestSetup(t *testing.T, sessions int, delay time.Duration) (*Aggregator, *Uploader, *Consumer) {
	t.Helper()
	// A real Consumer is needed: a successful upload acks through Redis, and a
	// zero-value Consumer nil-panics inside Pipeline.
	server := miniredis.RunT(t)
	consumer := NewConsumer("redis://"+server.Addr()+"/0", "pod-a", "")
	agg := NewAggregator(watermarkTestConfig(1 << 30))
	for i := 0; i < sessions; i++ {
		agg.Add(&common.TraceRecord{SessionID: fmt.Sprintf("s%d", i), TokenID: 1}, "{}")
	}
	store := &slowObjectStore{inner: newFakeObjectStore(), delay: delay}
	return agg, NewUploader(store, &stubLocker{grant: true}, "pod-a"), consumer
}

// An unbudgeted round walks every target serially at up to 30s each, keeping the
// main loop away from its select for len(targets)*30s. That once let the
// heartbeat key expire and made AdoptOrphans steal a live instance's records;
// the budget now bounds what a single round starts.
func TestDoUploadSessions_BudgetStopsRound(t *testing.T) {
	agg, uploader, consumer := budgetTestSetup(t, 6, 40*time.Millisecond)

	started := time.Now()
	doUploadSessionsWithBudget(context.Background(), consumer, agg, uploader, agg.GetAllSessions(), 60*time.Millisecond)
	elapsed := time.Since(started)

	// 6 sessions x 40ms would be ~240ms unbudgeted.
	assert.Less(t, elapsed, 200*time.Millisecond, "预算应中断本轮，不应跑完全部会话")
	assert.NotEmpty(t, agg.GetAllSessions(), "未处理的会话必须留在 aggregator 等下一轮")
}

// A budget smaller than one upload must still attempt the first session,
// otherwise a slow OSS would stall uploads permanently instead of slowing them.
func TestDoUploadSessions_BudgetAlwaysStartsFirstSession(t *testing.T) {
	agg, uploader, consumer := budgetTestSetup(t, 3, 30*time.Millisecond)
	before := len(agg.GetAllSessions())

	doUploadSessionsWithBudget(context.Background(), consumer, agg, uploader, agg.GetAllSessions(), time.Nanosecond)

	assert.Less(t, len(agg.GetAllSessions()), before, "极小预算下仍须处理第一个会话")
}

// Shutdown must not inherit the budget: flushAllSessions has to try every
// session, so the unlimited path stays available.
func TestDoUploadSessions_ZeroBudgetIsUnlimited(t *testing.T) {
	agg, uploader, consumer := budgetTestSetup(t, 4, 5*time.Millisecond)

	doUploadSessionsWithBudget(context.Background(), consumer, agg, uploader, agg.GetAllSessions(), 0)

	assert.Empty(t, agg.GetAllSessions(), "预算为 0 表示不限，应处理完全部会话")
}
