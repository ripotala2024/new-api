package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeTokenName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"normal-name", "normal-name"},
		{"name with spaces", "name_with_spaces"},
		{"path/with/slash", "path-with-slash"},
		{"colon:backslash\\question?hash#", "colon-backslash-question-hash-"},
		{"", "unnamed"},
		{"   ", "unnamed"},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.expected, sanitizeTokenName(tc.input), "input: %s", tc.input)
	}
}

func TestTraceSessionObjectKey(t *testing.T) {
	createdAt := time.Date(2026, 8, 15, 10, 30, 0, 0, time.UTC)
	key := TraceSessionObjectKey(123, "my-token", createdAt, "sess-abc")
	assert.Equal(t, "traces/my-token_123/202608/session_sess-abc.jsonl", key)
}

func TestTraceSessionObjectKeyWithSpecialChars(t *testing.T) {
	createdAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	key := TraceSessionObjectKey(456, "token/name with:special", createdAt, "sess-xyz")
	assert.Equal(t, "traces/token-name_with-special_456/202612/session_sess-xyz.jsonl", key)
}

func TestTraceTokenObjectPrefix(t *testing.T) {
	prefix := TraceTokenObjectPrefix(123, "my-token")
	assert.Equal(t, "traces/my-token_123/", prefix)
}

func TestTraceSessionObjectPrefix(t *testing.T) {
	createdAt := time.Date(2026, 8, 15, 10, 30, 0, 0, time.UTC)
	prefix := TraceSessionObjectPrefix(123, "my-token", createdAt, "sess-abc")
	assert.Equal(t, "traces/my-token_123/202608/session_sess-abc", prefix)
}
