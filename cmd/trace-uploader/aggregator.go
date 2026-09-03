package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// Aggregator aggregates trace records by session in memory
type Aggregator struct {
	sessions map[string]*SessionBuffer
	mu       sync.RWMutex
	timeout  int // seconds
}

// SessionBuffer holds records for a single session
type SessionBuffer struct {
	Records      []*common.TraceRecord
	RawItems     []string // original JSON strings, kept for precise ack
	LastActivity time.Time
}

// NewAggregator creates a new in-memory session aggregator
func NewAggregator(sessionTimeout int) *Aggregator {
	return &Aggregator{
		sessions: make(map[string]*SessionBuffer),
		timeout:  sessionTimeout,
	}
}

// Add adds a trace record (and its raw JSON form) to its session buffer.
func (a *Aggregator) Add(record *common.TraceRecord, rawJSON string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	sessionID := record.SessionID
	if _, exists := a.sessions[sessionID]; !exists {
		a.sessions[sessionID] = &SessionBuffer{
			Records:      make([]*common.TraceRecord, 0),
			RawItems:     make([]string, 0),
			LastActivity: time.Now(),
		}
	}

	buffer := a.sessions[sessionID]
	buffer.Records = append(buffer.Records, record)
	if rawJSON != "" {
		buffer.RawItems = append(buffer.RawItems, rawJSON)
	}
	buffer.LastActivity = time.Now()
}

// Get retrieves all records for a session
func (a *Aggregator) Get(sessionID string) []*common.TraceRecord {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if buffer, exists := a.sessions[sessionID]; exists {
		return buffer.Records
	}
	return nil
}

// Remove removes a session from the buffer and returns its raw JSON items
// for precise ack against the processing list.
func (a *Aggregator) Remove(sessionID string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	if buf, exists := a.sessions[sessionID]; exists {
		raw := buf.RawItems
		delete(a.sessions, sessionID)
		return raw
	}
	delete(a.sessions, sessionID)
	return nil
}

// ShouldUpload checks if a session should be uploaded
// Returns true if session has been inactive for longer than timeout
func (a *Aggregator) ShouldUpload(sessionID string, timeout int) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()

	buffer, exists := a.sessions[sessionID]
	if !exists {
		return false
	}

	// Upload if inactive for more than timeout seconds
	return time.Since(buffer.LastActivity) > time.Duration(timeout)*time.Second
}

// GetStaleSessions returns session IDs that haven't received new records for a while
func (a *Aggregator) GetStaleSessions(timeout int) []string {
	a.mu.RLock()
	defer a.mu.RUnlock()

	stale := make([]string, 0)
	now := time.Now()

	for sessionID, buffer := range a.sessions {
		if now.Sub(buffer.LastActivity) > time.Duration(timeout)*time.Second {
			stale = append(stale, sessionID)
		}
	}

	return stale
}

// GetAllSessions returns all session IDs (for shutdown flush)
func (a *Aggregator) GetAllSessions() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()

	sessions := make([]string, 0, len(a.sessions))
	for sessionID := range a.sessions {
		sessions = append(sessions, sessionID)
	}

	return sessions
}

// sessionBatch 是同一会话的轨迹记录批次，含会话创建时间用于路径拼接。
type sessionBatch struct {
	TokenID          int
	TokenName        string
	SessionID        string
	SessionCreatedAt time.Time // 该会话最早记录的 Timestamp
	Records          []*common.TraceRecord
}

// aggregateBySessions 把记录按 (tokenID, sessionID) 分组，每组计算最早时间作为会话创建时间。
// 返回的 batch 列表可直接用于逐会话上传。
func aggregateBySessions(records []*common.TraceRecord) []sessionBatch {
	groups := make(map[string]*sessionBatch)

	for _, rec := range records {
		key := sessionKeyForBatch(rec.TokenID, rec.SessionID)
		batch, exists := groups[key]
		if !exists {
			batch = &sessionBatch{
				TokenID:          rec.TokenID,
				TokenName:        rec.TokenName,
				SessionID:        rec.SessionID,
				SessionCreatedAt: rec.Timestamp,
				Records:          []*common.TraceRecord{},
			}
			groups[key] = batch
		}
		batch.Records = append(batch.Records, rec)
		// 取最早时间
		if rec.Timestamp.Before(batch.SessionCreatedAt) {
			batch.SessionCreatedAt = rec.Timestamp
		}
	}

	result := make([]sessionBatch, 0, len(groups))
	for _, batch := range groups {
		result = append(result, *batch)
	}
	return result
}

func sessionKeyForBatch(tokenID int, sessionID string) string {
	return fmt.Sprintf("%d/%s", tokenID, sessionID)
}

