package errmon

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestErrSignatureGroupsSameErrorDespiteVariableParts 锁定归一化的核心契约：
// 同一种错误的多次发生必须落到同一特征，不受每次调用都变的碎片影响。
//
// 用例文案全部取自真实库数据。这是本次改动的主要风险点：归一化太松会把
// 不同性质的故障合成一条（改动前的病），太紧则同一种错误按 request id
// 散成上百条单日志事件，比不拆更难看。
func TestErrSignatureGroupsSameErrorDespiteVariableParts(t *testing.T) {
	cases := []struct {
		name string
		logs []string
	}{
		{
			// 实测事件 9：16 条同一权限错误，仅末尾 request id 不同。
			// 按 content 原值分组会炸成 16 个单条事件。
			name: "令牌无权访问模型：仅 request id 不同",
			logs: []string{
				"status_code=403, 该令牌无权访问模型 gpt-image-2 (request id: 2026081813264576935804928rF7qWQ)",
				"status_code=403, 该令牌无权访问模型 gpt-image-2 (request id: 20260818132636288027285p3G7p8yV)",
				"status_code=403, 该令牌无权访问模型 gpt-image-2 (request id: 20260817182437888129448smpAT3KA)",
			},
		},
		{
			// 实测事件 5：一条报错里嵌两层 request id。
			name: "invalid request：嵌套多个 request id",
			logs: []string{
				"status_code=400, invalid request (request id: 20260817081259511887358268d9d6oLIJsRWp) (request id: 202608170812568761288188268d9d6Tx6EEK1W)",
				"status_code=400, invalid request (request id: 202608170920204607647648268d9d6Gf2Lk0ZR) (request id: 202608170920114990138648268d9d6O7zZBZc4)",
			},
		},
		{
			// 实测事件 10：cch_session_id 按会话变，同一故障却分了 3 组。
			name: "No available providers：会话 ID 不同",
			logs: []string{
				"status_code=503, No available providers (cch_session_id: sess_msy2w0iu_93bfdbf91645)",
				"status_code=503, No available providers (cch_session_id: sess_mswocifm_a9ca2bd39169)",
				"status_code=503, No available providers (cch_session_id: sess_mswocih8_ae42fc44c704)",
			},
		},
		{
			// 实测事件 9：金额随用户余额变化，不该因此分组。
			name: "余额不足：金额不同",
			logs: []string{
				"status_code=403, chat pre-consumed quota failed, user quota: ＄0.12, need quota: ＄1.50",
				"status_code=403, chat pre-consumed quota failed, user quota: ＄8.43, need quota: ＄2.10",
			},
		},
		{
			// 实测事件 5：Bedrock 的 RequestID 是裸 UUID，不带括号。
			name: "Bedrock 同一 ValidationException：RequestID 不同",
			logs: []string{
				"status_code=400, InvokeModelWithResponseStream: operation error Bedrock Runtime: InvokeModelWithResponseStream, https response error StatusCode: 400, RequestID: 9e8696e7-e686-4d83-a5df-2b0845bab257, ValidationException: context_management: Extra inputs are not permitted (request id: 202608170349340127535228268d9d6Uix0EBoq)",
				"status_code=400, InvokeModelWithResponseStream: operation error Bedrock Runtime: InvokeModelWithResponseStream, https response error StatusCode: 400, RequestID: fa6db6a9-1111-2222-3333-444455556666, ValidationException: context_management: Extra inputs are not permitted (request id: 20260818110000000000000000000000zzz)",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := errSignature(tc.logs[0])
			require.NotEmpty(t, first)
			for _, l := range tc.logs[1:] {
				assert.Equal(t, first, errSignature(l),
					"同一种错误应归为同一特征，否则会散成一堆单条事件\n归一化结果:\n  %s\n  %s",
					normalizeErr(tc.logs[0]), normalizeErr(l))
			}
		})
	}
}

// TestErrSignatureSeparatesDifferentErrors 锁定另一半契约：性质不同的错误必须分开。
// 这是本次改动要解决的问题本身——同一状态码下混着处置动作完全不同的故障。
func TestErrSignatureSeparatesDifferentErrors(t *testing.T) {
	cases := []struct {
		name string
		a, b string
	}{
		{
			// 实测事件 6：一个是上游挂了，一个是调用方参数错，处置方向相反。
			name: "上游故障 vs 请求参数错",
			a:    "status_code=500, upstream error: do request failed",
			b:    "status_code=500, field messages is required",
		},
		{
			// 实测事件 9：权限问题 vs 余额问题。
			name: "无权访问 vs 余额不足",
			a:    "status_code=403, 该令牌无权访问模型 gpt-image-2 (request id: 2026081813264576935804928rF7qWQ)",
			b:    "status_code=403, chat pre-consumed quota failed, user quota: ＄0.12, need quota: ＄1.50",
		},
		{
			// 实测事件 30：无可用供应商 vs 上游限流。
			name: "无可用供应商 vs 上游限流",
			a:    "status_code=503, 所有供应商暂时不可用，请稍后重试 (cch_session_id: sess_a_111)",
			b:    "status_code=503, Upstream rate limit exceeded, please retry later. ( ) ( ) (cch_session_id: sess_a_111)",
		},
		{
			// 实测事件 5：两类 Bedrock ValidationException，区分点在 200 字节之后。
			// 这条用例是 sigMaxLen 从 200 提到 500 的原因——上限太紧两者会误合。
			name: "Bedrock 两类 ValidationException：区分点在长文案尾部",
			a:    "status_code=400, InvokeModelWithResponseStream: operation error Bedrock Runtime: InvokeModelWithResponseStream, https response error StatusCode: 400, RequestID: 9e8696e7-e686-4d83-a5df-2b0845bab257, ValidationException: context_management: Extra inputs are not permitted",
			b:    "status_code=400, InvokeModelWithResponseStream: operation error Bedrock Runtime: InvokeModelWithResponseStream, https response error StatusCode: 400, RequestID: 8b830601-e99f-4647-9689-92ca45471ca3, ValidationException: ***.***.content.64: `thinking` or `redacted_thinking` blocks in the latest assistant message cannot be modified.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotEqual(t, errSignature(tc.a), errSignature(tc.b),
				"性质不同的错误不应合并\n  a: %s\n  b: %s",
				normalizeErr(tc.a), normalizeErr(tc.b))
		})
	}
}

// TestErrSignatureEdgeCases 覆盖边界输入。
func TestErrSignatureEdgeCases(t *testing.T) {
	// 空内容自成一类，不与任意内容混同。
	assert.Empty(t, errSignature(""), "空内容应返回空特征")
	assert.Empty(t, errSignature("   \n\t  "), "纯空白等同于空")

	// 特征定长且只含十六进制，可安全进合并键（键以竖线分隔，
	// 文案里的竖线会破坏键结构，故不能直接用归一化文案）。
	sig := errSignature("status_code=500, upstream error: do request failed")
	assert.Len(t, sig, 12)
	assert.NotContains(t, sig, "|", "特征不得含合并键分隔符")

	// 超长文案不 panic，且相同前缀的超长内容归为一类
	// （尾部差异被截断，这是刻意取舍：避免同一错误因响应体尾部细节而分裂）。
	long := "status_code=500, " + strings.Repeat("x", 20000)
	s1 := errSignature(long + "aaa")
	s2 := errSignature(long + "bbb")
	assert.NotEmpty(t, s1)
	assert.Equal(t, s1, s2, "超长文案的尾部差异应被截断吸收")

	// 中文文案截断不得切碎多字节字符导致特征不稳定。
	zh := "status_code=500, " + strings.Repeat("供应商暂时不可用", 200)
	assert.NotPanics(t, func() { errSignature(zh) })
	assert.Equal(t, errSignature(zh), errSignature(zh), "同一输入的特征必须稳定")
}

// TestMergeKeyIncludesErrSignature 确认合并键真的带上了错误特征，
// 且其余维度（站点/渠道/模型/状态码）仍然参与——避免归一化实现正确
// 但没接到键上，或接错位置把其他维度挤掉。
func TestMergeKeyIncludesErrSignature(t *testing.T) {
	base := ErrorLog{
		StationID: "st1", ChannelID: 7, ModelName: "claude-opus-4-8", StatusCode: 500,
		Content: "status_code=500, upstream error: do request failed",
	}

	// 仅报错内容不同 → 键必须不同（本次改动的目的）。
	other := base
	other.Content = "status_code=500, field messages is required"
	assert.NotEqual(t, mergeKeyOf(base), mergeKeyOf(other),
		"同状态码下不同性质的报错应分属不同事件")

	// 仅 request id 不同 → 键必须相同。
	same := base
	same.Content = base.Content + " (request id: 20260818132645769358049)"
	assert.Equal(t, mergeKeyOf(base), mergeKeyOf(same),
		"仅请求 ID 不同的同一错误应合并")

	// 其余维度各自仍然影响分组。
	for _, m := range []struct {
		name   string
		mutate func(*ErrorLog)
	}{
		{"站点", func(l *ErrorLog) { l.StationID = "st2" }},
		{"渠道", func(l *ErrorLog) { l.ChannelID = 8 }},
		{"模型", func(l *ErrorLog) { l.ModelName = "gpt-5.6" }},
		{"状态码", func(l *ErrorLog) { l.StatusCode = 502 }},
	} {
		t.Run(m.name, func(t *testing.T) {
			v := base
			m.mutate(&v)
			assert.NotEqual(t, mergeKeyOf(base), mergeKeyOf(v),
				"%s 不同应分属不同事件", m.name)
		})
	}
}
