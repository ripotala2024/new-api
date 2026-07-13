package logdegrade

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRuleChannelIDList(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []int64
	}{
		{"空串", "", nil},
		{"单值", "12", []int64{12}},
		{"多值", "12,15,20", []int64{12, 15, 20}},
		{"带空格与脏值", " 12 , ,x, 20 ", []int64{12, 20}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, Rule{ChannelIDs: c.in}.ChannelIDList())
		})
	}
}
