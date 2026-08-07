package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploader_Upload(t *testing.T) {
	// Skip if OSS credentials not configured
	endpoint := os.Getenv("TEST_OSS_ENDPOINT")
	accessKeyID := os.Getenv("TEST_OSS_ACCESS_KEY_ID")
	accessKeySecret := os.Getenv("TEST_OSS_ACCESS_KEY_SECRET")
	bucket := os.Getenv("TEST_OSS_BUCKET")

	if endpoint == "" || accessKeyID == "" || accessKeySecret == "" || bucket == "" {
		t.Skip("OSS credentials not configured, skipping integration test. Set TEST_OSS_ENDPOINT, TEST_OSS_ACCESS_KEY_ID, TEST_OSS_ACCESS_KEY_SECRET, TEST_OSS_BUCKET")
	}

	uploader := NewUploader(endpoint, accessKeyID, accessKeySecret, bucket)

	records := []*common.TraceRecord{
		{
			TokenID:   999,
			SessionID: "sess-integration-test",
			FlowID:    "flow-test-1",
			Duration:  1.5,
			Request:   map[string]interface{}{"model": "gpt-4", "messages": []interface{}{map[string]interface{}{"role": "user", "content": "Hello"}}},
			Response:  map[string]interface{}{"id": "msg-1", "choices": []interface{}{map[string]interface{}{"message": map[string]interface{}{"content": "Hi"}}}},
			Timestamp: time.Now(),
		},
		{
			TokenID:   999,
			SessionID: "sess-integration-test",
			FlowID:    "flow-test-2",
			Duration:  2.0,
			Request:   map[string]interface{}{"model": "gpt-4", "messages": []interface{}{map[string]interface{}{"role": "user", "content": "How are you"}}},
			Response:  map[string]interface{}{"id": "msg-2", "choices": []interface{}{map[string]interface{}{"message": map[string]interface{}{"content": "Good"}}}},
			Timestamp: time.Now().Add(1 * time.Second),
		},
	}

	ctx := context.Background()
	err := uploader.Upload(ctx, 999, "sess-integration-test", records)
	require.NoError(t, err)

	t.Log("✓ Successfully uploaded test session to OSS")
	t.Logf("  Path pattern: traces/999/sess-integration-test/%s-%s.jsonl", time.Now().Format("2006-01-02-15"), uploader.instanceID)
}

func TestUploader_EmptyRecords(t *testing.T) {
	uploader := NewUploader("oss-cn-hangzhou.aliyuncs.com", "test-key", "test-secret", "test-bucket")

	ctx := context.Background()
	err := uploader.Upload(ctx, 100, "sess-empty", []*common.TraceRecord{})

	// Should return nil without error (nothing to upload)
	require.NoError(t, err)
}

func TestUploader_GenerateOSSPath(t *testing.T) {
	uploader := &Uploader{
		instanceID: "pod-abc",
	}

	// Two consecutive calls for the same session must produce different paths
	// (this is the regression test for the same-hour overwrite bug).
	path1 := uploader.buildOSSPath(100, "sess-test")
	path2 := uploader.buildOSSPath(100, "sess-test")

	assert.NotEqual(t, path1, path2, "consecutive uploads must produce unique paths")
	assert.Contains(t, path1, "traces/100/sess-test/")
	assert.Contains(t, path1, "-pod-abc-")
	assert.True(t, strings.HasSuffix(path1, ".jsonl"))
}

func TestUploader_BuildOSSPath_UniqueAcrossRapidCalls(t *testing.T) {
	uploader := &Uploader{
		instanceID: "node-1",
	}

	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		p := uploader.buildOSSPath(42, "sess-rapid")
		require.NotContains(t, seen, p, "path collision at iteration %d", i)
		seen[p] = struct{}{}
	}
}
