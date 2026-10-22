package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestAuditContentEN_TokenQuota 锁定令牌余额调整审计文案的可读性契约：
// 必须含令牌名、ID、调整量、调整前后余额，且金额不带重复的「额度」后缀
// （params 由 FormatQuota 生成而非 LogQuota）。
func TestAuditContentEN_TokenQuota(t *testing.T) {
	params := map[string]interface{}{
		"id":    3,
		"name":  "test",
		"quota": "＄100.000000",
		"from":  "＄-0.009074",
		"to":    "＄99.990926",
	}

	add := auditContentEN("token.quota_add", params)
	assert.Equal(t, "令牌「test」(ID: 3) 增加额度 ＄100.000000，余额 ＄-0.009074 → ＄99.990926", add)
	assert.NotContains(t, add, "额度 ＄100.000000 额度", "金额不应带重复后缀")

	sub := auditContentEN("token.quota_subtract", params)
	assert.Contains(t, sub, "扣减额度")
	assert.Contains(t, sub, "(ID: 3)")
	assert.Contains(t, sub, "→")
}
