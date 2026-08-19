package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeGroups(t *testing.T) {
	cases := []struct {
		name       string
		group      string
		groups     string
		wantGroup  string
		wantGroups string
	}{
		{
			name:       "存量单组令牌_groups空串_填成单元素数组",
			group:      "default",
			groups:     "",
			wantGroup:  "default",
			wantGroups: `["default"]`,
		},
		{
			name:       "group不在groups中_插入首位",
			group:      "vip",
			groups:     `["cheap","default"]`,
			wantGroup:  "vip",
			wantGroups: `["vip","cheap","default"]`,
		},
		{
			name:       "group已在groups首位_保持不动",
			group:      "vip",
			groups:     `["vip","cheap"]`,
			wantGroup:  "vip",
			wantGroups: `["vip","cheap"]`,
		},
		{
			name:       "group在groups非首位_group改为首位元素",
			group:      "cheap",
			groups:     `["vip","cheap"]`,
			wantGroup:  "vip",
			wantGroups: `["vip","cheap"]`,
		},
		{
			name:       "group为空_取groups首位",
			group:      "",
			groups:     `["vip","cheap"]`,
			wantGroup:  "vip",
			wantGroups: `["vip","cheap"]`,
		},
		{
			name:       "两者皆空_保持皆空",
			group:      "",
			groups:     "",
			wantGroup:  "",
			wantGroups: "",
		},
		{
			name:       "groups含重复与空串_保序去重剔空",
			group:      "vip",
			groups:     `["vip","","cheap","vip","cheap"]`,
			wantGroup:  "vip",
			wantGroups: `["vip","cheap"]`,
		},
		{
			name:       "groups非法JSON_group非空_退化为单元素",
			group:      "default",
			groups:     `not-a-json`,
			wantGroup:  "default",
			wantGroups: `["default"]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := &Token{Group: tc.group, Groups: tc.groups}
			token.NormalizeGroups()
			assert.Equal(t, tc.wantGroup, token.Group)
			assert.Equal(t, tc.wantGroups, token.Groups)
		})
	}
}

// TestTokenNeedsGroupsNormalization 锁定启动迁移的改写判定：
// 哪些存量行会被 migrateTokenGroupsFirstGroup 改写。
func TestTokenNeedsGroupsNormalization(t *testing.T) {
	cases := []struct {
		name   string
		group  string
		groups string
		want   bool
	}{
		{"存量单组令牌需要补齐", "default", "", true},
		{"group不在groups中需要补齐", "vip", `["cheap"]`, true},
		{"groups顺序不对需要补齐", "cheap", `["vip","cheap"]`, true},
		{"已满足不变式无需改写", "vip", `["vip","cheap"]`, false},
		{"两者皆空无需改写", "", "", false},
		{"group空但groups非空需要补齐", "", `["vip"]`, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := Token{Group: tc.group, Groups: tc.groups}
			normalized := token
			normalized.NormalizeGroups()
			changed := normalized.Group != token.Group || normalized.Groups != token.Groups
			assert.Equal(t, tc.want, changed)
		})
	}
}

func TestNormalizeGroupsIsIdempotent(t *testing.T) {
	token := &Token{Group: "vip", Groups: `["cheap","default"]`}
	token.NormalizeGroups()
	firstGroup, firstGroups := token.Group, token.Groups
	require.Equal(t, `["vip","cheap","default"]`, firstGroups)

	token.NormalizeGroups()
	assert.Equal(t, firstGroup, token.Group)
	assert.Equal(t, firstGroups, token.Groups)
}
