package logdegrade

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

func TestValidateRuleRejectsBadRegex(t *testing.T) {
	r := Rule{Name: "x", Type: TypeCodeRegexWindow, StatusCodes: "429",
		MessageRegex: "(unclosed", WindowSec: 300, WindowCount: 1, Action: ActionDisableNotify}
	if err := ValidateRule(r); err == nil {
		t.Fatal("非法正则应被拒绝")
	}
}

func TestValidateRuleCodeRegexWindow(t *testing.T) {
	r := Rule{Name: "429", Type: TypeCodeRegexWindow, StatusCodes: "429",
		WindowSec: 300, WindowCount: 3, Action: ActionDisableNotify}
	if err := ValidateRule(r); err != nil {
		t.Fatalf("合法规则不应报错: %v", err)
	}
}

func TestValidateRuleFailureRate(t *testing.T) {
	valid := Rule{Name: "FR", Type: TypeFailureRate, WindowSec: 300,
		MinSamples: 20, FailRateBp: 3000, ChannelIDs: "12,15", Action: ActionDisable}

	assert.NoError(t, ValidateRule(valid))

	t.Run("空白名单_拒绝", func(t *testing.T) {
		r := valid
		r.ChannelIDs = ""
		assert.Error(t, ValidateRule(r))
	})
	t.Run("窗口为0_拒绝", func(t *testing.T) {
		r := valid
		r.WindowSec = 0
		assert.Error(t, ValidateRule(r))
	})
	t.Run("失败率越界_拒绝", func(t *testing.T) {
		r := valid
		r.FailRateBp = 10001
		assert.Error(t, ValidateRule(r))
	})
	t.Run("失败率为0_拒绝", func(t *testing.T) {
		r := valid
		r.FailRateBp = 0
		assert.Error(t, ValidateRule(r))
	})
	t.Run("min_samples=0_拒绝", func(t *testing.T) {
		r := valid
		r.MinSamples = 0
		assert.Error(t, ValidateRule(r))
	})
	t.Run("fail_rate_bp=10000_边界通过", func(t *testing.T) {
		r := valid
		r.FailRateBp = 10000
		assert.NoError(t, ValidateRule(r))
	})
	t.Run("status_codes_set_但_window_count=0_拒绝", func(t *testing.T) {
		r := valid
		r.StatusCodes = "429"
		r.WindowCount = 0
		assert.Error(t, ValidateRule(r))
	})
}

func TestExplainRuleFailureRate(t *testing.T) {
	r := Rule{Type: TypeFailureRate, WindowSec: 300, FailRateBp: 3000, MinSamples: 20,
		ChannelIDs: "12,15", Action: ActionDisable}
	got := ExplainRule(r)
	assert.Contains(t, got, "失败率")
	assert.Contains(t, got, "30")
	assert.Contains(t, got, "12")

	t.Run("with_status_codes", func(t *testing.T) {
		r2 := Rule{Type: TypeFailureRate, WindowSec: 300, FailRateBp: 3000, MinSamples: 20,
			ChannelIDs: "10,20", StatusCodes: "429", WindowCount: 10, Action: ActionDisable}
		got2 := ExplainRule(r2)
		assert.Contains(t, got2, "429")
		assert.Contains(t, got2, "错误码")
	})
}
