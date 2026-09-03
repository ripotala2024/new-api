package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildRankingExportRows_TokenScope 锁定令牌排行导出的表头与行格式。
// 表头由需求方指定，顺序不得调整。
func TestBuildRankingExportRows_TokenScope(t *testing.T) {
	items := []*model.RankingItem{
		{Name: "tok-a", UserName: "alice", Group: "g1",
			Quota: 250000, OriginalQuota: 500000, TotalTokens: 12345},
	}

	header, rows := buildRankingExportRows("token", items, "$", 1.0, "USD", "")

	assert.Equal(t,
		[]string{"令牌名称", "所属用户", "分组", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 1)
	require.Len(t, rows[0], len(header), "行列数必须与表头一致")
	assert.Equal(t, "tok-a", rows[0][0])
	assert.Equal(t, "alice", rows[0][1])
	assert.Equal(t, "g1", rows[0][2])
	// QuotaPerUnit = 500000，故 250000 折算 0.5
	assert.Equal(t, "$0.500000", rows[0][3], "消耗金额")
	assert.Equal(t, "$1.000000", rows[0][4], "原价金额")
	assert.Equal(t, "12345", rows[0][5])
}

// TestBuildRankingExportRows_GroupScope 分组排行不含用户与分组列。
func TestBuildRankingExportRows_GroupScope(t *testing.T) {
	items := []*model.RankingItem{
		{Name: "g1", Quota: 250000, OriginalQuota: 500000, TotalTokens: 999},
	}

	header, rows := buildRankingExportRows("group", items, "$", 1.0, "USD", "")

	assert.Equal(t,
		[]string{"分组名称", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 1)
	require.Len(t, rows[0], len(header))
	assert.Equal(t, "g1", rows[0][0])
	assert.Equal(t, "$0.500000", rows[0][1])
	assert.Equal(t, "$1.000000", rows[0][2])
	assert.Equal(t, "999", rows[0][3])
}

// TestBuildRankingExportRows_GroupScopeWithUsername 回归：分组排行按用户名筛选时，
// 导出必须带「所属用户」列并回填筛选值，否则导出文件无法区分数据归属。
func TestBuildRankingExportRows_GroupScopeWithUsername(t *testing.T) {
	items := []*model.RankingItem{
		{Name: "g1", Quota: 250000, OriginalQuota: 500000, TotalTokens: 999},
		{Name: "g2", Quota: 500000, OriginalQuota: 500000, TotalTokens: 1},
	}

	header, rows := buildRankingExportRows("group", items, "$", 1.0, "USD", "zl")

	assert.Equal(t,
		[]string{"分组名称", "所属用户", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 2)
	for i, row := range rows {
		require.Len(t, row, len(header), "第 %d 行列数必须与表头一致", i)
		assert.Equal(t, "zl", row[1], "所属用户列回填筛选值")
	}
	assert.Equal(t, "g1", rows[0][0])
	assert.Equal(t, "$0.500000", rows[0][2])
	assert.Equal(t, "$1.000000", rows[0][3])
	assert.Equal(t, "999", rows[0][4])
	assert.Equal(t, "g2", rows[1][0])
	assert.Equal(t, "$1.000000", rows[1][2])
}

// TestBuildRankingExportRows_TokenScopeIgnoresUsernameFilter token 维度自带
// 「所属用户」列，筛选值不得导致重复列。
func TestBuildRankingExportRows_TokenScopeIgnoresUsernameFilter(t *testing.T) {
	items := []*model.RankingItem{
		{Name: "tok-a", UserName: "zl", Group: "g1",
			Quota: 250000, OriginalQuota: 500000, TotalTokens: 12345},
	}

	header, rows := buildRankingExportRows("token", items, "$", 1.0, "USD", "zl")

	assert.Equal(t,
		[]string{"令牌名称", "所属用户", "分组", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 1)
	require.Len(t, rows[0], len(header))
	assert.Equal(t, "zl", rows[0][1])
}

// TestBuildRankingExportRows_EmptyItems 空结果仍须返回表头，
// 否则导出的 CSV 会是一个没有列名的空文件。
func TestBuildRankingExportRows_EmptyItems(t *testing.T) {
	for _, scope := range []string{"token", "group", "model", "channel"} {
		t.Run(scope, func(t *testing.T) {
			header, rows := buildRankingExportRows(scope, nil, "$", 1.0, "USD", "")

			assert.NotEmpty(t, header)
			assert.Empty(t, rows)
		})
	}
}

// TestValidRankingExportScopes 令牌/分组/模型/渠道支持导出，用户排行不支持。
func TestValidRankingExportScopes(t *testing.T) {
	assert.True(t, validRankingExportScopes["token"])
	assert.True(t, validRankingExportScopes["group"])
	assert.True(t, validRankingExportScopes["model"])
	assert.True(t, validRankingExportScopes["channel"])
	assert.False(t, validRankingExportScopes["user"])
	assert.False(t, validRankingExportScopes[""])
}

// TestRankingExportIdentityColsCoverAllScopes 白名单与标识列表必须同增同减，
// 否则新放行的维度会导出一个只有金额列、没有名称列的文件。
func TestRankingExportIdentityColsCoverAllScopes(t *testing.T) {
	for scope := range validRankingExportScopes {
		assert.NotEmpty(t, rankingExportIdentityCols[scope],
			"scope %s 已放行导出但缺少标识列定义", scope)
	}
	for scope := range rankingExportIdentityCols {
		assert.True(t, validRankingExportScopes[scope],
			"scope %s 定义了标识列但未放行导出", scope)
	}
}

// TestBuildRankingExportRows_ModelScope 模型排行导出不含用户列（未筛选时）。
func TestBuildRankingExportRows_ModelScope(t *testing.T) {
	items := []*model.RankingItem{
		{Name: "claude-opus-5", Quota: 250000, OriginalQuota: 500000, TotalTokens: 5600000},
	}

	header, rows := buildRankingExportRows("model", items, "$", 1.0, "USD", "")

	assert.Equal(t,
		[]string{"模型名称", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 1)
	require.Len(t, rows[0], len(header))
	assert.Equal(t, "claude-opus-5", rows[0][0])
	assert.Equal(t, "$0.500000", rows[0][1])
	assert.Equal(t, "$1.000000", rows[0][2])
	assert.Equal(t, "5600000", rows[0][3])
}

// TestBuildRankingExportRows_ModelScopeWithUsername 模型排行按用户名筛选时，
// 导出必须带「所属用户」列并回填筛选值，否则无法区分数据归属。
func TestBuildRankingExportRows_ModelScopeWithUsername(t *testing.T) {
	items := []*model.RankingItem{
		{Name: "claude-opus-5", Quota: 250000, OriginalQuota: 500000, TotalTokens: 5600000},
		{Name: "gpt-5.5", Quota: 500000, OriginalQuota: 500000, TotalTokens: 9686},
	}

	header, rows := buildRankingExportRows("model", items, "$", 1.0, "USD", "zl")

	assert.Equal(t,
		[]string{"模型名称", "所属用户", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 2)
	for i, row := range rows {
		require.Len(t, row, len(header), "第 %d 行列数必须与表头一致", i)
		assert.Equal(t, "zl", row[1], "所属用户列回填筛选值")
	}
	assert.Equal(t, "claude-opus-5", rows[0][0])
	assert.Equal(t, "$0.500000", rows[0][2])
	assert.Equal(t, "$1.000000", rows[0][3])
	assert.Equal(t, "5600000", rows[0][4])
	assert.Equal(t, "gpt-5.5", rows[1][0])
	assert.Equal(t, "$1.000000", rows[1][2])
}

// TestBuildRankingExportRows_ChannelScope 渠道排行导出带 ID 列：
// 渠道名称允许重复，只给名称无法定位到具体渠道。
func TestBuildRankingExportRows_ChannelScope(t *testing.T) {
	items := []*model.RankingItem{
		{ID: 7, Name: "azure-east", Quota: 250000, OriginalQuota: 500000, TotalTokens: 4813},
	}

	header, rows := buildRankingExportRows("channel", items, "$", 1.0, "USD", "")

	assert.Equal(t,
		[]string{"渠道ID", "渠道名称", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 1)
	require.Len(t, rows[0], len(header))
	assert.Equal(t, "7", rows[0][0])
	assert.Equal(t, "azure-east", rows[0][1])
	assert.Equal(t, "$0.500000", rows[0][2])
	assert.Equal(t, "$1.000000", rows[0][3])
	assert.Equal(t, "4813", rows[0][4])
}

// TestBuildRankingExportRows_ChannelScopeWithUsername 渠道排行筛选用户时补用户列，
// 且 ID 列不被挤位。
func TestBuildRankingExportRows_ChannelScopeWithUsername(t *testing.T) {
	items := []*model.RankingItem{
		{ID: 7, Name: "azure-east", Quota: 250000, OriginalQuota: 500000, TotalTokens: 4813},
	}

	header, rows := buildRankingExportRows("channel", items, "$", 1.0, "USD", "zl")

	assert.Equal(t,
		[]string{"渠道ID", "渠道名称", "所属用户", "消耗金额", "原价金额", "总Token"},
		header)
	require.Len(t, rows, 1)
	require.Len(t, rows[0], len(header))
	assert.Equal(t, "7", rows[0][0])
	assert.Equal(t, "azure-east", rows[0][1])
	assert.Equal(t, "zl", rows[0][2])
	assert.Equal(t, "$0.500000", rows[0][3])
}
