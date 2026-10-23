package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 停用分组的配置契约。守的是三件会在页面上看不出来的事：
//   - 停用的线路不进派发集合（ActiveGroups），但仍留在 Groups 里供页面显示；
//   - 停用容许 sk 缺失（线路下线后 env 变量会被回收），而重新启用必须被
//     sk 校验拦住，不能等到探针换来一串 401；
//   - 覆盖层能双向改这个开关，包括把 yaml 里停用的线路重新启用。

// disabledGroupsBlock 在默认三分组的基础上把 tier1-g2 停用。
const disabledGroupsBlock = `  tier_cron:
    tier2: "*/30 * * * *"
  groups:
    - id: tier1-g1
      tier: tier1
      name: 最新模型尝鲜测试
      sk: sk-avail-t1g1
      models: [claude-opus-4-6, gpt-6.1-sol]
    - id: tier1-g2
      tier: tier1
      name: 1-Claude专属1-AWS直连
      sk: sk-avail-t1g2
      disabled: true
      models: [claude-opus-4-6]
    - id: tier2-g1
      tier: tier2
      name: 1-Claude专属2-CC专用
      sk: sk-avail-t2g1
      client_profile: claude_code
      models: [claude-haiku-4-5]`

func TestGroups_DisabledExcludedFromActiveButKeptInConfig(t *testing.T) {
	cfg, err := Load(groupsYAML(t, disabledGroupsBlock))
	require.NoError(t, err)

	// Groups 保留全部三条：配置页与管理员看板要显示停用的线路，
	// 否则停用等于让一条线路从页面上凭空消失。
	require.Len(t, cfg.Availability.Groups, 3)
	assert.True(t, cfg.Availability.Groups[1].Disabled, "tier1-g2 应为停用")

	active := cfg.Availability.ActiveGroups()
	require.Len(t, active, 2, "停用的线路不得进入派发集合")
	assert.Equal(t, []string{"tier1-g1", "tier2-g1"},
		[]string{active[0].ID, active[1].ID})

	// GroupsByTier 刻意含停用——它服务页面而非派发。
	assert.Len(t, cfg.GroupsByTier("tier1"), 2)
}

func TestGroups_DisabledAllowsMissingSK(t *testing.T) {
	// 线路下线后 env 变量通常一并回收。强制保留只会让人为一条不再探测的
	// 线路养着一个废弃变量。
	block := replaceOnce(disabledGroupsBlock,
		"      sk: sk-avail-t1g2\n", "      sk: ${CCP_AVAIL_SK_GONE}\n")
	cfg, err := Load(groupsYAML(t, block))
	require.NoError(t, err)

	// 置空而非保留字面占位符：后者会在重新启用时被当成真 sk 发给上游。
	assert.Empty(t, cfg.Availability.Groups[1].SK)
	assert.NotContains(t, cfg.Availability.Groups[1].SK, "${")
}

func TestGroups_EnabledStillRequiresSK(t *testing.T) {
	// 「停用容许缺 sk」不得变成一条绕过 sk 校验的后门。
	block := replaceOnce(defaultGroupsBlock,
		"      sk: sk-avail-t1g2\n", "      sk: \"\"\n")
	_, err := Load(groupsYAML(t, block))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tier1-g2")
	assert.Contains(t, err.Error(), "sk")
}

func TestGroups_ReEnablingWithoutSKIsRejected(t *testing.T) {
	// 这是上一条在覆盖层的对应：从配置页把一条 sk 已回收的线路开回来，
	// 必须在保存那一刻被拒，而不是等第一轮探针换来一串 401。
	block := replaceOnce(disabledGroupsBlock,
		"      sk: sk-avail-t1g2\n", "      sk: ${CCP_AVAIL_SK_GONE}\n")
	base, err := Load(groupsYAML(t, block))
	require.NoError(t, err)

	off := false
	_, err = ApplyOverride(base, &Override{
		AvailGroups: map[string]GroupOverride{"tier1-g2": {Disabled: &off}},
	})
	require.Error(t, err, "重新启用一条没有 sk 的线路必须被拒")
	assert.Contains(t, err.Error(), "tier1-g2")
	assert.Contains(t, err.Error(), "sk")
}

func TestGroupOverride_DisableAndReEnable(t *testing.T) {
	base, err := Load(groupsYAML(t, defaultGroupsBlock))
	require.NoError(t, err)
	require.False(t, base.Availability.Groups[0].Disabled)

	on := true
	off := false

	// 停用 tier1-g1。
	out, err := ApplyOverride(base, &Override{
		AvailGroups: map[string]GroupOverride{"tier1-g1": {Disabled: &on}},
	})
	require.NoError(t, err)
	assert.True(t, out.Availability.Groups[0].Disabled)
	assert.Equal(t, []string{"tier1-g2", "tier2-g1"},
		groupIDs(out.Availability.ActiveGroups()))
	// 不就地改 base：页面要靠它渲染「yaml 初值 vs 当前」。
	assert.False(t, base.Availability.Groups[0].Disabled, "基线不得被覆盖写回")

	// 把 yaml 里停用的线路显式启用。sk 还在，故应放行。
	disabledBase, err := Load(groupsYAML(t, disabledGroupsBlock))
	require.NoError(t, err)
	out, err = ApplyOverride(disabledBase, &Override{
		AvailGroups: map[string]GroupOverride{"tier1-g2": {Disabled: &off}},
	})
	require.NoError(t, err)
	assert.False(t, out.Availability.Groups[1].Disabled)
	assert.Len(t, out.Availability.ActiveGroups(), 3)
}

func TestGroupOverride_NilDisabledKeepsYAMLValue(t *testing.T) {
	// nil 是「没覆盖」。只改 models 的提交不得把 yaml 的停用状态洗掉——
	// 否则在配置页上动一下模型清单就会让一条下线的线路悄悄复活。
	base, err := Load(groupsYAML(t, disabledGroupsBlock))
	require.NoError(t, err)

	models := []string{"claude-opus-4-7"}
	out, err := ApplyOverride(base, &Override{
		AvailGroups: map[string]GroupOverride{"tier1-g2": {Models: &models}},
	})
	require.NoError(t, err)
	assert.True(t, out.Availability.Groups[1].Disabled, "停用状态必须保持")
	assert.Equal(t, models, out.Availability.Groups[1].Models)
}

func TestGroups_DisabledExcludedFromTimeoutValidation(t *testing.T) {
	// 超时校验只服务派发：停用的线路不会被派发，它的模型数与「超时是否
	// 大于探测间隔」无关。不跳过的话，一个全部线路都已停用的档位仍会被
	// 要求满足超时约束。
	//
	// tier2 的节奏是 */30，而把超时设成 40 分钟只在 tier2 仍有待检模型时
	// 才该被拒。这里停掉 tier2 唯一的线路，于是同一份配置应当通过。
	block := replaceOnce(disabledGroupsBlock,
		"      client_profile: claude_code\n",
		"      client_profile: claude_code\n      disabled: true\n")
	// tier1 的节奏回落全局 */15，40 分钟超时同样会撞上它，故一并停掉
	// tier1 的两条（tier1-g2 在 disabledGroupsBlock 里已经是停用的）。
	block = replaceOnce(block,
		"      name: 最新模型尝鲜测试\n", "      name: 最新模型尝鲜测试\n      disabled: true\n")

	body := replaceOnce(groupsYAMLTemplate, "  probe_timeout: 90s", "  probe_timeout: 40m")
	cfg, err := Load(writeTempYAML(t, replaceOnce(body, "%s", block)))
	require.NoError(t, err, "全部线路停用时不应再校验超时与间隔的关系")
	assert.Empty(t, cfg.Availability.ActiveGroups())

	// 反向：把 tier2 那条开回来，同一个超时必须被拒。
	enabled := replaceOnce(block,
		"      client_profile: claude_code\n      disabled: true\n",
		"      client_profile: claude_code\n")
	_, err = Load(writeTempYAML(t, replaceOnce(body, "%s", enabled)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "probe_timeout")
}

func groupIDs(groups []Group) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.ID)
	}
	return out
}
