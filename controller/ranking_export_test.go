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

	header, rows := buildRankingExportRows("token", items, "$", 1.0, "USD")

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

	header, rows := buildRankingExportRows("group", items, "$", 1.0, "USD")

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

// TestBuildRankingExportRows_EmptyItems 空结果仍须返回表头，
// 否则导出的 CSV 会是一个没有列名的空文件。
func TestBuildRankingExportRows_EmptyItems(t *testing.T) {
	for _, scope := range []string{"token", "group"} {
		t.Run(scope, func(t *testing.T) {
			header, rows := buildRankingExportRows(scope, nil, "$", 1.0, "USD")

			assert.NotEmpty(t, header)
			assert.Empty(t, rows)
		})
	}
}

// TestValidRankingExportScopes 只有令牌与分组两个维度支持导出。
func TestValidRankingExportScopes(t *testing.T) {
	assert.True(t, validRankingExportScopes["token"])
	assert.True(t, validRankingExportScopes["group"])
	assert.False(t, validRankingExportScopes["user"])
	assert.False(t, validRankingExportScopes["model"])
	assert.False(t, validRankingExportScopes["channel"])
	assert.False(t, validRankingExportScopes[""])
}
