package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// sensitiveKeys 是绝不能出现在未登录响应里的字段。
// 新增字段若属敏感类，必须同时加进这个清单——它是 Review Focus #1 的闸门。
//
// scores 不在此列：维度得分是"分数怎么来的"的唯一解释，属于公开面的
// 信任背书。真正要藏的是上游物证（response_model / *_channel 能看出
// 掺假细节）、错因原文（可能带凭据）与计费信息。
var sensitiveKeys = []string{
	"token_audit", "error_message",
	"response_model", "stream_channel", "non_stream_channel",
}

func fullRun() store.Run {
	score := 82
	latency := 3400
	swap := false
	return store.Run{
		ID:               7,
		TierID:           "tier1",
		Model:            "claude-opus-5-5",
		Depth:            store.DepthDeep,
		Mode:             "full",
		Provider:         "claude",
		CCTestTaskID:     "task-xyz",
		Status:           store.StatusDone,
		VerdictKey:       "official_flawed",
		TotalScore:       &score,
		ResponseModel:    "claude-opus-5-5",
		StreamChannel:    "anthropic",
		NonStreamChannel: "",
		LatencyMs:        &latency,
		SwapSuspected:    &swap,
		ScoresJSON:       json.RawMessage(`{"signature_proto":4,"tag_check":10}`),
		TokenAuditJSON:   json.RawMessage(`{"overallRatio":1.84,"totalCost":0.85}`),
		AttributionJSON:  json.RawMessage(`{"prediction":"claude-sonnet-4-6","probability":61,"swapSuspected":false}`),
		RawJSON:          json.RawMessage(`{"verdictKey":"official_flawed"}`),
		StartedAt:        1000,
		FinishedAt:       1100,
	}
}

// marshalKeys 把脱敏结果序列化后取顶层键集合。
// 用键存在性而非零值比较：指针字段置 nil 后 omitempty 会让键整个消失，
// 这比"值为空"更强——前端拿不到键就不可能误渲染。
func marshalKeys(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

func TestSanitizeRun_NonAdminOmitsSensitiveKeys(t *testing.T) {
	keys := marshalKeys(t, SanitizeRun(fullRun(), false))

	for _, k := range sensitiveKeys {
		_, exists := keys[k]
		assert.False(t, exists, "敏感字段 %s 不应出现在未登录响应中", k)
	}

	// 必须保留的：判定、归因与维度得分是"我们交付的是不是真模型"的直接证据，
	// 该对外。缺了 scores，公开页就只剩一个无从解释的数字。
	for _, k := range []string{
		"tier_id", "model", "depth", "mode", "verdict_key",
		"total_score", "latency_ms", "started_at", "attribution", "scores",
	} {
		_, exists := keys[k]
		assert.True(t, exists, "字段 %s 应当对普通用户可见", k)
	}
}

func TestSanitizeRun_AdminKeepsEverything(t *testing.T) {
	r := fullRun()
	r.Status = store.StatusFailed
	r.FailureKind = store.FailureTarget
	r.ErrorMessage = "upstream 503"
	r.NonStreamChannel = "openai" // 填上值，否则空串字段的键本就不该出现
	keys := marshalKeys(t, SanitizeRun(r, true))

	for _, k := range sensitiveKeys {
		_, exists := keys[k]
		assert.True(t, exists, "管理员应当能看到 %s", k)
	}
}

func TestSanitizeRun_CollapsesFailureKind(t *testing.T) {
	cases := []struct {
		name       string
		kind       string
		wantPublic string
	}{
		{"平台失败归并为未测到", store.FailurePlatform, FailureClassNoData},
		{"超时归并为未测到", store.FailureTimeout, FailureClassNoData},
		{"目标站错误是真异常", store.FailureTarget, FailureClassAbnormal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := fullRun()
			r.Status = store.StatusFailed
			r.FailureKind = tc.kind
			r.ErrorMessage = "HTTP 503: model_not_found under group 3-OpenAI专用"

			pub := SanitizeRun(r, false)
			assert.Equal(t, tc.wantPublic, pub.FailureClass,
				"未登录只看到两类：未测到 / 异常")
			assert.Nil(t, pub.ErrorMessage, "具体错因不对外")

			adm := SanitizeRun(r, true)
			assert.Equal(t, tc.kind, adm.FailureKind, "管理员看到原始分类")
			require.NotNil(t, adm.ErrorMessage)
			assert.Contains(t, *adm.ErrorMessage, "model_not_found")
		})
	}
}

func TestSanitizeRun_SuccessHasNoFailureClass(t *testing.T) {
	pub := SanitizeRun(fullRun(), false)
	assert.Empty(t, pub.FailureClass, "成功的记录不该带失败分类")
}

func TestSanitizeRun_NeverLeaksCredentials(t *testing.T) {
	// 把凭据塞进 raw_json 与 error_message，断言两种角色的序列化结果
	// 都不含 sk- / cct- 前缀。raw 只经专用端点下发，不随 RunView 走。
	r := fullRun()
	r.RawJSON = json.RawMessage(`{"apiKey":"sk-leaked-secret","key":"cct-leaked-key"}`)
	r.ErrorMessage = "failed with sk-leaked-secret and cct-leaked-key"
	r.Status = store.StatusFailed
	r.FailureKind = store.FailureTarget

	for _, isAdmin := range []bool{false, true} {
		raw, err := json.Marshal(SanitizeRun(r, isAdmin))
		require.NoError(t, err)
		text := string(raw)
		assert.NotContains(t, text, "sk-leaked-secret",
			"isAdmin=%v 时不得泄漏 sk", isAdmin)
		assert.NotContains(t, text, "cct-leaked-key",
			"isAdmin=%v 时不得泄漏 cct- key", isAdmin)
	}
}

func TestSanitizeRun_RedactsCredentialsInAdminErrorMessage(t *testing.T) {
	// 管理员需要看错因，但错因里可能带 sk（cctest 转述目标站报文时会带）。
	// 脱敏掉凭据而保留其余信息。
	r := fullRun()
	r.Status = store.StatusFailed
	r.FailureKind = store.FailureTarget
	r.ErrorMessage = "HTTP 401 for key sk-abcdefghijklmnopqrst: unauthorized"

	adm := SanitizeRun(r, true)
	require.NotNil(t, adm.ErrorMessage)
	assert.NotContains(t, *adm.ErrorMessage, "sk-abcdefghijklmnopqrst")
	assert.Contains(t, *adm.ErrorMessage, "unauthorized", "非凭据内容要留着")
}

func TestSanitizeRun_PreservesAttributionForBothRoles(t *testing.T) {
	// 归因结论是普通用户"看懂得分怎么来的"的核心，两种角色都给。
	for _, isAdmin := range []bool{false, true} {
		v := SanitizeRun(fullRun(), isAdmin)
		require.NotNil(t, v.Attribution, "isAdmin=%v", isAdmin)
		var attr map[string]any
		require.NoError(t, json.Unmarshal(v.Attribution, &attr))
		assert.Equal(t, "claude-sonnet-4-6", attr["prediction"])
	}
}

func TestSanitizeRun_PreservesScoresForBothRoles(t *testing.T) {
	// 维度得分对两种角色都开放。公开页只给一个总分却不给扣分明细，
	// 等于要求用户无条件信任这个数字；维度名与得分不含凭据，可公开。
	for _, isAdmin := range []bool{false, true} {
		v := SanitizeRun(fullRun(), isAdmin)
		require.NotNil(t, v.Scores, "isAdmin=%v", isAdmin)
		var scores map[string]int
		require.NoError(t, json.Unmarshal(v.Scores, &scores))
		assert.Equal(t, 4, scores["signature_proto"], "扣分维度要能被看见")
	}
}

func TestSanitizeRun_ShallowRunHasNoScoresEvenForAdmin(t *testing.T) {
	// 浅测本来就没有 11 维与 tokenAudit，不该凭空造出空对象。
	r := fullRun()
	r.Depth = store.DepthShallow
	r.Mode = "attribution"
	r.ScoresJSON = json.RawMessage(`{"model_attribution":10}`)
	r.TokenAuditJSON = nil

	adm := SanitizeRun(r, true)
	keys := marshalKeys(t, adm)
	_, exists := keys["token_audit"]
	assert.False(t, exists, "浅测没有 tokenAudit，键不该出现")
	assert.NotNil(t, adm.Scores, "浅测的归因维度仍在 scores 里")
}

func TestSanitizeRuns_AppliesToEachElement(t *testing.T) {
	runs := []store.Run{fullRun(), fullRun()}
	views := SanitizeRuns(runs, false)
	require.Len(t, views, 2)
	for _, v := range views {
		assert.Nil(t, v.TokenAudit, "计费信息不对外")
		assert.Nil(t, v.ResponseModel, "上游物证不对外")
		assert.NotNil(t, v.Scores, "维度得分对两种角色都开放")
	}
}

func TestRedactCredentials(t *testing.T) {
	cases := []struct {
		in       string
		contains string
		omits    string
	}{
		{"key sk-abcdefghijklmnopqrstuvwx failed", "failed", "sk-abcdefghijklmnopqrstuvwx"},
		{"auth cct-0123456789abcdef0123456789abcdef denied", "denied", "cct-0123456789abcdef"},
		{"plain error without secrets", "plain error", ""},
	}
	for _, tc := range cases {
		got := redactCredentials(tc.in)
		assert.Contains(t, got, tc.contains)
		if tc.omits != "" {
			assert.NotContains(t, got, tc.omits)
			assert.True(t, strings.Contains(got, "[已脱敏]"), "应当留下脱敏标记")
		}
	}
}
