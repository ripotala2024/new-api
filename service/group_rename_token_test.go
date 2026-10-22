package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApplyGroupRenameToToken 锁定「改名后令牌不得残留旧分组名」这一契约。
//
// 回归点：此前实现只改 Groups 数组、把 Group 留作旧名，NormalizeGroups 规则 1
// 会把旧名当成「漏填的首位」塞回数组，["X","A"] 改名 X→Y 得到 ["X","Y","A"]。
// 残留的失效分组名使后续编辑令牌在 validateTokenGroups 报
// 「无权将令牌分配到分组 X」。
func TestApplyGroupRenameToToken(t *testing.T) {
	cases := []struct {
		name        string
		group       string
		groups      string
		oldName     string
		newName     string
		wantChanged bool
		wantGroup   string
		wantGroups  string
	}{
		{
			// 核心回归：被改名分组位于 groups 首位（即等于 group 列）
			name:        "首位命中_两列同步改名_不残留旧名",
			group:       "X",
			groups:      `["X","A"]`,
			oldName:     "X",
			newName:     "Y",
			wantChanged: true,
			wantGroup:   "Y",
			wantGroups:  `["Y","A"]`,
		},
		{
			name:        "非首位命中_首位不变",
			group:       "A",
			groups:      `["A","X"]`,
			oldName:     "X",
			newName:     "Y",
			wantChanged: true,
			wantGroup:   "A",
			wantGroups:  `["A","Y"]`,
		},
		{
			name:        "唯一分组改名",
			group:       "X",
			groups:      `["X"]`,
			oldName:     "X",
			newName:     "Y",
			wantChanged: true,
			wantGroup:   "Y",
			wantGroups:  `["Y"]`,
		},
		{
			// 存量令牌可能只有 group 而 groups 未回填
			name:        "仅有group列_groups为空",
			group:       "X",
			groups:      "",
			oldName:     "X",
			newName:     "Y",
			wantChanged: true,
			wantGroup:   "Y",
			wantGroups:  `["Y"]`,
		},
		{
			// 改名目标已在列表中时必须去重，不能出现 ["Y","Y"]
			name:        "新名已存在_保序去重",
			group:       "X",
			groups:      `["X","Y","A"]`,
			oldName:     "X",
			newName:     "Y",
			wantChanged: true,
			wantGroup:   "Y",
			wantGroups:  `["Y","A"]`,
		},
		{
			name:        "三分组中间命中_保持原序",
			group:       "A",
			groups:      `["A","X","B"]`,
			oldName:     "X",
			newName:     "Y",
			wantChanged: true,
			wantGroup:   "A",
			wantGroups:  `["A","Y","B"]`,
		},
		{
			// LIKE 粗筛会命中，但无精确匹配元素，不得改写
			name:        "前缀不误伤",
			group:       "A-测试2",
			groups:      `["A-测试2"]`,
			oldName:     "A-测试",
			newName:     "B",
			wantChanged: false,
			wantGroup:   "A-测试2",
			wantGroups:  `["A-测试2"]`,
		},
		{
			name:        "无命中_不变更",
			group:       "A",
			groups:      `["A","B"]`,
			oldName:     "X",
			newName:     "Y",
			wantChanged: false,
			wantGroup:   "A",
			wantGroups:  `["A","B"]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := &model.Token{Group: tc.group, Groups: tc.groups}
			changed, err := applyGroupRenameToToken(token, tc.oldName, tc.newName)
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed, "changed 标志")
			assert.Equal(t, tc.wantGroup, token.Group, "group 列")
			assert.Equal(t, tc.wantGroups, token.Groups, "groups 列")

			// 不变式：Groups 非空时首位必须等于 Group
			list := token.GetGroupsList()
			if len(list) > 0 {
				assert.Equal(t, token.Group, list[0], "groups[0] 必须等于 group")
			}
			// 旧名不得以任何形式残留
			if tc.wantChanged {
				assert.NotContains(t, list, tc.oldName, "改名后不得残留旧分组名")
				assert.NotEqual(t, tc.oldName, token.Group, "group 列不得残留旧分组名")
			}
		})
	}
}

// TestApplyGroupRenameToToken_Idempotent 同一次改名重复应用结果不变。
// 事务重试或迁移重跑时不应产生漂移。
func TestApplyGroupRenameToToken_Idempotent(t *testing.T) {
	token := &model.Token{Group: "X", Groups: `["X","A"]`}
	changed, err := applyGroupRenameToToken(token, "X", "Y")
	require.NoError(t, err)
	require.True(t, changed)
	firstGroup, firstGroups := token.Group, token.Groups

	// 再应用一次：旧名已不存在，应无变更
	changed, err = applyGroupRenameToToken(token, "X", "Y")
	require.NoError(t, err)
	assert.False(t, changed, "旧名已不存在，不应再次变更")
	assert.Equal(t, firstGroup, token.Group)
	assert.Equal(t, firstGroups, token.Groups)
}
