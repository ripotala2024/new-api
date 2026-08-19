package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToken_GetGroupsList(t *testing.T) {
	cases := []struct {
		name   string
		groups string
		want   []string
	}{
		{"empty", "", []string{}},
		{"emptyArray", "[]", []string{}},
		{"single", `["vip"]`, []string{"vip"}},
		{"ordered", `["gpt_tier2","cheap"]`, []string{"gpt_tier2", "cheap"}},
		{"invalid", `not-json`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tk := &Token{Groups: tc.groups}
			assert.Equal(t, tc.want, tk.GetGroupsList())
		})
	}
}
