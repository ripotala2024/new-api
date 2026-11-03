package xai

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestContext 构造一个带 task_request 的 gin context，模拟 ValidateRequestAndSetAction 之后的状态。
func newTestContext(t *testing.T, req relaycommon.TaskSubmitReq) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", bytes.NewReader(nil))
	c.Set("task_request", req)
	return c
}

func newTestAdaptor(model string) (*TaskAdaptor, *relaycommon.RelayInfo) {
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType:       constant.ChannelTypeXai,
		ChannelBaseUrl:    "https://api.x.ai",
		ApiKey:            "test-key",
		UpstreamModelName: model,
	}}
	a := &TaskAdaptor{}
	a.Init(info)
	return a, info
}

// buildBodyMap 跑 BuildRequestBody 并把上游 body 解回 map，便于断言「某个 key 不存在」。
func buildBodyMap(t *testing.T, a *TaskAdaptor, c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	t.Helper()
	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	raw, err := io.ReadAll(reader)
	require.NoError(t, err)

	var body map[string]any
	require.NoError(t, common.Unmarshal(raw, &body))
	return body
}

func TestBuildRequestURLUsesGenerationsEndpoint(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")

	url, err := a.BuildRequestURL(info)

	require.NoError(t, err)
	assert.Equal(t, "https://api.x.ai/v1/videos/generations", url)
}

func TestBuildRequestHeaderSetsBearerAndJSON(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	req := httptest.NewRequest(http.MethodPost, "https://api.x.ai/v1/videos/generations", nil)

	require.NoError(t, a.BuildRequestHeader(nil, req, info))

	assert.Equal(t, "Bearer test-key", req.Header.Get("Authorization"))
	assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
}

func TestBuildRequestBodyTextToVideo(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt: "a cat",
		Model:  "grok-imagine-video",
		Metadata: map[string]any{
			"duration":     float64(5),
			"resolution":   "720p",
			"aspect_ratio": "16:9",
		},
	})

	body := buildBodyMap(t, a, c, info)

	assert.Equal(t, "grok-imagine-video", body["model"])
	assert.Equal(t, "a cat", body["prompt"])
	assert.Equal(t, float64(5), body["duration"])
	assert.Equal(t, "720p", body["resolution"])
	assert.Equal(t, "16:9", body["aspect_ratio"])

	// 官方对这三个字段主动抛警告（do not support seed / custom FPS / multiple videos），
	// DTO 中根本不声明它们。上游 PR #4217 含 Seed 字段，是必须修掉的缺陷。
	for _, forbidden := range []string{"seed", "fps", "n"} {
		assert.NotContains(t, body, forbidden, "must not send unsupported field %q", forbidden)
	}
	assert.NotContains(t, body, "image", "pure text-to-video must not carry an image")
}

func TestBuildRequestBodyImageToVideo(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt: "make it move",
		Images: []string{"https://example.com/first-frame.png"},
	})

	body := buildBodyMap(t, a, c, info)

	image, ok := body["image"].(map[string]any)
	require.True(t, ok, "image must be an object, got %T", body["image"])
	assert.Equal(t, "https://example.com/first-frame.png", image["url"])
}

// 缺陷 1 的端到端护栏：PR #4217 的 EstimateBilling 在图片输入时必 panic。
func TestEstimateBillingDoesNotPanicWithImageInput(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt:         "make it move",
		InputReference: "data:image/jpeg;base64,AAAA",
		Images:         []string{"data:image/jpeg;base64,AAAA"},
	})

	require.NotPanics(t, func() { a.EstimateBilling(c, info) })
}

func TestEstimateBillingDoesNotPanicWithoutTaskRequest(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)

	var ratios map[string]float64
	require.NotPanics(t, func() { ratios = a.EstimateBilling(c, info) })
	assert.Nil(t, ratios)
}

// storage_options 会在网关自己的 xAI 账号里产生存储计费，不得透传客户端传入的值。
func TestBuildRequestBodyRejectsClientStorageOptions(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt: "a cat",
		Metadata: map[string]any{
			"storage_options": map[string]any{"persist": true},
		},
	})

	body := buildBodyMap(t, a, c, info)

	assert.NotContains(t, body, "storage_options")
}

func TestBuildRequestBodyDowngrades1080pForBaseModel(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt:   "a cat",
		Metadata: map[string]any{"resolution": "1080p"},
	})

	body := buildBodyMap(t, a, c, info)

	assert.Equal(t, "720p", body["resolution"], "基础版不支持 1080p，须降级发往上游")
}

func TestBuildRequestBodyKeeps1080pFor15Model(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video-1.5")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt:   "a cat",
		Metadata: map[string]any{"resolution": "1080p"},
	})

	body := buildBodyMap(t, a, c, info)

	assert.Equal(t, "1080p", body["resolution"])
}

func TestEstimateBillingReturnsSecondsAndResolution(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video-1.5")
	c := newTestContext(t, relaycommon.TaskSubmitReq{
		Prompt:   "a cat",
		Metadata: map[string]any{"duration": float64(6), "resolution": "720p"},
	})

	ratios := a.EstimateBilling(c, info)

	require.NotNil(t, ratios)
	assert.InDelta(t, 6.0, ratios["seconds"], 1e-6)
	assert.InDelta(t, 1.75, ratios["resolution"], 1e-6)
}

func TestEstimateBillingDefaultsWhenUnspecified(t *testing.T) {
	a, info := newTestAdaptor("grok-imagine-video")
	c := newTestContext(t, relaycommon.TaskSubmitReq{Prompt: "a cat"})

	ratios := a.EstimateBilling(c, info)

	require.NotNil(t, ratios)
	// 服务端默认 6 秒为 [低] 可信度的第三方说法，待真实请求实测校正。
	assert.InDelta(t, 6.0, ratios["seconds"], 1e-6)
	assert.InDelta(t, 1.0, ratios["resolution"], 1e-6)
}

// xAI 的错误响应有三种 union 形式（来自 @ai-sdk/xai 的 src/xai-error.ts），
// 且 code 可能是 string 或 number。
func TestExtractErrorMessage(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"对象形式带 message",
			`{"error":{"message":"prompt too long","type":"invalid_request","code":"invalid_argument"}}`,
			"prompt too long"},
		// 若把 code 声明为 string，common.Unmarshal 对 429 会整体报错，
		// 连 message 都提取不到 —— 这是必须用 map[string]any 解析的原因。
		{"对象形式 code 为数字",
			`{"error":{"message":"rate limited","code":429}}`,
			"rate limited"},
		{"顶层 code + error 字符串",
			`{"code":"invalid_argument","error":"duration must be 1-15"}`,
			"duration must be 1-15"},
		{"error 为裸字符串",
			`{"error":"speed must be between 0.7 and 1.5"}`,
			"speed must be between 0.7 and 1.5"},
		{"无错误字段",
			`{"status":"done"}`,
			""},
		{"body 不是 JSON",
			`<html>502 Bad Gateway</html>`,
			""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, extractErrorMessage([]byte(tc.body)))
		})
	}
}

func TestParseTaskResultFailureUsesExtractedMessage(t *testing.T) {
	a := &TaskAdaptor{}

	// 裸字符串形式，与状态映射表里的对象形式互补：确认 failed 分支走的是 union 兼容路径。
	got, err := a.ParseTaskResult([]byte(`{"status":"failed","error":"duration must be 1-15"}`))

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, model.TaskStatusFailure, got.Status)
	assert.Equal(t, "duration must be 1-15", got.Reason)
}

func TestParseTaskResultFailureWithObjectError(t *testing.T) {
	a := &TaskAdaptor{}

	got, err := a.ParseTaskResult([]byte(
		`{"status":"failed","error":{"code":"invalid_argument","message":"prompt too long"}}`))

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, model.TaskStatusFailure, got.Status)
	assert.Equal(t, "prompt too long", got.Reason)
}

func TestParseTaskResultStatusMapping(t *testing.T) {
	cases := []struct {
		name         string
		body         string
		wantStatus   string
		wantURL      string
		reasonSubstr string // 空串表示不检查
	}{
		{"pending 继续轮询",
			`{"status":"pending","progress":30}`,
			model.TaskStatusQueued, "", ""},
		{"done 且有 url",
			`{"status":"done","progress":100,"video":{"url":"https://x/v.mp4","duration":8,"respect_moderation":true}}`,
			model.TaskStatusSuccess, "https://x/v.mp4", ""},
		// 审核拦截：xAI 仍收费，记为已收费终态而非失败态 —— 返回 FAILURE 会触发
		// 无条件全额退款且 AdjustBillingOnComplete 根本不会被调用（见 ParseTaskResult 注释）。
		{"done 但审核拦截",
			`{"status":"done","video":{"respect_moderation":false}}`,
			model.TaskStatusSuccess, "", "moderation"},
		// error.message 的提取由错误体 union 兼容负责，见 TestExtractErrorMessage
		// 与 TestParseTaskResultFailureUsesExtractedMessage。
		{"failed 不留空状态",
			`{"status":"failed"}`,
			model.TaskStatusFailure, "", ""},
		{"expired 当失败",
			`{"status":"expired"}`,
			model.TaskStatusFailure, "", ""},
		// status 可能完全缺失（Vercel 官方 SDK 有同样兜底，上游 PR #5927
		// 记录 sora 逻辑曾因此误判 FAILURE）。
		{"status 缺失但有 url 视为完成",
			`{"video":{"url":"https://x/v.mp4","duration":6,"respect_moderation":true}}`,
			model.TaskStatusSuccess, "https://x/v.mp4", ""},
		{"status 缺失且无 url 不得留空状态",
			`{"progress":10}`,
			model.TaskStatusInProgress, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &TaskAdaptor{}
			got, err := a.ParseTaskResult([]byte(tc.body))

			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantURL, got.Url)
			if tc.reasonSubstr != "" {
				assert.Contains(t, strings.ToLower(got.Reason), tc.reasonSubstr)
			}
			// 空状态会让轮询走 FailTaskInfo 路径 → 全额退款，所以这不只是洁癖。
			assert.NotEmpty(t, got.Status, "状态不得为空，否则任务永不终结")
		})
	}
}
