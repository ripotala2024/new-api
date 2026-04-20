package ratio_setting

import (
	"sort"

	"github.com/QuantumNous/new-api/types"
)

// DynamicPricingTier 描述一档阶梯定价。
// 档位区间采用「左开右闭」的惯例：
//   - 第 0 档：[0, Tiers[0].MaxInputTokens]
//   - 第 i 档（i>0）：(Tiers[i-1].MaxInputTokens, Tiers[i].MaxInputTokens]
//
// 最后一档的 MaxInputTokens 若为 0 或 -1，代表 +∞（兜底档）。
type DynamicPricingTier struct {
	MaxInputTokens int     `json:"max_input_tokens"` // 本档上限（含），0/-1 表示 +∞
	InputRatio     float64 `json:"input_ratio"`      // 相对基础价的输入倍率
	OutputRatio    float64 `json:"output_ratio"`     // 相对基础价的输出倍率
}

// DynamicPricingRule 一个模型的完整阶梯定价规则。
type DynamicPricingRule struct {
	Model string               `json:"model"`
	Tiers []DynamicPricingTier `json:"tiers"`
}

// dynamicPricingMap: 模型名 → 规则。仅当模型显式配置阶梯时才存在条目。
var dynamicPricingMap = types.NewRWMap[string, DynamicPricingRule]()

// DynamicPricingOptionKey 与 common.OptionMap / options 表中使用的键名一致。
const DynamicPricingOptionKey = "DynamicPricing"

// DynamicPricing2JSONString 序列化当前规则集合为 JSON 字符串。
func DynamicPricing2JSONString() string {
	return dynamicPricingMap.MarshalJSONString()
}

// UpdateDynamicPricingByJSONString 反序列化 JSON 字符串并回填排序，失败时旧规则保留。
// 注意：normalize 必须在 LoadFromJsonString 之后、锁外执行，否则会触发
// sync.RWMutex 的重入死锁（回调内 ReadAll/Set 会再次抢同一把写锁）。
func UpdateDynamicPricingByJSONString(jsonStr string) error {
	if err := types.LoadFromJsonString(dynamicPricingMap, jsonStr); err != nil {
		return err
	}
	normalizeDynamicPricing()
	InvalidateExposedDataCache()
	return nil
}

// GetDynamicPricingCopy 返回规则 map 的副本，用于管理后台展示 / 导出。
func GetDynamicPricingCopy() map[string]DynamicPricingRule {
	return dynamicPricingMap.ReadAll()
}

// normalizeDynamicPricing 对所有规则的 tiers 做一次排序：
//   - 有限档按 MaxInputTokens 升序；
//   - +∞ 档（0/-1）始终排到最后。
func normalizeDynamicPricing() {
	for model, rule := range dynamicPricingMap.ReadAll() {
		tiers := make([]DynamicPricingTier, len(rule.Tiers))
		copy(tiers, rule.Tiers)
		sort.SliceStable(tiers, func(i, j int) bool {
			li, lj := tiers[i].MaxInputTokens, tiers[j].MaxInputTokens
			if li <= 0 {
				return false
			}
			if lj <= 0 {
				return true
			}
			return li < lj
		})
		rule.Tiers = tiers
		dynamicPricingMap.Set(model, rule)
	}
}

// HasDynamicPricing 快速判断模型是否配置了有效的动态定价规则。
// 规则存在但 tiers 为空时返回 false。
func HasDynamicPricing(model string) bool {
	name := FormatMatchingModelName(model)
	rule, ok := dynamicPricingMap.Get(name)
	if !ok {
		return false
	}
	return len(rule.Tiers) > 0
}

// MatchDynamicPricingTier 根据 promptTokens 命中档位。
//
//   - 未配置规则或 tiers 为空：hit=false。
//   - 命中正常档位：hit=true, overflow=false。
//   - promptTokens 超出所有有限档且无 +∞ 档：按最高档兜底，overflow=true, hit=true。
//
// tierIndex 从 0 开始，便于日志与 PriceData 展示。
func MatchDynamicPricingTier(model string, promptTokens int) (tier DynamicPricingTier, tierIndex int, overflow bool, hit bool) {
	name := FormatMatchingModelName(model)
	rule, ok := dynamicPricingMap.Get(name)
	if !ok || len(rule.Tiers) == 0 {
		return DynamicPricingTier{}, -1, false, false
	}
	for i, t := range rule.Tiers {
		upper := t.MaxInputTokens
		if upper <= 0 { // +∞ 档
			return t, i, false, true
		}
		if promptTokens <= upper {
			return t, i, false, true
		}
	}
	// 超出所有有限档且未配置 +∞ 档 → 最高档兜底（最贵价格）
	lastIdx := len(rule.Tiers) - 1
	return rule.Tiers[lastIdx], lastIdx, true, true
}

// LowerBoundOfTier 返回指定档位的闭区间下界：
//   - 第 0 档为 0；
//   - 第 i 档（i>0）为前一档 MaxInputTokens + 1（前一档为 +∞ 时返回 -1，理论不可达）。
func LowerBoundOfTier(model string, tierIndex int) int {
	if tierIndex <= 0 {
		return 0
	}
	name := FormatMatchingModelName(model)
	rule, ok := dynamicPricingMap.Get(name)
	if !ok || tierIndex >= len(rule.Tiers) {
		return 0
	}
	prev := rule.Tiers[tierIndex-1].MaxInputTokens
	if prev <= 0 {
		return -1
	}
	return prev + 1
}
