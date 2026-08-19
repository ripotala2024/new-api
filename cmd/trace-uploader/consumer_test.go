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

func newTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	opt, err := redis.ParseURL("redis://localhost:6379/0")
	require.NoError(t, err)
	rdb := redis.NewClient(opt)
	ctx := context.Background()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("Redis not available, skipping test")
	}
	return rdb
}

func newTestConsumer(t *testing.T, rdb *redis.Client, queueKey, instanceID string) *Consumer {
	t.Helper()
	return &Consumer{
		rdb:           rdb,
		queueKey:      queueKey,
		processingKey: "trace:processing:" + instanceID,
	}
}

func TestConsumer_ConsumeBatch(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:batch"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	consumer := newTestConsumer(t, rdb, queueKey, "test-instance")
	defer rdb.Del(ctx, consumer.processingKey)

	// Push test records to queue
	for i := 0; i < 3; i++ {
		rec := &common.TraceRecord{
			TokenID:   123,
			SessionID: "sess-batch",
			FlowID:    "flow-" + string(rune('a'+i)),
			Duration:  float64(i),
			Timestamp: time.Now(),
		}
		data, _ := json.Marshal(rec)
		rdb.RPush(ctx, queueKey, string(data))
	}

	// Consume batch
	records, _, err := consumer.ConsumeBatch(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, records, 3)
	assert.Equal(t, "sess-batch", records[0].SessionID)

	// Main queue should be empty now
	qLen, _ := rdb.LLen(ctx, queueKey).Result()
	assert.Equal(t, int64(0), qLen)

	// Processing list should hold the 3 records
	pLen, _ := rdb.LLen(ctx, consumer.processingKey).Result()
	assert.Equal(t, int64(3), pLen)
}

func TestConsumer_ConsumeBatchEmpty(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:empty"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	consumer := newTestConsumer(t, rdb, queueKey, "test-empty")
	defer rdb.Del(ctx, consumer.processingKey)

	_, _, err := consumer.ConsumeBatch(ctx, 10)
	assert.ErrorIs(t, err, ErrQueueEmpty)
}

// TestConsumer_AckRecords_PreciseRemoval is the regression test for the DEL bug:
// when the processing list contains records from BOTH uploaded and not-yet-uploaded
// sessions, AckRecords must remove only the uploaded ones, leaving the rest intact.
// The old Ack (DEL) would wipe everything, losing the un-uploaded records forever.
func TestConsumer_AckRecords_PreciseRemoval(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:precise-ack"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	consumer := newTestConsumer(t, rdb, queueKey, "test-precise")
	defer rdb.Del(ctx, consumer.processingKey)

	// Push 4 records: 2 for session-A (will be "uploaded"), 2 for session-B (not yet)
	rawA1 := `{"token_id":1,"session_id":"A","flow_id":"a1","timestamp":"2026-01-01T00:00:00Z"}`
	rawA2 := `{"token_id":1,"session_id":"A","flow_id":"a2","timestamp":"2026-01-01T00:00:01Z"}`
	rawB1 := `{"token_id":1,"session_id":"B","flow_id":"b1","timestamp":"2026-01-01T00:00:02Z"}`
	rawB2 := `{"token_id":1,"session_id":"B","flow_id":"b2","timestamp":"2026-01-01T00:00:03Z"}`

	for _, r := range []string{rawA1, rawA2, rawB1, rawB2} {
		rdb.RPush(ctx, queueKey, r)
	}

	// Consume all 4 into processing list
	_, rawItems, err := consumer.ConsumeBatch(ctx, 10)
	require.NoError(t, err)
	require.Len(t, rawItems, 4)

	// Simulate: session A uploaded successfully, ack only its records
	require.NoError(t, consumer.AckRecords(ctx, []string{rawA1, rawA2}))

	// Processing list should still contain session B's records
	remaining, _ := rdb.LRange(ctx, consumer.processingKey, 0, -1).Result()
	require.Len(t, remaining, 2, "session B records must survive precise ack")
	assert.Equal(t, rawB1, remaining[0])
	assert.Equal(t, rawB2, remaining[1])
}

func TestConsumer_AckAll(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:ackall"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	consumer := newTestConsumer(t, rdb, queueKey, "test-ackall")
	defer rdb.Del(ctx, consumer.processingKey)

	// Push and consume
	rec := &common.TraceRecord{TokenID: 1, SessionID: "s", FlowID: "f", Timestamp: time.Now()}
	data, _ := json.Marshal(rec)
	rdb.RPush(ctx, queueKey, string(data))

	_, _, err := consumer.ConsumeBatch(ctx, 10)
	require.NoError(t, err)

	// AckAll clears everything
	require.NoError(t, consumer.AckAll(ctx))

	exists, _ := rdb.Exists(ctx, consumer.processingKey).Result()
	assert.Equal(t, int64(0), exists)
}

// TestConsumer_CrashRecovery is the regression test for the original bug:
// records consumed via BLPop were lost on crash because they only existed in
// process memory. With the new reliable-queue design, records survive in the
// processing list and are reclaimed on restart.
func TestConsumer_CrashRecovery(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:crash"
	instanceID := "crash-instance"
	procKey := "trace:processing:" + instanceID
	rdb.Del(ctx, queueKey)
	rdb.Del(ctx, procKey)
	defer rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, procKey)

	// Simulate: previous run consumed records into processing list then crashed
	// (records moved to processing list but never acked)
	rec1 := &common.TraceRecord{TokenID: 10, SessionID: "sess-crash", FlowID: "flow-1", Timestamp: time.Now()}
	rec2 := &common.TraceRecord{TokenID: 10, SessionID: "sess-crash", FlowID: "flow-2", Timestamp: time.Now()}
	data1, _ := json.Marshal(rec1)
	data2, _ := json.Marshal(rec2)
	rdb.RPush(ctx, procKey, string(data1), string(data2))

	// New instance starts and recovers pending records
	consumer := newTestConsumer(t, rdb, queueKey, instanceID)
	recovered, _, err := consumer.RecoverPending(ctx)
	require.NoError(t, err)
	require.Len(t, recovered, 2, "crashed records must be recoverable from processing list")
	assert.Equal(t, "flow-1", recovered[0].FlowID)
	assert.Equal(t, "flow-2", recovered[1].FlowID)

	// After successful upload, ack clears them
	require.NoError(t, consumer.AckAll(ctx))
	exists, _ := rdb.Exists(ctx, procKey).Result()
	assert.Equal(t, int64(0), exists)
}

func TestConsumer_HandleMalformedJSON(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:malformed"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	consumer := newTestConsumer(t, rdb, queueKey, "test-malformed")
	defer rdb.Del(ctx, consumer.processingKey)

	// Push one valid + one malformed record
	validRec := &common.TraceRecord{TokenID: 5, SessionID: "s", FlowID: "f", Timestamp: time.Now()}
	validData, _ := json.Marshal(validRec)
	rdb.RPush(ctx, queueKey, "{invalid json", string(validData))

	records, _, err := consumer.ConsumeBatch(ctx, 10)
	require.NoError(t, err)
	// Only the valid record should be returned (malformed one dropped with log)
	assert.Len(t, records, 1)
	assert.Equal(t, "f", records[0].FlowID)
}

func TestConsumer_MultiInstanceIsolation(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:multi"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	c1 := newTestConsumer(t, rdb, queueKey, "instance-a")
	c2 := newTestConsumer(t, rdb, queueKey, "instance-b")
	defer rdb.Del(ctx, c1.processingKey)
	defer rdb.Del(ctx, c2.processingKey)

	// Push 4 records
	for i := 0; i < 4; i++ {
		rec := &common.TraceRecord{TokenID: 1, SessionID: "s", FlowID: "f" + string(rune('0'+i)), Timestamp: time.Now()}
		data, _ := json.Marshal(rec)
		rdb.RPush(ctx, queueKey, string(data))
	}

	// Instance A claims 2
	recs1, _, err := c1.ConsumeBatch(ctx, 2)
	require.NoError(t, err)
	assert.Len(t, recs1, 2)

	// Instance B claims remaining 2
	recs2, _, err := c2.ConsumeBatch(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, recs2, 2)

	// No overlap
	assert.NotEqual(t, recs1[0].FlowID, recs2[0].FlowID)

	// Each has its own processing list
	p1, _ := rdb.LLen(ctx, c1.processingKey).Result()
	p2, _ := rdb.LLen(ctx, c2.processingKey).Result()
	assert.Equal(t, int64(2), p1)
	assert.Equal(t, int64(2), p2)
}

// TestConsumer_AdoptOrphans_DeadInstance is the regression test for the orphan
// processing list bug: when a pod gets a new hostname (OOMKill, rolling update,
// ImagePullBackOff), the old processing list trace:processing:{old-hostname}
// is never reclaimed because RecoverPending only reads its own key. Data stays
// in Redis forever (neither uploaded nor queryable after the claim).
//
// With AdoptOrphans + heartbeat, the new instance detects the dead heartbeat
// and moves the orphaned records into its own processing list.
func TestConsumer_AdoptOrphans_DeadInstance(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:orphan"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	// Simulate: old pod "dead-pod-xyz" left records in its processing list
	deadProcKey := "trace:processing:dead-pod-xyz"
	deadHeartbeat := "trace:heartbeat:dead-pod-xyz"
	rdb.Del(ctx, deadProcKey)
	rdb.Del(ctx, deadHeartbeat)
	defer rdb.Del(ctx, deadProcKey)
	defer rdb.Del(ctx, deadHeartbeat)

	orphanRec := `{"token_id":42,"session_id":"sess-orphan","flow_id":"flow-orphan","timestamp":"2026-01-01T00:00:00Z"}`
	rdb.RPush(ctx, deadProcKey, orphanRec)

	// No heartbeat for dead-pod-xyz (simulating it expired/never existed)

	// New instance adopts orphans
	newConsumer := newTestConsumer(t, rdb, queueKey, "new-pod-abc")
	defer rdb.Del(ctx, newConsumer.processingKey)

	records, rawItems, err := newConsumer.AdoptOrphans(ctx)
	require.NoError(t, err)
	require.Len(t, records, 1, "orphaned record must be adopted")
	assert.Equal(t, "flow-orphan", records[0].FlowID)
	assert.Len(t, rawItems, 1)

	// Dead pod's processing list should be deleted
	exists, _ := rdb.Exists(ctx, deadProcKey).Result()
	assert.Equal(t, int64(0), exists, "orphan key must be cleaned up")

	// Record should now be in new consumer's processing list
	newProcLen, _ := rdb.LLen(ctx, newConsumer.processingKey).Result()
	assert.Equal(t, int64(1), newProcLen)
}

func TestConsumer_AdoptOrphans_SkipsAliveInstance(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	queueKey := "test:queue:alive"
	rdb.Del(ctx, queueKey)
	defer rdb.Del(ctx, queueKey)

	// Simulate: alive-pod has both a processing list AND an active heartbeat
	aliveProcKey := "trace:processing:alive-pod"
	aliveHeartbeat := "trace:heartbeat:alive-pod"
	rdb.Del(ctx, aliveProcKey)
	rdb.Del(ctx, aliveHeartbeat)
	defer rdb.Del(ctx, aliveProcKey)
	defer rdb.Del(ctx, aliveHeartbeat)

	rdb.RPush(ctx, aliveProcKey, `{"token_id":1,"session_id":"s","flow_id":"f","timestamp":"2026-01-01T00:00:00Z"}`)
	rdb.Set(ctx, aliveHeartbeat, "1", 60*time.Second) // heartbeat alive

	// Another consumer should NOT adopt it
	otherConsumer := newTestConsumer(t, rdb, queueKey, "other-pod")
	defer rdb.Del(ctx, otherConsumer.processingKey)

	records, _, _ := otherConsumer.AdoptOrphans(ctx)
	assert.Len(t, records, 0, "must not adopt records from alive instance")

	// alive-pod's processing list should be untouched
	pLen, _ := rdb.LLen(ctx, aliveProcKey).Result()
	assert.Equal(t, int64(1), pLen)
}

func TestConsumer_Heartbeat(t *testing.T) {
	rdb := newTestRedis(t)
	defer rdb.Close()

	ctx := context.Background()
	consumer := newTestConsumer(t, rdb, "test:queue:hb", "hb-test")
	defer rdb.Del(ctx, consumer.heartbeatKey)

	consumer.Heartbeat(ctx)

	ttl, err := rdb.TTL(ctx, consumer.heartbeatKey).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl.Seconds(), float64(0), "heartbeat key must have TTL")
}

// TestHeartbeatTTLOutlivesRefreshInterval guards the liveness contract that
// AdoptOrphans relies on. The heartbeat used to be refreshed from uploadTicker,
// so raising TRACE_UPLOAD_INTERVAL past heartbeatTTL left the key expired for
// most of every cycle and a live instance looked dead — a second replica would
// then steal its in-flight records and upload them twice. The TTL must stay
// comfortably above the refresh interval, and the interval must not be derived
// from the upload schedule.
func TestHeartbeatTTLOutlivesRefreshInterval(t *testing.T) {
	assert.Greater(t, heartbeatTTL, heartbeatInterval,
		"TTL must exceed the refresh interval or a live instance expires between refreshes")
	assert.GreaterOrEqual(t, heartbeatTTL, 2*heartbeatInterval,
		"TTL should survive at least one missed refresh")
}

// NewConsumer hardcoded "trace:queue", so TRACE_QUEUE_KEY silently had no
// effect: an operator pointing the gateway at a custom queue would watch the
// uploader consume nothing while records piled up in the configured key.
func TestNewConsumer_UsesConfiguredQueueKey(t *testing.T) {
	newTestRedis(t) // skips when Redis is unavailable; NewConsumer pings on construct

	consumer := NewConsumer("redis://localhost:6379/0", "instance-1", "custom:trace:queue")

	assert.Equal(t, "custom:trace:queue", consumer.queueKey)
	assert.Equal(t, "trace:processing:instance-1", consumer.processingKey)
}

// An empty key must not produce a Consumer that reads from "" — falling back to
// the default keeps a missing config from breaking consumption entirely.
func TestNewConsumer_EmptyQueueKeyFallsBackToDefault(t *testing.T) {
	newTestRedis(t)

	consumer := NewConsumer("redis://localhost:6379/0", "instance-1", "")

	assert.Equal(t, defaultQueueKey, consumer.queueKey)
}
