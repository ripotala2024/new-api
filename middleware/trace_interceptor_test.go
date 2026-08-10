package middleware

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// A trace has to say whether the relay succeeded. Before status was captured, an
// upstream 502 and a healthy 200 produced records that differed only by response
// body shape, so failures could not be filtered out at query time.
func TestTruncateTraceBody_KeepsShortBodyIntact(t *testing.T) {
	body := `<html><body>502 Bad Gateway</body></html>`
	assert.Equal(t, body, truncateTraceBody(body))
}

// An unparseable upstream body can be an arbitrarily large HTML page. The record
// still has to fit through Redis and the query side's read cap, so oversized
// bodies are cut with an explicit marker rather than stored whole or dropped.
func TestTruncateTraceBody_CutsOversizedBodyWithMarker(t *testing.T) {
	body := strings.Repeat("x", traceRawBodyLimit+500)

	got := truncateTraceBody(body)

	assert.Len(t, got, traceRawBodyLimit+len("...[truncated]"))
	assert.True(t, strings.HasSuffix(got, "...[truncated]"), "truncation must be visible in the stored value")
	assert.Equal(t, strings.Repeat("x", traceRawBodyLimit), strings.TrimSuffix(got, "...[truncated]"))
}

// Exactly-at-limit bodies must not gain a misleading truncation marker.
func TestTruncateTraceBody_AtLimitIsNotMarked(t *testing.T) {
	body := strings.Repeat("y", traceRawBodyLimit)

	got := truncateTraceBody(body)

	assert.Equal(t, body, got)
	assert.NotContains(t, got, "[truncated]")
}

func TestTraceResponseWriter_CapturesBodyWhilePassingItThrough(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}}

	_, err := w.Write([]byte("part-one "))
	assert.NoError(t, err)
	_, err = w.WriteString("part-two")
	assert.NoError(t, err)

	assert.Equal(t, "part-one part-two", w.body.String(), "captured copy feeds the trace")
	assert.Equal(t, "part-one part-two", rec.written.String(), "client must still receive every byte")
}

// fakeResponseWriter is the minimal gin.ResponseWriter needed to prove the
// wrapper forwards bytes; gin's own recorder would also buffer, hiding the bug.
type fakeResponseWriter struct {
	gin.ResponseWriter
	header  http.Header
	written bytes.Buffer
	status  int
}

func (f *fakeResponseWriter) Header() http.Header { return f.header }

func (f *fakeResponseWriter) Write(b []byte) (int, error) { return f.written.Write(b) }

func (f *fakeResponseWriter) WriteString(s string) (int, error) { return f.written.WriteString(s) }

func (f *fakeResponseWriter) Status() int { return f.status }

// Replaces the original assertion-free smoke test. The contract that actually
// matters is that wrapping the writer never disturbs the relay: status, body and
// headers must reach the client byte-for-byte even while tracing is on. Redis is
// deliberately absent here, which also pins that a missing client degrades to a
// skipped trace instead of failing the request.
func TestTraceInterceptor_DoesNotAlterResponseWhenTracingEnabled(t *testing.T) {
	prevRDB, prevRedis := common.RDB, common.RedisEnabled
	prevTrace := common.TraceEnabled()
	common.RDB, common.RedisEnabled = nil, true
	common.SetTraceEnabled(true)
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = prevRDB, prevRedis
		common.SetTraceEnabled(prevTrace)
	})

	const upstreamBody = `{"id":"chatcmpl-123","choices":[]}`

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TraceInterceptor())
	router.POST("/v1/chat/completions", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		assert.NoError(t, err)
		// The interceptor consumes the body to capture it; the handler must still
		// see the original bytes.
		assert.JSONEq(t, `{"model":"gpt-4","messages":[]}`, string(body))
		c.Header("X-Upstream", "kept")
		c.String(http.StatusOK, upstreamBody)
	})

	req := httptest.NewRequest("POST", "/v1/chat/completions",
		bytes.NewBufferString(`{"model":"gpt-4","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-claude-code-session-id", "sess-test")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, upstreamBody, w.Body.String())
	assert.Equal(t, "kept", w.Header().Get("X-Upstream"))
}

// With tracing off the middleware must be a pass-through and must not read the
// request body at all.
func TestTraceInterceptor_DisabledIsPassThrough(t *testing.T) {
	prevTrace := common.TraceEnabled()
	common.SetTraceEnabled(false)
	t.Cleanup(func() { common.SetTraceEnabled(prevTrace) })

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TraceInterceptor())
	router.POST("/v1/messages", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		assert.NoError(t, err)
		assert.Equal(t, `{"model":"claude-3"}`, string(body))
		c.String(http.StatusAccepted, "ok")
	})

	req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(`{"model":"claude-3"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusAccepted, w.Code)
	assert.Equal(t, "ok", w.Body.String())
}
