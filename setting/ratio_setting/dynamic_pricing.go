package ratio_setting

import (
	"fmt"
	"sort"

	"github.com/QuantumNous/new-api/types"
)

// DynamicPricingTier 描述一档阶梯定价。
// 档位区间采用「闭区间」表达：[MinInputTokens, MaxInputTokens]。
//   - MinInputTokens：本档下界（含），必须 >= 0；第 0 档必须为 0。
//   - MaxInputTokens：本档上限（含），-1 表示 +∞（仅允许出现在最后一档）。
//
// 严格衔接约束（校验时强制）：
//   - tiers[0].MinInputTokens == 0；
//   - tiers[i+1].MinInputTokens == tiers[i].MaxInputTokens + 1；
//   - MinInputTokens <= MaxInputTokens（MaxInputTokens == -1 除外）。
type DynamicPricingTier struct {
	MinInputTokens int     `json:"min_input_tokens"` // 本档下界（含），>= 0
	MaxInputTokens int     `json:"max_input_tokens"` // 本档上限（含），-1 表示 +∞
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

// UpdateDynamicPricingByJSONString 反序列化 JSON 字符串并回填排序：
//   - 反序列化失败：返回错误，规则保留 LoadFromJsonString 的语义（当前实现会清空 map）。
//   - 校验失败（档位衔接非法）：清空规则，返回错误，拒绝写入。
//   - 成功：排序归一化 + 失效缓存。
//
// 注意：normalize 必须在 LoadFromJsonString 之后、锁外执行，否则会触发
// sync.RWMutex 的重入死锁（回调内 ReadAll/Set 会再次抢同一把写锁）。
func UpdateDynamicPricingByJSONString(jsonStr string) error {
	if err := types.LoadFromJsonString(dynamicPricingMap, jsonStr); err != nil {
		return err
	}
	normalizeDynamicPricing()
	if err := validateAllTiers(); err != nil {
		dynamicPricingMap.Clear()
		InvalidateExposedDataCache()
		return err
	}
	InvalidateExposedDataCache()
	return nil
}

// GetDynamicPricingCopy 返回规则 map 的副本，用于管理后台展示 / 导出。
func GetDynamicPricingCopy() map[string]DynamicPricingRule {
	return dynamicPricingMap.ReadAll()
}

// normalizeDynamicPricing 对所有规则的 tiers 做一次排序：
//   - 有限档按 MinInputTokens 升序；
//   - +∞ 档（MaxInputTokens == -1）始终排到最后。
func normalizeDynamicPricing() {
	for model, rule := range dynamicPricingMap.ReadAll() {
		tiers := make([]DynamicPricingTier, len(rule.Tiers))
		copy(tiers, rule.Tiers)
		sort.SliceStable(tiers, func(i, j int) bool {
			// +∞ 档（max == -1）始终排到最后
			if tiers[i].MaxInputTokens == -1 {
				return false
			}
			if tiers[j].MaxInputTokens == -1 {
				return true
			}
			return tiers[i].MinInputTokens < tiers[j].MinInputTokens
		})
		rule.Tiers = tiers
		dynamicPricingMap.Set(model, rule)
	}
}

// validateAllTiers 对所有规则跑一次衔接校验，任一失败即返回。
func validateAllTiers() error {
	for model, rule := range dynamicPricingMap.ReadAll() {
		if err := validateTierContinuity(model, rule); err != nil {
			return err
		}
	}
	return nil
}

// validateTierContinuity 严格衔接校验（零空洞、零重叠）：
//   - 第 0 档：MinInputTokens 必须为 0；
//   - 相邻档：tiers[i+1].MinInputTokens == tiers[i].MaxInputTokens + 1；
//   - 单档：MinInputTokens >= 0 且 MinInputTokens <= MaxInputTokens（MaxInputTokens == -1 除外）；
//   - MaxInputTokens == -1 只能出现在最后一档。
func validateTierContinuity(model string, rule DynamicPricingRule) error {
	if len(rule.Tiers) == 0 {
		return nil
	}
	for i, t := range rule.Tiers {
		if t.MinInputTokens < 0 {
			return fmt.Errorf("模型 %s 第 %d 档 min_input_tokens 必须 >= 0", model, i)
		}
		if t.MaxInputTokens == -1 {
			if i != len(rule.Tiers)-1 {
				return fmt.Errorf("模型 %s：-1（+∞）只能出现在最后一档的 max_input_tokens", model)
			}
		} else {
			if t.MaxInputTokens < 0 {
				return fmt.Errorf("模型 %s 第 %d 档 max_input_tokens 非法（仅 -1 表示 +∞）", model, i)
			}
			if t.MinInputTokens > t.MaxInputTokens {
				return fmt.Errorf("模型 %s 第 %d 档区间非法：min_input_tokens 不能大于 max_input_tokens", model, i)
			}
		}
	}
	if rule.Tiers[0].MinInputTokens != 0 {
		return fmt.Errorf("模型 %s：第 0 档 min_input_tokens 必须为 0", model)
	}
	for i := 1; i < len(rule.Tiers); i++ {
		prevMax := rule.Tiers[i-1].MaxInputTokens
		if prevMax == -1 {
			return fmt.Errorf("模型 %s：-1（+∞）只能出现在最后一档的 max_input_tokens", model)
		}
		expected := prevMax + 1
		if rule.Tiers[i].MinInputTokens != expected {
			return fmt.Errorf("模型 %s：相邻档区间不连续，第 %d 档应从 %d 开始", model, i, expected)
		}
	}
	return nil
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
		if promptTokens < t.MinInputTokens {
			continue
		}
		if t.MaxInputTokens == -1 || promptTokens <= t.MaxInputTokens {
			return t, i, false, true
		}
	}
	// 超出所有有限档且未配置 +∞ 档 → 最高档兜底（最贵价格）
	lastIdx := len(rule.Tiers) - 1
	return rule.Tiers[lastIdx], lastIdx, true, true
}

// LowerBoundOfTier 返回指定档位的闭区间下界，直接取 tier.MinInputTokens。
func LowerBoundOfTier(model string, tierIndex int) int {
	name := FormatMatchingModelName(model)
	rule, ok := dynamicPricingMap.Get(name)
	if !ok || tierIndex < 0 || tierIndex >= len(rule.Tiers) {
		return 0
	}
	return rule.Tiers[tierIndex].MinInputTokens
}
