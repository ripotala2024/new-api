# 禁用自定义动态定价，切换至 new-api 原生表达式计费

日期：2026-05-07

## 背景

项目中存在两套动态计价系统：

| 维度 | 系统 A（我们自己的） | 系统 B（new-api 原生） |
|------|---------------------|----------------------|
| 名称 | 阶梯动态定价 | 表达式计费 tiered_expr |
| 后端 | `setting/ratio_setting/dynamic_pricing.go` + `relay/helper/price_dynamic.go` | `setting/billing_setting/tiered_billing.go` + `pkg/billingexpr/` |
| 存储 | `options` 表，key = `DynamicPricing` | `config` 系统，key = `billing_setting.billing_mode` + `billing_setting.billing_expr` |
| 前端（旧版） | `web/classic/.../DynamicPricingSettings.jsx` | 无 |
| 前端（新版） | `web/default/.../dynamic-pricing-card.tsx` | Model Pricing 编辑器中的 BillingMode / BillingExpr 字段 |
| 逻辑 | 按 promptTokens 匹配档位，用倍率乘以 modelRatio / completionRatio | 表达式语言计算 quota，支持变量（p/c/len/cr/cc 等）和条件分支 |

## 调度关系（互斥）

在 `relay/helper/price.go` 的 `ModelPriceHelper` 中：

```
1. 先检查 billing_mode == "tiered_expr" → 走系统 B，直接 return
2. 否则走传统 ratio 路径 → 在此路径中调用 applyDynamicPricing（系统 A）
```

两套系统**不会同时生效**。一个模型要么走 tiered_expr，要么走传统 ratio + 阶梯定价。

## 本次变更

### 目标

禁用系统 A（我们的阶梯动态定价），统一使用系统 B（new-api 原生表达式计费）。

### 改动内容

1. **新版 UI**：`web/default/src/features/system-settings/models/section-registry.tsx`
   - 移除 `DynamicPricingCard` 的 import 和 section 注册

2. **旧版 UI**：`web/classic/src/components/settings/RatioSetting.jsx`
   - 移除 `DynamicPricingSettings` 的 import 和「动态定价规则」Tab 页

3. **数据库清空**（手动执行）：
   ```sql
   UPDATE options SET value = '{}' WHERE key = 'DynamicPricing';
   ```

### 未删除的后端代码

以下文件保留未动，因为只要 `DynamicPricing` option 为空，它们就是死代码：

- `setting/ratio_setting/dynamic_pricing.go`
- `relay/helper/price_dynamic.go`
- `web/classic/src/pages/Setting/Ratio/DynamicPricingSettings.jsx`
- `web/default/src/features/system-settings/models/dynamic-pricing-card.tsx`

## 旧版 UI 中 new-api 原生表达式计费的入口

旧版 UI 已经集成了 new-api 原生的 `billing_setting` 系统，入口路径：

**系统设置 → 分组与模型定价设置 → 「模型定价设置」Tab → 选中模型 → 计费模式切换**

组件链路：
1. `web/classic/src/components/settings/RatioSetting.jsx` — 顶层 Tab 容器
2. → 第一个 Tab「模型定价设置」→ `web/classic/src/pages/Setting/Ratio/ModelPricingCombined.jsx`
3. → `web/classic/src/pages/Setting/Ratio/components/ModelPricingEditor.jsx` — 模型定价编辑器，含 BillingMode 切换（ratio / tiered_expr）
4. → 选择 `tiered_expr` 后展开 `web/classic/src/pages/Setting/Ratio/components/TieredPricingEditor.jsx` — 表达式编辑器

此入口与被隐藏的「动态定价规则」Tab 是完全不同的功能，不受本次变更影响。

## 验证方式

1. 清空数据库后重启服务
2. `HasDynamicPricing(model)` 对所有模型返回 `false`
3. 给模型配置 `billing_mode = tiered_expr` + 表达式 → 走 new-api 原生计费
4. 未配置 tiered_expr 的模型 → 走传统 ratio 路径（无阶梯加价）
