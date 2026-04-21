# 模型动态定价（按输入 Token 阶梯计费）设计文档

> 创建日期：2026-04-20
> 作者：new-api 核心维护者
> 状态：Draft

---

## 1. 背景与现状

### 1.1 现状

当前系统的模型计费由 [setting/ratio_setting/ratio.go](../../setting/ratio_setting/ratio.go) 与 [setting/ratio_setting/model_ratio.go](../../setting/ratio_setting/model_ratio.go) 驱动，核心函数是：

```go
func GetModelRatio(name string) (float64, bool, string)
```

它通过 `modelRatioMap`（底层为 `types.RWMap[string, float64]`）按模型名查一个 **单点** 的 `ModelRatio`。该倍率在 [relay/helper/price.go](../../relay/helper/price.go) 的 `ModelPriceHelper` 中被组装成 `types.PriceData`，再由 `service/text_quota.go` 等结算路径消费：

```
GetModelPrice ──┐
                ├──► ModelPriceHelper ──► types.PriceData ──► service/text_quota.go
GetModelRatio ──┘                                      ──► service/quota.go（logContent）
```

**缺陷**：`GetModelRatio` 只能返回一个标量，无法表达「同一模型在不同 prompt token 区间使用不同倍率」的定价模型。

### 1.2 需求样例

部分上游（如 Gemini 2.5 Pro / 某些长上下文模型）对 `prompt tokens` 做 **阶梯计费**：不同档位的 input / output 同时改变价格。

**样例 A（基础价）：**

| 输入 Token 区间 | 输入倍率 | 输出倍率 | 输入价格 | 输出价格 |
| --- | --- | --- | --- | --- |
| `[0, 256000]` | `1x` | `1x` | ⚡6.000 / 1M | ⚡36.000 / 1M |
| `(256000, 1000000]` | `4x` | `4x` | ⚡24.000 / 1M | ⚡144.000 / 1M |

**样例 B（基础价减半变体）：**

| 输入 Token 区间 | 输入倍率 | 输出倍率 | 输入价格 | 输出价格 |
| --- | --- | --- | --- | --- |
| `[0, 256000]` | `1x` | `1x` | ⚡3.000 / 1M | ⚡18.000 / 1M |
| `(256000, 1000000]` | `4x` | `4x` | ⚡12.000 / 1M | ⚡72.000 / 1M |

关键观察：

1. 同一模型可能有 **多档**（本样例是 2 档，设计上需支持 N 档）。
2. 同一档内 input / output 恰好取相同倍率，但 **设计上必须允许两者独立配置**，避免未来需求反复返工。
3. 档位命中以 **prompt/input token 数** 为准，与 completion tokens 数量无关。
4. 超出最高档（如 `>1_000_000`）本次 **不在考虑范围**，但设计上必须给出明确的兜底行为，不能静默崩溃。

### 1.3 与既有 tier（推理强度后缀）方案的关系

本项目在 [setting/ratio_setting/compact_suffix.go](../../setting/ratio_setting/compact_suffix.go) 及相关路径中存在一个 **tier** 机制，用于处理 `-max / -high / -medium / -low / -minimal` 后缀派生的 **推理强度变体** 定价（例如 `claude-opus-4-6-max`、`o3-mini-high`）。

**明确声明：本方案与 tier 机制完全正交，不要混为一谈。**

| 维度 | tier（推理强度） | 动态定价（本方案） |
| --- | --- | --- |
| 触发条件 | 模型名包含 `-max/-high/-medium/-low/-minimal` 后缀 | prompt token 数落入某个配置区间 |
| 配置粒度 | 每个后缀一个 Multiplier | 每个模型一组有序 Tiers |
| 生效点 | `GetModelRatio` 内部按后缀解析 | `ModelPriceHelper` 内按 promptTokens 覆盖 |
| 数据结构 | 后缀 → multiplier 映射 | 模型名 → 有序 tier 数组 |

本方案 **禁止** 引用 tier 相关代码路径（例如 `CompactModelSuffix`、`CompactWildcardModelKey`、`handleThinkingBudgetModel`），也不要复用其 `Multiplier` 表结构命名。两类机制如果未来确实需要叠加，请另行开设计文档讨论叠加顺序。

---

## 2. 方案对比

围绕「阶梯定价的覆盖点在哪一层」有三个候选。

### 方案 A：在 `GetModelRatio` 层改造

改签名为 `GetModelRatio(name string, promptTokens int)`，内部判断是否阶梯模型。

| 维度 | 评估 |
| --- | --- |
| 改动面 | 🔴 大。`GetModelRatio` 在整仓被调用 20+ 处（包括 `ContainPriceOrRatio`、`GetModelRatioOrPrice`、UI 暴露、同步脚本等）。 |
| 副作用 | 🔴 重。上游同步（`UpstreamRatioSync`）、管理后台展示、缓存计算等都不持有 promptTokens，强行下沉会产生语义错位。 |
| 与静态 map 的兼容 | 🟢 可在内部做 fallback，但签名变更会波及 `ContainPriceOrRatio` 等纯静态查询。 |
| 得分 | ⭐⭐ |

### 方案 B：在 `ModelPriceHelper` 层覆盖（推荐）

保持 `GetModelRatio` 不变作为「基础价兜底」，在 `ModelPriceHelper` 内按 `promptTokens` 命中动态规则后 **覆盖** `modelRatio` / `completionRatio`。

| 维度 | 评估 |
| --- | --- |
| 改动面 | 🟢 小。`ModelPriceHelper` 是唯一拿到 `promptTokens` 的入口，单点改造即可。 |
| 副作用 | 🟢 极低。静态查询路径（UI 展示、上游同步、`ContainPriceOrRatio`）完全不受影响。 |
| 与静态 map 的兼容 | 🟢 自然兼容：未配置动态规则的模型走原有逻辑，零破坏。 |
| 精确度 | 🟢 `promptTokens` 在此处已通过 `TokenCountMeta` 计算完毕，档位判定准确。 |
| 得分 | ⭐⭐⭐⭐⭐ |

### 方案 C：独立 adaptor 改写

在 `relay/channel/<provider>/adaptor.go` 里为阶梯模型单独接管计费。

| 维度 | 评估 |
| --- | --- |
| 改动面 | 🔴 巨大。需要侵入每一个支持阶梯定价的 provider adaptor，且 adaptor 层本应是「协议翻译层」，掺入计费逻辑破坏职责。 |
| 复用性 | 🔴 差。不同 provider 需各写一套，完全无法复用。 |
| 可观测性 | 🔴 差。结算日志（`logContent`）在 service 层，adaptor 层修改难以贯穿。 |
| 得分 | ⭐ |

### 2.1 结论

**采用方案 B**。核心理由：

1. `ModelPriceHelper` 是 **唯一** 同时持有 `promptTokens` 和 `PriceData` 构造权限的位置。
2. 不改 `GetModelRatio` 签名 → 静态展示、上游同步、批量查询零破坏。
3. 动态规则作为 **覆盖层**，未配置时自然回退到现有逻辑。

---

## 3. 详细设计

### 3.1 数据结构

新增文件：`setting/ratio_setting/dynamic_pricing.go`

```go
package ratio_setting

import (
	"sort"

	"github.com/QuantumNous/new-api/types"
)

// DynamicPricingTier 描述一档阶梯定价。
// 档位区间采用「左开右闭」的惯例：
//   - 第 0 档：[0, Tiers[0].MaxInputTokens]
//   - 第 i 档（i>0）：(Tiers[i-1].MaxInputTokens, Tiers[i].MaxInputTokens]
// 最后一档的 MaxInputTokens 若为 0 或 -1，代表 +∞（兜底档）。
type DynamicPricingTier struct {
	MaxInputTokens int     `json:"max_input_tokens"` // 本档上限（含），0/-1 表示 +∞
	InputRatio     float64 `json:"input_ratio"`      // 相对基础价的输入倍率
	OutputRatio    float64 `json:"output_ratio"`     // 相对基础价的输出倍率（与 CompletionRatio 叠加方式见 3.4）
}

// DynamicPricingRule 一个模型的完整阶梯定价规则。
type DynamicPricingRule struct {
	Model string               `json:"model"`
	Tiers []DynamicPricingTier `json:"tiers"`
}

// dynamicPricingMap: 模型名 → 规则。仅当模型显式配置阶梯时才存在条目。
var dynamicPricingMap = types.NewRWMap[string, DynamicPricingRule]()
```

**设计要点：**

- **独立的 map**：不复用 `modelRatioMap`，避免污染静态查询路径。
- **Tier 按 `MaxInputTokens` 升序**：加载时做一次排序，运行时二分或线性命中均可（档数极小，O(N) 即可）。
- **最后一档的 `MaxInputTokens = 0 或 -1`**：表达 +∞，避免硬编码超大整数。
- **Input / Output 独立**：即便当前样例同倍率，也保留两个字段，未来需求（例如输入翻倍但输出不变）无缝扩展。

### 3.2 持久化与 Option 键

对齐 `ModelRatio2JSONString` / `UpdateModelRatioByJSONString` 的 API 风格：

```go
// Option 表中的键名
const DynamicPricingOptionKey = "DynamicPricing"

// 序列化：Map<model, rule> → JSON 字符串
func DynamicPricing2JSONString() string {
	return dynamicPricingMap.MarshalJSONString()
}

// 反序列化并回填排序
func UpdateDynamicPricingByJSONString(jsonStr string) error {
	return types.LoadFromJsonStringWithCallback(dynamicPricingMap, jsonStr, func() {
		normalizeDynamicPricing()
		InvalidateExposedDataCache()
	})
}

func normalizeDynamicPricing() {
	for model, rule := range dynamicPricingMap.ReadAll() {
		sort.SliceStable(rule.Tiers, func(i, j int) bool {
			// 0/-1（+∞）排到最后
			li, lj := rule.Tiers[i].MaxInputTokens, rule.Tiers[j].MaxInputTokens
			if li <= 0 {
				return false
			}
			if lj <= 0 {
				return true
			}
			return li < lj
		})
		dynamicPricingMap.Set(model, rule)
	}
}
```

加载时机与 `ModelRatio` 保持一致：`InitRatioSettings` 调用点不需要改动；新键由 `model/option.go` 的 option loader 走既有的「load option → call UpdateXxxByJSONString」路径（与 `ModelRatio` 完全对称）。

### 3.3 读路径

仅提供两个对外函数：

```go
// HasDynamicPricing 快速判断是否需要进入阶梯覆盖路径（避免无谓的规则拷贝）。
func HasDynamicPricing(model string) bool {
	name := FormatMatchingModelName(model)
	_, ok := dynamicPricingMap.Get(name)
	return ok
}

// MatchDynamicPricingTier 命中档位；未配置或 tiers 为空时返回 (tier, -1, false)。
//
// 返回的 tierIndex 从 0 开始，便于日志 / PriceData 展示。
//
// 超档兜底：若 promptTokens 超出所有有限档且未配置 +∞ 档，
// 统一按最高档（Tiers[len-1]）计费，并通过 overflow 返回标记让调用方写日志。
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
	// 超出所有有限档且无 +∞ 档 → 按最高档兜底（最贵价格）
	lastIdx := len(rule.Tiers) - 1
	return rule.Tiers[lastIdx], lastIdx, true, true
}
```

**`FormatMatchingModelName` 复用说明**：为了与 `GetModelRatio` 保持一致的模型名归一化（比如 `gpt-4-gizmo-xxx → gpt-4-gizmo-*`），这里同样调用该函数。但注意 **不** 走 `handleThinkingBudgetModel` 的 tier 归一化路径（tier 归一化在 `FormatMatchingModelName` 内部已经处理完毕，对本方案透明）。

### 3.4 `ModelPriceHelper` 覆盖逻辑

在 [relay/helper/price.go](../../relay/helper/price.go) `ModelPriceHelper` 的「非 usePrice 分支」中插入覆盖。关键：**「精确静态价胜过动态规则」不是指 `modelRatioMap` 命中即跳过，而是指 `ratio_setting.GetModelPrice` 命中（即 `usePrice=true`）时跳过**——因为 `ModelPrice` 是按次固定价，语义上与阶梯无关。对于走 `modelRatio` 路径的模型，动态规则始终优先。

> **精确静态价的界定**：在本系统中，
> - `modelPriceMap` 是「按次固定价」（例：`dall-e-3 = 0.04`），命中即 `usePrice = true`；
> - `modelRatioMap` 是「按 token 的基础倍率」。
> 阶梯规则的语义是「按 token 的基础倍率在不同档位有不同值」，因此它是 `modelRatioMap` 的延伸，与 `modelPriceMap` 互斥。命中 `modelPriceMap` 时直接按原逻辑走，动态规则不参与。

**伪代码 diff：**

```go
if !usePrice {
    // ... 既有逻辑：GetModelRatio / GetCompletionRatio / GetCacheRatio ...
    modelRatio, success, matchName = ratio_setting.GetModelRatio(info.OriginModelName)
    // ...
    completionRatio = ratio_setting.GetCompletionRatio(info.OriginModelName)

    // ===== 新增：动态定价覆盖 =====
    if tier, tierIdx, overflow, hit := ratio_setting.MatchDynamicPricingTier(info.OriginModelName, promptTokens); hit {
        if overflow {
            logger.LogWarn(c, fmt.Sprintf(
                "dynamic pricing overflow: prompt %d exceeds max tier for model %s, billed at top tier #%d",
                promptTokens, info.OriginModelName, tierIdx,
            ))
        }
        // 基础倍率 × 档位倍率
        modelRatio = modelRatio * tier.InputRatio
        // Completion 侧：完成倍率是「相对 input 倍率的比例」，
        // 因此 output 档位倍率需要落在 completionRatio 之外（见下方说明）。
        completionRatio = completionRatio * (tier.OutputRatio / tier.InputRatio)

        priceData.DynamicPricing = &types.DynamicPricingHit{
            TierIndex:   tierIdx,
            LowerBound:  lowerBoundOf(tier, tierIdx, rule),
            UpperBound:  tier.MaxInputTokens,
            InputRatio:  tier.InputRatio,
            OutputRatio: tier.OutputRatio,
        }
    }
    // ==============================

    // ... 原有 cacheRatio / imageRatio / audioRatio 不变 ...
    ratio := modelRatio * groupRatioInfo.GroupRatio
    preConsumedQuota = int(float64(preConsumedTokens) * ratio)
}
```

**关于 `completionRatio` 的计算方式**（这里是最容易出错的点）：

既有结算逻辑（`service/text_quota.go`）中：

```
finalInputQuota  = promptTokens   * modelRatio * groupRatio
finalOutputQuota = completionTokens * modelRatio * completionRatio * groupRatio
```

即 `completionRatio` 是「在 modelRatio 基础上的放大系数」。而动态定价语义是：

```
finalInputQuota  = promptTokens   * baseModelRatio * tier.InputRatio  * groupRatio
finalOutputQuota = completionTokens * baseModelRatio * baseCompletionRatio * tier.OutputRatio * groupRatio
```

想让既有结算公式不动，必须令覆盖后的两个 ratio 满足：

```
modelRatio'      = baseModelRatio * tier.InputRatio
completionRatio' = baseCompletionRatio * (tier.OutputRatio / tier.InputRatio)
```

因为 `modelRatio' * completionRatio' = baseModelRatio * baseCompletionRatio * tier.OutputRatio`，两侧恰好还原。

⚠️ 边界：当 `tier.InputRatio == 0` 时不允许做除法，需在配置校验阶段就拒绝保存；运行时作为第二道保险，命中 `InputRatio <= 0` 直接跳过覆盖并写 Warn 日志。

### 3.5 `PriceData` 字段扩展

在 [types/price_data.go](../../types/price_data.go) 增加可空结构，向后兼容（未命中时指针为 nil，序列化自然省略）：

```go
type DynamicPricingHit struct {
	TierIndex   int     `json:"tier_index"`
	LowerBound  int     `json:"lower_bound"`  // 闭区间下界（左开右闭语义下，内部表示为前一档 upper + 1；第 0 档为 0）
	UpperBound  int     `json:"upper_bound"`  // 闭区间上界；+∞ 档输出 -1
	InputRatio  float64 `json:"input_ratio"`
	OutputRatio float64 `json:"output_ratio"`
	Overflow    bool    `json:"overflow,omitempty"` // 超出最高档、按最高档兜底时为 true
}

type PriceData struct {
	// ... 既有字段保持顺序不变 ...
	DynamicPricing *DynamicPricingHit // 命中动态档位时填充
}

func (p *PriceData) ToSetting() string {
	// 追加输出（可选），保持原 Sprintf 顺序，末尾拼接：
	// if p.DynamicPricing != nil { ... }
}
```

**为什么选指针而非内嵌**：保持 `PriceData{}` 的零值语义（既有代码有 `return types.PriceData{}, fmt.Errorf(...)` 的写法），内嵌值类型会干扰「有没有命中」的判定。

### 3.6 结算日志集成

在 [service/quota.go](../../service/quota.go) 与 [service/text_quota.go](../../service/text_quota.go) 的 `logContent` 构造点追加档位描述。最小侵入方式：

```go
if relayInfo.PriceData.DynamicPricing != nil {
    dp := relayInfo.PriceData.DynamicPricing
    upper := "+∞"
    if dp.UpperBound > 0 {
        upper = fmt.Sprintf("%d", dp.UpperBound)
    }
    logContent += fmt.Sprintf(
        "，动态定价命中档位#%d [%d, %s] 输入倍率 %.2fx 输出倍率 %.2fx",
        dp.TierIndex, dp.LowerBound, upper, dp.InputRatio, dp.OutputRatio,
    )
}
```

只在 `!usePrice` 分支追加（`usePrice = true` 时不会命中动态定价，见 3.4）。所有现存包含 `logContent` 的位点都按此模式追加，避免遗漏；可抽一个 `BuildDynamicPricingSuffix(priceData)` 小函数复用。

### 3.7 前端：分组与模型定价设置页 · 新增 Tab

既有页面 [web/src/pages/Setting/Ratio/ModelRatioSettings.jsx](../../web/src/pages/Setting/Ratio/ModelRatioSettings.jsx) 已使用 JSON 编辑器管理「模型倍率设置」。动态定价复用完全一致的 pattern：

- **位置**：同一页面（`RatioSetting.jsx`）的 Tabs 下，新增一个子 Tab：`动态定价规则`。
- **编辑形态**：JSON 文本框 + 「保存」「重置」「格式化」按钮，与 `ModelRatioSettings` 一致。
- **JSON Schema**（用于前端 lint 与 placeholder 示例）：

```json
{
  "gemini-2.5-pro": {
    "model": "gemini-2.5-pro",
    "tiers": [
      { "max_input_tokens": 256000,  "input_ratio": 1, "output_ratio": 1 },
      { "max_input_tokens": 1000000, "input_ratio": 4, "output_ratio": 4 }
    ]
  }
}
```

- **后端 API**：复用 `/api/option/` 通用接口，option key = `DynamicPricing`。
- **校验**：保存前后端双重校验：
  1. `tiers` 非空且按 `max_input_tokens` 单调递增（0/-1 只能出现在最后一档）；
  2. 所有 `input_ratio / output_ratio > 0`；
  3. `model` 字段与 map key 一致（或允许留空，以 key 为准）。
- **i18n**：新增文案键 `动态定价规则 / Dynamic Pricing Rules` 等，走既有 i18n 流程。

> 前端不承担 tier 命中模拟器（第一版保持最小界面），如未来有需要再叠加「输入 token 数 → 命中档位预览」的辅助工具。

---

## 4. 边界情况

### 4.1 精确静态价 vs 动态规则冲突

| 场景 | 期望行为 | 依据 |
| --- | --- | --- |
| 模型同时配置了 `modelPriceMap`（按次固定价）与动态规则 | **静态价胜**，动态规则忽略 | 固定价语义上与「按 token 阶梯」互斥；保持与现有 `usePrice` 分支一致 |
| 模型只在 `modelRatioMap` 配了基础倍率，同时有动态规则 | **动态规则胜出**：`modelRatio ← base × tier.InputRatio` | 阶梯规则是 `modelRatio` 的延伸 |
| 模型未在 `modelRatioMap` 配置，但有动态规则 | 以 `GetModelRatio` 的兜底值（`37.5` 或自用模式判定）为 base，再乘 tier 倍率 | 保持既有语义，不因新增特性破坏「未配置也能跑」的自用模式 |

需要在管理后台给出 **警告**（不阻塞保存）：若一个模型同时出现在 `modelPriceMap` 与 `DynamicPricing` 中，提示「静态价生效，动态规则将不会生效」。

### 4.2 与 `GroupRatio` 的叠加

动态档位倍率作用在 `modelRatio` 上，`GroupRatio` 仍然在最外层相乘，叠加顺序为：

```
finalInputRatio  = baseModelRatio * tier.InputRatio                    * groupRatio
finalOutputRatio = baseModelRatio * baseCompletionRatio * tier.OutputRatio * groupRatio
```

即「档位倍率」与「分组倍率」独立相乘。若分组设置了 `GroupSpecialRatio`，仍以该特殊倍率替换 `groupRatio`，不影响档位判定。

### 4.3 `UpstreamRatioSync` 交互

`UpstreamRatioSync`（上游倍率同步脚本）只写入 `modelRatioMap` / `completionRatioMap`，**不感知动态规则**。行为约定：

- 同步脚本照常更新 `modelRatio`（作为「基础价」）。
- `DynamicPricing` 中的 `input_ratio / output_ratio` 是 **相对量**，与基础价解耦，同步不会把它冲掉。
- 管理员调整基础价时，档位倍率无需重配。

⚠️ 若未来出现「上游同步直接下发阶梯表」的需求，需要扩展同步协议；本版本不做。

### 4.4 超出最高档的兜底

**策略：按最高档（即价格最贵的一档）计费。**

如 prompt tokens `> 1_000_000` 且配置里最后一档 `MaxInputTokens = 1_000_000`（非 +∞ 档）：

- `MatchDynamicPricingTier` 返回最后一档的 tier，`overflow = true`，`hit = true`；
- `ModelPriceHelper` 走覆盖路径，使用最高档倍率计费；
- `PriceData.DynamicPricing.Overflow` 置为 `true`，结算日志追加「超档兜底」字样；
- 同时写 Warn 日志：`dynamic pricing overflow: prompt %d exceeds max tier for model %s, billed at top tier #%d`，便于运营发现「该配 +∞ 档而没配」或「样本超出预期」的情况。

**为什么选「按最高档」而不是「回退基础价」**：

1. **防薅羊毛**：阶梯定价的商业本质是「长上下文更贵」，若超档回退基础价反而让超长请求享受最便宜价，与定价意图相反；
2. **行为可预测**：用户看到价格是 4x，发送 1.2M tokens 仍按 4x 计费，符合直觉；
3. **告警而非静默**：Warn 日志 + `PriceData.DynamicPricing.Overflow` 字段留痕，运营可排查是否该补 +∞ 档。

若配置者希望严格拒绝「超档请求」，可在未来增加「超档策略」字段（`overflow_strategy: top_tier | reject | base`）。本版本默认 `top_tier`。

### 4.5 PromptToken 估算不准的影响

`ModelPriceHelper` 拿到的 `promptTokens` 来自上游分词估算（`TokenCountMeta`），可能与真实值有 ±N 的偏差。影响：

| 偏差情况 | 影响 |
| --- | --- |
| 估算值在档位边界附近（如 255_998 vs 真实 256_001） | 档位判定可能偏差 1 档，输入 / 输出倍率随之变化 |
| 估算值远离边界 | 无影响 |

**缓解：**

1. 档位判定统一以 **估算值** 为准（预扣和结算一致），避免「预扣按档 A、结算按档 B」产生用户困惑；
2. 若未来出现争议，可以在「结算阶段」使用上游返回的真实 `prompt_tokens` 重新判定并校正，本版本不做（遵循 YAGNI）。

### 4.6 流式请求的档位判定时机

流式与非流式一致：都在 `ModelPriceHelper` 被调用时用当时的 `promptTokens` 判定档位并写入 `PriceData.DynamicPricing`。`PriceData` 随 `relayInfo` 在整个请求生命周期内不可变，结算阶段直接复用，**不在流式途中重新判定**——避免同一次请求跨档漂移。

### 4.7 并发与热更新

- `dynamicPricingMap` 基于 `types.RWMap`，`Get / Set` 均带锁，与既有 `modelRatioMap` 同构。
- 管理员在后台保存新规则 → `UpdateDynamicPricingByJSONString` → 全量替换 + 排序。替换瞬间的请求可能读到旧 / 新规则，但单次请求内 `MatchDynamicPricingTier` 仅调用一次，不会出现「档位判定与结算不一致」。

### 4.8 `tier.InputRatio == 0` / `OutputRatio == 0`

- 保存时拒绝：前后端校验 `> 0`。
- 运行时二次兜底：若因配置绕过校验，`InputRatio <= 0` 时跳过覆盖并写 Error 日志，避免除零。

### 4.9 空 tier 数组 / 非法 JSON

- 反序列化失败：`UpdateDynamicPricingByJSONString` 返回错误，旧规则保留不覆盖（对齐 `ModelRatio` 的行为）。
- Tiers 为空：当作「未配置」，`HasDynamicPricing` 仍返回 true（因为 key 存在）但 `MatchDynamicPricingTier` 返回 `false`。这里有轻微语义歧义，建议 `HasDynamicPricing` 额外检查 `len(rule.Tiers) > 0`。

---

## 5. 测试策略

### 5.1 单元测试

新增 `setting/ratio_setting/dynamic_pricing_test.go`，覆盖：

| 用例 | 输入 | 期望 |
| --- | --- | --- |
| `TestMatchDynamicPricingTier_FirstTier` | 配置 2 档 `[256k, 1M]`，prompt = 100_000 | 命中档 0，InputRatio=1 |
| `TestMatchDynamicPricingTier_BoundaryLow` | prompt = 256_000（恰好上界） | 命中档 0（左开右闭） |
| `TestMatchDynamicPricingTier_BoundaryHigh` | prompt = 256_001 | 命中档 1，InputRatio=4 |
| `TestMatchDynamicPricingTier_SecondTier` | prompt = 900_000 | 命中档 1 |
| `TestMatchDynamicPricingTier_Overflow` | prompt = 2_000_000，最后档 1M（非 +∞） | 命中最后一档，`overflow = true` |
| `TestMatchDynamicPricingTier_InfinityTier` | 最后档 `MaxInputTokens = -1`，prompt = 2_000_000 | 命中最后档，`overflow = false` |
| `TestMatchDynamicPricingTier_ModelNotConfigured` | 未配置模型 | 返回 `(_, -1, false)` |
| `TestMatchDynamicPricingTier_EmptyTiers` | 配置存在但 tiers=[] | 返回 `(_, -1, false)` |
| `TestMatchDynamicPricingTier_Unsorted` | JSON 中档位乱序 | Load 后自动排序，命中正确 |
| `TestMatchDynamicPricingTier_WithFormatMatching` | 模型名 `gpt-4-gizmo-foo`，规则配在 `gpt-4-gizmo-*` | 命中通配 key |

### 5.2 `ModelPriceHelper` 覆盖测试

新增 `relay/helper/price_dynamic_test.go`：

| 用例 | 场景 | 期望 |
| --- | --- | --- |
| 动态规则命中档 0 | baseRatio=3, InputRatio=1 | `PriceData.ModelRatio == 3`，`DynamicPricing != nil`，`TierIndex == 0` |
| 动态规则命中档 1 | baseRatio=3, InputRatio=4, OutputRatio=4, baseCompletion=6 | `ModelRatio == 12`，`CompletionRatio == 6`（比值不变） |
| 输入输出倍率不同 | InputRatio=2, OutputRatio=3 | `CompletionRatio' = baseCompletion * 1.5` |
| 未配置规则 | 走原路径 | `DynamicPricing == nil` |
| 命中静态价（`usePrice=true`） | 同时配 `modelPriceMap` 与 `DynamicPricing` | `DynamicPricing == nil`（静态价胜） |
| `InputRatio <= 0` 兜底 | 非法配置 | 不覆盖 + 写 Error 日志 |

### 5.3 结算集成测试

构造两档跨越场景，验证最终扣费：

```
设定：
  base modelRatio = 3
  base completionRatio = 6
  tier[0] = {upper: 256k, in: 1, out: 1}
  tier[1] = {upper: 1M,   in: 4, out: 4}
  groupRatio = 1

场景 A: promptTokens = 100_000, completionTokens = 10_000
  期望 input quota  = 100_000  * 3     = 300_000 (units: *QuotaPerUnit/1M 见 text_quota.go)
  期望 output quota = 10_000   * 3 * 6 = 180_000

场景 B: promptTokens = 500_000, completionTokens = 10_000
  覆盖后 modelRatio' = 12, completionRatio' = 6
  期望 input quota  = 500_000 * 12     = 6_000_000
  期望 output quota = 10_000  * 12 * 6 = 720_000
```

用表驱动写在 `service/text_quota_test.go` 里，断言 `Quota` 与 `Content`（`logContent`）都包含预期档位描述。

### 5.4 回归测试

- **静态价路径回归**：选 3~5 个既有模型（如 `gpt-4o`、`claude-3-opus-20240229`），确认未配动态规则时行为完全不变（`PriceData` 字段、`logContent` 字符串、最终扣费三项全等）。
- **tier（推理强度后缀）回归**：确认 `claude-opus-4-6-max` 等带后缀模型在本次改动前后的 `modelRatio` 完全一致，证明两套机制正交。
- **上游同步回归**：跑一次 `UpstreamRatioSync`，确认 `DynamicPricing` option 内容未被触碰。

### 5.5 数据库兼容性

动态规则持久化在 `options` 表中（走既有 option 机制），不新增表、不新增列 → **SQLite / MySQL / PostgreSQL 三库无需任何迁移改动**，自然兼容。测试只需确认在三库下 option 的读写路径一致（既有集成测试已覆盖）。

---

## 6. 风险矩阵

| # | 风险 | 可能性 | 影响 | 缓解措施 |
| --- | --- | --- | --- | --- |
| R1 | `completionRatio` 覆盖公式推导错误，导致输出计费偏离预期 | 中 | 高（直接影响扣费） | 集成测试覆盖两档跨越 + 输入输出倍率不同两个样本；代码 review 重点核对 3.4 的数学推导 |
| R2 | 档位边界 off-by-one（开 / 闭区间理解分歧） | 中 | 中 | 明确「左开右闭」语义并在单测中覆盖 `256_000` / `256_001` 两个临界点 |
| R3 | 管理员误配导致所有请求命中最贵档 | 低 | 高 | 前端保存前展示「样例 prompt token 数 → 命中档位」预览（后续迭代）；后台日志打印档位便于排查 |
| R4 | 与 tier 后缀机制耦合混淆 | 低 | 中 | 文档显式声明两者正交；代码不引用 `CompactModelSuffix` 等 tier 路径；单测同时覆盖带后缀模型确认无副作用 |
| R5 | `UpstreamRatioSync` 后续需要下发阶梯表 | 中 | 低（本版本不涉及） | 本版本不支持；未来扩展同步协议时单独评估 |
| R6 | prompt token 估算不准导致档位漂移 | 低 | 低~中 | 预扣与结算使用同一估算值；记录档位日志便于用户申诉时复核 |
| R7 | 配置 JSON 反序列化失败导致旧规则丢失 | 低 | 中 | 对齐 `ModelRatio` 失败则保留旧值的语义；`UpdateDynamicPricingByJSONString` 返回 error 时不清空 map |
| R8 | 同一模型同时配静态价与动态规则导致用户困惑 | 中 | 低 | 管理后台 Warning 提示；文档说明优先级 |
| R9 | 超出最高档按最高档计费，用户可能误以为是 bug | 中 | 低 | 命中兜底时打 Warn 日志 + `PriceData.DynamicPricing.Overflow=true`，结算日志明确「超档兜底，按最高档计费」 |
| R10 | 并发热更新瞬间读到不一致规则 | 低 | 低 | 单次请求只命中一次，`PriceData` 不可变；结算阶段复用预扣时的判定结果 |

---

## 7. 实施步骤

按照「后端 → 前端 → 测试 → 文档」顺序推进，每一步独立可提交、可回滚。

### Step 1：后端基础设施（`setting/ratio_setting`）

- [ ] 新建 `setting/ratio_setting/dynamic_pricing.go`：
  - `DynamicPricingTier` / `DynamicPricingRule` 结构体
  - `dynamicPricingMap` 全局 map
  - `DynamicPricing2JSONString` / `UpdateDynamicPricingByJSONString` / `normalizeDynamicPricing`
  - `HasDynamicPricing` / `MatchDynamicPricingTier`
- [ ] 单元测试 `setting/ratio_setting/dynamic_pricing_test.go`（覆盖 5.1 全部用例）

### Step 2：Option 持久化

- [ ] 在 `model/option.go` 的 option loader 中注册 `DynamicPricing` key，映射到 `UpdateDynamicPricingByJSONString`（对齐 `ModelRatio` 既有写法）
- [ ] 验证：写入 → 重启 → 读取，规则保留

### Step 3：`PriceData` 扩展

- [ ] 在 `types/price_data.go` 增加 `DynamicPricingHit` 结构与 `PriceData.DynamicPricing *DynamicPricingHit` 字段
- [ ] `PriceData.ToSetting()` 追加输出

### Step 4：`ModelPriceHelper` 覆盖逻辑

- [ ] 在 `relay/helper/price.go` 的 `ModelPriceHelper` 非 `usePrice` 分支插入 3.4 的覆盖块
- [ ] 防御性校验：`InputRatio <= 0` 跳过并记录 Error
- [ ] 单元 / 集成测试 `relay/helper/price_dynamic_test.go`

### Step 5：结算日志

- [ ] 抽 `BuildDynamicPricingSuffix(priceData) string` 工具函数
- [ ] 在 `service/quota.go` 与 `service/text_quota.go` 所有 `logContent` 构造点追加后缀
- [ ] 集成测试断言 `Content` 字符串包含档位描述

### Step 6：前端 Tab

- [ ] 在 `web/src/pages/Setting/Ratio/` 下新增 `DynamicPricingSettings.jsx`，复用 `ModelRatioSettings.jsx` 的 JSON 编辑器结构
- [ ] 在 `RatioSetting.jsx` 或其父容器的 Tabs 中挂载新 Tab
- [ ] 保存前做 JSON schema 校验（tiers 非空 / 递增 / 倍率 > 0）
- [ ] i18n 文案入库

### Step 7：冒烟 + 文档

- [ ] 手动冒烟：配样例 A（Gemini 2.5 Pro 阶梯），分别构造 100k / 500k 两次请求，对比结算日志与额度扣除
- [ ] 更新 `CHANGELOG.md`（中文）：新增「模型动态定价（阶梯）」特性
- [ ] 更新管理员手册（`docs/dev/` 下相关文档）

---

## 8. 附录

### 8.1 样例配置 JSON

以第 1.2 节的样例 A 为例，写入 `DynamicPricing` option 的完整 JSON：

```json
{
  "gemini-2.5-pro": {
    "model": "gemini-2.5-pro",
    "tiers": [
      { "max_input_tokens": 256000,  "input_ratio": 1, "output_ratio": 1 },
      { "max_input_tokens": 1000000, "input_ratio": 4, "output_ratio": 4 }
    ]
  }
}
```

配合 `modelRatioMap["gemini-2.5-pro"] = 3`（对应 ⚡6.000 / 1M 的基础输入价，按既有 `1 倍率 = $0.002/1K` 换算）与 `completionRatio = 6`（对应 ⚡36.000 / 1M 输出）。

### 8.2 关键路径代码引用

- 基础价查询：[setting/ratio_setting/model_ratio.go:397-411](../../setting/ratio_setting/model_ratio.go#L397-L411)
- Helper 入口：[relay/helper/price.go:48-140](../../relay/helper/price.go#L48-L140)
- Price 载体：[types/price_data.go:11-28](../../types/price_data.go#L11-L28)
- 结算日志：[service/quota.go:195-201](../../service/quota.go#L195-L201)、[service/text_quota.go:34-89](../../service/text_quota.go#L34-L89)
- UI 参考：[web/src/pages/Setting/Ratio/ModelRatioSettings.jsx](../../web/src/pages/Setting/Ratio/ModelRatioSettings.jsx)

### 8.3 非目标（Non-Goals）

以下内容 **明确不在本次设计范围**：

1. 超出最高档的请求「拒绝策略」或「回退基础价策略」（当前默认按最高档兜底计费）。
2. 上游同步协议扩展（不下发阶梯表）。
3. 按 `completion_tokens` 或 `total_tokens` 分档（只按 prompt/input）。
4. 与 tier 后缀机制的叠加（两者正交，本版本不联动）。
5. 管理后台的「档位命中模拟器」UI（第二版可加）。
6. 结算阶段用上游真实 `prompt_tokens` 校正档位（YAGNI，预留接口不实现）。

### 8.4 计费完整流程图

下图描绘命中动态定价后的计费主路径，覆盖「基础倍率 → 档位匹配 → 倍率覆盖 → 分组倍率 → 配额计算 → 日志写入」全链路。

```mermaid
flowchart TD
    Start([请求进入]) --> UsePrice{usePrice?<br/>命中 modelPriceMap}
    UsePrice -->|是 按次固定价| SkipFixed[Skip-按次价<br/>整个动态模块不启用]
    UsePrice -->|否| HasDyn{HasDynamicPricing?<br/>模型是否配置动态规则}
    HasDyn -->|否 未配置| SkipNoRule[Skip-未配置规则<br/>走基础倍率 99% 路径]
    HasDyn -->|是| GetBase[取基础倍率<br/>baseModelRatio = GetModelRatio model<br/>completionRatio = GetCompletionRatio model]
    GetBase --> Match{MatchDynamicPricingTier<br/>model, promptTokens}

    Match -->|tiers 为空<br/>hit=false overflow=false| SkipEmpty[Skip-空 tiers<br/>配置半成品]
    Match -->|命中档位 hit=true<br/>overflow=false| CheckRatio{tier.InputRatio &gt; 0?}
    Match -->|超出最高档 overflow=true| Overflow[兜底按最高档<br/>写 Warn 日志]
    Match -->|未命中任何档<br/>防御性分支| SkipNoMatch[Skip-未命中<br/>理论不可达]

    CheckRatio -->|是| Hit[命中正常档位]
    CheckRatio -->|否 非法倍率| SkipBadRatio[Skip-InputRatio&lt;=0<br/>写 Error 日志]

    Hit --> Override[覆盖倍率<br/>modelRatio = baseModelRatio × tier.InputRatio<br/>completionRatio = baseCompletionRatio × tier.OutputRatio / tier.InputRatio]
    Overflow --> Override
    SkipFixed --> Group
    SkipNoRule --> Group
    SkipEmpty --> Group
    SkipNoMatch --> Group
    SkipBadRatio --> Group
    Override --> Group

    Group[应用分组倍率<br/>finalInputRatio = modelRatio × groupRatio<br/>分组倍率独立相乘]
    Group --> Calc[计算配额<br/>quota = promptTokens × finalInputRatio<br/>+ completionTokens × finalInputRatio × completionRatio<br/>+ 缓存/工具附加项]

    Calc --> Log[写日志<br/>详情行追加档位信息<br/>PriceData.DynamicPricing 留痕<br/>含 Overflow 标志]
    Log --> End([返回计费结果])

    style Hit fill:#d4edda,stroke:#155724,color:#155724
    style Overflow fill:#fff3cd,stroke:#856404,color:#856404
    style SkipFixed fill:#e2e3e5,stroke:#383d41,color:#383d41
    style SkipNoRule fill:#e2e3e5,stroke:#383d41,color:#383d41
    style SkipEmpty fill:#e2e3e5,stroke:#383d41,color:#383d41
    style SkipNoMatch fill:#e2e3e5,stroke:#383d41,color:#383d41
    style SkipBadRatio fill:#f5c6cb,stroke:#721c24,color:#721c24
    style Override fill:#cce5ff,stroke:#004085,color:#004085
    style Group fill:#f8d7da,stroke:#721c24,color:#721c24
```

**关键节点说明：**

- **档位匹配**（`MatchDynamicPricingTier`）：按 `promptTokens` 命中档位；未配置、空 tiers、未命中均走 Skip 分支；超档则走 Overflow 兜底。
- **Skip 分支（走原逻辑，不做档位覆盖）**：这是对现有计费链路的**零侵入退路**，保证动态定价模块在任何异常配置下都能降级为基础倍率，永远不会因动态规则本身而让请求失败或错扣费。具体触发场景、运行时行为、数据链路如下：
  - **触发场景（图内，共 3 种）**：
    1. **未配置动态规则** —— `ModelDynamicPricing` 表中无该模型记录，或记录存在但 `HasDynamicPricing()` 判定为 false（详见 4.9）。最常见，日常 99% 的请求走这条路径。
    2. **tiers 为空数组** —— 记录存在但 `Tiers: []`，属配置半成品状态（管理员创建记录后尚未填档位），`MatchDynamicPricingTier` 返回 `hit=false, overflow=false`。
    3. **运行时 `tier.InputRatio <= 0`** —— 虽命中档位但倍率非法（0 或负数），视为配置错误：跳过覆盖 + 写 `Error` 日志，不走 Override（详见 3.4、4.8）。
  - **图外前置退路（另 2 种，不进入本图）**：
    4. **`usePrice=true`（按次固定价）** —— 命中 `modelPriceMap`，整个动态倍率模块不启用（详见 3.4、4.1）。
    5. **`HasDynamicPricing()=false`** —— 在 `usePrice` 判断之后、进入本图之前由调用方短路，避免无谓的 tier 匹配开销。
  - **运行时行为**：
    - `modelRatio` / `completionRatio` 保持 `GetModelRatio` / `GetCompletionRatio` 返回的基础值，不做任何乘法覆盖；
    - `PriceData.DynamicPricing` 字段置为 `nil`（或标记 `Matched=false`），表明本次请求未参与档位计费；
    - 结算阶段 `postConsumeQuota` 据此跳过档位日志字段，日志文案回退到旧格式（「模型倍率 X，补全倍率 Y，分组倍率 Z」），与未上线动态定价前完全一致；
    - 分组倍率 `groupRatio` 仍在最外层独立相乘，与 Skip 无关。
  - **数据链路**：Skip 分支下，`relayInfo.PriceData` 仍被正常填充（`ModelRatio`、`CompletionRatio`、`GroupRatio`），只是 `DynamicPricing` 子结构缺席；预扣 (`preConsumeQuota`) 与结算 (`postConsumeQuota`) 读取的是同一份 `PriceData` 快照，不会出现「预扣走基础价、结算走档位价」的漂移。
- **倍率覆盖**：仅在命中或兜底时执行；`completionRatio` 的推导见 3.4 节「关于 `completionRatio` 的计算方式」。
- **分组倍率**：始终在最外层相乘，与动态档位正交。
- **日志留痕**：`PriceData.DynamicPricing` 是唯一的跨阶段载体，预扣与结算共用，避免档位漂移。

---
