package alert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestUserBalanceMarkdown 用户额度告警必须带站点名，多站部署下没有站点名无法定位。
func TestUserBalanceMarkdown(t *testing.T) {
	md := UserBalanceMarkdown("中国站", "alice", 1_750_000, 5_000_000, 1)
	assert.Contains(t, md, "中国站")
	assert.Contains(t, md, "alice")
	assert.Contains(t, md, "1,750,000", "额度须带千分位，否则七八位数字在钉钉里没法比大小")
	assert.Contains(t, md, "5,000,000")
	assert.NotContains(t, md, "USD", "运管端不做货币换算，文案不得带货币单位")
	assert.Contains(t, md, "用户额度不足")
}

// TestTokenBalanceMarkdown 令牌告警须同时带令牌名与所属用户，否则不知该找谁。
func TestTokenBalanceMarkdown(t *testing.T) {
	md := TokenBalanceMarkdown("美国站", "tk-prod", "bob", 100_000, 2_500_000, 1)
	assert.Contains(t, md, "美国站")
	assert.Contains(t, md, "tk-prod")
	assert.Contains(t, md, "bob")
	assert.Contains(t, md, "100,000")
	assert.Contains(t, md, "2,500,000")
	assert.NotContains(t, md, "USD")
	assert.Contains(t, md, "令牌额度不足")
}

// TestTokenExpiryMarkdownDistinguishesExpired 已过期与临期必须是不同文案，
// 两者处置紧急度不同：前者已经在拒绝请求，后者还有缓冲期。
func TestTokenExpiryMarkdownDistinguishesExpired(t *testing.T) {
	soon := TokenExpiryMarkdown("中国站", "tk", "alice", "2026-08-05 10:00", 3, false, 1)
	assert.Contains(t, soon, "即将过期")
	assert.Contains(t, soon, "3 天")
	assert.Contains(t, soon, "2026-08-05 10:00")

	gone := TokenExpiryMarkdown("中国站", "tk", "alice", "2026-07-01 10:00", 0, true, 1)
	assert.Contains(t, gone, "已过期")
	assert.NotContains(t, gone, "即将过期")
	assert.False(t, strings.Contains(gone, "剩余"), "已过期文案不应出现剩余天数")
}

// TestUserbalanceTemplatesRenderThrottleFooter 三个新模板必须和既有四类告警一样渲染
// 收敛尾注：两处监控推同一个钉钉群，只有一半消息带「第 N/3 报」会让接收方无法判断
// 还会不会再来。seq<=0（gate 读库失败降级）时不加尾注。
func TestUserbalanceTemplatesRenderThrottleFooter(t *testing.T) {
	cases := []struct {
		name string
		fn   func(seq int) string
	}{
		{"用户额度", func(seq int) string { return UserBalanceMarkdown("站", "u", 1, 2, seq) }},
		{"令牌额度", func(seq int) string { return TokenBalanceMarkdown("站", "tk", "o", 1, 2, seq) }},
		{"令牌临期", func(seq int) string { return TokenExpiryMarkdown("站", "tk", "o", "t", 3, false, seq) }},
		{"令牌已过期", func(seq int) string { return TokenExpiryMarkdown("站", "tk", "o", "t", 0, true, seq) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Contains(t, c.fn(1), "第 1/3 次提醒")
			assert.Contains(t, c.fn(3), "第 3/3 次提醒")
			assert.NotContains(t, c.fn(0), "次提醒", "seq=0 降级路径不应加尾注")
			assert.NotContains(t, c.fn(-1), "次提醒")
		})
	}
}

// TestUserAndTokenBalanceMarkdownAreDistinct 两类额度告警文案必须可区分，
// 否则运维在钉钉里分不清是用户欠费还是某个令牌额度耗尽。
func TestUserAndTokenBalanceMarkdownAreDistinct(t *testing.T) {
	u := UserBalanceMarkdown("站", "x", 1, 2, 1)
	tk := TokenBalanceMarkdown("站", "x", "owner", 1, 2, 1)
	assert.NotEqual(t, u, tk)
}

// TestUpstreamBalanceMarkdownUnchanged 既有上游供应商余额告警文案不得被本次改动影响
// （两套监控共用 alert 包，改错会让原有告警语义漂移）。
func TestUpstreamBalanceMarkdownUnchanged(t *testing.T) {
	md := BalanceMarkdown("供应商A", 45.5, 100, 1)
	assert.Contains(t, md, "余额不足告警")
	assert.NotContains(t, md, "用户额度")
	assert.NotContains(t, md, "令牌额度")
	assert.Contains(t, md, "第 1/3 次提醒", "既有模板的收敛尾注不应丢失")
}

// TestGroupDigits 锁定千分位分组的边界：负额度（欠费）不能把负号也当数字分组。
func TestGroupDigits(t *testing.T) {
	cases := map[int64]string{
		0: "0", 5: "5", 100: "100", 1000: "1,000",
		999_999: "999,999", 1_000_000: "1,000,000",
		-1_234_567: "-1,234,567", -100: "-100",
	}
	for in, want := range cases {
		assert.Equal(t, want, groupDigits(in))
	}
}
