package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

// Consumer consumes trace records from Redis queue
type Consumer struct {
	rdb      *redis.Client
	queueKey string
}

// NewConsumer creates a new Redis queue consumer
func NewConsumer(redisConnString string) *Consumer {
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
		rdb:      rdb,
		queueKey: "trace:queue",
	}
}

// ConsumeOne consumes one record from Redis queue (blocking with timeout)
func (c *Consumer) ConsumeOne(ctx context.Context, timeout time.Duration) (*common.TraceRecord, error) {
	result, err := c.rdb.BLPop(ctx, timeout, c.queueKey).Result()
	if err == redis.Nil {
		// Timeout, no data available
		return nil, fmt.Errorf("timeout")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read from queue: %w", err)
	}

	// result[0] is the key, result[1] is the value
	if len(result) < 2 {
		return nil, fmt.Errorf("invalid result format")
	}

	recordJSON := result[1]
	record := &common.TraceRecord{}
	if err := json.Unmarshal([]byte(recordJSON), record); err != nil {
		return nil, fmt.Errorf("failed to parse record: %w", err)
	}

	return record, nil
}
