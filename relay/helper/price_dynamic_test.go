package helper

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func newTestContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	return c
}

// 通用两档规则：[0,256000] + [256001,1000000]
const twoTierJSON = `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`

func TestApplyDynamicPricing_NotConfigured(t *testing.T) {
	_ = ratio_setting.UpdateDynamicPricingByJSONString(`{}`)
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "not-configured"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 100, &mr, &cr)
	if hit != nil || mr != 3.0 || cr != 6.0 {
		t.Fatalf("no rule should keep ratios, got hit=%v mr=%v cr=%v", hit, mr, cr)
	}
}

func TestApplyDynamicPricing_HitFirstTier(t *testing.T) {
	if err := ratio_setting.UpdateDynamicPricingByJSONString(twoTierJSON); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 100_000, &mr, &cr)
	if hit == nil || hit.TierIndex != 0 {
		t.Fatalf("expect tier0 hit, got %+v", hit)
	}
	if mr != 3.0 || cr != 6.0 {
		t.Fatalf("tier0 in=1 out=1 should keep ratios, got mr=%v cr=%v", mr, cr)
	}
}

func TestApplyDynamicPricing_HitAtZero(t *testing.T) {
	// 边界：promptTokens=0 应命中第 0 档
	if err := ratio_setting.UpdateDynamicPricingByJSONString(twoTierJSON); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 0, &mr, &cr)
	if hit == nil || hit.TierIndex != 0 || hit.LowerBound != 0 {
		t.Fatalf("expect tier0 lower=0, got %+v", hit)
	}
}

func TestApplyDynamicPricing_HitAtUpperBoundary(t *testing.T) {
	// 边界：promptTokens 恰等于第 0 档 max_input_tokens → 命中第 0 档
	if err := ratio_setting.UpdateDynamicPricingByJSONString(twoTierJSON); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 256_000, &mr, &cr)
	if hit == nil || hit.TierIndex != 0 {
		t.Fatalf("256000 should hit tier0, got %+v", hit)
	}
}

func TestApplyDynamicPricing_HitAtLowerBoundaryOfNext(t *testing.T) {
	// 边界：promptTokens 恰等于第 1 档 min_input_tokens → 命中第 1 档
	if err := ratio_setting.UpdateDynamicPricingByJSONString(twoTierJSON); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 256_001, &mr, &cr)
	if hit == nil || hit.TierIndex != 1 {
		t.Fatalf("256001 should hit tier1, got %+v", hit)
	}
	if mr != 12.0 || cr != 6.0 {
		t.Fatalf("tier1 expect mr=12 cr=6, got mr=%v cr=%v", mr, cr)
	}
}

func TestApplyDynamicPricing_AsymmetricRatio(t *testing.T) {
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":-1,"input_ratio":2,"output_ratio":3}]}}`
	if err := ratio_setting.UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 10, &mr, &cr)
	if hit == nil {
		t.Fatalf("expect hit")
	}
	if mr != 6.0 {
		t.Fatalf("expect mr=6, got %v", mr)
	}
	if cr != 9.0 {
		t.Fatalf("expect cr=9 (base 6 * 1.5), got %v", cr)
	}
}

func TestApplyDynamicPricing_Overflow(t *testing.T) {
	if err := ratio_setting.UpdateDynamicPricingByJSONString(twoTierJSON); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 2_000_000, &mr, &cr)
	if hit == nil || !hit.Overflow || hit.TierIndex != 1 {
		t.Fatalf("expect overflow top tier, got %+v", hit)
	}
}

func TestApplyDynamicPricing_InfinityTierHit(t *testing.T) {
	// +∞ 档命中：不应产生 overflow，UpperBound 应为 -1
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":100,"input_ratio":1,"output_ratio":1},{"min_input_tokens":101,"max_input_tokens":-1,"input_ratio":4,"output_ratio":4}]}}`
	if err := ratio_setting.UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 5_000_000, &mr, &cr)
	if hit == nil || hit.TierIndex != 1 || hit.Overflow {
		t.Fatalf("expect inf tier hit no overflow, got %+v", hit)
	}
	if hit.UpperBound != -1 {
		t.Fatalf("expect UpperBound=-1 for +∞ tier, got %d", hit.UpperBound)
	}
}

func TestApplyDynamicPricing_InvalidInputRatio(t *testing.T) {
	// input_ratio=0 是非法倍率，应被 applyDynamicPricing 跳过。
	// 为了绕过 validate 强制要求 input_ratio > 0 的语义（validate 只检查衔接，不检查 ratio），
	// 这里测试 applyDynamicPricing 自己的防御。
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":-1,"input_ratio":0,"output_ratio":1}]}}`
	if err := ratio_setting.UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, info.OriginModelName, 10, &mr, &cr)
	if hit != nil || mr != 3.0 || cr != 6.0 {
		t.Fatalf("invalid ratio should skip, got hit=%v mr=%v cr=%v", hit, mr, cr)
	}
}

// BuildDynamicPricingSuffix 的用例随函数迁到
// service/dynamic_pricing_log_test.go（本包 import service 会成环）。
