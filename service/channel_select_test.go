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

func TestMultiGroupCandidates_EmptyFallback(t *testing.T) {
	setUsableGroupsForTest(t, `{"default":"默认"}`)

	// 令牌多分组全部越权 → 候选为空（路由分支应回退，不 panic）
	got := buildTokenGroupCandidates([]string{"blocked1", "blocked2"}, "default")
	assert.Empty(t, got)

	// 空输入 → 候选为空
	got2 := buildTokenGroupCandidates(nil, "default")
	assert.Empty(t, got2)
}

func TestBuildTokenGroupCandidates(t *testing.T) {
	// 显式初始化：用户可用分组 = vip, cheap, tier2（不含 blocked）
	setUsableGroupsForTest(t, `{"vip":"VIP","cheap":"廉价","tier2":"二档"}`)

	// 保序去重 + 交集；不含 defaultGroup 概念
	got := buildTokenGroupCandidates([]string{"cheap", "vip", "cheap"}, "vip")
	require.Equal(t, []string{"cheap", "vip"}, got)

	// 越权分组 "blocked" 被静默剔除
	got2 := buildTokenGroupCandidates([]string{"blocked", "tier2"}, "vip")
	require.Equal(t, []string{"tier2"}, got2)

	// 空输入 → 空候选
	got3 := buildTokenGroupCandidates(nil, "vip")
	require.Empty(t, got3)
}

func TestRouting_SmartRouteOff_EmptyGroups_FallbackSingle(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "vip", ModelName: "x", Retry: common.GetPointer(0),
		SmartRouteEnabled: false, TokenGroups: nil,
	}
	_, selectGroup, err := CacheGetRandomSatisfiedChannel(param)
	// 空 Groups → 走单组 token.Group；无渠道 fixture 时允许 err，
	// 关键断言是走了单组分支（selectGroup 停在 token 默认组，不进多分组/auto 状态机）。
	require.Equal(t, "vip", selectGroup)
	_ = err
}

func TestRouting_SmartRouteOff_NoUsableGroup_Errors(t *testing.T) {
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

func TestRouting_SmartRouteOff_AllCandidatesNoChannel_Errors(t *testing.T) {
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

func TestRouting_SmartRouteOn_IgnoresTokenGroups(t *testing.T) {
	setUsableGroupsForTest(t, `{"vip":"VIP"}`)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
	param := &RetryParam{
		Ctx: c, TokenGroup: "vip", ModelName: "x", Retry: common.GetPointer(0),
		SmartRouteEnabled: true, TokenGroups: []string{"blocked1", "blocked2"},
	}
	// SmartRouteEnabled=true 且 TokenGroup != "auto" → 不进多分组分支（否则会因
	// blocked1/blocked2 越权而报错 "no usable group"），落到单组 else 分支。
	_, selectGroup, err := CacheGetRandomSatisfiedChannel(param)
	require.Equal(t, "vip", selectGroup)
	if err != nil {
		assert.NotContains(t, err.Error(), "no usable group")
	}
}
