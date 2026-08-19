package main

import (
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAggregator_AddAndGet(t *testing.T) {
	aggregator := NewAggregator(unboundedTestConfig(30))

	// Add multiple records to same session
	record1 := &common.TraceRecord{
		TokenID:   100,
		SessionID: "sess-agg-1",
		FlowID:    "flow-1",
		Duration:  1.5,
		Request:   map[string]interface{}{"model": "gpt-4"},
		Response:  map[string]interface{}{"id": "msg-1"},
		Timestamp: time.Now(),
	}

	record2 := &common.TraceRecord{
		TokenID:   100,
		SessionID: "sess-agg-1",
		FlowID:    "flow-2",
		Duration:  2.0,
		Request:   map[string]interface{}{"model": "gpt-4"},
		Response:  map[string]interface{}{"id": "msg-2"},
		Timestamp: time.Now().Add(1 * time.Second),
	}

	aggregator.Add(record1, "raw1")
	aggregator.Add(record2, "raw2")

	// Verify session has 2 records
	records := aggregator.Get("sess-agg-1")
	require.NotNil(t, records)
	assert.Len(t, records, 2)
	assert.Equal(t, "flow-1", records[0].FlowID)
	assert.Equal(t, "flow-2", records[1].FlowID)
}

func TestAggregator_ShouldUpload(t *testing.T) {
	aggregator := NewAggregator(unboundedTestConfig(1)) // 1 second timeout

	record := &common.TraceRecord{
		TokenID:   200,
		SessionID: "sess-timeout",
		FlowID:    "flow-timeout",
		Duration:  1.0,
		Timestamp: time.Now(),
	}

	aggregator.Add(record, "")

	// Should not upload immediately
	assert.False(t, aggregator.ShouldUpload("sess-timeout", 1))

	// Wait for timeout
	time.Sleep(1200 * time.Millisecond)

	// Should upload now
	assert.True(t, aggregator.ShouldUpload("sess-timeout", 1))
}

func TestAggregator_GetStaleSessions(t *testing.T) {
	aggregator := NewAggregator(unboundedTestConfig(30))

	// Add records to multiple sessions with different timestamps
	now := time.Now()

	record1 := &common.TraceRecord{
		TokenID:   300,
		SessionID: "sess-stale-1",
		FlowID:    "flow-1",
		Timestamp: now.Add(-2 * time.Minute),
	}
	record2 := &common.TraceRecord{
		TokenID:   300,
		SessionID: "sess-stale-2",
		FlowID:    "flow-2",
		Timestamp: now.Add(-10 * time.Second),
	}

	aggregator.Add(record1, "raw1")
	aggregator.Add(record2, "raw2")

	// Manually set LastActivity to simulate passage of time
	aggregator.sessions["sess-stale-1"].LastActivity = now.Add(-2 * time.Minute)
	aggregator.sessions["sess-stale-2"].LastActivity = now.Add(-10 * time.Second)

	// Get stale sessions (timeout: 60 seconds)
	staleSessions := aggregator.GetStaleSessions(60)

	// sess-stale-1 should be stale (2 minutes > 60 seconds)
	// sess-stale-2 should NOT be stale (10 seconds < 60 seconds)
	assert.Len(t, staleSessions, 1)
	assert.Equal(t, "sess-stale-1", staleSessions[0])
}

func TestAggregator_RemoveSession(t *testing.T) {
	aggregator := NewAggregator(unboundedTestConfig(30))

	record := &common.TraceRecord{
		TokenID:   400,
		SessionID: "sess-remove",
		FlowID:    "flow-remove",
		Timestamp: time.Now(),
	}

	aggregator.Add(record, `{"flow_id":"flow-remove"}`)

	// Verify session exists
	records := aggregator.Get("sess-remove")
	assert.Len(t, records, 1)

	// Remove session — should return raw items
	rawItems := aggregator.Remove("sess-remove")
	assert.Len(t, rawItems, 1)
	assert.Equal(t, `{"flow_id":"flow-remove"}`, rawItems[0])

	// Verify session is gone
	records = aggregator.Get("sess-remove")
	assert.Nil(t, records)
}

func TestAggregator_GetAllSessions(t *testing.T) {
	aggregator := NewAggregator(unboundedTestConfig(30))

	// Add records to multiple sessions
	for i := 1; i <= 3; i++ {
		record := &common.TraceRecord{
			TokenID:   500,
			SessionID: "sess-all-" + string(rune('0'+i)),
			FlowID:    "flow-" + string(rune('0'+i)),
			Timestamp: time.Now(),
		}
		aggregator.Add(record, "")
	}

	// Get all sessions
	allSessions := aggregator.GetAllSessions()
	assert.Len(t, allSessions, 3)
}

func TestAggregator_ConcurrentAccess(t *testing.T) {
	aggregator := NewAggregator(unboundedTestConfig(30))

	// Concurrent writes
	done := make(chan bool)
	for i := 0; i < 10; i++ {
		go func(id int) {
			record := &common.TraceRecord{
				TokenID:   600,
				SessionID: "sess-concurrent",
				FlowID:    "flow-" + string(rune('0'+id)),
				Timestamp: time.Now(),
			}
			aggregator.Add(record, "")
			done <- true
		}(i)
	}

	// Wait for all goroutines
	for i := 0; i < 10; i++ {
		<-done
	}

	// Verify all records were added
	records := aggregator.Get("sess-concurrent")
	assert.Len(t, records, 10)
}

// unboundedTestConfig keeps the pre-existing tests exercising idle-timeout
// behaviour only: their ceilings are set high enough never to fire, so the flush
// flag stays out of the way.
func unboundedTestConfig(timeoutSeconds int) *Config {
	return &Config{
		SessionTimeoutSeconds: timeoutSeconds,
		SessionMaxRecords:     1 << 20,
		SessionMaxBytes:       1 << 40,
		AggregatorMaxBytes:    1 << 40,
	}
}

// boundedTestConfig builds a Config with small ceilings so the bounds are
// reachable without allocating megabytes in a test.
func boundedTestConfig(maxRecords int, maxBytes, aggregatorMax int64) *Config {
	return &Config{
		SessionTimeoutSeconds: 30,
		SessionMaxRecords:     maxRecords,
		SessionMaxBytes:       maxBytes,
		AggregatorMaxBytes:    aggregatorMax,
	}
}

func boundedTestRecord(sessionID string) *common.TraceRecord {
	return &common.TraceRecord{SessionID: sessionID, TokenID: 1}
}

// Idle timeout was the only flush trigger, so a session receiving a steady
// stream of records never became stale and grew until the process died. A record
// count ceiling gives such a session a second way out.
func TestAggregator_AddSignalsFlushOnRecordCount(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(3, 1<<20, 1<<30))

	assert.False(t, agg.Add(boundedTestRecord("s1"), "a"), "未达上限不应要求 flush")
	assert.False(t, agg.Add(boundedTestRecord("s1"), "b"))
	assert.True(t, agg.Add(boundedTestRecord("s1"), "c"), "达到记录数上限应要求 flush")
}

// Record count alone is not enough: a handful of long-context records can hold
// far more memory than many small ones, so bytes need their own ceiling.
func TestAggregator_AddSignalsFlushOnBytes(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 100, 1<<30))

	assert.False(t, agg.Add(boundedTestRecord("s1"), strings.Repeat("x", 50)))
	assert.True(t, agg.Add(boundedTestRecord("s1"), strings.Repeat("y", 60)),
		"累计字节超限应要求 flush")
}

// The per-session ceilings do not bound the process: many concurrently active
// sessions each stay under their own limit while the total still grows without
// end. The global watermark is what actually caps uploader memory.
func TestAggregator_WatermarkTracksBytesAcrossSessions(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 1<<20, 100))

	assert.False(t, agg.IsAboveWatermark(), "空聚合器不应处于高水位")

	agg.Add(boundedTestRecord("s1"), strings.Repeat("x", 60))
	assert.False(t, agg.IsAboveWatermark())

	agg.Add(boundedTestRecord("s2"), strings.Repeat("y", 60))
	assert.True(t, agg.IsAboveWatermark(), "跨会话累计超限应进入高水位")
}

// Without releasing bytes on Remove the watermark would latch on permanently
// after the first burst and the uploader would stop claiming for good.
func TestAggregator_RemoveReleasesWatermarkBytes(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 1<<20, 100))

	agg.Add(boundedTestRecord("s1"), strings.Repeat("x", 120))
	require.True(t, agg.IsAboveWatermark())

	agg.Remove("s1")

	assert.False(t, agg.IsAboveWatermark(), "flush 后必须退出高水位")
	assert.Zero(t, agg.TotalBytes(), "移除会话应归还其字节数")
}

// Remove is also reached for sessions that were never added (the empty-records
// path in doUploadSessions). Double counting there would drive totalBytes
// negative and disable the watermark.
func TestAggregator_RemoveIsIdempotentForWatermark(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 1<<20, 100))

	agg.Add(boundedTestRecord("s1"), strings.Repeat("x", 80))
	agg.Remove("s1")
	agg.Remove("s1")
	agg.Remove("never-existed")

	assert.Zero(t, agg.TotalBytes(), "重复移除不应把计数压成负数")
}

// Records arriving without a raw JSON form (rawItems shorter than records) must
// not be counted as bytes, or the watermark drifts away from real memory use.
func TestAggregator_EmptyRawIsNotCounted(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 1<<20, 1<<30))

	agg.Add(boundedTestRecord("s1"), "")

	assert.Zero(t, agg.TotalBytes(), "无 raw JSON 的记录不计字节")
}

// The flush flag is only useful if it stays true until the session is drained:
// the main loop may not act on the very first signal, and a flag that reset
// itself would let the buffer keep growing unnoticed.
func TestAggregator_FlushSignalPersistsUntilRemove(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(2, 1<<20, 1<<30))

	agg.Add(boundedTestRecord("s1"), "a")
	require.True(t, agg.Add(boundedTestRecord("s1"), "b"), "达到上限应报 flush")
	assert.True(t, agg.Add(boundedTestRecord("s1"), "c"), "未 flush 前应持续报警")

	agg.Remove("s1")

	assert.False(t, agg.Add(boundedTestRecord("s1"), "d"), "drain 后应回到正常")
}

// Bounds must not fire on a fresh session or every record would flush
// individually, defeating aggregation and producing one OSS object per record.
func TestAggregator_FirstRecordDoesNotFlushUnderDefaults(t *testing.T) {
	agg := NewAggregator(&Config{
		SessionTimeoutSeconds: 1800,
		SessionMaxRecords:     defaultSessionMaxRecords,
		SessionMaxBytes:       defaultSessionMaxBytes,
		AggregatorMaxBytes:    defaultAggregatorMaxBytes,
	})

	assert.False(t, agg.Add(boundedTestRecord("s1"), strings.Repeat("x", 4096)),
		"默认配置下单条常规记录不应触发 flush")
	assert.False(t, agg.IsAboveWatermark())
}

// High water mark handling needs a flush target. Sessions are only stale after
// the idle timeout, and at the watermark they are typically all still active —
// so stale is empty exactly when memory pressure is highest and the drain-all
// fallback is what actually releases memory.
func TestAggregator_GetAllSessionsCoversNonStaleUnderPressure(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 1<<20, 100))

	agg.Add(boundedTestRecord("busy-1"), strings.Repeat("x", 70))
	agg.Add(boundedTestRecord("busy-2"), strings.Repeat("y", 70))
	require.True(t, agg.IsAboveWatermark())

	assert.Empty(t, agg.GetStaleSessions(300), "刚活动的会话不是 stale")
	assert.Len(t, agg.GetAllSessions(), 2, "全量兜底必须能看到活跃会话")
}

// Draining every session must clear the watermark, otherwise the main loop
// pauses claim forever and the uploader stops making progress.
func TestAggregator_DrainingAllSessionsClearsWatermark(t *testing.T) {
	agg := NewAggregator(boundedTestConfig(1000, 1<<20, 100))

	agg.Add(boundedTestRecord("s1"), strings.Repeat("x", 70))
	agg.Add(boundedTestRecord("s2"), strings.Repeat("y", 70))
	require.True(t, agg.IsAboveWatermark())

	for _, sid := range agg.GetAllSessions() {
		agg.Remove(sid)
	}

	assert.False(t, agg.IsAboveWatermark(), "全部 drain 后必须退出高水位")
	assert.Zero(t, agg.TotalBytes())
}
