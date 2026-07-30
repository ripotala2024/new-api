package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setUsableGroupsForTest 覆写全局可用分组,并在测试结束时恢复原状态,避免污染其他测试。
func setUsableGroupsForTest(t *testing.T, jsonStr string) {
	t.Helper()
	original := setting.UserUsableGroups2JSONString()
	t.Cleanup(func() {
		_ = setting.UpdateUserUsableGroupsByJSONString(original)
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(jsonStr))
}

// setAutoGroupsForTest 覆写全局系统自动分组集合,并在测试结束时恢复原状态,避免污染其他测试。
func setAutoGroupsForTest(t *testing.T, jsonStr string) {
	t.Helper()
	original := setting.AutoGroups2JsonString()
	t.Cleanup(func() {
		_ = setting.UpdateAutoGroupsByJsonString(original)
	})
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(jsonStr))
}

func TestMultiGroupCandidates_EmptyFallback(t *testing.T) {
	setUsableGroupsForTest(t, `{"default":"默认"}`)

	// 令牌多分组全部越权 → 候选为空（路由分支应回退，不 panic）
	got := buildTokenGroupCandidates([]string{"blocked1", "blocked2"}, "default", "")
	assert.Empty(t, got)

	// 空输入 → 候选为空
	got2 := buildTokenGroupCandidates(nil, "default", "")
	assert.Empty(t, got2)
}

func TestBuildTokenGroupCandidates(t *testing.T) {
	// 显式初始化：用户可用分组 = vip, cheap, tier2（不含 blocked）
	setUsableGroupsForTest(t, `{"vip":"VIP","cheap":"廉价","tier2":"二档"}`)

	// 保序去重 + 交集；不含 defaultGroup 概念
	got := buildTokenGroupCandidates([]string{"cheap", "vip", "cheap"}, "vip", "")
	require.Equal(t, []string{"cheap", "vip"}, got)

	// 越权分组 "blocked" 被静默剔除
	got2 := buildTokenGroupCandidates([]string{"blocked", "tier2"}, "vip", "")
	require.Equal(t, []string{"tier2"}, got2)

	// 空输入 → 空候选
	got3 := buildTokenGroupCandidates(nil, "vip", "")
	require.Empty(t, got3)
}

func TestRouting_EmptyGroups_FallbackSingle(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "vip", ModelName: "x", Retry: common.GetPointer(0),
		SmartRouteEnabled: false, TokenGroups: nil,
	}
	_, selectGroup, err := CacheGetRandomSatisfiedChannel(param)
	// Group != "auto" 且空 Groups → 走单组 token.Group；无渠道 fixture 时允许 err，
	// 关键断言是走了单组分支（selectGroup 停在 token 默认组，不进多分组/auto 状态机）。
	require.Equal(t, "vip", selectGroup)
	_ = err
}

func TestRouting_ManualMultiGroup_NoUsableGroup_Errors(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "vip", ModelName: "x", Retry: common.GetPointer(0),
		SmartRouteEnabled: false, TokenGroups: []string{"blocked1", "blocked2"},
	}
	_, _, err := CacheGetRandomSatisfiedChannel(param)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no usable group")
}

func TestRouting_ManualMultiGroup_AllCandidatesNoChannel_Errors(t *testing.T) {
	// 用户有权访问 vip/cheap，但内存缓存中没有任何 abilities/渠道数据，
	// 所以 model.GetRandomSatisfiedChannel 对这两个分组都会返回 nil。
	// 候选队列非空 + 全部分组均无该模型可用渠道 → 应报错，不回退默认分组（契约2）。
	setUsableGroupsForTest(t, `{"vip":"VIP","cheap":"廉价"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "vip", ModelName: "no-such-model", Retry: common.GetPointer(0),
		SmartRouteEnabled: false, TokenGroups: []string{"vip", "cheap"},
	}
	channel, selectGroup, err := CacheGetRandomSatisfiedChannel(param)
	require.Error(t, err)
	assert.Nil(t, channel)
	assert.Contains(t, err.Error(), "no available channel in any token group")
	_ = selectGroup
}

func TestRouting_AutoGroup_IgnoresTokenGroups(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)
	setAutoGroupsForTest(t, `[]`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "auto", ModelName: "x", Retry: common.GetPointer(0),
		SmartRouteEnabled: true, TokenGroups: []string{"blocked1", "blocked2"},
	}
	// TokenGroup == "auto" → 走系统自动路由分支，绝不看 TokenGroups（否则会因
	// blocked1/blocked2 越权而报错 "no usable group"）。此处未配置 auto groups，
	// 应报 "auto groups is not enabled"，而不是 "no usable group"。
	_, _, err := CacheGetRandomSatisfiedChannel(param)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auto groups is not enabled")
	assert.NotContains(t, err.Error(), "no usable group")
}

// TestRouting_LegacyAutoToken_SmartRouteDisabled_RoutesAutoNotSingleGroup 是
// Critical 回归的锁定测试：存量 auto 令牌升级后 SmartRouteEnabled 为零值 false（无数据迁移回填），
// 必须仍然走系统自动路由分支（由 TokenGroup=="auto" 驱动），而不是掉进单组 else 分支
// 把字面量 "auto" 当普通分组名去查渠道（那样会报 "no such group" 类错误导致存量令牌全挂）。
func TestRouting_LegacyAutoToken_SmartRouteDisabled_RoutesAutoNotSingleGroup(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)
	setAutoGroupsForTest(t, `[]`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "auto", ModelName: "x", Retry: common.GetPointer(0),
		// 存量令牌的零值状态：SmartRouteEnabled 默认 false，且未配置手动 TokenGroups。
		SmartRouteEnabled: false, TokenGroups: nil,
	}
	_, _, err := CacheGetRandomSatisfiedChannel(param)
	// 系统未配置 auto groups 时，auto 分支应报 "auto groups is not enabled"。
	// 若回归复发（掉进单组 else 分支），err 会来自把 "auto" 当组名查渠道的路径，
	// 不会包含这条 auto 分支专属的错误信息，从而被本断言捕获。
	require.Error(t, err)
	assert.Contains(t, err.Error(), "auto groups is not enabled")
}

// TestRouting_SingleConfiguredGroup_EntersMultiGroupBranch 验证方案B：len(TokenGroups)==1
// 且该组异于默认 TokenGroup 时，进多分组分支并路由到配置的那个组（不静默忽略回退到默认组）。
// 单候选组开/关行为一致（只有一个组，无跨组可言）。
func TestRouting_SingleConfiguredGroup_EntersMultiGroupBranch(t *testing.T) {
	// 用户可用 gpt/claude；令牌默认组 gpt，但只配置了 claude 一个可用分组
	setUsableGroupsForTest(t, `{"gpt":"GPT","claude":"Claude"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "gpt")
	param := &RetryParam{
		Ctx: c, TokenGroup: "gpt", ModelName: "claude-3-opus", Retry: common.GetPointer(0),
		SmartRouteEnabled: false, TokenGroups: []string{"claude"}, // 恰好 1 个，异于默认组 gpt
	}
	_, _, err := CacheGetRandomSatisfiedChannel(param)
	// 进多分组分支：候选=[claude]，测试环境无渠道 → 报多分组分支专属错误。
	// 若错误地走单组 else 分支（路由默认组 gpt），则 err 为 nil（单组无渠道返回 nil,nil），
	// 那就是"配置组被静默忽略"的回归 —— 本断言捕获它。
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no available channel in any token group")
}

// TestRouting_EmptyTokenGroups_FallsBackToSingleGroup 验证：TokenGroups 为空（存量单分组令牌）
// 仍走原单组 else 分支，selectGroup 保持 TokenGroup，AutoGroupIndex 不被污染。
func TestRouting_EmptyTokenGroups_FallsBackToSingleGroup(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "vip", ModelName: "gpt-4o", Retry: common.GetPointer(0),
		SmartRouteEnabled: true, TokenGroups: nil, // 空 → 走单组分支
	}
	_, selectGroup, _ := CacheGetRandomSatisfiedChannel(param)
	assert.Equal(t, "vip", selectGroup)
	_, exists := common.GetContextKey(c, constant.ContextKeyAutoGroupIndex)
	assert.False(t, exists, "空 TokenGroups 的单组路径不应写入 AutoGroupIndex")
}

// TestRouting_MultiGroup_ClosedSwitch_EntersMultiGroupBranch 验证：
// SmartRouteEnabled=false 且 len>1 时仍进多分组分支（报专属错误而非单组路径的 nil,nil）。
func TestRouting_MultiGroup_ClosedSwitch_EntersMultiGroupBranch(t *testing.T) {
	setUsableGroupsForTest(t, `{"gpt":"GPT","claude":"Claude"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "gpt", ModelName: "claude-3-opus", Retry: common.GetPointer(0),
		SmartRouteEnabled: false, TokenGroups: []string{"gpt", "claude"},
	}
	_, _, err := CacheGetRandomSatisfiedChannel(param)
	// 测试环境无渠道 fixture → 全候选均无渠道 → 多分组分支专属错误
	// 若误走单组 else 分支，err 为 nil（单组无渠道返回 nil, nil）—— 那就是回归
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no available channel in any token group")
}
