package ratio_setting

import (
	"strings"
	"testing"
)

func resetDynamicPricing() {
	dynamicPricingMap.Clear()
}

// ---- 命中逻辑 ----------------------------------------------------------------

func TestMatchDynamicPricingTier_FirstTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"gemini-2.5-pro":{"model":"gemini-2.5-pro","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	tier, idx, overflow, hit := MatchDynamicPricingTier("gemini-2.5-pro", 100_000)
	if !hit || overflow || idx != 0 || tier.InputRatio != 1 {
		t.Fatalf("expect tier0 hit, got idx=%d overflow=%v tier=%+v", idx, overflow, tier)
	}
}

func TestMatchDynamicPricingTier_BoundaryLowZero(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	_, idx, _, hit := MatchDynamicPricingTier("m", 0)
	if !hit || idx != 0 {
		t.Fatalf("expect idx=0 at promptTokens=0, got idx=%d hit=%v", idx, hit)
	}
}

func TestMatchDynamicPricingTier_BoundaryHighOfTier0(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	_, idx, _, hit := MatchDynamicPricingTier("m", 256_000)
	if !hit || idx != 0 {
		t.Fatalf("expect idx=0 at boundary max, got idx=%d hit=%v", idx, hit)
	}
}

func TestMatchDynamicPricingTier_BoundaryLowOfTier1(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	tier, idx, _, hit := MatchDynamicPricingTier("m", 256_001)
	if !hit || idx != 1 || tier.InputRatio != 4 {
		t.Fatalf("expect idx=1 InputRatio=4, got idx=%d tier=%+v", idx, tier)
	}
}

func TestMatchDynamicPricingTier_SecondTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	_, idx, _, hit := MatchDynamicPricingTier("m", 900_000)
	if !hit || idx != 1 {
		t.Fatalf("expect idx=1, got idx=%d hit=%v", idx, hit)
	}
}

func TestMatchDynamicPricingTier_Overflow(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	tier, idx, overflow, hit := MatchDynamicPricingTier("m", 2_000_000)
	if !hit || !overflow || idx != 1 || tier.InputRatio != 4 {
		t.Fatalf("expect overflow top tier, got idx=%d overflow=%v tier=%+v", idx, overflow, tier)
	}
}

func TestMatchDynamicPricingTier_InfinityTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":-1,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	tier, idx, overflow, hit := MatchDynamicPricingTier("m", 2_000_000)
	if !hit || overflow || idx != 1 || tier.InputRatio != 4 {
		t.Fatalf("expect inf tier no overflow, got idx=%d overflow=%v tier=%+v", idx, overflow, tier)
	}
}

func TestMatchDynamicPricingTier_SingleInfinityTier(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":-1,"input_ratio":2,"output_ratio":2}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("single inf tier should be legal, got err: %v", err)
	}
	_, idx, overflow, hit := MatchDynamicPricingTier("m", 5_000_000)
	if !hit || overflow || idx != 0 {
		t.Fatalf("expect idx=0 hit no overflow, got idx=%d hit=%v overflow=%v", idx, hit, overflow)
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
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[]}}`)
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
	// 乱序输入，normalize 应按 min 升序排序，+∞ 档排到最后
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4},{"min_input_tokens":1000001,"max_input_tokens":-1,"input_ratio":8,"output_ratio":8},{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
	_, idx, _, hit := MatchDynamicPricingTier("m", 100_000)
	if !hit || idx != 0 {
		t.Fatalf("after sort, 100k should hit idx=0, got idx=%d", idx)
	}
	_, idx, _, _ = MatchDynamicPricingTier("m", 500_000)
	if idx != 1 {
		t.Fatalf("after sort, 500k should hit idx=1, got idx=%d", idx)
	}
	_, idx, overflow, _ := MatchDynamicPricingTier("m", 5_000_000)
	if idx != 2 || overflow {
		t.Fatalf("after sort, 5M should hit inf tier idx=2, got idx=%d overflow=%v", idx, overflow)
	}
}

func TestMatchDynamicPricingTier_WithFormatMatching(t *testing.T) {
	resetDynamicPricing()
	json := `{"gpt-4-gizmo-*":{"model":"gpt-4-gizmo-*","tiers":[{"min_input_tokens":0,"max_input_tokens":100000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":100001,"max_input_tokens":-1,"input_ratio":3,"output_ratio":3}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("load err: %v", err)
	}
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
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":100,"input_ratio":1,"output_ratio":1}]}}`)
	if !HasDynamicPricing("m") {
		t.Fatalf("expect true after load")
	}
}

func TestLowerBoundOfTier(t *testing.T) {
	resetDynamicPricing()
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":256000,"input_ratio":1,"output_ratio":1},{"min_input_tokens":256001,"max_input_tokens":1000000,"input_ratio":4,"output_ratio":4}]}}`)
	if lb := LowerBoundOfTier("m", 0); lb != 0 {
		t.Fatalf("tier0 lower=0, got %d", lb)
	}
	if lb := LowerBoundOfTier("m", 1); lb != 256_001 {
		t.Fatalf("tier1 lower=256001, got %d", lb)
	}
}

// ---- 衔接校验（零空洞、零重叠） ----------------------------------------------

func TestValidate_Legal3Tiers(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":10,"input_ratio":1,"output_ratio":1},{"min_input_tokens":11,"max_input_tokens":200,"input_ratio":2,"output_ratio":2},{"min_input_tokens":201,"max_input_tokens":-1,"input_ratio":4,"output_ratio":4}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("expect legal, got err: %v", err)
	}
}

func TestValidate_FirstTierMinNotZero(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":1,"max_input_tokens":10,"input_ratio":1,"output_ratio":1}]}}`
	err := UpdateDynamicPricingByJSONString(json)
	if err == nil || !strings.Contains(err.Error(), "第 0 档") {
		t.Fatalf("expect error about first tier min=0, got: %v", err)
	}
}

func TestValidate_Gap(t *testing.T) {
	resetDynamicPricing()
	// 空洞：[0,10] + [12,20]
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":10,"input_ratio":1,"output_ratio":1},{"min_input_tokens":12,"max_input_tokens":20,"input_ratio":2,"output_ratio":2}]}}`
	err := UpdateDynamicPricingByJSONString(json)
	if err == nil || !strings.Contains(err.Error(), "相邻档区间不连续") {
		t.Fatalf("expect gap error, got: %v", err)
	}
}

func TestValidate_Overlap(t *testing.T) {
	resetDynamicPricing()
	// 重叠：[0,10] + [10,20]
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":10,"input_ratio":1,"output_ratio":1},{"min_input_tokens":10,"max_input_tokens":20,"input_ratio":2,"output_ratio":2}]}}`
	err := UpdateDynamicPricingByJSONString(json)
	if err == nil || !strings.Contains(err.Error(), "相邻档区间不连续") {
		t.Fatalf("expect overlap error, got: %v", err)
	}
}

func TestValidate_MinGreaterThanMax(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":10,"input_ratio":1,"output_ratio":1},{"min_input_tokens":11,"max_input_tokens":5,"input_ratio":2,"output_ratio":2}]}}`
	err := UpdateDynamicPricingByJSONString(json)
	if err == nil || !strings.Contains(err.Error(), "min_input_tokens 不能大于 max_input_tokens") {
		t.Fatalf("expect min>max error, got: %v", err)
	}
}

func TestValidate_InfinityNotLast(t *testing.T) {
	resetDynamicPricing()
	// -1 在非最后一档。normalize 会把 -1 排到最后，因此为了触发该错误，我们让它排完序后仍然违规：
	// 用两个 +∞ 档是不可能的，但 normalize 后只要第一个含 -1 会排到末尾。
	// 这里构造排序后仍违规的场景：第 0 档 max=-1，后续又有有限档 → 排序后 -1 到末尾，反而合法。
	// 所以真正能触发「-1 不在末尾」的是 validate 阶段直接拿到 raw 顺序之前的 normalize 结果。
	// 使用 min 倒置让 -1 被排到非末尾：min=-1 是非法的；改用 min 相同场景不可行。
	// 综上，normalize 保证 -1 一定在末尾，因此这条分支通过相邻档 prevMax==-1 来命中。
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":-1,"input_ratio":1,"output_ratio":1},{"min_input_tokens":100,"max_input_tokens":200,"input_ratio":2,"output_ratio":2}]}}`
	err := UpdateDynamicPricingByJSONString(json)
	if err == nil || !strings.Contains(err.Error(), "-1") {
		t.Fatalf("expect error about -1 only in last tier, got: %v", err)
	}
}

func TestValidate_SingleTierZeroToInfinityIsLegal(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":-1,"input_ratio":1,"output_ratio":1}]}}`
	if err := UpdateDynamicPricingByJSONString(json); err != nil {
		t.Fatalf("single [0, +∞] tier should be legal, got err: %v", err)
	}
}

func TestValidate_NegativeMin(t *testing.T) {
	resetDynamicPricing()
	json := `{"m":{"model":"m","tiers":[{"min_input_tokens":-5,"max_input_tokens":10,"input_ratio":1,"output_ratio":1}]}}`
	err := UpdateDynamicPricingByJSONString(json)
	if err == nil || !strings.Contains(err.Error(), "min_input_tokens 必须 \u003e= 0") {
		t.Fatalf("expect negative min error, got: %v", err)
	}
}

func TestUpdateDynamicPricingByJSONString_InvalidJSON(t *testing.T) {
	resetDynamicPricing()
	_ = UpdateDynamicPricingByJSONString(`{"m":{"model":"m","tiers":[{"min_input_tokens":0,"max_input_tokens":100,"input_ratio":1,"output_ratio":1}]}}`)
	if err := UpdateDynamicPricingByJSONString(`not-a-json`); err == nil {
		t.Fatalf("expect err on invalid json")
	}
}
