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
	_ = ratio_setting.UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`)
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

func TestApplyDynamicPricing_HitSecondTier(t *testing.T) {
	_ = ratio_setting.UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`)
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, 500_000, &mr, &cr)
	if hit == nil || hit.TierIndex != 1 {
		t.Fatalf("expect tier1, got %+v", hit)
	}
	// modelRatio' = 3 * 4 = 12, completionRatio' = 6 * (4/4) = 6
	if mr != 12.0 || cr != 6.0 {
		t.Fatalf("tier1 expect mr=12 cr=6, got mr=%v cr=%v", mr, cr)
	}
}

func TestApplyDynamicPricing_AsymmetricRatio(t *testing.T) {
	// InputRatio=2, OutputRatio=3 → completionRatio' = base * 1.5
	_ = ratio_setting.UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":-1,"input_ratio":2,"output_ratio":3}]}}`)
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
	_ = ratio_setting.UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`)
	c := newTestContext()
	info := &relaycommon.RelayInfo{OriginModelName: "m"}
	mr, cr := 3.0, 6.0
	hit := applyDynamicPricing(c, info, 2_000_000, &mr, &cr)
	if hit == nil || !hit.Overflow || hit.TierIndex != 1 {
		t.Fatalf("expect overflow top tier, got %+v", hit)
	}
}

func TestApplyDynamicPricing_InvalidInputRatio(t *testing.T) {
	_ = ratio_setting.UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":-1,"input_ratio":0,"output_ratio":1}]}}`)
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
	if s == "" || !containsStr(s, "超档兜底") {
		t.Fatalf("overflow suffix should include 超档兜底, got %q", s)
	}
}

func TestBuildDynamicPricingSuffix_InfinityUpper(t *testing.T) {
	pd := types_PriceDataWithHit(2, 1000001, -1, 8, 8, false)
	s := BuildDynamicPricingSuffix(pd)
	if !containsStr(s, "+∞") {
		t.Fatalf("infinity tier should render +∞, got %q", s)
	}
}

// ---- test helpers ---------------------------------------------------------

func containsStr(s, sub string) bool {
	return strings.Contains(s, sub)
}
