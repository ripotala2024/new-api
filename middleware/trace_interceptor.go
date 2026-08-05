package middleware

import (
	"bytes"
	"io"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// TraceInterceptor middleware for capturing request/response traces
func TraceInterceptor() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !common.TraceEnabled() {
			c.Next()
			return
		}

		// Extract session ID early
		sessionID := service.ExtractSessionID(c)

		// Capture request body
		var requestBody map[string]interface{}
		if body, err := io.ReadAll(c.Request.Body); err == nil {
			c.Request.Body = io.NopCloser(bytes.NewBuffer(body)) // Restore for next handler
			common.Unmarshal(body, &requestBody)
			c.Request.Body = io.NopCloser(bytes.NewBuffer(body)) // Restore again
		}

		// Record start time
		startTime := time.Now()

		// Capture response writer
		writer := &traceResponseWriter{
			ResponseWriter: c.Writer,
			body:           &bytes.Buffer{},
		}
		c.Writer = writer

		// Continue request processing
		c.Next()

		// After request completes: extract token_id and write trace
		duration := time.Since(startTime).Seconds()
		tokenID, _ := common.GetContextKey(c, constant.ContextKeyTokenId)

		// Check if response is streaming (SSE)
		contentType := c.Writer.Header().Get("Content-Type")
		isStreaming := contentType == "text/event-stream"

		var responseBody map[string]interface{}
		if isStreaming {
			// Reassemble SSE stream into final message
			collector := helper.NewStreamCollector()
			collector.Append(writer.body.String())
			if reassembled, err := collector.Reassemble(); err == nil {
				responseBody = reassembled
			}
		} else {
			// Non-streaming: parse response directly
			common.Unmarshal(writer.body.Bytes(), &responseBody)
		}

		// Async write to Redis
		if tid, ok := tokenID.(int); ok {
			common.AsyncWriteTraceToRedis(c, tid, sessionID, requestBody, responseBody, duration)
		}
	}
}

// traceResponseWriter wraps gin.ResponseWriter to capture response body
type traceResponseWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

func (w *traceResponseWriter) Write(b []byte) (int, error) {
	w.body.Write(b) // Capture
	return w.ResponseWriter.Write(b)
}

func (w *traceResponseWriter) WriteString(s string) (int, error) {
	w.body.WriteString(s) // Capture
	return w.ResponseWriter.WriteString(s)
}
