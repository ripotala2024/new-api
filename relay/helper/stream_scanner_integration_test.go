package helper

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func TestStreamScannerWithTraceCollection(t *testing.T) {
	os.Setenv("TRACE_ENABLED", "true")
	defer os.Unsetenv("TRACE_ENABLED")

	if !common.RedisEnabled {
		t.Skip("Redis not enabled")
	}

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	common.SetContextKey(c, constant.ContextKeyTokenId, 123)

	// Simulate SSE response
	sseData := `data: {"type":"message_start","message":{"id":"msg_123","role":"assistant","model":"claude-3","usage":{"input_tokens":10}}}

data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

data: {"type":"content_block_stop","index":0}

data: [DONE]

`

	resp := &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(bytes.NewBufferString(sseData)),
		Header:     make(http.Header),
	}
	resp.Header.Set("Content-Type", "text/event-stream")

	info := &relaycommon.RelayInfo{}
	var receivedChunks []string

	// Execute stream scanner with trace collection enabled
	StreamScannerHandler(c, resp, info, func(data string, sr *StreamResult) {
		receivedChunks = append(receivedChunks, data)
	})

	// Wait for async trace write
	time.Sleep(200 * time.Millisecond)

	// Verify: at least received chunks
	if len(receivedChunks) == 0 {
		t.Error("Expected to receive SSE chunks, got none")
	}

	// Full Redis verification is in trace_writer_test.go
}
