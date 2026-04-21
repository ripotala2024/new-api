package helper

import (
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func types_PriceDataNil() types.PriceData {
	return types.PriceData{}
}

func types_PriceDataWithHit(tierIdx, lower, upper int, in, out float64, overflow bool) types.PriceData {
	return types.PriceData{
		DynamicPricing: &types.DynamicPricingHit{
			TierIndex:   tierIdx,
			LowerBound:  lower,
			UpperBound:  upper,
			InputRatio:  in,
			OutputRatio: out,
			Overflow:    overflow,
		},
	}
}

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
	hit := applyDynamicPricing(c, info, 100, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 100_000, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 0, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 256_000, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 256_001, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 10, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 2_000_000, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 5_000_000, &mr, &cr)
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
	hit := applyDynamicPricing(c, info, 10, &mr, &cr)
	if hit != nil || mr != 3.0 || cr != 6.0 {
		t.Fatalf("invalid ratio should skip, got hit=%v mr=%v cr=%v", hit, mr, cr)
	}
}

func TestBuildDynamicPricingSuffix_Nil(t *testing.T) {
	if s := BuildDynamicPricingSuffix(types_PriceDataNil()); s != "" {
		t.Fatalf("nil DynamicPricing should return empty suffix, got %q", s)
	}
}

func TestBuildDynamicPricingSuffix_Hit(t *testing.T) {
	pd := types_PriceDataWithHit(1, 256001, 1000000, 4, 4, false)
	s := BuildDynamicPricingSuffix(pd)
	if s == "" {
		t.Fatalf("expect non-empty")
	}
}

func TestBuildDynamicPricingSuffix_Overflow(t *testing.T) {
	pd := types_PriceDataWithHit(1, 256001, 1000000, 4, 4, true)
	s := BuildDynamicPricingSuffix(pd)
	if s == "" || !strings.Contains(s, "超档兜底") {
		t.Fatalf("overflow suffix should include 超档兜底, got %q", s)
	}
}

func TestBuildDynamicPricingSuffix_InfinityUpper(t *testing.T) {
	pd := types_PriceDataWithHit(2, 1000001, -1, 8, 8, false)
	s := BuildDynamicPricingSuffix(pd)
	if !strings.Contains(s, "+∞") {
		t.Fatalf("infinity tier should render +∞, got %q", s)
	}
}
