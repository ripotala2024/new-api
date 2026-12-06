package qiniuvideo

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

func TestBuildRequestURL(t *testing.T) {
	a := &TaskAdaptor{baseURL: "https://api.qnaigc.com"}
	url, err := a.BuildRequestURL(newInfo("https://api.qnaigc.com", "veo3.1"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "https://api.qnaigc.com/queue/fal-ai/veo3.1" {
		t.Fatalf("got %s", url)
	}

	if _, err := a.BuildRequestURL(newInfo("https://api.qnaigc.com", "")); err == nil {
		t.Fatal("空模型名应报错")
	}
}

// newInfo 构造带 ChannelMeta 的 RelayInfo。ChannelMeta 是指针嵌入，
// 相关字段无法在 RelayInfo 字面量里直接赋值。
func newInfo(baseURL, modelName string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    baseURL,
			UpstreamModelName: modelName,
			ApiKey:            "test-key",
		},
	}
}

// baseURL 带尾斜杠时不能拼出双斜杠，否则上游 404。
func TestBuildRequestURLTrimsSlash(t *testing.T) {
	a := &TaskAdaptor{}
	a.Init(newInfo("https://api.qnaigc.com/", "veo3.1"))
	url, err := a.BuildRequestURL(newInfo("https://api.qnaigc.com/", "veo3.1"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "https://api.qnaigc.com/queue/fal-ai/veo3.1" {
		t.Fatalf("got %s", url)
	}
}

// generate_audio 必须始终出现在请求体里。缺省时上游默认生成音轨并按有声档
// 计费，而 resolveTier 对 nil 同样按有声预扣 —— 两处同源才不会净亏。
func TestBuildRequestPayloadAlwaysSendsAudioFlag(t *testing.T) {
	req := relaycommon.TaskSubmitReq{Prompt: "a cat", Duration: 1, Size: "1280x720"}
	payload := buildRequestPayload(&req)
	if payload.GenerateAudio == nil {
		t.Fatal("generate_audio 不应为 nil")
	}
	if *payload.GenerateAudio != true {
		t.Fatal("未表态时应跟随上游默认 true")
	}
	// 上游只接受 4s/6s/8s，1 秒必须向上吸附到 4s 而不是原样下发（原样会被 400 拒）。
	if payload.Duration != "4s" {
		t.Fatalf("duration = %q, want 4s", payload.Duration)
	}
	if payload.Resolution != "720p" {
		t.Fatalf("resolution = %s, want 720p", payload.Resolution)
	}
}

func TestBuildRequestPayloadSilent(t *testing.T) {
	req := relaycommon.TaskSubmitReq{
		Prompt:   "a cat",
		Duration: 1,
		Metadata: map[string]any{"generate_audio": false, "resolution": "720p"},
	}
	payload := buildRequestPayload(&req)
	if payload.GenerateAudio == nil || *payload.GenerateAudio != false {
		t.Fatal("显式无声未透传")
	}
}

func TestBuildRequestPayloadImageToVideo(t *testing.T) {
	req := relaycommon.TaskSubmitReq{Prompt: "move", Image: "https://example.com/a.png"}
	if got := buildRequestPayload(&req).ImageURL; got != "https://example.com/a.png" {
		t.Fatalf("image_url = %s", got)
	}
	req2 := relaycommon.TaskSubmitReq{Prompt: "move", Images: []string{"https://example.com/b.png"}}
	if got := buildRequestPayload(&req2).ImageURL; got != "https://example.com/b.png" {
		t.Fatalf("images[0] 未被采用: %s", got)
	}
}

func TestParseTaskResultCompleted(t *testing.T) {
	body := []byte(`{"video":{"url":"https://cdn/1.mp4","duration":8,"content_type":"video/mp4"}}`)
	a := &TaskAdaptor{}
	info, err := a.ParseTaskResult(nil, nil, body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Status != model.TaskStatusSuccess {
		t.Fatalf("status = %s", info.Status)
	}
	if info.Url != "https://cdn/1.mp4" {
		t.Fatalf("url = %s", info.Url)
	}
}

func TestParseTaskResultInQueue(t *testing.T) {
	a := &TaskAdaptor{}
	info, err := a.ParseTaskResult(nil, nil, []byte(`{"status":"IN_QUEUE","queue_position":3}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Status != model.TaskStatusQueued {
		t.Fatalf("status = %s", info.Status)
	}
}

func TestParseTaskResultInProgress(t *testing.T) {
	a := &TaskAdaptor{}
	info, _ := a.ParseTaskResult(nil, nil, []byte(`{"status":"IN_PROGRESS","queue_position":0}`))
	if info.Status != model.TaskStatusInProgress {
		t.Fatalf("status = %s", info.Status)
	}
}

func TestParseTaskResultFailed(t *testing.T) {
	a := &TaskAdaptor{}
	info, _ := a.ParseTaskResult(nil, nil, []byte(`{"status":"FAILED","error":{"message":"content policy"}}`))
	if info.Status != model.TaskStatusFailure {
		t.Fatalf("status = %s", info.Status)
	}
	if info.Reason != "content policy" {
		t.Fatalf("reason = %s", info.Reason)
	}
}

// COMPLETED 但没有 url 时必须留在进行中：置 SUCCESS 会以空地址终结任务，
// 置 FAILURE 会触发全额退款而上游已经计费。
func TestParseTaskResultCompletedWithoutURL(t *testing.T) {
	a := &TaskAdaptor{}
	info, _ := a.ParseTaskResult(nil, nil, []byte(`{"status":"COMPLETED"}`))
	if info.Status != model.TaskStatusInProgress {
		t.Fatalf("status = %s, want IN_PROGRESS", info.Status)
	}
}

// 状态字段缺失不能留空：轮询对空状态会按错误路径处理并最终全额退款。
func TestParseTaskResultUnknownStatus(t *testing.T) {
	a := &TaskAdaptor{}
	info, _ := a.ParseTaskResult(nil, nil, []byte(`{"foo":"bar"}`))
	if info.Status != model.TaskStatusInProgress {
		t.Fatalf("status = %s, want IN_PROGRESS", info.Status)
	}
}

func TestFetchTaskRequiresModel(t *testing.T) {
	a := &TaskAdaptor{}
	if _, err := a.FetchTask("https://api.qnaigc.com", "k", &model.Task{TaskID: "qvideo-1"}, ""); err == nil {
		t.Fatal("缺模型名应报错")
	}
	if _, err := a.FetchTask("https://api.qnaigc.com", "k", &model.Task{Properties: model.Properties{UpstreamModelName: "veo3.1"}}, ""); err == nil {
		t.Fatal("缺 task_id 应报错")
	}
}

// 上游只接受 4s/6s/8s 三档。向上吸附而非就近取整：上游会出更长的片并按更长
// 时长收费，向下取整会让预扣低于实际成本。
func TestSnapDurationSeconds(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 8}, // 缺省走 defaultDurationSeconds
		{1, 4}, {4, 4},
		{5, 6}, {6, 6},
		{7, 8}, {8, 8},
		{20, 8}, // 超出封顶
	}
	for _, c := range cases {
		if got := snapDurationSeconds(c.in); got != c.want {
			t.Errorf("snapDurationSeconds(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

// 提交路径把变体折成子路径，查询路径必须剥回基础模型名。
// 实测：POST /queue/fal-ai/veo3.1-fast 返回 404；提交成功后上游给出的
// response_url 指向 veo3.1 而非 veo3.1/fast。
func TestModelVariantPaths(t *testing.T) {
	if got := submitModelPath("veo3.1-fast"); got != "veo3.1/fast" {
		t.Errorf("submitModelPath(veo3.1-fast) = %s, want veo3.1/fast", got)
	}
	if got := submitModelPath("veo3.1"); got != "veo3.1" {
		t.Errorf("submitModelPath(veo3.1) = %s, want veo3.1", got)
	}
	if got := queryModelPath("veo3.1-fast"); got != "veo3.1" {
		t.Errorf("queryModelPath(veo3.1-fast) = %s, want veo3.1", got)
	}
	if got := queryModelPath("veo3.1"); got != "veo3.1" {
		t.Errorf("queryModelPath(veo3.1) = %s, want veo3.1", got)
	}
}

// 计费秒数必须与实际下发给上游的档位一致，否则预扣与成本脱钩。
func TestBillingUsesSnappedDuration(t *testing.T) {
	req := relaycommon.TaskSubmitReq{Prompt: "a cat", Duration: 5, Size: "1280x720"}

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	// EstimateBilling 从 context 缓存键读请求，不重新解析 body。
	c.Set("task_request", req)

	a := &TaskAdaptor{}
	ratios := a.EstimateBilling(c, newInfo("https://api.qnaigc.com", "veo3.1"))
	if ratios == nil {
		t.Fatal("EstimateBilling 返回 nil")
	}
	if ratios["seconds"] != 6 {
		t.Fatalf("billing seconds = %v, want 6 (5s 吸附到 6s)", ratios["seconds"])
	}
	if payload := buildRequestPayload(&req); payload.Duration != "6s" {
		t.Fatalf("payload duration = %q, want 6s", payload.Duration)
	}
}

// 从请求参数到预扣倍率校验六档单价，同时确保标准版价格保持不变。
func TestBillingResolutionPrices(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, model := range []string{"veo3.1-fast", "veo3.1"} {
		basePrice := 0.08
		if model == "veo3.1" {
			basePrice = 0.20
		}
		for _, tc := range []struct {
			resolution    string
			audio         bool
			fastPrice     float64
			standardPrice float64
		}{
			{"720p", false, 0.08, 0.20},
			{"720p", true, 0.10, 0.40},
			{"1080p", false, 0.10, 0.20},
			{"1080p", true, 0.12, 0.40},
			{"4k", false, 0.25, 0.40},
			{"4k", true, 0.30, 0.60},
		} {
			t.Run(fmt.Sprintf("%s/%s/audio=%t", model, tc.resolution, tc.audio), func(t *testing.T) {
				req := relaycommon.TaskSubmitReq{Duration: 4, Metadata: map[string]any{
					"resolution": tc.resolution, "generate_audio": tc.audio,
				}}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Set("task_request", req)
				ratios := (&TaskAdaptor{}).EstimateBilling(c, newInfo("https://api.qnaigc.com", model))
				require.NotNil(t, ratios)
				assert.Equal(t, 4.0, ratios["seconds"])
				want := tc.fastPrice
				if model == "veo3.1" {
					want = tc.standardPrice
				}
				assert.InDelta(t, want*4, basePrice*ratios["seconds"]*ratios["tier"], 1e-9)
			})
		}
	}
}

// 分辨率的别名、尺寸和 metadata 优先级必须在上游请求与计费中保持一致。
func TestBillingResolutionMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		size       string
		metadata   map[string]any
		resolution string
		ratio      float64
	}{
		{"默认720p有声", "", nil, "", 1.25},
		{"尺寸1080p", "1920x1080", nil, "1080p", 1.5},
		{"竖屏1080p", "1080x1920", nil, "1080p", 1.5},
		{"metadata优先", "1920x1080", map[string]any{"resolution": "720p"}, "720p", 1.25},
		{"metadata尺寸", "", map[string]any{"resolution": "1920x1080"}, "1080p", 1.5},
		{"quality别名", "", map[string]any{"quality": " 1080P ", "generate_audio": false}, "1080p", 1.25},
		{"4K别名", "", map[string]any{"resolution": "2160"}, "4k", 3.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := relaycommon.TaskSubmitReq{Size: tc.size, Metadata: tc.metadata}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set("task_request", req)
			ratios := (&TaskAdaptor{}).EstimateBilling(c, newInfo("https://api.qnaigc.com", "veo3.1-fast"))
			require.NotNil(t, ratios)
			assert.Equal(t, tc.ratio, ratios["tier"])
			assert.Equal(t, tc.resolution, buildRequestPayload(&req).Resolution)
		})
	}
}

func TestQiniuSubmitUsesGatewayTaskID(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	info := newInfo("https://api.qnaigc.com", "veo3.1-fast")
	info.PublicTaskID = "task_gateway"
	body := `{"status":"IN_QUEUE","request_id":"qvideo-provider"}`
	response := &http.Response{Body: io.NopCloser(strings.NewReader(body))}

	parsed, err := (&TaskAdaptor{}).ParseResponse(c, response, info)

	require.Nil(t, err)
	require.NotNil(t, parsed)
	assert.Equal(t, "qvideo-provider", parsed.UpstreamTaskID)
	assert.JSONEq(t, body, string(parsed.TaskData))
	assert.Equal(t, gin.H{"request_id": "task_gateway", "task_id": "task_gateway"}, parsed.ClientResponse)
	assert.Empty(t, recorder.Body.String(), "host presents the response after persistence")
}

func TestQiniuPollsStatusThenResult(t *testing.T) {
	for _, test := range []struct {
		name                  string
		statusCode            int
		status, expectedState string
		resultStatus          int
	}{
		{"queued", http.StatusAccepted, "IN_QUEUE", model.TaskStatusQueued, 0},
		{"completed", http.StatusOK, "COMPLETED", model.TaskStatusSuccess, http.StatusOK},
		{"result not yet visible", http.StatusOK, "COMPLETED", model.TaskStatusInProgress, http.StatusNotFound},
		{"result unavailable", http.StatusOK, "COMPLETED", model.TaskStatusInProgress, http.StatusGone},
		{"failed", http.StatusOK, "FAILED", model.TaskStatusFailure, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			const resultPath = "/queue/fal-ai/veo3.1/requests/qvideo-provider"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				assert.Equal(t, http.MethodGet, req.Method)
				assert.Equal(t, "fixture-key", req.Header.Get("Authorization"))
				switch req.URL.Path {
				case resultPath + "/status":
					w.WriteHeader(test.statusCode)
					fmt.Fprintf(w, `{"status":%q}`, test.status)
				case resultPath:
					if !assert.NotZero(t, test.resultStatus, "unexpected request for the result") {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					w.WriteHeader(test.resultStatus)
					if test.resultStatus == http.StatusOK {
						fmt.Fprint(w, `{"video":{"url":"https://media.example/video.mp4","duration":4}}`)
					}
				default:
					t.Errorf("unknown provider route %s", req.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			task := &model.Task{
				TaskID:      "task_gateway",
				PrivateData: model.TaskPrivateData{UpstreamTaskID: "qvideo-provider"},
				Properties:  model.Properties{UpstreamModelName: "veo3.1-fast"},
			}
			adaptor := &TaskAdaptor{}
			resp, err := adaptor.FetchTask(server.URL, "fixture-key", task, "")
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, test.statusCode, resp.StatusCode)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			result, err := adaptor.ParseTaskResult(task, resp, body)
			require.NoError(t, err)
			assert.Equal(t, test.expectedState, result.Status)
			if test.resultStatus == http.StatusOK {
				assert.Equal(t, "https://media.example/video.mp4", result.Url)
			}
		})
	}
}

func TestQiniuRejectsOutOfRangeDurationAndInvalidEnums(t *testing.T) {
	for _, test := range []struct{ body, errCode string }{
		{`{"prompt":"test","duration":3601}`, "invalid_seconds"},
		{`{"prompt":"test","seconds":"3600.25"}`, "invalid_seconds"},
		{`{"prompt":"test","metadata":{"duration":"Infinity"}}`, "invalid_seconds"},
		{`{"prompt":"test","metadata":{"duration":99999999999}}`, "invalid_seconds"},
		{`{"prompt":"test","metadata":{"resolution":"999k"}}`, "invalid_resolution"},
		{`{"prompt":"test","metadata":{"aspect_ratio":"1:1"}}`, "invalid_aspect_ratio"},
	} {
		t.Run(test.body, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(test.body))
			c.Request.Header.Set("Content-Type", "application/json")

			result := (&TaskAdaptor{}).ValidateRequestAndSetAction(c, newInfo("https://api.qnaigc.com", "veo3.1-fast"))

			require.NotNil(t, result)
			assert.Equal(t, test.errCode, result.Code)
			assert.Equal(t, http.StatusBadRequest, result.StatusCode)
		})
	}
}
