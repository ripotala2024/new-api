package main

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAggregator_AddAndGet(t *testing.T) {
	aggregator := NewAggregator(30)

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
	aggregator := NewAggregator(1) // 1 second timeout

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
	aggregator := NewAggregator(30)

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
	aggregator := NewAggregator(30)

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
	aggregator := NewAggregator(30)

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
	aggregator := NewAggregator(30)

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
