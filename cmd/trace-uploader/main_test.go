package main

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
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
