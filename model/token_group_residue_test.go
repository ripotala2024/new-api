package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStripUnknownTokenGroups 锁定存量残留清理的契约。
//
// 残留来源不限一种：分组改名曾因 group 列未同步而把旧名塞回 groups 首位、
// 早期版本删除分组时未级联、以及直接改库等旁路写入。无论来源，残留的失效
// 分组名都会让编辑令牌在 validateTokenGroups 报错、relay 侧被 auth 拒绝。
func TestStripUnknownTokenGroups(t *testing.T) {
	known := map[string]bool{"default": true, "A": true, "B": true, "auto": true}

	cases := []struct {
		name        string
		group       string
		groups      string
		wantChanged bool
		wantGroup   string
		wantGroups  string
	}{
		{
			// 改名 bug 的典型产物：旧名 X 被塞回首位
			name:        "首位为失效名_剩余顶替首位",
			group:       "X",
			groups:      `["X","A"]`,
			wantChanged: true,
			wantGroup:   "A",
			wantGroups:  `["A"]`,
		},
		{
			name:        "非首位为失效名_首位不变",
			group:       "A",
			groups:      `["A","X"]`,
			wantChanged: true,
			wantGroup:   "A",
			wantGroups:  `["A"]`,
		},
		{
			// 改名 bug 的另一形态：group 已被修正、groups 仍含旧名
			name:        "group已修正_groups残留旧名",
			group:       "A",
			groups:      `["X","A"]`,
			wantChanged: true,
			wantGroup:   "A",
			wantGroups:  `["A"]`,
		},
		{
			name:        "全部失效_置空退化为无分组态",
			group:       "X",
			groups:      `["X","Y"]`,
			wantChanged: true,
			wantGroup:   "",
			wantGroups:  "",
		},
		{
			name:        "唯一分组失效_置空",
			group:       "X",
			groups:      `["X"]`,
			wantChanged: true,
			wantGroup:   "",
			wantGroups:  "",
		},
		{
			name:        "仅有group列且失效_置空",
			group:       "X",
			groups:      "",
			wantChanged: true,
			wantGroup:   "",
			wantGroups:  "",
		},
		{
			name:        "三分组中间失效_保持原序",
			group:       "A",
			groups:      `["A","X","B"]`,
			wantChanged: true,
			wantGroup:   "A",
			wantGroups:  `["A","B"]`,
		},
		{
			name:        "auto为合法分组_不被清理",
			group:       "auto",
			groups:      `["auto","A"]`,
			wantChanged: false,
			wantGroup:   "auto",
			wantGroups:  `["auto","A"]`,
		},
		{
			name:        "无残留_不变更",
			group:       "A",
			groups:      `["A","B"]`,
			wantChanged: false,
			wantGroup:   "A",
			wantGroups:  `["A","B"]`,
		},
		{
			// 存量令牌可能只有 group 而 groups 未回填，且该分组合法
			name:        "仅有group列且合法_不变更",
			group:       "A",
			groups:      "",
			wantChanged: false,
			wantGroup:   "A",
			wantGroups:  "",
		},
		{
			name:        "本就无分组_不变更",
			group:       "",
			groups:      "",
			wantChanged: false,
			wantGroup:   "",
			wantGroups:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := &Token{Group: tc.group, Groups: tc.groups}
			changed, err := stripUnknownTokenGroups(token, known)
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed, "changed 标志")
			assert.Equal(t, tc.wantGroup, token.Group, "group 列")
			assert.Equal(t, tc.wantGroups, token.Groups, "groups 列")

			// 不变式：Groups 非空时首位必须等于 Group
			list := token.GetGroupsList()
			if len(list) > 0 {
				assert.Equal(t, token.Group, list[0], "groups[0] 必须等于 group")
			}
			// 清理后不得残留任何失效分组名
			for _, g := range list {
				assert.True(t, known[g], "清理后不得残留失效分组名: %s", g)
			}
		})
	}
}

// TestStripUnknownTokenGroups_Idempotent 清理可重复执行，第二次应无变更。
// 迁移在每次启动时都会跑，不得产生漂移。
func TestStripUnknownTokenGroups_Idempotent(t *testing.T) {
	known := map[string]bool{"A": true}
	token := &Token{Group: "X", Groups: `["X","A"]`}

	changed, err := stripUnknownTokenGroups(token, known)
	require.NoError(t, err)
	require.True(t, changed)
	firstGroup, firstGroups := token.Group, token.Groups

	changed, err = stripUnknownTokenGroups(token, known)
	require.NoError(t, err)
	assert.False(t, changed, "二次执行不应再变更")
	assert.Equal(t, firstGroup, token.Group)
	assert.Equal(t, firstGroups, token.Groups)
}

// TestStripUnknownTokenGroups_EmptyKnownSetWouldWipe 说明为何
// loadKnownGroupNamesFromDB 在无法判定时必须返回 ok=false 让调用方整体跳过。
//
// 若传入空集合（例如误用 InitOptionMap 之前的内存配置），所有分组都会被判为
// 失效并清空——这是数据损坏级别的后果。本测试固定这一危险行为，提醒调用方
// 永远不要在 known 不可靠时进入清理。
func TestStripUnknownTokenGroups_EmptyKnownSetWouldWipe(t *testing.T) {
	token := &Token{Group: "A", Groups: `["A","B"]`}
	changed, err := stripUnknownTokenGroups(token, map[string]bool{})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Empty(t, token.Group, "空 known 集合会清空全部分组，故调用方必须先确认集合可靠")
	assert.Empty(t, token.Groups)
}
