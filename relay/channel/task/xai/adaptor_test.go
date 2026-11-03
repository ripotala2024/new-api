package xai

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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
