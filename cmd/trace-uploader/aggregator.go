package main

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// Aggregator aggregates trace records by session in memory
type Aggregator struct {
	sessions map[string]*SessionBuffer
	mu       sync.RWMutex
	config   *Config
	// totalBytes is the buffered raw JSON across every session. Per-session
	// ceilings cannot bound the process on their own: many concurrently active
	// sessions each stay under their own limit while the total keeps growing.
	totalBytes int64
}

// SessionBuffer holds records for a single session
type SessionBuffer struct {
	Records      []*common.TraceRecord
	RawItems     []string // original JSON strings, kept for precise ack
	LastActivity time.Time
	// TotalBytes tracks the buffered raw JSON for this session so the flush
	// decision can consider payload size, not just record count.
	TotalBytes int64
}

// NewAggregator creates a new in-memory session aggregator
func NewAggregator(cfg *Config) *Aggregator {
	return &Aggregator{
		sessions: make(map[string]*SessionBuffer),
		config:   cfg,
	}
}

// Add adds a trace record (and its raw JSON form) to its session buffer,
// reporting whether the session has reached a flush threshold.
//
// Idle timeout used to be the only trigger, so a session under a steady stream
// of records never went stale and grew until the process was OOM-killed. The
// returned flag gives such a session a second way out; the caller decides when
// to act on it.
func (a *Aggregator) Add(record *common.TraceRecord, rawJSON string) bool {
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
		// Only raw JSON occupies the memory the watermark is meant to bound;
		// counting records without it would drift from real usage.
		buffer.TotalBytes += int64(len(rawJSON))
		a.totalBytes += int64(len(rawJSON))
	}
	buffer.LastActivity = time.Now()

	return a.sessionNeedsFlushLocked(buffer)
}

// sessionNeedsFlushLocked reports whether a buffer hit either per-session bound.
// A non-positive bound is treated as unset rather than as "flush always", which
// would defeat aggregation entirely.
func (a *Aggregator) sessionNeedsFlushLocked(buffer *SessionBuffer) bool {
	if a.config == nil {
		return false
	}
	if a.config.SessionMaxRecords > 0 && len(buffer.Records) >= a.config.SessionMaxRecords {
		return true
	}
	return a.config.SessionMaxBytes > 0 && buffer.TotalBytes >= a.config.SessionMaxBytes
}

// TotalBytes returns the raw JSON currently buffered across all sessions.
func (a *Aggregator) TotalBytes() int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.totalBytes
}

// IsAboveWatermark reports whether buffered memory reached the global ceiling.
// The main loop uses this to stop claiming new work until a flush drains it.
func (a *Aggregator) IsAboveWatermark() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.config != nil && a.config.AggregatorMaxBytes > 0 &&
		a.totalBytes >= a.config.AggregatorMaxBytes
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
		// Release the session's bytes. Without this the watermark latches on
		// after the first burst and the uploader stops claiming for good.
		a.totalBytes -= buf.TotalBytes
		if a.totalBytes < 0 {
			a.totalBytes = 0
		}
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
