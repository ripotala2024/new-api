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
	"github.com/QuantumNous/new-api/dto"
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

// The cap exists to bound memory and the Redis record size, but it must never be
// visible to the client: a capped trace still has to relay every byte upstream
// sent. A cap that truncated the real response would corrupt user traffic.
func TestTraceResponseWriter_CapBoundsCopyWithoutTouchingClientBytes(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}, limit: 100}

	payload := bytes.Repeat([]byte("x"), 200)
	n, err := w.Write(payload)

	require.NoError(t, err)
	assert.Equal(t, 200, n, "必须返回透传的真实字节数")
	assert.Equal(t, 200, rec.written.Len(), "客户端必须收到完整响应")
	assert.Equal(t, 100, w.body.Len(), "旁路副本应停在 cap")
	assert.True(t, w.truncated, "超限应打标")
	assert.Equal(t, int64(200), w.observed, "应记录真实观察字节数而非 cap")
}

func TestTraceResponseWriter_UnderCapIsNotMarkedTruncated(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}, limit: 1000}

	_, err := w.Write([]byte("small response"))

	require.NoError(t, err)
	assert.Equal(t, "small response", w.body.String())
	assert.False(t, w.truncated, "未超限不应打标")
	assert.Equal(t, int64(len("small response")), w.observed)
}

// SSE arrives as many small writes, so the cap has to apply to the running total
// rather than to any single write. Checking per-write would let an unbounded
// stream through one chunk at a time.
func TestTraceResponseWriter_CapAppliesAcrossWritesNotPerWrite(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}, limit: 50}

	_, err := w.Write(bytes.Repeat([]byte("a"), 30))
	require.NoError(t, err)
	assert.Equal(t, int64(30), w.observed)
	assert.False(t, w.truncated, "首次未超限")

	_, err = w.Write(bytes.Repeat([]byte("b"), 30))
	require.NoError(t, err)

	assert.Equal(t, int64(60), w.observed, "observed 应累计")
	assert.True(t, w.truncated, "累计超限应打标")
	assert.Equal(t, 50, w.body.Len(), "副本应停在 cap")
	assert.Equal(t, 60, rec.written.Len(), "客户端仍收到全部字节")
}

// WriteString is a separate path on gin's interface; routing it around the cap
// would leave streaming responses (which use it) unbounded.
func TestTraceResponseWriter_WriteStringHonoursCap(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}, limit: 10}

	n, err := w.WriteString("0123456789abcdef")

	require.NoError(t, err)
	assert.Equal(t, 16, n, "应返回真实字节数")
	assert.Equal(t, "0123456789", w.body.String(), "副本受 cap 约束")
	assert.Equal(t, "0123456789abcdef", rec.written.String(), "客户端收到完整字符串")
	assert.True(t, w.truncated)
	assert.Equal(t, int64(16), w.observed)
}

// The request half had no cap at all: an oversized body went into the Redis
// queue whole, where it occupies memory yet still exceeds the query side's read
// cap — written but unreadable. Degrading to _raw keeps the content and marks it
// rather than emitting JSON the uploader cannot parse.
func TestCapTraceRequest_OversizedDegradesToRawAndMarks(t *testing.T) {
	body := map[string]interface{}{"prompt": strings.Repeat("x", 500)}

	capped, truncated := capTraceRequest(body, 100)

	require.True(t, truncated, "超限应打标")
	raw, ok := capped[common.TraceRawResponseKey].(string)
	require.True(t, ok, "超限应降级为 _raw 字符串")
	assert.Len(t, raw, 100, "内容应截到 cap")
	assert.NotContains(t, capped, "prompt", "结构化字段已被替换")
}

// Slicing a marshalled body to the cap would leave invalid JSON, which the
// uploader drops on unmarshal — losing the whole record instead of part of one.
// The _raw form must therefore stay a plain string, not a JSON fragment.
func TestCapTraceRequest_CappedRecordSurvivesMarshalRoundTrip(t *testing.T) {
	body := map[string]interface{}{"messages": strings.Repeat("y", 400)}

	capped, truncated := capTraceRequest(body, 50)
	require.True(t, truncated)

	encoded, err := common.Marshal(capped)
	require.NoError(t, err, "截断后的记录必须可序列化")

	var decoded map[string]interface{}
	require.NoError(t, common.Unmarshal(encoded, &decoded), "uploader 必须能反序列化，否则整条记录被丢弃")
	assert.Contains(t, decoded, common.TraceRawResponseKey)
}

func TestCapTraceRequest_UnderCapKeepsStructureUntouched(t *testing.T) {
	body := map[string]interface{}{"model": "claude-3", "stream": true}

	capped, truncated := capTraceRequest(body, 1<<20)

	assert.False(t, truncated, "未超限不应打标")
	assert.Equal(t, "claude-3", capped["model"], "结构应原样保留")
	assert.Equal(t, true, capped["stream"])
	assert.NotContains(t, capped, common.TraceRawResponseKey)
}

// Mirrors the response writer: config clamps to a positive value, so a
// non-positive limit means "unset" and must not silently blank the request.
func TestCapTraceRequest_NonPositiveLimitMeansUnlimited(t *testing.T) {
	body := map[string]interface{}{"prompt": strings.Repeat("z", 4096)}

	capped, truncated := capTraceRequest(body, 0)

	assert.False(t, truncated)
	assert.Equal(t, body["prompt"], capped["prompt"], "limit<=0 应不限制")
}

func TestCapTraceRequest_NilBodyIsNotAFailure(t *testing.T) {
	capped, truncated := capTraceRequest(nil, 100)

	assert.Nil(t, capped)
	assert.False(t, truncated, "无请求体不是截断")
}

// Trace is a side channel: a body that cannot be marshalled (a channel value
// reaching the map, say) must pass through untouched rather than panic or blank
// the record on the request goroutine.
func TestCapTraceRequest_UnmarshalableBodyPassesThroughUnmarked(t *testing.T) {
	body := map[string]interface{}{"bad": make(chan int)}

	require.NotPanics(t, func() {
		capped, truncated := capTraceRequest(body, 10)
		assert.False(t, truncated, "无法量化大小时不应谎报截断")
		assert.Equal(t, body, capped)
	})
}

// A non-positive limit would otherwise mean "copy nothing", silently disabling
// capture. Config clamps to a positive value, so the writer treating limit<=0 as
// unlimited keeps a bare struct literal (as in older tests) capturing normally.
func TestTraceResponseWriter_NonPositiveLimitMeansUnlimited(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}, limit: 0}

	_, err := w.Write(bytes.Repeat([]byte("z"), 4096))

	require.NoError(t, err)
	assert.Equal(t, 4096, w.body.Len(), "limit<=0 应视为不限制")
	assert.False(t, w.truncated)
}

// The writer must keep satisfying http.Flusher: relay/helper/common.go type
// asserts c.Writer to it and returns a streaming error when the assertion
// fails, which would break every SSE response while tracing is on.
func TestTraceResponseWriter_RemainsFlusherForStreaming(t *testing.T) {
	rec := &fakeResponseWriter{header: http.Header{}}
	w := &traceResponseWriter{ResponseWriter: rec, body: &bytes.Buffer{}, limit: 100}

	flusher, ok := interface{}(w).(http.Flusher)
	require.True(t, ok, "SSE 依赖此断言成立")
	require.NotPanics(t, func() { flusher.Flush() }, "Flush 应转发到底层 writer")
	assert.True(t, rec.flushed, "应真正转发而非空实现")
}

// fakeResponseWriter is the minimal gin.ResponseWriter needed to prove the
// wrapper forwards bytes; gin's own recorder would also buffer, hiding the bug.
type fakeResponseWriter struct {
	gin.ResponseWriter
	header  http.Header
	written bytes.Buffer
	status  int
	flushed bool
}

// Flush records the forward. The embedded gin.ResponseWriter is nil here, so
// without this the wrapper's Flush would nil-panic and the streaming test could
// not tell a real forward from a swallowed one.
func (f *fakeResponseWriter) Flush() { f.flushed = true }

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
	router.Use(withTracedUser(true))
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

// traceRecordOnQueue returns the whole queued record. traceRequestOnQueue peels
// off the request object, which hides the top-level truncation markers.
func traceRecordOnQueue(t *testing.T, mr *miniredis.Miniredis) map[string]interface{} {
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
	return record
}

// A correct capTraceRequest is worthless if the interceptor never calls it, so
// this drives the cap through the real middleware and reads the queued record.
func TestTraceInterceptor_AppliesRequestCapAndMarksRecord(t *testing.T) {
	mr := setUpTraceRedis(t)

	capped := *common.GetTraceConfig()
	capped.RequestMaxBytes = 120
	t.Cleanup(common.SetTraceConfigForTest(capped))

	router := newTraceRelayRouter(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyModifiedRequest, map[string]interface{}{
			"model":  traceMappedModel,
			"prompt": strings.Repeat("x", 600),
		})
	})

	req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(traceClientRequest))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "trace 是旁路，截断不得影响主请求")

	record := traceRecordOnQueue(t, mr)
	assert.Equal(t, true, record["request_truncated"], "记录应带截断标记")

	reqObj, ok := record["request"].(map[string]interface{})
	require.True(t, ok)
	raw, ok := reqObj[common.TraceRawResponseKey].(string)
	require.True(t, ok, "超限请求应以 _raw 形式落盘")
	assert.Len(t, raw, 120)
}

// The marker must stay absent for normal traffic: if it were always emitted,
// every record would look truncated and the flag would carry no information.
func TestTraceInterceptor_NormalRequestCarriesNoTruncationMarker(t *testing.T) {
	mr := setUpTraceRedis(t)

	router := newTraceRelayRouter(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyModifiedRequest, map[string]interface{}{
			"model": traceMappedModel,
		})
	})

	req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(traceClientRequest))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	record := traceRecordOnQueue(t, mr)
	assert.NotContains(t, record, "request_truncated", "未截断记录不应带标记")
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
	// The interceptor reads the per-user switch from context, which TokenAuth
	// publishes in production. Standing in for it keeps these cases focused on
	// request capture rather than on the switch.
	router.Use(withTracedUser(true))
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

// withTracedUser stands in for TokenAuth by publishing the user setting the
// interceptor consults.
func withTracedUser(recordTrace bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordTrace: recordTrace})
		c.Next()
	}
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

// newTraceUserSwitchRouter mounts the interceptor behind a stand-in auth layer
// that publishes (or withholds) the user setting, and reports whether the
// interceptor installed its capturing writer.
func newTraceUserSwitchRouter(auth gin.HandlerFunc, sawTraceWriter *bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if auth != nil {
		router.Use(auth)
	}
	router.Use(TraceInterceptor())
	router.POST("/v1/messages", func(c *gin.Context) {
		// Installing the wrapper is what makes the middleware start buffering the
		// response, so its presence is the observable signal that trace is active.
		_, wrapped := c.Writer.(*traceResponseWriter)
		*sawTraceWriter = wrapped
		common.SetContextKey(c, constant.ContextKeyTokenId, 42)
		c.String(http.StatusOK, `{"id":"msg_1"}`)
	})
	return router
}

func doTraceUserSwitchRequest(t *testing.T, router *gin.Engine) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/messages", bytes.NewBufferString(`{"model":"claude-3"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// A user who turned tracing off must cost nothing: the interceptor previously
// hit model.GetUserSetting on every request to find that out, adding a
// cache/DB lookup to the hot path just to decide to do nothing.
func TestTraceInterceptor_UserDisabledSkipsCaptureEntirely(t *testing.T) {
	prevTrace := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(prevTrace) })

	var sawTraceWriter bool
	router := newTraceUserSwitchRouter(withTracedUser(false), &sawTraceWriter)

	w := doTraceUserSwitchRequest(t, router)

	assert.Equal(t, http.StatusOK, w.Code, "请求应正常放行")
	assert.False(t, sawTraceWriter, "用户关闭时不应安装捕获 writer")
}

// The switch being on is what the whole feature hangs off; if the context value
// is read with the wrong type or key the interceptor would silently never arm.
func TestTraceInterceptor_UserEnabledInstallsCapture(t *testing.T) {
	prevTrace := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(prevTrace) })

	var sawTraceWriter bool
	router := newTraceUserSwitchRouter(withTracedUser(true), &sawTraceWriter)

	w := doTraceUserSwitchRequest(t, router)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, sawTraceWriter, "用户开启时应安装捕获 writer")
}

// TokenAuth aborts when it cannot load the user, so a missing setting means the
// request never went through authorization. Re-querying Redis/DB here would
// reintroduce the very lookup this change removes, on an unauthenticated path.
func TestTraceInterceptor_MissingUserSettingSkipsWithoutLookup(t *testing.T) {
	prevTrace := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(prevTrace) })

	var sawTraceWriter bool
	router := newTraceUserSwitchRouter(nil, &sawTraceWriter)

	w := doTraceUserSwitchRequest(t, router)

	assert.Equal(t, http.StatusOK, w.Code, "缺失时应放行请求")
	assert.False(t, sawTraceWriter, "缺失时应跳过 trace，不补查 Redis/DB")
}

// A value stored under the key with an unexpected type must be treated as
// absent rather than panicking the request through a failed assertion.
func TestTraceInterceptor_UnexpectedUserSettingTypeIsTreatedAsMissing(t *testing.T) {
	prevTrace := common.TraceEnabled()
	common.SetTraceEnabled(true)
	t.Cleanup(func() { common.SetTraceEnabled(prevTrace) })

	var sawTraceWriter bool
	poison := func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUserSetting, "not-a-user-setting")
		c.Next()
	}
	router := newTraceUserSwitchRouter(poison, &sawTraceWriter)

	require.NotPanics(t, func() {
		w := doTraceUserSwitchRequest(t, router)
		assert.Equal(t, http.StatusOK, w.Code)
	})
	assert.False(t, sawTraceWriter, "类型不符应视为缺失并跳过")
}
