package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTokenGroups(t *testing.T) {
	err := setting.UpdateUserUsableGroupsByJSONString(`{"default":"默认","vip":"VIP"}`)
	require.NoError(t, err)

	cases := []struct {
		name       string
		groups     []string
		userGroup  string
		wantOk     bool
		wantBadHas bool
	}{
		{"empty", nil, "default", true, false},
		{"allValid", []string{"vip"}, "default", true, false},
		{"hasOverreach", []string{"vip", "blocked"}, "default", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad, ok := validateTokenGroups(tc.groups, tc.userGroup, "")
			assert.Equal(t, tc.wantOk, ok)
			assert.Equal(t, tc.wantBadHas, bad != "")
		})
	}
}

// TestNormalizeGroupsAppliedOnWrite 锁定写入点依赖的归一化契约：
// AddToken / UpdateToken / UpdateTokenAdmin 落库前 cleanToken 必满足 groups[0] == group。
func TestNormalizeGroupsAppliedOnWrite(t *testing.T) {
	cases := []struct {
		name       string
		group      string
		groups     string
		wantGroup  string
		wantGroups string
	}{
		{"空groups填成单元素", "default", "", "default", `["default"]`},
		{"group补进首位", "vip", `["cheap"]`, "vip", `["vip","cheap"]`},
		{"首位已对齐则不动", "vip", `["vip","cheap"]`, "vip", `["vip","cheap"]`},
		{"清空两者", "", "", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := &model.Token{Group: tc.group, Groups: tc.groups}
			token.NormalizeGroups()
			require.Equal(t, tc.wantGroup, token.Group)
			require.Equal(t, tc.wantGroups, token.Groups)
		})
	}
}
