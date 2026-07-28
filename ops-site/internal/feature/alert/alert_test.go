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
