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

	// 令牌多分组全部越权 → 候选仅剩默认分组
	got := buildTokenGroupCandidates("default", []string{"blocked1", "blocked2"}, "default")
	assert.Equal(t, []string{"default"}, got)

	// 默认为空且多分组全越权 → 候选为空（路由分支应回退，不 panic）
	got2 := buildTokenGroupCandidates("", []string{"blocked1"}, "default")
	assert.Empty(t, got2)
}

func TestBuildTokenGroupCandidates(t *testing.T) {
	// 显式初始化：用户可用分组 = default, vip, cheap（不含 blocked）
	err := setting.UpdateUserUsableGroupsByJSONString(
		`{"default":"默认","vip":"VIP","cheap":"廉价"}`)
	require.NoError(t, err)

	cases := []struct {
		name         string
		defaultGroup string
		tokenGroups  []string
		userGroup    string
		want         []string
	}{
		{"emptyGroups_fallbackDefault", "default", nil, "default", []string{"default"}},
		{"defaultPinnedFirst", "default", []string{"vip", "cheap"}, "default",
			[]string{"default", "vip", "cheap"}},
		{"dedupDefaultInGroups", "vip", []string{"vip", "cheap"}, "default",
			[]string{"vip", "cheap"}},
		{"overreachFilteredOut", "default", []string{"vip", "blocked"}, "default",
			[]string{"default", "vip"}},
		{"emptyDefault_onlyGroups", "", []string{"vip"}, "default", []string{"vip"}},
		{"defaultNotInUsable", "blocked", []string{"vip", "cheap"}, "default",
			[]string{"vip", "cheap"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildTokenGroupCandidates(tc.defaultGroup, tc.tokenGroups, tc.userGroup)
			assert.Equal(t, tc.want, got)
		})
	}
}
