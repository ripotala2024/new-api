package middleware

import (
	"bytes"
	"io"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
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

		// 用户级别轨迹开关:读 TokenAuth 已写入 context 的设置,不再自己查
		// Redis/DB。原先每个请求都调 model.GetUserSetting,哪怕结论是"不采集",
		// 等于给热路径白加一次查询。
		//
		// 缺失即跳过,且不回查:生产链路上 TokenAuth 必定写入该 key(取不到用户会
		// 直接 abort),所以缺失意味着请求没走过鉴权,此时补查反而把这次查询搬到了
		// 未授权路径上。
		userSetting, ok := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
		if !ok || !userSetting.RecordTrace {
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

		// Capture response writer. The cap bounds only the side copy; the client
		// still receives every byte the relay forwards.
		writer := &traceResponseWriter{
			ResponseWriter: c.Writer,
			body:           &bytes.Buffer{},
			limit:          common.GetTraceConfig().ResponseMaxBytes,
		}
		c.Writer = writer

		// Continue request processing
		c.Next()

		// After request completes: extract token_id and write trace.
		// Seconds, not milliseconds — both consoles format this value as seconds.
		duration := time.Since(startTime).Seconds()
		tokenID, _ := common.GetContextKey(c, constant.ContextKeyTokenId)

		// relay 层把最终发往上游的请求体写进了 context，优先记录它：它含 model mapping、
		// system prompt 注入、thinking 补全等网关侧改动，才是实际发出去的内容。
		// 只能在 c.Next() 之后读 —— 这个 key 是 relay 执行期间写入的，放到捕获原始 body
		// 那里读永远取不到。relay 未写入（非 relay 路由、请求提前失败、解析失败静默跳过）
		// 时沿用上面捕获的客户端原始请求。
		if modified, ok := common.GetContextKey(c, constant.ContextKeyModifiedRequest); ok {
			if reqMap, ok := modified.(map[string]interface{}); ok && len(reqMap) > 0 {
				requestBody = reqMap
			}
		}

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

		// An upstream failure often answers with plain text or an HTML error page.
		// Dropping those bodies erases the only evidence of what went wrong, so
		// keep the raw payload under a reserved key instead.
		if responseBody == nil && writer.body.Len() > 0 {
			responseBody = map[string]interface{}{
				common.TraceRawResponseKey: truncateTraceBody(writer.body.String()),
			}
		}

		// Bound the request body before it reaches the queue.
		requestBody, requestTruncated := capTraceRequest(requestBody, common.GetTraceConfig().RequestMaxBytes)

		// Async write to Redis
		if tid, ok := tokenID.(int); ok {
			common.AsyncWriteTraceToRedis(c, tid, sessionID, requestBody, responseBody, duration, c.Writer.Status(), requestTruncated)
		}
	}
}

// capTraceRequest bounds a captured request body to limit bytes, reporting
// whether it had to truncate.
//
// Without a cap an oversized request went into the Redis queue whole, where it
// both occupies queue memory and still exceeds the query side's read cap — the
// record is written but can never be read back.
//
// The body is already a map by the time it arrives here, so the cap cannot just
// slice bytes off: a sliced JSON document fails to unmarshal and the uploader
// discards the entire record, turning a partial trace into no trace. Oversized
// bodies therefore degrade to the same _raw form used for unparseable
// responses, which preserves content and marks it while staying valid JSON.
func capTraceRequest(body map[string]interface{}, limit int) (map[string]interface{}, bool) {
	if body == nil || limit <= 0 {
		return body, false
	}

	encoded, err := common.Marshal(body)
	if err != nil {
		// Trace is a side channel: a body that cannot be marshalled here would
		// also fail in the worker, and claiming truncation would misreport why.
		return body, false
	}
	if len(encoded) <= limit {
		return body, false
	}

	return map[string]interface{}{
		common.TraceRawResponseKey: string(encoded[:limit]),
	}, true
}

// traceRawBodyLimit caps the retained raw body. An unparseable payload can be an
// arbitrarily large HTML page, and the whole record has to fit through Redis and
// the query side's read cap.
const traceRawBodyLimit = 16 * 1024

func truncateTraceBody(body string) string {
	if len(body) <= traceRawBodyLimit {
		return body
	}
	return body[:traceRawBodyLimit] + "...[truncated]"
}

// traceResponseWriter wraps gin.ResponseWriter to capture response body.
//
// The client's bytes are never affected: every write is forwarded first and the
// forwarded count is what the caller sees. Only the side copy is capped, so an
// oversized response bounds trace memory instead of corrupting user traffic.
//
// The wrapper keeps satisfying http.Flusher through the embedded interface,
// which relay/helper's stream path type asserts on before sending SSE.
type traceResponseWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
	// limit caps the side copy in bytes. Non-positive means unlimited, which
	// keeps bare struct literals capturing normally.
	limit int
	// observed counts every byte forwarded, including those past the cap, so a
	// marginally oversized body stays distinguishable from a runaway one.
	observed  int64
	truncated bool
}

func (w *traceResponseWriter) Write(b []byte) (int, error) {
	// Forward first: a copy of bytes that never reached the client would make
	// the trace disagree with what the caller actually received.
	n, err := w.ResponseWriter.Write(b)
	w.capture(b[:max(n, 0)])
	return n, err
}

func (w *traceResponseWriter) WriteString(s string) (int, error) {
	n, err := w.ResponseWriter.WriteString(s)
	w.capture([]byte(s[:max(n, 0)]))
	return n, err
}

// capture copies as much of the forwarded bytes as the cap allows. The cap
// applies to the running total, not per write: SSE arrives as many small writes,
// and a per-write check would let an unbounded stream through one chunk at a
// time.
func (w *traceResponseWriter) capture(forwarded []byte) {
	w.observed += int64(len(forwarded))

	if w.limit <= 0 {
		w.body.Write(forwarded)
		return
	}

	remaining := w.limit - w.body.Len()
	if remaining <= 0 {
		if len(forwarded) > 0 {
			w.truncated = true
		}
		return
	}
	if len(forwarded) > remaining {
		w.body.Write(forwarded[:remaining])
		w.truncated = true
		return
	}
	w.body.Write(forwarded)
}
