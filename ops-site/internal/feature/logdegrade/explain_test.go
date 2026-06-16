package logdegrade

import (
	"strings"
	"testing"
)

func TestExplainRule(t *testing.T) {
	cases := []struct {
		name string
		rule Rule
		want string // 子串断言
	}{
		{"consecutive", Rule{Type: TypeConsecutiveFail, ChannelID: 5, FailCount: 3, Action: ActionDisable}, "连续失败"},
		{"window", Rule{Type: TypeWindowFailCount, ChannelID: 0, WindowSec: 600, WindowCount: 5, Action: ActionAlert}, "所有渠道"},
		{"noop", Rule{Type: TypeConsecutiveFail, ChannelID: 1, FailCount: 2, Action: ActionNoop}, "仅记录事件"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ExplainRule(c.rule)
			if got == "" || !strings.Contains(got, c.want) {
				t.Fatalf("explain %q missing %q", got, c.want)
			}
		})
	}
}

func TestValidateRule(t *testing.T) {
	ok := []Rule{
		{Name: "a", Type: TypeConsecutiveFail, FailCount: 3, Action: ActionDisable},
		{Name: "b", Type: TypeWindowFailCount, WindowSec: 600, WindowCount: 5, Action: ActionAlert},
	}
	for _, r := range ok {
		if err := ValidateRule(r); err != nil {
			t.Errorf("want valid, got %v for %+v", err, r)
		}
	}
	bad := []Rule{
		{Name: "", Type: TypeConsecutiveFail, FailCount: 3, Action: ActionDisable},                // 缺 name
		{Name: "a", Type: TypeConsecutiveFail, FailCount: 0, Action: ActionDisable},               // fail_count<=0
		{Name: "a", Type: TypeWindowFailCount, WindowSec: 0, WindowCount: 5, Action: ActionAlert}, // window_sec<=0
		{Name: "a", Type: "bogus", Action: ActionAlert},                                           // 非法类型
		{Name: "a", Type: TypeConsecutiveFail, FailCount: 3, Action: "explode"},                   // 非法动作
	}
	for i, r := range bad {
		if err := ValidateRule(r); err == nil {
			t.Errorf("case %d want error for %+v", i, r)
		}
	}
}
