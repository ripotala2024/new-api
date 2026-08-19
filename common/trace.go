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
	Duration  float64                `json:"duration,omitempty"` // seconds, matching the console formatters
	// InstanceID must stay on the struct: the uploader round-trips every record
	// through TraceRecord, so a field missing here is dropped before it reaches
	// OSS and multi-pod traces lose their origin.
	InstanceID string `json:"instance_id,omitempty"`
	// Status carries the HTTP status code so a failed relay is distinguishable
	// from a successful one. Without it an upstream 5xx and a normal 200 produce
	// records that look identical apart from the response body.
	Status int `json:"status,omitempty"`
	// RequestTruncated / ResponseTruncated mark a body that hit the capture cap.
	// Without the marker a capped payload is indistinguishable from a genuinely
	// short one, so anyone debugging from storage would read a partial exchange
	// as complete. omitempty keeps untruncated records byte-identical to the
	// records written before caps existed.
	RequestTruncated  bool `json:"request_truncated,omitempty"`
	ResponseTruncated bool `json:"response_truncated,omitempty"`
	// ResponseObservedBytes is the response size actually seen upstream,
	// including the part discarded by the cap. Clamping it to the cap would
	// erase the difference between a marginally oversized body and a runaway
	// one, which is the signal needed to tune the cap.
	ResponseObservedBytes int64 `json:"response_observed_bytes,omitempty"`
}

// TraceRawResponseKey holds a response body that was not valid JSON (an upstream
// plain-text or HTML error page, for example). Such bodies used to be discarded
// entirely, hiding the very failures traces are meant to explain.
const TraceRawResponseKey = "_raw"
