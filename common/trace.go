package common

import "time"

// TraceRecord represents a single trace record
type TraceRecord struct {
	TokenID   int                    `json:"token_id"`
	SessionID string                 `json:"session_id"`
	FlowID    string                 `json:"flow_id"`
	Timestamp time.Time              `json:"timestamp"`
	Request   map[string]interface{} `json:"request"`
	Response  map[string]interface{} `json:"response,omitempty"`
	Duration  float64                `json:"duration,omitempty"` // milliseconds
}
