package common

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Once bodies are capped, a trace that hit the cap and one that genuinely held a
// short body look identical on the wire. Without an explicit marker, anyone
// debugging from OSS would read a truncated payload as the complete exchange.
func TestTraceRecord_TruncationMarkersOnWire(t *testing.T) {
	record := TraceRecord{
		TokenID:               123,
		SessionID:             "sess-abc",
		Status:                200,
		Duration:              1.5,
		RequestTruncated:      true,
		ResponseTruncated:     false,
		ResponseObservedBytes: 2048000,
	}

	jsonBytes, err := Marshal(&record)
	require.NoError(t, err)

	var decoded map[string]interface{}
	require.NoError(t, json.Unmarshal(jsonBytes, &decoded))

	assert.Equal(t, true, decoded["request_truncated"])
	assert.Equal(t, float64(2048000), decoded["response_observed_bytes"])

	// omitempty keeps untruncated records byte-identical to today's output, so the
	// common case adds no storage cost.
	_, exists := decoded["response_truncated"]
	assert.False(t, exists, "false 应被 omitempty 省略")
}

// The uploader decodes every queued record into TraceRecord. Records written
// before these fields existed must still decode, or a deploy would drop the
// entire in-flight backlog.
func TestTraceRecord_DecodesRecordsWrittenBeforeTruncationFields(t *testing.T) {
	oldJSON := `{
		"token_id": 456,
		"session_id": "sess-old",
		"status": 200,
		"duration": 0.5,
		"request": {"model": "claude"}
	}`

	var record TraceRecord
	require.NoError(t, json.Unmarshal([]byte(oldJSON), &record))

	assert.Equal(t, 456, record.TokenID)
	assert.Equal(t, "sess-old", record.SessionID)
	assert.False(t, record.RequestTruncated, "缺失字段应默认 false")
	assert.False(t, record.ResponseTruncated)
	assert.Equal(t, int64(0), record.ResponseObservedBytes, "缺失字段应默认 0")
}

// ResponseObservedBytes records the size actually seen upstream, including the
// part beyond the cap. Clamping it to the cap would erase the evidence needed to
// tell a marginally oversized body from a runaway one.
func TestTraceRecord_ObservedBytesExceedsStoredBody(t *testing.T) {
	record := TraceRecord{
		SessionID:             "sess-big",
		Response:              map[string]interface{}{TraceRawResponseKey: "truncated prefix"},
		ResponseTruncated:     true,
		ResponseObservedBytes: 9 << 20, // 9 MiB observed under a 1 MiB cap
	}

	jsonBytes, err := Marshal(&record)
	require.NoError(t, err)

	var round TraceRecord
	require.NoError(t, json.Unmarshal(jsonBytes, &round))

	assert.True(t, round.ResponseTruncated)
	assert.Equal(t, int64(9<<20), round.ResponseObservedBytes, "应保留真实观察字节数而非 cap 值")
}
