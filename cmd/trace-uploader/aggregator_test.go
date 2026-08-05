package main

import (
	"context"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAggregator_AggregateBySession(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available")
	}

	// Cleanup
	rdb.Del(ctx, "test:session:sess-agg-1")
	defer rdb.Del(ctx, "test:session:sess-agg-1")

	aggregator := NewAggregator(rdb, "test:session:", 30*time.Minute)

	// Add multiple records to same session
	record1 := &TraceRecord{
		TokenID:   100,
		SessionID: "sess-agg-1",
		FlowID:    "flow-1",
		Duration:  1.5,
		Request:   map[string]interface{}{"model": "gpt-4", "messages": []interface{}{map[string]interface{}{"role": "user", "content": "Hello"}}},
		Response:  map[string]interface{}{"id": "msg-1", "choices": []interface{}{map[string]interface{}{"message": map[string]interface{}{"content": "Hi"}}}},
		Timestamp: time.Now(),
	}

	record2 := &TraceRecord{
		TokenID:   100,
		SessionID: "sess-agg-1",
		FlowID:    "flow-2",
		Duration:  2.0,
		Request:   map[string]interface{}{"model": "gpt-4", "messages": []interface{}{map[string]interface{}{"role": "user", "content": "How are you"}}},
		Response:  map[string]interface{}{"id": "msg-2", "choices": []interface{}{map[string]interface{}{"message": map[string]interface{}{"content": "Good"}}}},
		Timestamp: time.Now().Add(1 * time.Second),
	}

	err := aggregator.Aggregate(ctx, record1)
	require.NoError(t, err)

	err = aggregator.Aggregate(ctx, record2)
	require.NoError(t, err)

	// Verify Redis hash has 2 records
	records, err := aggregator.GetSessionRecords(ctx, 100, "sess-agg-1")
	require.NoError(t, err)
	assert.Len(t, records, 2)
	assert.Equal(t, "flow-1", records[0].FlowID)
	assert.Equal(t, "flow-2", records[1].FlowID)
}

func TestAggregator_SessionTimeout(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available")
	}

	rdb.Del(ctx, "test:session:sess-timeout")
	defer rdb.Del(ctx, "test:session:sess-timeout")

	aggregator := NewAggregator(rdb, "test:session:", 200*time.Millisecond)

	record := &TraceRecord{
		TokenID:   200,
		SessionID: "sess-timeout",
		FlowID:    "flow-timeout",
		Duration:  1.0,
		Timestamp: time.Now(),
	}

	err := aggregator.Aggregate(ctx, record)
	require.NoError(t, err)

	// Wait for TTL to expire
	time.Sleep(300 * time.Millisecond)

	// Should return empty (expired)
	records, err := aggregator.GetSessionRecords(ctx, 200, "sess-timeout")
	require.NoError(t, err)
	assert.Empty(t, records)
}

func TestAggregator_GetReadyToUploadSessions(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available")
	}

	// Cleanup
	keys, _ := rdb.Keys(ctx, "test:session:sess-ready-*").Result()
	if len(keys) > 0 {
		rdb.Del(ctx, keys...)
	}
	defer func() {
		keys, _ := rdb.Keys(ctx, "test:session:sess-ready-*").Result()
		if len(keys) > 0 {
			rdb.Del(ctx, keys...)
		}
	}()

	aggregator := NewAggregator(rdb, "test:session:", 30*time.Minute)

	// Add records to multiple sessions
	record1 := &TraceRecord{
		TokenID:   300,
		SessionID: "sess-ready-1",
		FlowID:    "flow-1",
		Timestamp: time.Now(),
	}
	record2 := &TraceRecord{
		TokenID:   300,
		SessionID: "sess-ready-2",
		FlowID:    "flow-2",
		Timestamp: time.Now(),
	}

	aggregator.Aggregate(ctx, record1)
	aggregator.Aggregate(ctx, record2)

	// Get all sessions (hourly upload trigger)
	sessions, err := aggregator.GetReadyToUploadSessions(ctx)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(sessions), 2)

	// Should contain our test sessions
	foundSession1 := false
	foundSession2 := false
	for _, s := range sessions {
		if s.TokenID == 300 && s.SessionID == "sess-ready-1" {
			foundSession1 = true
		}
		if s.TokenID == 300 && s.SessionID == "sess-ready-2" {
			foundSession2 = true
		}
	}
	assert.True(t, foundSession1, "sess-ready-1 should be found")
	assert.True(t, foundSession2, "sess-ready-2 should be found")
}
