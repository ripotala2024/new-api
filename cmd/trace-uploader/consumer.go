package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/go-redis/redis/v8"
)

// TraceRecord represents a single trace record from Redis queue
type TraceRecord struct {
	TokenID   int                    `json:"token_id"`
	SessionID string                 `json:"session_id"`
	Request   map[string]interface{} `json:"request"`
	Response  map[string]interface{} `json:"response"`
	FlowID    string                 `json:"flow_id"`
	Duration  float64                `json:"duration"`
	Timestamp time.Time              `json:"timestamp"`
}

// Validate checks if the trace record has required fields
func (r *TraceRecord) Validate() error {
	if r.TokenID == 0 {
		return fmt.Errorf("token_id is required")
	}
	if r.SessionID == "" {
		return fmt.Errorf("session_id is required")
	}
	return nil
}

// Consumer consumes trace records from Redis queue
type Consumer struct {
	rdb      *redis.Client
	queueKey string
	timeout  time.Duration
}

// NewConsumer creates a new Redis queue consumer
func NewConsumer(rdb *redis.Client, queueKey string, timeout time.Duration) *Consumer {
	return &Consumer{
		rdb:      rdb,
		queueKey: queueKey,
		timeout:  timeout,
	}
}

// Start begins consuming from Redis queue
// Sends valid records to recordChan, stops when stopChan is closed
func (c *Consumer) Start(ctx context.Context, recordChan chan<- *TraceRecord, stopChan <-chan struct{}) {
	log.Printf("Consumer started, listening on queue: %s", c.queueKey)

	for {
		select {
		case <-stopChan:
			log.Println("Consumer stopped")
			return
		case <-ctx.Done():
			log.Println("Consumer context cancelled")
			return
		default:
			// BLPOP with timeout
			result, err := c.rdb.BLPop(ctx, c.timeout, c.queueKey).Result()
			if err == redis.Nil {
				// Timeout, no data available, continue
				continue
			}
			if err != nil {
				log.Printf("Error reading from queue: %v", err)
				time.Sleep(1 * time.Second)
				continue
			}

			// result[0] is the key, result[1] is the value
			if len(result) < 2 {
				continue
			}

			recordJSON := result[1]
			record := &TraceRecord{}
			if err := json.Unmarshal([]byte(recordJSON), record); err != nil {
				log.Printf("Failed to parse trace record: %v", err)
				continue
			}

			if err := record.Validate(); err != nil {
				log.Printf("Invalid trace record: %v", err)
				continue
			}

			// Send to channel (non-blocking)
			select {
			case recordChan <- record:
			case <-stopChan:
				return
			case <-ctx.Done():
				return
			}
		}
	}
}
