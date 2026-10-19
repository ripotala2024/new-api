package cctest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKey = "cct-test-key"

// newTestClient 起一个桩服务器并返回指向它的 client。
func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(srv.URL, testKey, srv.Client())
}

func TestStartCheck_SendsProviderExplicitly(t *testing.T) {
	// 守 spec §3.6 的实测结论：provider 必须显式出现在请求里。
	// 不传时 cctest 默认按 claude 处理且不看模型名，GPT 检测会静默走错流程。
	var body map[string]any
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &body))
		_, _ = w.Write([]byte(`{"taskId":"t-1"}`))
	})

	taskID, err := c.StartCheck(context.Background(), CheckRequest{
		URL:             "https://api.example.com",
		APIKey:          "sk-x",
		Model:           "gpt-6.1-sol",
		Provider:        "codex",
		AttributionOnly: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "t-1", taskID)
	assert.Equal(t, "codex", body["provider"])
	assert.Equal(t, "gpt-6.1-sol", body["model"])
	assert.Equal(t, true, body["attributionOnly"])
}

func TestStartCheck_SendsAuthorizationHeader(t *testing.T) {
	var gotAuth string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"taskId":"t-1"}`))
	})
	_, err := c.StartCheck(context.Background(), validRequest())
	require.NoError(t, err)
	assert.Equal(t, "Bearer "+testKey, gotAuth)
}

func TestStartCheck_OmitsUnsetOptionalFields(t *testing.T) {
	// 可选字段用 omitempty：未设置时不出现在 JSON 里。
	// 若发送 attributionOnly:false，cctest 可能按"显式要求完整检测"理解，
	// 与"未指定"语义不同。
	var body map[string]json.RawMessage
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(raw, &body))
		_, _ = w.Write([]byte(`{"taskId":"t-1"}`))
	})

	_, err := c.StartCheck(context.Background(), CheckRequest{
		URL:      "https://api.example.com",
		APIKey:   "sk-x",
		Model:    "claude-opus-5-5",
		Provider: "claude",
	})
	require.NoError(t, err)

	for _, k := range []string{"attributionOnly", "checkTokenUsage", "concurrency"} {
		_, exists := body[k]
		assert.False(t, exists, "未设置的可选字段 %s 不应出现在请求中", k)
	}
}

func TestStartCheck_APIErrors(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		respBody string
		wantMsg  string
	}{
		{"错误 key", http.StatusUnauthorized, `{"error":"Invalid API key"}`, "Invalid API key"},
		{"缺必填字段", http.StatusBadRequest, `{"error":"Missing required fields: url, apiKey, model"}`, "Missing required fields"},
		{"provider 非法", http.StatusBadRequest, `{"error":"provider must be \"claude\" or \"codex\""}`, "provider must be"},
		{"服务端错误", http.StatusInternalServerError, `{"error":"internal"}`, "internal"},
		{"非 JSON 响应体", http.StatusBadGateway, `<html>502</html>`, "502"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.respBody))
			})
			_, err := c.StartCheck(context.Background(), validRequest())
			require.Error(t, err)

			var apiErr *APIError
			require.ErrorAs(t, err, &apiErr, "应当返回 *APIError 以便上层区分平台失败")
			assert.Equal(t, tc.status, apiErr.StatusCode)
			assert.Contains(t, apiErr.Error(), tc.wantMsg)
		})
	}
}

func TestStartCheck_RejectsEmptyTaskID(t *testing.T) {
	// 200 但没有 taskId 等于没受理。若放过，上层会拿空 id 去轮询，
	// 永远拿不到结果且 credit 已可能被扣。
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	_, err := c.StartCheck(context.Background(), validRequest())
	require.Error(t, err)
}

func TestGetResult_ParsesShallowAttrMatch(t *testing.T) {
	c := newTestClient(t, serveJSON(shallowAttrMatchJSON))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err)

	assert.Equal(t, "done", got.Status)
	assert.Equal(t, "attribution", got.Mode)
	assert.Equal(t, "codex", got.Provider)
	assert.Equal(t, "attr_match", got.VerdictKey)
	assert.Equal(t, 100, got.Total)
	assert.Equal(t, 10, got.Scores["model_attribution"])
	assert.Len(t, got.Scores, 1, "浅测只有归因一维")
	assert.Equal(t, "gpt-6.1-sol", got.ResponseModel)
	assert.Equal(t, "gpt-6.1-sol", got.ExpectedModel)

	require.NotNil(t, got.Attribution)
	assert.Equal(t, "gpt-6.1-sol", got.Attribution.Prediction)
	assert.Equal(t, 77, got.Attribution.Probability)
	assert.Equal(t, "gpt", got.Attribution.Family)
	assert.Equal(t, 100, got.Attribution.FamilyProbability)
	assert.False(t, got.Attribution.SwapSuspected)
	assert.True(t, got.Attribution.ClaimedInBank)
	assert.Equal(t, 3, got.Attribution.UsedOutputs)
	require.Len(t, got.Attribution.Top, 3)
	assert.Equal(t, "gpt-6.1-sol", got.Attribution.Top[0].Model)
	assert.Equal(t, 77, got.Attribution.Top[0].Probability)
	assert.Contains(t, got.Attribution.Reason, "与声称一致")

	assert.Nil(t, got.TokenAudit, "浅测拿不到 tokenAudit，这是 cctest 的硬约束")
	assert.False(t, got.IsDeep())
	assert.True(t, got.IsTerminal())
}

func TestGetResult_ParsesAttrUncertain(t *testing.T) {
	c := newTestClient(t, serveJSON(shallowAttrUncertainJSON))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err)

	assert.Equal(t, "attr_uncertain", got.VerdictKey)
	assert.Equal(t, 50, got.Total)
	assert.Equal(t, 5, got.Scores["model_attribution"])
	assert.Empty(t, got.ResponseModel, "源 JSON 里 responseModel 是 null")
	require.NotNil(t, got.Attribution)
	assert.Equal(t, "claude-sonnet-4-6", got.Attribution.Prediction)
	assert.Equal(t, 61, got.Attribution.Probability)
	assert.False(t, got.Attribution.SwapSuspected,
		"置信不足不等于判定被换")
}

func TestGetResult_ParsesDeepElevenDimensions(t *testing.T) {
	c := newTestClient(t, serveJSON(deepFullJSON))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err)

	wantDims := []string{
		"tag_check", "stream_structure", "non_stream", "websearch",
		"signature_proto", "output_config", "server_tool", "knowledge",
		"model_attribution", "doc_recognition", "image_recognition",
	}
	require.Len(t, got.Scores, 11)
	for _, d := range wantDims {
		_, ok := got.Scores[d]
		assert.True(t, ok, "深测应含维度 %s", d)
	}
	assert.Equal(t, 4, got.Scores["signature_proto"])
	assert.Equal(t, "official_flawed", got.VerdictKey)
	assert.Equal(t, 82, got.Total)
	assert.Equal(t, "anthropic", got.StreamChannel)
	assert.Empty(t, got.NonStreamChannel, "源 JSON 里是 null")
	assert.Equal(t, 3400, got.LatencyMs)
	require.NotNil(t, got.TokenAudit)

	// 实测契约：深测响应不含 mode / provider，二者恒为空串。
	// IsDeep() 正是靠这个差异判定，故一并锁住。
	assert.Empty(t, got.Mode, "深测响应不返回 mode 字段")
	assert.Empty(t, got.Provider, "深测响应不返回 provider 字段")
	assert.True(t, got.IsDeep())
	assert.Equal(t, "full", got.DisplayMode(), "空 mode 归一为 full，避免历史表空白格")
}

func TestGetResult_TargetErrorStatus(t *testing.T) {
	// cctest 跑完了并如实转述目标站的 503。这是 target_error 的判定依据
	// （Task 6 据此分类），不是平台失效。
	c := newTestClient(t, serveJSON(targetErrorJSON))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err, "HTTP 200 + status=error 不是传输层错误")

	assert.Equal(t, "error", got.Status)
	assert.Contains(t, got.Error, "HTTP 503")
	assert.Contains(t, got.Error, "model_not_found")
	assert.True(t, got.IsTerminal())
	assert.Empty(t, got.VerdictKey, "失败的任务没有判定")
}

func TestGetResult_RunningIsNotTerminal(t *testing.T) {
	c := newTestClient(t, serveJSON(runningJSON))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err)
	assert.Equal(t, "running", got.Status)
	assert.False(t, got.IsTerminal())
	assert.InDelta(t, 0.3, got.Progress, 0.001)
}

func TestGetResult_UnknownVerdictKeyDoesNotFail(t *testing.T) {
	// Review Focus #2：spec §12 已知浅测可能存在未观测到的第三种 verdictKey
	// （表示"确认被换"）。遇到未知值必须原样保留并继续，不能报错丢记录。
	body := `{"status":"done","mode":"attribution","verdictKey":"attr_swapped_future","total":0}`
	c := newTestClient(t, serveJSON(body))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err)
	assert.Equal(t, "attr_swapped_future", got.VerdictKey)
	assert.True(t, got.IsTerminal())
}

func TestGetResult_TaskNotFound(t *testing.T) {
	// Task 7 的重启恢复靠 404 区分"taskId 已失效"，需要能拿到状态码。
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Task not found"}`))
	})
	_, err := c.GetResult(context.Background(), "gone")
	require.Error(t, err)

	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	assert.True(t, apiErr.IsNotFound())
}

func TestGetResult_PreservesRawPayload(t *testing.T) {
	// 管理员要看原始 JSON；且 spec §12 说明字段集可能变，
	// cctest 加维度不该要我们改代码才能留证。
	c := newTestClient(t, serveJSON(shallowAttrMatchJSON))
	got, err := c.GetResult(context.Background(), "t-1")
	require.NoError(t, err)
	require.NotEmpty(t, got.Raw)

	var reparsed map[string]any
	require.NoError(t, json.Unmarshal(got.Raw, &reparsed))
	assert.Equal(t, "attr_match", reparsed["verdictKey"])
	assert.Contains(t, reparsed, "stepStatus", "原文里的字段都要留着")
}

func TestGetResult_UsesTaskIDInPath(t *testing.T) {
	var gotPath string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(runningJSON))
	})
	_, err := c.GetResult(context.Background(), "abc-123")
	require.NoError(t, err)
	assert.Equal(t, "/api/v1/check/abc-123", gotPath)
}

func TestStartCheck_UsesCheckPath(t *testing.T) {
	var gotPath, gotMethod string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		_, _ = w.Write([]byte(`{"taskId":"t-1"}`))
	})
	_, err := c.StartCheck(context.Background(), validRequest())
	require.NoError(t, err)
	assert.Equal(t, "/api/v1/check", gotPath)
	assert.Equal(t, http.MethodPost, gotMethod)
}

func TestGetResult_RespectsContextCancellation(t *testing.T) {
	c := newTestClient(t, serveJSON(runningJSON))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.GetResult(ctx, "t-1")
	require.Error(t, err)
}

func validRequest() CheckRequest {
	return CheckRequest{
		URL:      "https://api.example.com",
		APIKey:   "sk-x",
		Model:    "claude-opus-5-5",
		Provider: "claude",
	}
}

func serveJSON(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}
