# upstream 增量同步 v2 实施计划

**Goal:** 将 upstream/main 最新提交 (415d21d) 增量合并到本地 main，保留所有本地定制功能。

**Date:** 2026-05-07

**Upstream Target:** `415d21d07100fbf767255cecde6e5c48752daa35`

**Result:** `f9057c2d6` (merge commit on main)

---

## 合并概况

| 项目 | 详情 |
|------|------|
| 合并方式 | `git merge --no-commit --no-ff upstream/main` |
| 冲突文件数 | 4 |
| 新增 upstream 功能 | 性能指标(PerfMetric)、排行榜(Rankings)、渠道亲和(Channel Affinity)、IoNet 模型部署、站点主题定制 |
| 本地保留功能 | TokenDept、动态定价(DynamicPricing)、Intent Intercept、Panel、displayName |

---

## 冲突解决策略

### 1. model/main.go

**冲突原因:** 双方各自在 AutoMigrate 列表末尾添加了新 model。

**解决:** 保留双方 — `&TokenDept{}` (ours) + `&PerfMetric{}` (upstream)。两处冲突（AutoMigrate 和 migration 列表）均采用相同策略。

### 2. web/classic/src/helpers/render.jsx

**冲突原因:** upstream 重构了模型选择器组件结构（添加 `renderRatio`），我们添加了 `displayName` 显示逻辑。

**解决:** 采用 upstream 的组件结构（缩进、`renderRatio` 调用），同时保留我们的 `item.displayName || value` 显示逻辑。

### 3. web/default/src/features/system-settings/types.ts

**冲突原因:** upstream 将 `MaintenanceSettings` 重命名为 `OperationsSettings` 并扩展字段；我们添加了独立的 `ModelSettings` 类型（与 upstream 已有的重复）。

**解决:**
- 删除我们的重复 `ModelSettings` 定义（upstream 版本已包含所有字段 + 新增 `channel_affinity_setting.*`、`model_deployment.*`）
- 在 upstream 的 `ModelSettings` 中追加我们独有的 `DynamicPricing?: string`
- 采用 upstream 的 `OperationsSettings` 替代我们的 `MaintenanceSettings`

### 4. web/default/AGENTS.md

**冲突原因:** 我们在 `96de4c4` 中删除了该文件，upstream 修改了它。

**解决:** `git rm` — 该文件对项目无实际作用。

---

## 验证结果

| 验证项 | 结果 |
|--------|------|
| Go 编译 (`go build ./...`) | 通过 |
| 前端构建 (`bun run build`) | 通过 (18.2MB total) |
| 本地功能测试 (`service`, `model`, `controller`, `setting/ratio_setting`) | 全部通过 |
| 本地功能文件完整性 | 全部存在 |
| upstream 测试 | 2 个失败 (`relay/channel/claude`, `relay/helper`) — upstream 自带，非本次合并引入 |

---

## upstream 引入的已知测试失败

以下测试在 upstream/main 上已失败，与本次合并无关：

- `TestRequestOpenAI2ClaudeMessage_IgnoresUnsupportedFileContent`
- `TestRequestOpenAI2ClaudeMessage_SupportsPDFFileContent`
- `TestRequestOpenAI2ClaudeMessage_ConvertsTextFileContentToText`
- `TestStreamScannerHandler_StreamStatus_PreInitialized`

原因：upstream commit `38a3314b9` (fix: preserve OpenAI image edit reference fields) 修改了 claude channel 逻辑但未同步更新测试断言。

---

## 后续事项

- [ ] 关注 upstream 修复上述 4 个测试失败
- [ ] 评估是否需要在 web/default 前端中集成 `DynamicPricing` 设置 UI（当前仅有类型定义）
- [ ] 评估 upstream 新增的 `OperationsSettings` 是否需要与我们的运维面板对接
