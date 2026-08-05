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
	timeout  int // seconds
}

// SessionBuffer holds records for a single session
type SessionBuffer struct {
	Records      []*common.TraceRecord
	LastActivity time.Time
}

// NewAggregator creates a new in-memory session aggregator
func NewAggregator(sessionTimeout int) *Aggregator {
	return &Aggregator{
		sessions: make(map[string]*SessionBuffer),
		timeout:  sessionTimeout,
	}
}

// Add adds a trace record to its session buffer
func (a *Aggregator) Add(record *common.TraceRecord) {
	a.mu.Lock()
	defer a.mu.Unlock()

	sessionID := record.SessionID
	if _, exists := a.sessions[sessionID]; !exists {
		a.sessions[sessionID] = &SessionBuffer{
			Records:      make([]*common.TraceRecord, 0),
			LastActivity: time.Now(),
		}
	}

	buffer := a.sessions[sessionID]
	buffer.Records = append(buffer.Records, record)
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

// Remove removes a session from the buffer (after successful upload)
func (a *Aggregator) Remove(sessionID string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	delete(a.sessions, sessionID)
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
