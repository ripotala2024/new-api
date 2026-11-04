package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func taskUsageSnapshot(exprStr string, groupRatio float64, facts map[string]any) *billingexpr.BillingSnapshot {
	return &billingexpr.BillingSnapshot{
		BillingMode:      "tiered_expr",
		ModelName:        "doubao-seedance-2-0-260128",
		ExprString:       exprStr,
		ExprHash:         billingexpr.ExprHashString(exprStr),
		GroupRatio:       groupRatio,
		QuotaPerUnit:     500000,
		ExprVersion:      1,
		TaskUsageBilling: true,
		UsageFacts:       facts,
	}
}

// 任务表达式的输出已经是本次请求的美元成本，不得再除以 100 万。
// 这个换算如果错了，视频计费会偏离 6 个数量级。
func TestTaskUsageQuotaConversionIsNotScaledByMillion(t *testing.T) {
	const expr = `tier("base", u("tokens") * 9.8 / 1000000)`
	facts := map[string]any{"tokens": 243000.0}

	taskSnap := taskUsageSnapshot(expr, 1, facts)
	taskResult, err := billingexpr.ComputeTieredQuotaWithRequest(
		taskSnap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
	require.NoError(t, err)

	// 243000 token × $9.8/1M = $2.3814；任务换算 = 美元 × QuotaPerUnit。
	assert.InDelta(t, 2.3814, taskResult.ActualQuotaBeforeGroup/500000, 0.0001)

	// 同一表达式按 token 计费口径会再除一次 100 万，二者必须不同。
	tokenSnap := taskUsageSnapshot(expr, 1, facts)
	tokenSnap.TaskUsageBilling = false
	tokenResult, err := billingexpr.ComputeTieredQuotaWithRequest(
		tokenSnap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
	require.NoError(t, err)
	assert.InDelta(t, taskResult.ActualQuotaBeforeGroup/1e6, tokenResult.ActualQuotaBeforeGroup, 0.0001)
}

// 分辨率档位必须能被表达式命中，这是「不同分辨率不同计费」的落地方式。
func TestTaskUsageExpressionMatchesResolutionTier(t *testing.T) {
	const expr = `u("resolution") == "1080p"
		? tier("1080p", u("tokens") * 51 / 1000000)
		: tier("base", u("tokens") * 46 / 1000000)`

	cases := []struct {
		resolution string
		tokens     float64
		wantTier   string
		wantUSD    float64
	}{
		{"720p", 108000, "base", 108000 * 46 / 1e6},
		{"1080p", 243000, "1080p", 243000 * 51 / 1e6},
	}
	for _, tc := range cases {
		t.Run(tc.resolution, func(t *testing.T) {
			facts := map[string]any{"tokens": tc.tokens, "resolution": tc.resolution}
			snap := taskUsageSnapshot(expr, 1, facts)
			result, err := billingexpr.ComputeTieredQuotaWithRequest(
				snap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
			require.NoError(t, err)
			assert.Equal(t, tc.wantTier, result.MatchedTier)
			assert.InDelta(t, tc.wantUSD, result.ActualQuotaBeforeGroup/500000, 0.0001)
		})
	}
}

// 完成事实逐键覆盖提交事实：上游上报的键用真实值，未上报的键保留估算值。
func TestEvaluateTaskCompletionUsageOverlaysFactsPerKey(t *testing.T) {
	const expr = `u("resolution") == "1080p"
		? tier("1080p", u("tokens") * 51 / 1000000)
		: tier("base", u("tokens") * 46 / 1000000)`

	snap := taskUsageSnapshot(expr, 1, map[string]any{
		"tokens":      243000.0,
		"resolution":  "1080p",
		"video_input": "none",
	})

	// 上游只回传了 tokens：resolution 必须保留提交时的 1080p。
	result, facts, err := EvaluateTaskCompletionUsage(snap, map[string]any{"tokens": 250000.0})
	require.NoError(t, err)
	assert.Equal(t, "1080p", facts["resolution"])
	assert.Equal(t, "none", facts["video_input"], "未上报的事实保留估算值")
	assert.Equal(t, 250000.0, facts["tokens"], "上报的事实被真实值覆盖")
	assert.Equal(t, "1080p", result.MatchedTier)
	assert.InDelta(t, 250000*51/1e6, result.ActualQuotaBeforeGroup/500000, 0.0001)
}

// 完成事实可以改变命中的档位，从而产生结算差额。
func TestEvaluateTaskCompletionUsageCanCrossTier(t *testing.T) {
	const expr = `u("resolution") == "1080p"
		? tier("1080p", u("tokens") * 51 / 1000000)
		: tier("base", u("tokens") * 46 / 1000000)`

	snap := taskUsageSnapshot(expr, 1, map[string]any{"tokens": 243000.0, "resolution": "1080p"})
	snap.EstimatedTier = "1080p"

	// 上游实际降级到 720p：必须改命中基准档并退费。
	result, _, err := EvaluateTaskCompletionUsage(snap, map[string]any{
		"tokens": 108000.0, "resolution": "720p",
	})
	require.NoError(t, err)
	assert.Equal(t, "base", result.MatchedTier)
	assert.True(t, result.CrossedTier)
	assert.InDelta(t, 108000*46/1e6, result.ActualQuotaBeforeGroup/500000, 0.0001)
}

func TestEvaluateTaskCompletionUsageRejectsMissingSnapshot(t *testing.T) {
	_, _, err := EvaluateTaskCompletionUsage(nil, map[string]any{"tokens": 1.0})
	require.Error(t, err)
}

// 负成本必须被拒绝，避免表达式写错导致反向充值。
func TestEvaluateTaskCompletionUsageRejectsNegativeCost(t *testing.T) {
	snap := taskUsageSnapshot(`tier("bad", u("tokens") * -1 / 1000000)`, 1,
		map[string]any{"tokens": 1000.0})
	_, _, err := EvaluateTaskCompletionUsage(snap, map[string]any{"tokens": 1000.0})
	require.Error(t, err)
}

// 分组倍率必须作用在任务结算额度上。
func TestTaskUsageAppliesGroupRatio(t *testing.T) {
	const expr = `tier("base", u("tokens") * 46 / 1000000)`
	facts := map[string]any{"tokens": 108000.0}

	full := taskUsageSnapshot(expr, 1, facts)
	fullResult, err := billingexpr.ComputeTieredQuotaWithRequest(
		full, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
	require.NoError(t, err)

	half := taskUsageSnapshot(expr, 0.5, facts)
	halfResult, err := billingexpr.ComputeTieredQuotaWithRequest(
		half, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
	require.NoError(t, err)

	assert.Equal(t, fullResult.ActualQuotaAfterGroup/2, halfResult.ActualQuotaAfterGroup)
}

// 结算日志必须带上真实 token，否则使用日志的 Tokens 列恒显示 "-"。
func TestRecalculateTaskQuotaRecordsTokensOnLog(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 70, 70, 70
	const initQuota, preConsumed, actualQuota = 100000, 2000, 5000

	seedUser(t, userID, initQuota)
	seedToken(t, tokenID, userID, "sk-task-tokens", 50000)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	RecalculateTaskQuota(ctx, task, actualQuota, "用量表达式结算", &relaycommon.TaskInfo{
		TotalTokens:      243000,
		CompletionTokens: 240000,
	})

	logEntry := getLastLog(t)
	require.NotNil(t, logEntry)
	assert.Equal(t, 240000, logEntry.CompletionTokens)
	assert.Equal(t, 3000, logEntry.PromptTokens, "total 与 completion 之差记为输入 token")
}

// 上游未回传用量时不得凭空造出 token 数。
func TestRecalculateTaskQuotaWithoutUsageLeavesTokensZero(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 71, 71, 71
	seedUser(t, userID, 100000)
	seedToken(t, tokenID, userID, "sk-task-no-tokens", 50000)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, 2000, tokenID, BillingSourceWallet, 0)
	RecalculateTaskQuota(ctx, task, 5000, "adaptor计费调整")

	logEntry := getLastLog(t)
	require.NotNil(t, logEntry)
	assert.Zero(t, logEntry.CompletionTokens)
	assert.Zero(t, logEntry.PromptTokens)
}

// 任务失败退款必须回减预扣时累计的用量，否则统计虚高。
func TestRefundTaskQuotaRollsBackUsedQuota(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 72, 72, 72
	const preConsumed = 3000

	seedUser(t, userID, 100000)
	seedToken(t, tokenID, userID, "sk-task-refund-usage", 50000)
	seedChannel(t, channelID)

	// 模拟提交阶段已累计的用量。
	model.UpdateUserUsedQuotaAndRequestCount(userID, preConsumed)
	model.UpdateChannelUsedQuota(channelID, preConsumed)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	RefundTaskQuota(ctx, task, "任务失败")

	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Zero(t, user.UsedQuota, "退款后累计用量应回到零")
	assert.Equal(t, 1, user.RequestCount, "请求次数不回减：请求确实发生过")
	assert.Zero(t, task.Quota, "退款后清零，避免重启重复退款")
}

// ===========================================================================
// settleTaskBillingOnComplete 优先级与 token 回退
// ===========================================================================

// 上游只回传 completion_tokens 时（豆包纯文生视频常见），必须回退到它结算。
// 这是「计费了但 token 没收到」的根因：此前只看 TotalTokens，为 0 就沉默保留定额预扣。
func TestSettleFallsBackToCompletionTokensWhenTotalMissing(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 80, 80, 80
	const preConsumed = 2000

	seedUser(t, userID, 10000000)
	seedToken(t, tokenID, userID, "sk-completion-fallback", 10000000)
	seedChannel(t, channelID)

	// token 重算要求模型配有倍率（非固定价格）。
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":1}`))
	t.Cleanup(func() { _ = ratio_setting.UpdateModelRatioByJSONString(`{}`) })

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	settleTaskBillingOnComplete(ctx, &mockAdaptor{}, task, &relaycommon.TaskInfo{
		TotalTokens:      0,
		CompletionTokens: 108000,
	})

	assert.NotEqual(t, preConsumed, task.Quota,
		"TotalTokens 为 0 但有 CompletionTokens 时必须重算，不能保留定额预扣")
}

// 两个 token 字段都为 0 时保持预扣，不得把「无用量上报」当成零消耗。
func TestSettleKeepsPreConsumedWhenNoTokensReported(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 81, 81, 81
	const preConsumed = 2000

	seedUser(t, userID, 100000)
	seedToken(t, tokenID, userID, "sk-no-tokens-reported", 50000)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	settleTaskBillingOnComplete(ctx, &mockAdaptor{}, task, &relaycommon.TaskInfo{})

	assert.Equal(t, preConsumed, task.Quota)
}

// 用量表达式快照优先于 adaptor 调整与 token 重算。
func TestSettlePrefersUsageExpressionOverAdaptor(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 82, 82, 82
	const preConsumed = 2000

	seedUser(t, userID, 10000000)
	seedToken(t, tokenID, userID, "sk-expr-priority", 10000000)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.PrivateData.BillingContext.TieredSnapshot = taskUsageSnapshot(
		`tier("base", u("tokens") * 46 / 1000000)`, 1,
		map[string]any{"tokens": 108000.0})

	// adaptor 返回一个明显不同的额度；表达式结果必须胜出。
	settleTaskBillingOnComplete(ctx, &mockAdaptor{adjustReturn: 999999}, task,
		&relaycommon.TaskInfo{UsageFacts: map[string]any{"tokens": 108000.0}})

	expected := billingexpr.QuotaRound(108000 * 46 / 1e6 * 500000)
	assert.Equal(t, expected, task.Quota)
	assert.NotEqual(t, 999999, task.Quota, "表达式优先于 adaptor 调整")
}

// 表达式求值失败必须保留预扣，不能当成零消耗而错误全退。
func TestSettleKeepsPreConsumedWhenExpressionFails(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 83, 83, 83
	const preConsumed = 2000

	seedUser(t, userID, 100000)
	seedToken(t, tokenID, userID, "sk-expr-fail", 50000)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.PrivateData.BillingContext.TieredSnapshot = taskUsageSnapshot(
		`this is not a valid expression (((`, 1, map[string]any{"tokens": 1.0})

	settleTaskBillingOnComplete(ctx, &mockAdaptor{}, task, &relaycommon.TaskInfo{})

	assert.Equal(t, preConsumed, task.Quota)
}

// 失败任务不走表达式结算，交由调用方全额退款。
func TestSettleSkipsExpressionForFailedTask(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 84, 84, 84
	const preConsumed = 2000

	seedUser(t, userID, 100000)
	seedToken(t, tokenID, userID, "sk-expr-failed-task", 50000)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.Status = model.TaskStatusFailure
	task.PrivateData.BillingContext.TieredSnapshot = taskUsageSnapshot(
		`tier("base", u("tokens") * 46 / 1000000)`, 1,
		map[string]any{"tokens": 108000.0})

	settleTaskBillingOnComplete(ctx, &mockAdaptor{}, task,
		&relaycommon.TaskInfo{UsageFacts: map[string]any{"tokens": 108000.0}})

	assert.Equal(t, preConsumed, task.Quota, "失败任务保留预扣额度待全额退款")
}
