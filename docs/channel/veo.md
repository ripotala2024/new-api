# Google Veo 视频生成渠道配置指南

## 概述

本文档说明如何在 new-api 中配置 Google Veo 视频生成模型（`veo_3_1-fast`、`veo_3_1-high`）的渠道接入与计费。

**重要提示**：当前 Veo 模型通过**中转站**（Sora 协议）接入，非 Google Gemini 原生 API，渠道类型为 **Sora（渠道类型 55）**。

---

## 1. 渠道类型与协议

| 项目 | 值 |
|------|-----|
| **渠道类型** | Sora（55） |
| **协议** | Sora 任务协议（非 Gemini 原生） |
| **端点示例** | `https://your-relay.com/` |
| **模型名称** | `veo_3_1-fast`、`veo_3_1-high` |

中转站将 Sora 格式的请求转发至 Google Veo，但**不会**返回 Google 的实际计费数据（无 `usage.cost_in_usd_ticks`）。

---

## 2. 计费机制

### 2.1 计费类型

Veo 模型使用**按次计费**（`ModelPrice`），但实际计费是**按秒计费**：

| 模型 | ModelPrice（每秒） | 请求 4 秒视频的预扣额 |
|------|-------------------|---------------------|
| `veo_3_1-fast` | $0.15/秒 | $0.60 |
| `veo_3_1-high` | $0.40/秒 | $1.60 |

**关键特性**：
- **预扣即最终扣费**（`PerCallBilling` 标志），无差额结算
- 扣费公式：`最终扣费 = ModelPrice × seconds`
- 即使实际生成视频时长与请求不同，也**不会调整扣费**

### 2.2 与 grok-imagine-video 计费对比

| 维度 | veo（中转站，Sora 协议） | grok-imagine-video（xAI 原生） |
|------|-------------------------|------------------------------|
| **渠道类型** | 55（Sora） | 36（xAI） |
| **计费类型** | `ModelPrice`（按次） | `ModelRatio`（按量） |
| **计费依据** | 请求参数 `seconds` | 上游返回 `usage.cost_in_usd_ticks` |
| **预扣公式** | `ModelPrice × seconds` | `ModelRatio × seconds × resolution_multiplier / 2` |
| **差额结算** | ❌ 无（预扣即最终） | ✅ 有（完成后覆盖 `tasks.quota`） |
| **日志条数** | 1 条（预扣） | 2 条（预扣 + adaptor 调整） |
| **计费精度** | 按请求秒数 | 按实际生成秒数 + 上游实际花费 |

**示例**：
- **veo**：请求 4 秒视频，预扣 $0.60，生成 6 秒视频仍扣 $0.60
- **grok**：请求 6 秒视频，预扣 $0.15，生成 6 秒视频实际扣 $0.30（覆盖预扣）

---

## 3. 配置步骤

### 3.1 创建渠道

在管理后台 **渠道管理** → **新建渠道**：

| 字段 | 配置值 |
|------|--------|
| **渠道类型** | Sora |
| **Base URL** | `https://your-relay-endpoint.com/` |
| **密钥** | 中转站提供的 API Key |
| **模型映射** | 留空（使用默认映射） |

**可选**：如果中转站的模型 ID 与 `veo_3_1-fast`、`veo_3_1-high` 不同，在**模型映射**中配置：
```json
{
  "veo_3_1-fast": "relay-veo-fast-id",
  "veo_3_1-high": "relay-veo-high-id"
}
```

### 3.2 启用模型

在 **模型管理** 中确认以下模型已启用：

- `veo_3_1-fast`（默认 $0.15/秒）
- `veo_3_1-high`（默认 $0.40/秒）

如需调整价格，在 **模型价格设置** 中修改 `ModelPrice`（注意：该值是**每秒价格**，不是每次价格）。

### 3.3 分配用户组

在 **用户组管理** 中，将创建的 Sora 渠道和 Veo 模型关联到目标用户组。

---

## 4. 请求参数要求

### 4.1 必填参数

| 参数 | 类型 | 说明 | 默认值 |
|------|------|------|--------|
| `model` | string | 模型名称（`veo_3_1-fast` 或 `veo_3_1-high`） | 无 |
| `prompt` | string | 视频生成提示词 | 无 |
| `seconds` | string | 视频时长（秒），影响计费 | `"4"` |

**注意**：
- `seconds` 是**字符串类型**（Sora 协议要求）
- 如果省略 `seconds`，默认按 4 秒计费
- 中转站可能有时长上限（如 6 秒），请咨询中转站文档

### 4.2 可选参数

| 参数 | 类型 | 说明 |
|------|------|------|
| `aspect_ratio` | string | 宽高比（如 `"16:9"`、`"9:16"`、`"1:1"`） |
| `loop` | boolean | 是否循环 |

---

## 5. 测试验证

### 5.1 测试请求

```bash
curl https://your-api.com/v1/tasks \
  -H "Authorization: Bearer sk-xxxxxx" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "veo_3_1-fast",
    "prompt": "A cat walking on the beach at sunset",
    "seconds": "4",
    "aspect_ratio": "16:9"
  }'
```

**预期响应**：
```json
{
  "id": "task-abc123",
  "status": "pending",
  "model": "veo_3_1-fast"
}
```

### 5.2 计费验证

**请求 4 秒视频**（`veo_3_1-fast`）：
- 预扣额：$0.15 × 4 = **$0.60**
- 实际生成 6 秒视频，最终扣费仍为 **$0.60**（无差额结算）

**请求 6 秒视频**（`veo_3_1-high`）：
- 预扣额：$0.40 × 6 = **$2.40**
- 实际生成 4 秒视频，最终扣费仍为 **$2.40**

查看 **用户使用日志**：
- 应有 **1 条** 扣费记录（来源：`OnlineChat`，`QuotaType=2`）
- 无 `adaptor` 调整记录（因为无差额结算）

---

## 6. 故障排查

### 6.1 "model not found" 或 "channel not available"

**原因**：
- 模型未启用，或用户组未关联 Sora 渠道

**解决**：
1. 检查 **模型管理** 中 `veo_3_1-fast`、`veo_3_1-high` 是否启用
2. 检查 **用户组管理** 中是否勾选了 Sora 渠道
3. 检查渠道是否处于启用状态

### 6.2 实际扣费与请求秒数不符

**检查点**：
- 确认 `seconds` 参数是否传递正确（字符串类型）
- 查看日志中的 `OtherRatio` 字段（应等于 `seconds` 值）
- 确认 `ModelPrice` 未被手动修改

**示例日志**（4 秒视频）：
```
UsedQuota: 600000  (对应 $0.60，OtherRatio=4)
ModelName: veo_3_1-fast
QuotaType: 2 (ModelPrice)
```

### 6.3 中转站返回错误

**常见错误**：
- `invalid seconds`：中转站不支持该时长（如超过 6 秒）
- `prompt too short`：提示词不能为空
- `rate limit exceeded`：中转站 API Key 限速

**解决**：
- 查看中转站文档的参数限制
- 联系中转站技术支持确认 API Key 状态

---

## 7. 注意事项

1. **计费不可退回**：由于无差额结算，请确保 `seconds` 参数准确反映实际需要的时长
2. **与 grok 混用时的区别**：veo 是按次计费（预扣即最终），grok 是按量计费（差额结算），两者日志结构不同
3. **中转站协议限制**：当前接法受限于 Sora 协议，未来若切换至 Gemini 原生 API，计费机制可能变化
4. **默认时长陷阱**：省略 `seconds` 时默认按 4 秒计费，但实际生成可能是 6 秒或其他时长
5. **ModelPrice 语义**：虽然配置在"按次计费"表中，但实际是**每秒价格**，需乘以 `seconds`

---

## 8. 配置示例总结

| 项目 | 推荐配置 |
|------|----------|
| **渠道类型** | Sora（55） |
| **Base URL** | 中转站提供的端点 |
| **模型** | `veo_3_1-fast`（$0.15/秒）、`veo_3_1-high`（$0.40/秒） |
| **用户组** | 关联 Sora 渠道 + veo 模型 |
| **测试参数** | `{"model":"veo_3_1-fast", "prompt":"...", "seconds":"4"}` |
| **预期扣费** | $0.15 × 4 = $0.60（无差额调整） |

---

如有问题，请参考：
- [CHANGELOG.md](../CHANGELOG.md)（视频模型接入相关的版本说明）
- [xAI Grok Imagine 配置指南](./grok-imagine-video.md)（对比参考）
