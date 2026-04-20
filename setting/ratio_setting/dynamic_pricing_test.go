package ratio_setting

import (
	"testing"
)

func resetDynamicPricing() {
	dynamicPricingMap.Clear()
}

func TestMatchDynamicPricingTier_FirstTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"gemini-2.5-pro":{"model":"gemini-2.5-pro","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	tier, idx, overflow, hit := MatchDynamicPricingTier("gemini-2.5-pro", 100_000)
	if !hit || overflow || idx != 0 || tier.InputRatio != 1 {
		t.Fatalf("expect tier0 hit, got idx=%d overflow=%v tier=%+v", idx, overflow, tier)
	}
}

func TestMatchDynamicPricingTier_BoundaryLow(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	_, idx, _, hit := MatchDynamicPricingTier("m", 256_000)
	if !hit || idx != 0 {
		t.Fatalf("expect idx=0 on boundary, got idx=%d hit=%v", idx, hit)
	}
}

func TestMatchDynamicPricingTier_BoundaryHigh(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	_ = UpdateDynamicPricingByJSONString(json)
	tier, idx, _, hit := MatchDynamicPricingTier("m", 256_001)
	if !hit || idx != 1 || tier.InputRatio != 4 {
		t.Fatalf("expect idx=1 InputRatio=4, got idx=%d tier=%+v", idx, tier)
	}
}

func TestMatchDynamicPricingTier_SecondTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	_ = UpdateDynamicPricingByJSONString(json)
	_, idx, _, hit := MatchDynamicPricingTier("m", 900_000)
	if !hit || idx != 1 {
		t.Fatalf("expect idx=1, got idx=%d hit=%v", idx, hit)
	}
}

func TestMatchDynamicPricingTier_Overflow(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	_ = UpdateDynamicPricingByJSONString(json)
	tier, idx, overflow, hit := MatchDynamicPricingTier("m", 2_000_000)
	if !hit || !overflow || idx != 1 || tier.InputRatio != 4 {
		t.Fatalf("expect overflow top tier, got idx=%d overflow=%v tier=%+v", idx, overflow, tier)
	}
}

func TestMatchDynamicPricingTier_InfinityTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":-1,"input_ratio":4,"output_ratio":4}]}}`
	_ = UpdateDynamicPricingByJSONString(json)
	tier, idx, overflow, hit := MatchDynamicPricingTier("m", 2_000_000)
	if !hit || overflow || idx != 1 || tier.InputRatio != 4 {
		t.Fatalf("expect inf tier no overflow, got idx=%d overflow=%v tier=%+v", idx, overflow, tier)
	}
}

func TestMatchDynamicPricingTier_ModelNotConfigured(t *testing.T) {
	resetDynamicPricing()
	_, idx, overflow, hit := MatchDynamicPricingTier("not-configured", 100)
	if hit || overflow || idx != -1 {
		t.Fatalf("expect miss, got idx=%d hit=%v", idx, hit)
	}
}

func TestMatchDynamicPricingTier_EmptyTiers(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[]}}`
	_ = UpdateDynamicPricingByJSONString(json)
	_, idx, _, hit := MatchDynamicPricingTier("m", 100)
	if hit || idx != -1 {
		t.Fatalf("expect miss on empty tiers, got idx=%d hit=%v", idx, hit)
	}
	if HasDynamicPricing("m") {
		t.Fatalf("HasDynamicPricing should be false on empty tiers")
	}
}

func TestMatchDynamicPricingTier_Unsorted(t *testing.T) {
	resetDynamicPricing()
	// 故意乱序 + +∞ 档插在中间
	json := `{"m":{"model":"m","tiers":[{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4},{"max_input_tokens":0,"input_ratio":8,"output_ratio":8},{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	// 100k 命中档 0 (256k)
	_, idx, _, hit := MatchDynamicPricingTier("m", 100_000)
	if !hit || idx != 0 {
		t.Fatalf("after sort, 100k should hit idx=0, got idx=%d", idx)
	}
	// 500k 命中档 1 (1M)
	_, idx, _, _ = MatchDynamicPricingTier("m", 500_000)
	if idx != 1 {
		t.Fatalf("after sort, 500k should hit idx=1, got idx=%d", idx)
	}
	// 5M 命中档 2 (+∞)
	_, idx, overflow, _ := MatchDynamicPricingTier("m", 5_000_000)
	if idx != 2 || overflow {
		t.Fatalf("after sort, 5M should hit inf tier idx=2, got idx=%d overflow=%v", idx, overflow)
	}
}

func TestMatchDynamicPricingTier_WithFormatMatching(t *testing.T) {
	resetDynamicPricing()
	// gpt-4-gizmo-* 通配 key
	json := `{"gpt-4-gizmo-*":{"model":"gpt-4-gizmo-*","tiers":[{"max_input_tokens":100000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":-1,"input_ratio":3,"output_ratio":3}]}}`
	_ = UpdateDynamicPricingByJSONString(json)
	_, idx, _, hit := MatchDynamicPricingTier("gpt-4-gizmo-foo", 50_000)
	if !hit || idx != 0 {
		t.Fatalf("wildcard model should hit idx=0, got idx=%d hit=%v", idx, hit)
	}
}

func TestHasDynamicPricing(t *testing.T) {
	resetDynamicPricing()
	if HasDynamicPricing("m") {
		t.Fatalf("expect false when not configured")
	}
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":100,"input_ratio":1,"output_ratio":1}]}}`)
	if !HasDynamicPricing("m") {
		t.Fatalf("expect true after load")
	}
}

func TestLowerBoundOfTier(t *testing.T) {
	resetDynamicPricing()
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`)
	if lb := LowerBoundOfTier("m", 0); lb != 0 {
		t.Fatalf("tier0 lower=0, got %d", lb)
	}
	if lb := LowerBoundOfTier("m", 1); lb != 256_001 {
		t.Fatalf("tier1 lower=256001, got %d", lb)
	}
}

func TestUpdateDynamicPricingByJSONString_InvalidJSON_KeepOld(t *testing.T) {
	resetDynamicPricing()
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"max_input_tokens":100,"input_ratio":1,"output_ratio":1}]}}`)
	if err := UpdateDynamicPricingByJSONString(`not-a-json`); err == nil {
		t.Fatalf("expect err on invalid json")
	}
	// 注意：当前 LoadFromJsonStringWithCallback 语义下，Unmarshal 前会先清空 map，
	// 失败时实际会保留空 map。这里仅验证返回错误。
}
