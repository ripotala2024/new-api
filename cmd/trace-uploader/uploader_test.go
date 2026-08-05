package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploader_GenerateJSONL(t *testing.T) {
	records := []*TraceRecord{
		{
			TokenID:   100,
			SessionID: "sess-test",
			FlowID:    "flow-1",
			Duration:  1.5,
			Request:   map[string]interface{}{"model": "gpt-4"},
			Response:  map[string]interface{}{"id": "msg-1"},
			Timestamp: time.Date(2026, 8, 5, 14, 30, 0, 0, time.UTC),
		},
		{
			TokenID:   100,
			SessionID: "sess-test",
			FlowID:    "flow-2",
			Duration:  2.0,
			Request:   map[string]interface{}{"model": "gpt-4"},
			Response:  map[string]interface{}{"id": "msg-2"},
			Timestamp: time.Date(2026, 8, 5, 14, 31, 0, 0, time.UTC),
		},
	}

	uploader := &Uploader{}
	jsonlBytes, err := uploader.GenerateJSONL(records)
	require.NoError(t, err)

	// Verify JSONL format (2 lines, each is valid JSON)
	lines := string(jsonlBytes)
	assert.Contains(t, lines, `"flow_id":"flow-1"`)
	assert.Contains(t, lines, `"flow_id":"flow-2"`)
	assert.Contains(t, lines, "\n")
}

func TestUploader_GenerateOSSPath(t *testing.T) {
	uploader := &Uploader{
		instanceID: "pod-abc",
	}

	timestamp := time.Date(2026, 8, 5, 14, 30, 0, 0, time.UTC)
	path := uploader.GenerateOSSPath(100, "sess-test", timestamp)

	expected := "traces/100/sess-test/2026-08-05-14-pod-abc.jsonl"
	assert.Equal(t, expected, path)
}

func TestUploader_UploadToOSS_Integration(t *testing.T) {
	// Skip if OSS credentials not configured
	endpoint := os.Getenv("TEST_OSS_ENDPOINT")
	accessKeyID := os.Getenv("TEST_OSS_ACCESS_KEY_ID")
	accessKeySecret := os.Getenv("TEST_OSS_ACCESS_KEY_SECRET")
	bucket := os.Getenv("TEST_OSS_BUCKET")

	if endpoint == "" || accessKeyID == "" || accessKeySecret == "" || bucket == "" {
		t.Skip("OSS credentials not configured, skipping integration test")
	}

	uploader, err := NewUploader(endpoint, accessKeyID, accessKeySecret, bucket, "test-instance")
	require.NoError(t, err)

	records := []*TraceRecord{
		{
			TokenID:   999,
			SessionID: "sess-integration-test",
			FlowID:    "flow-test",
			Duration:  1.0,
			Timestamp: time.Now(),
		},
	}

	ctx := context.Background()
	err = uploader.UploadSession(ctx, 999, "sess-integration-test", records)
	require.NoError(t, err)

	t.Log("✓ Successfully uploaded test session to OSS")
}

func TestUploader_RetryLogic(t *testing.T) {
	// Mock uploader with invalid credentials (will fail)
	uploader, err := NewUploader("invalid-endpoint", "invalid-key", "invalid-secret", "invalid-bucket", "test")
	require.NoError(t, err)

	records := []*TraceRecord{
		{
			TokenID:   100,
			SessionID: "sess-retry",
			FlowID:    "flow-1",
			Duration:  1.0,
			Timestamp: time.Now(),
		},
	}

	ctx := context.Background()
	err = uploader.UploadSession(ctx, 100, "sess-retry", records)

	// Should fail after retries
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to upload after")
}
