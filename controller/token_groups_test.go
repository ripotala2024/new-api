package controller

import (
	"testing"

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
