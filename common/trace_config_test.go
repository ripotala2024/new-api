package common

import (
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTraceEnabled_WhenEnvTrue(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "true")
	defer os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()

	if !TraceEnabled() {
		t.Error("Expected TraceEnabled() to return true when TRACE_ENABLED=true")
	}
}

func TestTraceEnabled_WhenEnvFalse(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "false")
	defer os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()

	if TraceEnabled() {
		t.Error("Expected TraceEnabled() to return false when TRACE_ENABLED=false")
	}
}

func TestTraceEnabled_DefaultFalse(t *testing.T) {
	os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()

	if TraceEnabled() {
		t.Error("Expected TraceEnabled() to return false by default")
	}
}

func TestSetTraceEnabled_OverridesEnv(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "false")
	defer os.Unsetenv("TRACE_ENABLED")
	InitTraceFromEnv()
	SetTraceEnabled(true)
	if !TraceEnabled() {
		t.Error("Expected SetTraceEnabled(true) to override env false")
	}
	SetTraceEnabled(false)
	if TraceEnabled() {
		t.Error("Expected SetTraceEnabled(false) to disable")
	}
}

func TestTraceReadMaxBytes_FromEnv(t *testing.T) {
	original := GetTraceReadMaxBytes()
	defer SetTraceReadMaxBytes(original)

	t.Setenv("TRACE_READ_MAX_BYTES", strconv.Itoa(16<<20))
	InitTraceReadMaxBytesFromEnv()
	assert.Equal(t, int64(16<<20), GetTraceReadMaxBytes())

	os.Unsetenv("TRACE_READ_MAX_BYTES")
	InitTraceReadMaxBytesFromEnv()
	assert.Equal(t, int64(defaultTraceReadMaxBytes), GetTraceReadMaxBytes())
}

// TestTraceReadMaxBytes_ClampsBelowOneRecord guards the bug this config was
// introduced for: a cap smaller than a single record cuts the JSONL line in
// half, so every record in the object fails to parse and the query returns an
// empty list. The old hard-coded 100 KiB sat below a real record.
func TestTraceReadMaxBytes_ClampsBelowOneRecord(t *testing.T) {
	original := GetTraceReadMaxBytes()
	defer SetTraceReadMaxBytes(original)

	SetTraceReadMaxBytes(102400)
	assert.Equal(t, int64(minTraceReadMaxBytes), GetTraceReadMaxBytes())

	SetTraceReadMaxBytes(0)
	assert.Equal(t, int64(minTraceReadMaxBytes), GetTraceReadMaxBytes())
}
