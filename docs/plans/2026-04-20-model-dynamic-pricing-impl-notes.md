# 模型动态定价（阶梯计费）实施说明

> 创建日期：2026-04-20
> 分支：`feature/model-dynamic-pricing`
> 关联设计：[2026-04-20-model-dynamic-pricing-design.md](./2026-04-20-model-dynamic-pricing-design.md)

---

## 1. 变更摘要

在 `ModelPriceHelper` 层新增「按 prompt token 分档」的动态定价覆盖机制。已配置动态规则的模型，请求到来时会根据 `promptTokens` 命中档位，以档位倍率覆盖 `modelRatio` / `completionRatio`；未配置的模型走既有静态倍率路径，**零破坏、零侵入**。

与既有 tier（推理强度后缀）机制**完全正交**：两者走不同代码路径，本次未做联动。

## 2. 落地文件清单

### 后端

| 文件 | 类型 | 说明 |
| --- | --- | --- |
| `setting/ratio_setting/dynamic_pricing.go` | 新增 | `DynamicPricingTier` / `DynamicPricingRule` 数据结构；`dynamicPricingMap` 全局表；`HasDynamicPricing` / `MatchDynamicPricingTier` / `LowerBoundOfTier` 查询 API；`UpdateDynamicPricingByJSONString` 持久化回填 + 自动排序。 |
| `setting/ratio_setting/dynamic_pricing_test.go` | 新增 | 单元测试覆盖：首档 / 边界 / 超档 / +∞ 档 / 未配置 / 空 tiers / 乱序回填 / 通配 key 等 11 组用例。 |
| `model/option.go` | 修改 | 注册 `DynamicPricing` option：`OptionMap` 快照 + `updateOptionMap` switch 分支。 |
| `types/price_data.go` | 修改 | `PriceData` 新增 `*DynamicPricingHit` 指针字段；`ToSetting()` 追加档位描述用于 debug 日志。 |
| `relay/helper/price.go` | 修改 | `ModelPriceHelper` 非 `usePrice` 分支调用 `applyDynamicPricing` 覆盖倍率；`PriceData.DynamicPricing` 留痕。 |
| `relay/helper/price_dynamic.go` | 新增 | `applyDynamicPricing` 实现档位匹配 / overflow Warn / 非法倍率跳过 + Error 日志；`BuildDynamicPricingSuffix` 生成结算日志后缀。 |
| `relay/helper/price_dynamic_test.go` | 新增 | 单元测试覆盖：未配置 / 首档 / 次档 / 不对称倍率（input≠output）/ overflow / 非法倍率跳过 / suffix 构造（nil/命中/overflow/+∞）。 |
| `service/text_quota.go` | 修改 | 文本结算路径在 `logContent` 拼接 `BuildDynamicPricingSuffix`。 |
| `service/quota.go` | 修改 | WebSocket（`PostWssConsumeQuota`）与 Audio（`PostAudioConsumeQuota`）结算路径追加 suffix。 |

### 前端

| 文件 | 类型 | 说明 |
| --- | --- | --- |
| `web/src/pages/Setting/Ratio/DynamicPricingSettings.jsx` | 新增 | JSON 编辑器 Tab；前端校验 tiers 非空 / 单调递增 / 0/-1 只能在最后 / 倍率 > 0；支持「保存」「格式化」。 |
| `web/src/components/settings/RatioSetting.jsx` | 修改 | 挂载新 Tab `动态定价规则`，紧随「模型倍率设置」之后。 |
| `web/src/i18n/locales/en.json` | 修改 | 新增 5 条英文文案。 |
| `web/src/i18n/locales/zh-TW.json` | 修改 | 新增 5 条繁中文案。 |

## 3. 关键设计点速览

### 3.1 覆盖公式（见设计文档 3.4 节）

既有结算公式未变：
```
finalInput  = prompt     * modelRatio'    * groupRatio
finalOutput = completion * modelRatio' * completionRatio' * groupRatio
```

为保证叠加后语义仍然是「基础价 × 档位倍率」，覆盖时：
```
modelRatio'      = baseModelRatio      * tier.InputRatio
completionRatio' = baseCompletionRatio * (tier.OutputRatio / tier.InputRatio)
```

两式相乘后 = `baseModelRatio * baseCompletionRatio * tier.OutputRatio`，与预期一致。

### 3.2 兜底策略

- **已配静态按次价（`usePrice=true`）**：静态价胜，动态规则不参与。
- **`tier.InputRatio <= 0`**：跳过覆盖 + 写 Error 日志（防御配置错误 / 除零）。
- **超出最高档且未配 +∞ 档**：按最高档兜底（最贵）+ Warn 日志 + `PriceData.DynamicPricing.Overflow=true`。
- **空 tiers**：`HasDynamicPricing` 返回 false，不进入覆盖路径。

### 3.3 数据库兼容性

动态规则持久化走 `options` 表（复用既有 option 机制），**不新增表/列**，SQLite / MySQL / PostgreSQL 三库零迁移改动。

## 4. 样例配置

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

配合 `modelRatio["gemini-2.5-pro"]=3` / `completionRatio=6`：
- `prompt≤256k`：按 3x / 6x（与基础价相同）；
- `256k<prompt≤1M`：`modelRatio'=12`、`completionRatio'=6` → input 侧 4 倍放大，output 侧也 4 倍放大。

## 5. 冒烟指引（需有 Go 环境时执行）

```bash
# 1. 单元测试
go test ./setting/ratio_setting/... -run DynamicPricing -v
go test ./relay/helper/... -run DynamicPricing -v

# 2. 本地启动后，在「运营设置 → 倍率设置 → 动态定价规则」Tab 填入 §4 样例配置

# 3. 构造两次请求（同一模型）
#    场景 A: prompt ≈ 100_000 tokens
#    场景 B: prompt ≈ 500_000 tokens
#    对比 RecordConsumeLog.Content 中的「动态定价命中档位#X ...」字段
#    对比扣费额度：B 应约为 A 的 4 倍（忽略补全差异）
```

## 6. 未覆盖项（遵循 YAGNI）

- 上游同步协议扩展（不下发阶梯表）。
- 结算阶段用上游真实 `prompt_tokens` 重新判定档位。
- 管理后台「档位命中模拟器」UI。
- 与 tier 后缀机制的叠加。

以上均在设计文档 §8.3「Non-Goals」中明确排除。
