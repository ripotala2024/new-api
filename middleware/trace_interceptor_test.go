package middleware

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

const (
	traceClientRequest   = `{"model":"claude-3","messages":[{"role":"user","content":"hi"}]}`
	traceMappedModel     = "claude-3-5-sonnet-20241022"
	traceInjectedSysHint = "injected system prompt"
)

// traceRequestOnQueue drains the request body out of the trace record the
// middleware pushed. The write goes through a goroutine pool, hence the wait.
func traceRequestOnQueue(t *testing.T, mr *miniredis.Miniredis) map[string]interface{} {
	t.Helper()
	var raw string
	require.Eventually(t, func() bool {
		items, err := mr.List("trace:queue")
		if err != nil || len(items) == 0 {
			return false
		}
		raw = items[0]
		return true
	}, 3*time.Second, 10*time.Millisecond, "trace record must reach the Redis queue")

	var record map[string]interface{}
	require.NoError(t, common.Unmarshal([]byte(raw), &record))
	req, ok := record["request"].(map[string]interface{})
	require.True(t, ok, "trace record must carry a request object, got %#v", record["request"])
	return req
}

// setUpTraceRedis backs the async trace writer with miniredis and turns tracing
// on. Without a live client AsyncWriteTraceToRedis short-circuits, so the
// recorded request body would be unobservable.
func setUpTraceRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr := setUpRedis(t)
	prevTrace := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(prevTrace) })
	return mr
}

// newTraceRelayRouter mounts the interceptor ahead of a stand-in relay handler.
// relayDidRun executes during c.Next(), which is the only point where the relay
// can publish its context keys — the same ordering the real relay follows.
func newTraceRelayRouter(relayDidRun func(c *gin.Context)) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TraceInterceptor())
	router.POST("/v1/messages", func(c *gin.Context) {
		// Records without a token id are dropped, so the fake auth result stands in.
		common.SetContextKey(c, constant.ContextKeyTokenId, 42)
		if relayDidRun != nil {
			relayDidRun(c)
		}
		c.String(http.StatusOK, `{"id":"msg_1"}`)
	})
	return router
}

// The client request is not what reaches the provider: model mapping, system
// prompt injection and thinking defaults are applied inside the relay. Tracing
// the raw client body made traces useless for debugging upstream behaviour, so
// the relay's final body wins whenever it is present.
func TestTraceInterceptor_RecordsRelayModifiedRequest(t *testing.T) {
	mr := setUpTraceRedis(t)

	router := newTraceRelayRouter(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyModifiedRequest, map[string]interface{}{
			"model":    traceMappedModel,
			"messages": []interface{}{map[string]interface{}{"role": "user", "content": "hi"}},
			"system":   traceInjectedSysHint,
			"thinking": map[string]interface{}{"type": "enabled"},
		})
	})

	req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(traceClientRequest))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	traced := traceRequestOnQueue(t, mr)
	assert.Equal(t, traceMappedModel, traced["model"], "mapped model must replace the client's alias")
	assert.Equal(t, traceInjectedSysHint, traced["system"], "gateway-injected system prompt must be traced")
	assert.Equal(t, map[string]interface{}{"type": "enabled"}, traced["thinking"])
}

// Not every request reaches the relay's store call: non-relay routes, early
// failures and unparseable bodies leave the key unset. Those traces must still
// carry the client request rather than nothing at all.
func TestTraceInterceptor_FallsBackToClientRequestWhenRelayStoredNothing(t *testing.T) {
	mr := setUpTraceRedis(t)

	router := newTraceRelayRouter(nil)

	req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(traceClientRequest))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	traced := traceRequestOnQueue(t, mr)
	assert.Equal(t, "claude-3", traced["model"])
	assert.NotContains(t, traced, "system", "nothing may be invented when the relay stored no body")
}

// The context key is untyped, so a wrong or empty value must degrade to the
// client request instead of panicking or storing an empty request. A trace is a
// side channel; it may never take the relay down.
func TestTraceInterceptor_FallsBackWhenStoredValueIsNotAUsableRequest(t *testing.T) {
	cases := []struct {
		name   string
		stored interface{}
	}{
		{name: "wrong type", stored: "a string"},
		{name: "empty map", stored: map[string]interface{}{}},
		{name: "nil map", stored: map[string]interface{}(nil)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr := setUpTraceRedis(t)

			router := newTraceRelayRouter(func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyModifiedRequest, tc.stored)
			})

			req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(traceClientRequest))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			require.NotPanics(t, func() { router.ServeHTTP(w, req) })
			require.Equal(t, http.StatusOK, w.Code)

			traced := traceRequestOnQueue(t, mr)
			assert.Equal(t, "claude-3", traced["model"], "unusable stored value must fall back to the client body")
		})
	}
}

func TestSetupContextForTokenPropagatesTraceDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	token := &model.Token{
		Id:             42,
		UserId:         7,
		UnlimitedQuota: true,
		TraceDisabled:  true,
	}

	require.NoError(t, SetupContextForToken(c, token))
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyTokenTraceDisabled))
}

// traceReadTracker makes it observable whether the interceptor consumed a
// request body that should have been excluded from tracing.
type traceReadTracker struct {
	reader io.Reader
	reads  int
}

func (t *traceReadTracker) Read(p []byte) (int, error) {
	t.reads++
	return t.reader.Read(p)
}

func (t *traceReadTracker) Close() error { return nil }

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

// A disabled token must be rejected before the interceptor reads the body or
// enqueues a trace. The request itself still has to reach the relay unchanged.
func TestTraceInterceptor_SkipsDisabledTokenBeforeCapture(t *testing.T) {
	mr := setUpTraceRedis(t)
	body := &traceReadTracker{reader: strings.NewReader(`{"model":"claude-3"}`)}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyTokenId, 42)
		c.Set("token_trace_disabled", true)
		c.Next()
	})
	router.Use(TraceInterceptor())
	router.POST("/v1/messages", func(c *gin.Context) {
		c.String(http.StatusAccepted, "ok")
	})

	req := httptest.NewRequest("POST", "/v1/messages", nil)
	req.Header.Set("Content-Type", "application/json")
	req.Body = body
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusAccepted, w.Code)
	assert.Equal(t, "ok", w.Body.String())
	assert.Zero(t, body.reads, "disabled token body must not be consumed by tracing")
	require.Never(t, func() bool {
		items, err := mr.List("trace:queue")
		return err == nil && len(items) > 0
	}, 200*time.Millisecond, 10*time.Millisecond, "disabled token must not enqueue a trace")
}
