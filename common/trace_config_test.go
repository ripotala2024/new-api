package common

import (
	"os"
	"testing"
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
