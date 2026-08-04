package alert

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBalanceMarkdown(t *testing.T) {
	md := BalanceMarkdown("站A", 45.5, 100, 1)
	if !strings.Contains(md, "站A") || !strings.Contains(md, "45.5") || !strings.Contains(md, "100") {
		t.Errorf("balance md missing fields: %q", md)
	}
	if !strings.Contains(md, "余额") {
		t.Errorf("balance md missing title: %q", md)
	}
}

func TestDegradeMarkdown(t *testing.T) {
	md := DegradeMarkdown("R1", 7, "disable", 5)
	if !strings.Contains(md, "R1") || !strings.Contains(md, "7") || !strings.Contains(md, "5") {
		t.Errorf("degrade md missing fields: %q", md)
	}
	if !strings.Contains(md, "禁用") {
		t.Errorf("degrade md missing action text: %q", md)
	}
}

// TestThrottleFooter 验证收敛尾注：seq>0 标注第 N/3 次，seq<=0 不加（gate 降级路径），
// 负余额如实渲染。
func TestThrottleFooter(t *testing.T) {
	// seq>0 时尾注含次序；负余额如实显示
	md := BalanceMarkdown("站A", -3.5, 10, 2)
	assert.Contains(t, md, "-3.50")
	assert.Contains(t, md, "第 2/3 次提醒")

	// seq<=0 不加尾注（gate 读库失败降级路径）
	md0 := QueryFailedMarkdown("站A", "boom", 0)
	assert.NotContains(t, md0, "次提醒")

	// 4 类都带尾注
	assert.Contains(t, CaptchaMarkdown("站A", "https://x", 1), "第 1/3 次提醒")
	assert.Contains(t, AuthExpiredMarkdown("站A", "https://x", 3), "第 3/3 次提醒")
	assert.Contains(t, QueryFailedMarkdown("站A", "boom", 2), "第 2/3 次提醒")
}

// baseErrorEvent 是报错事件告警的基准入参，各用例按需覆盖单个字段。
func baseErrorEvent() ErrorEventArgs {
	return ErrorEventArgs{
		StationName: "智源业务站",
		Kind:        "public",
		Token:       "—",
		Model:       "gpt-4o",
		Channel:     "Azure-East",
		Content:     "502 bad gateway",
		FirstSeen:   "2026-08-04 14:00:00",
		LastSeen:    "2026-08-04 14:30:00",
		LogCount:    12,
		DetailURL:   "https://ops.example.com/f/errmon/detail?event=3",
		Seq:         1,
	}
}

// TestErrorEventMarkdownCarriesAllFields 验证告警含全部约定字段。
// 这是与需求方逐项确认的内容契约，缺任一项接收方无法判断该找谁处理。
func TestErrorEventMarkdownCarriesAllFields(t *testing.T) {
	md := ErrorEventMarkdown(baseErrorEvent())
	for _, want := range []string{
		"智源业务站", "公共故障", "gpt-4o", "Azure-East", "502 bad gateway",
		"2026-08-04 14:00:00", "2026-08-04 14:30:00", "累计 12 条",
		"https://ops.example.com/f/errmon/detail?event=3",
	} {
		assert.Contains(t, md, want)
	}
}

// TestErrorEventKindText 验证两档位各有独立标识，未知档位如实透出而非静默丢失。
func TestErrorEventKindText(t *testing.T) {
	a := baseErrorEvent()
	assert.Contains(t, ErrorEventMarkdown(a), "🔴 公共故障")

	a.Kind = "user"
	a.Token = "生产令牌"
	md := ErrorEventMarkdown(a)
	assert.Contains(t, md, "🟠 用户侧")
	assert.Contains(t, md, "生产令牌")

	a.Kind = "weird"
	assert.Contains(t, ErrorEventMarkdown(a), "weird")
}

// TestErrorEventTimeLines 验证触发时间行的三种形态：
// 首次==最近折成一行、两者不同分两行、缺失则省略该行（不印 1970）。
func TestErrorEventTimeLines(t *testing.T) {
	a := baseErrorEvent()
	a.LastSeen = a.FirstSeen
	md := ErrorEventMarkdown(a)
	assert.Contains(t, md, "触发时间：2026-08-04 14:00:00")
	assert.NotContains(t, md, "首次触发", "只触发一次不该分两行")

	a = baseErrorEvent()
	md = ErrorEventMarkdown(a)
	assert.Contains(t, md, "首次触发")
	assert.Contains(t, md, "最近触发")

	a.FirstSeen, a.LastSeen = "", ""
	md = ErrorEventMarkdown(a)
	assert.NotContains(t, md, "触发", "时间缺失应省略该行")
	assert.Contains(t, md, "智源业务站", "其余字段仍在")
}

// TestErrorEventThrottleFooter 验证收敛尾注随次序变化，越界（含 gate 降级的 0）不加。
func TestErrorEventThrottleFooter(t *testing.T) {
	a := baseErrorEvent()
	a.Seq = 1
	assert.Contains(t, ErrorEventMarkdown(a), "首次上报")
	a.Seq = 2
	assert.Contains(t, ErrorEventMarkdown(a), "第 2 报")
	a.Seq = 3
	assert.Contains(t, ErrorEventMarkdown(a), "第 3 报")

	// seq 越界不加尾注。断言「不再重发」而非「报」——后者在标题「报错事件告警」里就有。
	a.Seq = 0
	assert.NotContains(t, ErrorEventMarkdown(a), "不再重发", "gate 降级路径不加尾注")
	a.Seq = 4
	assert.NotContains(t, ErrorEventMarkdown(a), "不再重发")
}
