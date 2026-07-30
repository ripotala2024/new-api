package service

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiGroupCandidates_EmptyFallback(t *testing.T) {
	err := setting.UpdateUserUsableGroupsByJSONString(`{"default":"默认"}`)
	require.NoError(t, err)

	// 令牌多分组全部越权 → 候选为空（路由分支应回退，不 panic）
	got := buildTokenGroupCandidates([]string{"blocked1", "blocked2"}, "default")
	assert.Empty(t, got)

	// 空输入 → 候选为空
	got2 := buildTokenGroupCandidates(nil, "default")
	assert.Empty(t, got2)
}

func TestBuildTokenGroupCandidates(t *testing.T) {
	// 显式初始化：用户可用分组 = vip, cheap, tier2（不含 blocked）
	err := setting.UpdateUserUsableGroupsByJSONString(
		`{"vip":"VIP","cheap":"廉价","tier2":"二档"}`)
	require.NoError(t, err)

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
