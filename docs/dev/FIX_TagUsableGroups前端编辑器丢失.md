# FIX: upstream v1.0 重构导致 TagUsableGroups 前端编辑器丢失

## 问题描述

系统设置 → 分组相关设置 → 手动编辑模式中，"标签可用分组"(TagUsableGroups) 编辑区域缺失。

## 根因分析

| 时间点 | 事件 |
|--------|------|
| `d57e7204d` | 我们在旧版 `web/src/pages/Setting/Ratio/GroupRatioSettings.jsx` 中添加了 TagUsableGroups TextArea |
| `a42b39760` | upstream v1.0 前端重构，完全重写前端，旧 `web/src/` 移至 `web/classic/src/`，文件内容从零编写 |
| 合并 upstream | 因文件路径变更（`web/src/` → `web/classic/src/`），git 无法识别为同一文件的冲突，直接采用 upstream 全新版本 |

**本质**：upstream 大规模重构 + 路径重命名，导致 git 无法自动检测我们自定义代码与新版本之间的内容冲突，自定义修改被静默覆盖。

## 影响范围

- **后端**：无影响，`setting/tag_usable_groups.go`、`model/option.go`（读写 TagUsableGroups）、`service/group.go`（业务调用）均完好
- **前端**：仅 classic 前端的 `GroupRatioSettings.jsx` 缺失编辑器，功能数据仍在数据库中

## 修复方案

### 方案 A（手动编辑模式）— 已完成

文件：`web/classic/src/pages/Setting/Ratio/GroupRatioSettings.jsx`

1. `OPTION_KEYS` 数组添加 `'TagUsableGroups'`
2. `inputs` state 添加 `TagUsableGroups: ''`
3. `renderManualMode()` 中在"用户可选分组"TextArea 之后插入"标签可用分组"TextArea

### 方案 B（可视化编辑模式）— 已完成

新建组件：`web/classic/src/pages/Setting/Ratio/components/TagUsableGroupRules.jsx`

修改文件：`web/classic/src/pages/Setting/Ratio/GroupRatioSettings.jsx`

实现内容：
1. 新建 `TagUsableGroupRules` 可视化编辑组件，参照 `GroupSpecialUsableRules` 模式
   - 按标签名分组，每个标签一个可折叠卡片
   - 卡片内展示分组名 + 展示描述列表，支持增删改
   - 底部提供"添加标签"入口（Input + Button）
2. `GroupRatioSettings.jsx` 中 import 组件、添加 `handleTagUsableGroupsChange` callback
3. `renderVisualMode()` 在"分组管理"Section 之后插入"标签可用分组"Section

## 经验教训

合并 upstream 大版本重构时，需人工核对我们的自定义 feature 列表，逐一确认是否被覆盖。特别是涉及路径重命名的场景，git 的冲突检测会失效。

建议维护一份**自定义功能清单**，每次 upstream sync 后逐项验证。
