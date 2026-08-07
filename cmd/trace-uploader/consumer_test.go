package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsumer_ConsumeOne(t *testing.T) {
	// Setup: create Redis client
	opt, err := redis.ParseURL("redis://localhost:6379/0")
	require.NoError(t, err)
	rdb := redis.NewClient(opt)
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available, skipping consumer test")
	}

	// Cleanup queue before test
	rdb.Del(ctx, "test:queue")
	defer rdb.Del(ctx, "test:queue")

	// Create consumer
	consumer := &Consumer{
		rdb:      rdb,
		queueKey: "test:queue",
	}

	// Push test record to queue
	testRecord := &common.TraceRecord{
		TokenID:   123,
		SessionID: "sess-test",
		FlowID:    "flow-abc",
		Duration:  2.5,
		Request:   map[string]interface{}{"model": "gpt-4"},
		Response:  map[string]interface{}{"id": "msg-123"},
		Timestamp: time.Now(),
	}
	recordBytes, _ := json.Marshal(testRecord)
	rdb.RPush(ctx, "test:queue", string(recordBytes))

	// Consume the record
	record, err := consumer.ConsumeOne(ctx, 1*time.Second)
	require.NoError(t, err)
	assert.Equal(t, 123, record.TokenID)
	assert.Equal(t, "sess-test", record.SessionID)
	assert.Equal(t, "flow-abc", record.FlowID)
	assert.Equal(t, 2.5, record.Duration)
}

func TestConsumer_ConsumeOneTimeout(t *testing.T) {
	opt, err := redis.ParseURL("redis://localhost:6379/0")
	require.NoError(t, err)
	rdb := redis.NewClient(opt)
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available")
	}

	rdb.Del(ctx, "test:queue:empty")
	defer rdb.Del(ctx, "test:queue:empty")

	consumer := &Consumer{
		rdb:      rdb,
		queueKey: "test:queue:empty",
	}

	// Consume from empty queue (should report an idle queue, not a failure)
	_, err = consumer.ConsumeOne(ctx, 100*time.Millisecond)
	assert.ErrorIs(t, err, ErrQueueEmpty)
}

func TestConsumer_HandleMalformedJSON(t *testing.T) {
	opt, err := redis.ParseURL("redis://localhost:6379/0")
	require.NoError(t, err)
	rdb := redis.NewClient(opt)
	defer rdb.Close()

	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available")
	}

	rdb.Del(ctx, "test:queue:malformed")
	defer rdb.Del(ctx, "test:queue:malformed")

	consumer := &Consumer{
		rdb:      rdb,
		queueKey: "test:queue:malformed",
	}

	// Push malformed JSON
	rdb.RPush(ctx, "test:queue:malformed", "{invalid json")

	// Should return error
	_, err = consumer.ConsumeOne(ctx, 1*time.Second)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse record")
}
