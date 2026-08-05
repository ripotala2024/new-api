package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsumer_ConsumeFromQueue(t *testing.T) {
	// Setup: create Redis client
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available, skipping consumer test")
	}

	// Cleanup queue before test
	rdb.Del(ctx, "test:queue")
	defer rdb.Del(ctx, "test:queue")

	// Create consumer
	consumer := NewConsumer(rdb, "test:queue", 100*time.Millisecond)

	// Push test record to queue
	testRecord := map[string]interface{}{
		"token_id":   123,
		"session_id": "sess-test",
		"request":    map[string]interface{}{"model": "gpt-4"},
		"response":   map[string]interface{}{"id": "msg-123"},
		"flow_id":    "flow-abc",
		"duration":   2.5,
	}
	recordBytes, _ := json.Marshal(testRecord)
	rdb.RPush(ctx, "test:queue", string(recordBytes))

	// Start consumer in background
	recordChan := make(chan *TraceRecord, 10)
	stopChan := make(chan struct{})
	go consumer.Start(ctx, recordChan, stopChan)

	// Wait for record to be consumed
	select {
	case record := <-recordChan:
		assert.Equal(t, 123, record.TokenID)
		assert.Equal(t, "sess-test", record.SessionID)
		assert.Equal(t, "flow-abc", record.FlowID)
		assert.Equal(t, 2.5, record.Duration)
	case <-time.After(1 * time.Second):
		t.Fatal("Timeout waiting for record from consumer")
	}

	// Stop consumer
	close(stopChan)
}

func TestConsumer_HandleMalformedJSON(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available")
	}

	rdb.Del(ctx, "test:queue:malformed")
	defer rdb.Del(ctx, "test:queue:malformed")

	consumer := NewConsumer(rdb, "test:queue:malformed", 100*time.Millisecond)

	// Push malformed JSON
	rdb.RPush(ctx, "test:queue:malformed", "{invalid json")

	recordChan := make(chan *TraceRecord, 10)
	stopChan := make(chan struct{})
	go consumer.Start(ctx, recordChan, stopChan)

	// Should not receive anything (malformed records are skipped with log)
	select {
	case <-recordChan:
		t.Fatal("Should not receive malformed record")
	case <-time.After(300 * time.Millisecond):
		// Expected: timeout, no record received
	}

	close(stopChan)
}

func TestTraceRecord_Validation(t *testing.T) {
	validRecord := &TraceRecord{
		TokenID:   123,
		SessionID: "sess-abc",
		FlowID:    "flow-xyz",
		Duration:  1.5,
	}
	require.NoError(t, validRecord.Validate())

	invalidRecord := &TraceRecord{
		TokenID:   0, // Missing token_id
		SessionID: "sess-abc",
	}
	require.Error(t, invalidRecord.Validate())

	invalidRecord2 := &TraceRecord{
		TokenID:   123,
		SessionID: "", // Missing session_id
	}
	require.Error(t, invalidRecord2.Validate())
}
