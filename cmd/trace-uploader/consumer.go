package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

// Consumer consumes trace records from Redis queue with at-least-once delivery.
//
// Records move through three states:
//  1. Pending   — sitting in the main queue (trace:queue)
//  2. Processing — atomically moved to a per-instance processing list
//  3. Done       — deleted from processing list after successful upload
//
// On crash recovery, any records left in the processing list are reclaimed.
// Orphaned processing lists from dead instances are also adopted on startup.
type Consumer struct {
	rdb           *redis.Client
	queueKey      string
	processingKey string // trace:processing:{instanceID}
	instanceID    string
	heartbeatKey  string // trace:heartbeat:{instanceID}
}

// defaultQueueKey is the fallback when no queue key is configured. An empty key
// would make the consumer read from "" and consume nothing at all.
const defaultQueueKey = "trace:queue"

// NewConsumer creates a consumer bound to queueKey.
// instanceID should uniquely identify this uploader process (e.g. hostname).
//
// The key used to be hardcoded, so TRACE_QUEUE_KEY had no effect: an operator
// pointing the gateway at a custom queue would see the uploader consume nothing
// while records accumulated in the configured key.
func NewConsumer(redisConnString string, instanceID string, queueKey string) *Consumer {
	if queueKey == "" {
		queueKey = defaultQueueKey
	}
	opt, err := redis.ParseURL(redisConnString)
	if err != nil {
		panic(fmt.Sprintf("Failed to parse Redis URL: %v", err))
	}

	rdb := redis.NewClient(opt)

	// Test connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		panic(fmt.Sprintf("Failed to connect to Redis: %v", err))
	}

	return &Consumer{
		rdb:           rdb,
		queueKey:      queueKey,
		processingKey: "trace:processing:" + instanceID,
		instanceID:    instanceID,
		heartbeatKey:  "trace:heartbeat:" + instanceID,
	}
}

// ErrQueueEmpty means no records were available in the queue.
var ErrQueueEmpty = errors.New("trace queue empty")

// claimScript atomically moves up to ARGV[1] records from the main queue
// into the processing list. This guarantees that concurrent consumers never
// see the same records, and that claimed records survive process crashes
// (they remain in the processing list until explicitly acknowledged).
//
// KEYS[1] = queue key (trace:queue)
// KEYS[2] = processing key (trace:processing:{instance})
// ARGV[1] = batch size
// Returns: array of claimed JSON strings
var claimScript = redis.NewScript(`
local queue = KEYS[1]
local proc  = KEYS[2]
local n = tonumber(ARGV[1])
local items = redis.call('LRANGE', queue, 0, n - 1)
if #items > 0 then
    redis.call('LTRIM', queue, #items, -1)
    for i = 1, #items do
        redis.call('RPUSH', proc, items[i])
    end
end
return items
`)

// ConsumeBatch atomically claims up to batchSize records from the main queue,
// moving them into the per-instance processing list.
// Returns ErrQueueEmpty when the queue has no records.
func (c *Consumer) ConsumeBatch(ctx context.Context, batchSize int) ([]*common.TraceRecord, []string, error) {
	result, err := claimScript.Run(ctx, c.rdb, []string{c.queueKey, c.processingKey}, batchSize).StringSlice()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil, ErrQueueEmpty
		}
		return nil, nil, fmt.Errorf("failed to claim batch from queue: %w", err)
	}

	if len(result) == 0 {
		return nil, nil, ErrQueueEmpty
	}

	return parseRecords(result)
}

// AckRecords removes only the specified raw JSON items from the processing list.
// Each item is removed exactly once (LREM count=1) to handle the unlikely case
// of identical payloads. Uses a pipeline for efficiency.
func (c *Consumer) AckRecords(ctx context.Context, rawItems []string) error {
	if len(rawItems) == 0 {
		return nil
	}
	pipe := c.rdb.Pipeline()
	for _, item := range rawItems {
		pipe.LRem(ctx, c.processingKey, 1, item)
	}
	_, err := pipe.Exec(ctx)
	return err
}

// AckAll deletes the entire processing list (used only during graceful shutdown
// after ALL records have been confirmed uploaded).
func (c *Consumer) AckAll(ctx context.Context) error {
	return c.rdb.Del(ctx, c.processingKey).Err()
}

// RecoverPending returns any records left in the processing list from a
// previous crash. Callers should process these before consuming new records.
func (c *Consumer) RecoverPending(ctx context.Context) ([]*common.TraceRecord, []string, error) {
	result, err := c.rdb.LRange(ctx, c.processingKey, 0, -1).Result()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read processing list: %w", err)
	}
	if len(result) == 0 {
		return nil, nil, nil
	}
	return parseRecords(result)
}

// QueueLen returns the current length of the main trace queue.
func (c *Consumer) QueueLen(ctx context.Context) (int64, error) {
	return c.rdb.LLen(ctx, c.queueKey).Result()
}

// Client 暴露底层 Redis 连接，供会话锁复用同一个连接池。
func (c *Consumer) Client() *redis.Client {
	return c.rdb
}

// parseRecords converts raw JSON strings into TraceRecords.
// Returns parsed records and the raw strings (for re-processing on partial failure).
func parseRecords(rawItems []string) ([]*common.TraceRecord, []string, error) {
	records := make([]*common.TraceRecord, 0, len(rawItems))
	for _, raw := range rawItems {
		record := &common.TraceRecord{}
		if err := common.Unmarshal([]byte(raw), record); err != nil {
			fmt.Printf("Dropped malformed trace record: %v\n", err)
			continue
		}
		records = append(records, record)
	}
	if len(records) == 0 {
		return nil, nil, ErrQueueEmpty
	}
	return records, rawItems, nil
}

// --- Heartbeat & orphan recovery ---

const (
	// heartbeatInterval is how often Heartbeat must be called. It is deliberately
	// independent of TRACE_UPLOAD_INTERVAL: deriving it from the upload schedule
	// let the key expire once that interval grew past the TTL.
	heartbeatInterval = 20 * time.Second
	// heartbeatTTL outlives several missed refreshes so a slow tick or a brief
	// Redis hiccup does not make a live instance look dead to AdoptOrphans.
	heartbeatTTL     = 3 * heartbeatInterval
	heartbeatPrefix  = "trace:heartbeat:"
	processingPrefix = "trace:processing:"
)

// Heartbeat sets/refreshes the TTL heartbeat key for this instance.
// Must be called at least every heartbeatInterval.
func (c *Consumer) Heartbeat(ctx context.Context) {
	c.rdb.Set(ctx, c.heartbeatKey, "1", heartbeatTTL)
}

// AdoptOrphans scans all trace:processing:* keys, checks whether their
// corresponding heartbeat is alive, and moves orphaned records into our own
// processing list. This recovers data left by pods that were killed (OOMKill,
// node eviction, ImagePullBackOff replacement) and got a new hostname.
func (c *Consumer) AdoptOrphans(ctx context.Context) ([]*common.TraceRecord, []string, error) {
	var allRaw []string
	var cursor uint64

	for {
		keys, nextCursor, err := c.rdb.Scan(ctx, cursor, processingPrefix+"*", 50).Result()
		if err != nil {
			break
		}
		for _, key := range keys {
			// Skip our own processing list
			if key == c.processingKey {
				continue
			}

			// Check heartbeat of the owning instance
			ownerID := key[len(processingPrefix):]
			hbKey := heartbeatPrefix + ownerID
			exists, _ := c.rdb.Exists(ctx, hbKey).Result()
			if exists > 0 {
				// Owner is still alive, don't touch
				continue
			}

			// Owner is dead — adopt its records
			vals, err := c.rdb.LRange(ctx, key, 0, -1).Result()
			if err != nil || len(vals) == 0 {
				// Clean up empty/unreadable key
				c.rdb.Del(ctx, key)
				continue
			}

			// Move to our processing list and delete the orphan key
			pipe := c.rdb.Pipeline()
			for _, v := range vals {
				pipe.RPush(ctx, c.processingKey, v)
			}
			pipe.Del(ctx, key)
			if _, err := pipe.Exec(ctx); err != nil {
				fmt.Printf("Warning: failed to adopt orphan key %s: %v\n", key, err)
				continue
			}

			fmt.Printf("Adopted %d orphaned records from %s\n", len(vals), key)
			allRaw = append(allRaw, vals...)
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}

	if len(allRaw) == 0 {
		return nil, nil, nil
	}
	return parseRecords(allRaw)
}