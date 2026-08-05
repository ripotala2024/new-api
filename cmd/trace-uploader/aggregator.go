package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"
)

// Aggregator aggregates trace records by session in Redis
type Aggregator struct {
	rdb            *redis.Client
	sessionPrefix  string
	sessionTimeout time.Duration
}

// SessionKey represents a unique session identifier
type SessionKey struct {
	TokenID   int
	SessionID string
}

// NewAggregator creates a new session aggregator
func NewAggregator(rdb *redis.Client, sessionPrefix string, sessionTimeout time.Duration) *Aggregator {
	return &Aggregator{
		rdb:            rdb,
		sessionPrefix:  sessionPrefix,
		sessionTimeout: sessionTimeout,
	}
}

// Aggregate adds a trace record to its session in Redis
// Stores records in a Redis Hash: key = "session:{token_id}:{session_id}", field = timestamp, value = JSON
func (a *Aggregator) Aggregate(ctx context.Context, record *TraceRecord) error {
	if err := record.Validate(); err != nil {
		return fmt.Errorf("invalid record: %w", err)
	}

	// Build Redis key: session:{token_id}:{session_id}
	key := fmt.Sprintf("%s%d:%s", a.sessionPrefix, record.TokenID, record.SessionID)

	// Serialize record to JSON
	recordJSON, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("failed to marshal record: %w", err)
	}

	// Use timestamp as field name (ensures chronological order)
	field := fmt.Sprintf("%d", record.Timestamp.UnixNano())

	// Store in Redis Hash with TTL
	pipe := a.rdb.Pipeline()
	pipe.HSet(ctx, key, field, string(recordJSON))
	pipe.Expire(ctx, key, a.sessionTimeout)
	_, err = pipe.Exec(ctx)
	if err != nil {
		return fmt.Errorf("failed to store record in Redis: %w", err)
	}

	return nil
}

// GetSessionRecords retrieves all records for a session, sorted by timestamp
func (a *Aggregator) GetSessionRecords(ctx context.Context, tokenID int, sessionID string) ([]*TraceRecord, error) {
	key := fmt.Sprintf("%s%d:%s", a.sessionPrefix, tokenID, sessionID)

	// Get all fields from hash
	recordMap, err := a.rdb.HGetAll(ctx, key).Result()
	if err != nil {
		return nil, fmt.Errorf("failed to get session records: %w", err)
	}

	if len(recordMap) == 0 {
		return []*TraceRecord{}, nil
	}

	// Parse records and sort by timestamp
	records := make([]*TraceRecord, 0, len(recordMap))
	for _, recordJSON := range recordMap {
		record := &TraceRecord{}
		if err := json.Unmarshal([]byte(recordJSON), record); err != nil {
			log.Printf("Failed to parse record in session %s: %v", sessionID, err)
			continue
		}
		records = append(records, record)
	}

	// Sort by timestamp (already chronological due to field naming)
	return records, nil
}

// GetReadyToUploadSessions returns all sessions that have records
// This is called periodically (e.g., every hour) to upload all active sessions
func (a *Aggregator) GetReadyToUploadSessions(ctx context.Context) ([]SessionKey, error) {
	// Scan all session keys
	pattern := fmt.Sprintf("%s*", a.sessionPrefix)
	var sessions []SessionKey

	iter := a.rdb.Scan(ctx, 0, pattern, 1000).Iterator()
	for iter.Next(ctx) {
		key := iter.Val()
		// Parse key: session:{token_id}:{session_id}
		parts := strings.TrimPrefix(key, a.sessionPrefix)
		segments := strings.SplitN(parts, ":", 2)
		if len(segments) != 2 {
			continue
		}

		tokenID, err := strconv.Atoi(segments[0])
		if err != nil {
			log.Printf("Invalid token_id in key %s: %v", key, err)
			continue
		}

		sessions = append(sessions, SessionKey{
			TokenID:   tokenID,
			SessionID: segments[1],
		})
	}

	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan session keys: %w", err)
	}

	return sessions, nil
}

// DeleteSession removes a session from Redis after successful upload
func (a *Aggregator) DeleteSession(ctx context.Context, tokenID int, sessionID string) error {
	key := fmt.Sprintf("%s%d:%s", a.sessionPrefix, tokenID, sessionID)
	return a.rdb.Del(ctx, key).Err()
}
