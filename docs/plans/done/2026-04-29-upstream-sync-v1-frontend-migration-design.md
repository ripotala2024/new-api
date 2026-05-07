# upstream 全量同步 + v1.0 前端迁移设计文档

## 概述

将 upstream/main（QuantumNous/new-api）的 206 个新提交全量合并到本地 main，同时将本地定制功能从旧前端（`web/src`，Semi Design）迁移到新前端（`web/default`，Radix UI + TanStack Router）。

## 背景

| 维度 | 现状 |
|------|------|
| upstream 新提交 | 206 个，含 v1.0 全新前端重构 |
| 本地后端定制 | 20 个新增文件（TokenDept、Ranking、动态定价、意图拦截等） |
| 本地前端定制 | 396 个文件有差异，61 个页面新增 |
| 数据库 | PostgreSQL，生产数据，不可破坏 |
| 回滚保障 | 完整备份 + Docker 镜像版本管理 |

## 合并策略

**方案 C：隔离分支合并**

在 `feature/upstream-sync-v1` 分支上完成所有工作，验证通过后合入 main。main 分支在整个过程中保持可用。

```
main ──────────────────────────────────────────► (稳定)
       \                                        /
        feature/upstream-sync-v1 ─────────────►
        (merge upstream + 冲突解决 + 前端迁移)
```

## 数据库变更分析

合并后涉及以下 DB 变更，均为**安全变更**（不删除数据）：

| 表 | 变更类型 | 处理方式 |
|----|---------|---------|
| `users` | 新增 `created_at`、`last_login_at` 列 | AutoMigrate 自动处理 |
| `top_ups` | 新增 `payment_provider` 列 | AutoMigrate 自动处理 |
| `tokens` | `key` 列类型 char(48) → varchar(128) | **需手动执行 SQL** |

手动 SQL（PostgreSQL）：
```sql
ALTER TABLE tokens ALTER COLUMN key TYPE varchar(128);
```

## 前端架构对比

| 维度 | 旧前端 (`web/src`) | 新前端 (`web/default`) |
|------|------|------|
| UI 框架 | Semi Design | Radix UI + shadcn/ui |
| 样式 | CSS Modules | Tailwind CSS |
| 路由 | React Router | TanStack Router（文件路由） |
| 状态管理 | 自定义 hooks | Zustand stores |
| 语言 | JSX | TSX |

## 本地定制功能迁移清单

### 后端（无需迁移，直接保留）
本地新增的后端文件在合并时会产生冲突或直接保留，逐一解决即可：

- `controller/ranking.go` — Ranking 排行榜 API
- `controller/token_dept.go` — TokenDept 部门额度 API
- `controller/token_stats.go` — Token 统计 API
- `model/token_dept*.go` — TokenDept 数据模型
- `model/ranking*.go` — Ranking 数据模型
- `relay/helper/price_dynamic.go` — 动态定价逻辑
- `setting/ratio_setting/dynamic_pricing.go` — 动态定价设置
- `setting/tag_usable_groups.go` — Tag 可用分组设置
- `service/intent_intercept.go` — 意图拦截服务

### 前端（需在新前端重新实现）

优先级排序（按业务重要性）：

| 功能 | 旧前端位置 | 新前端目标位置 | 优先级 |
|------|-----------|--------------|--------|
| 动态定价设置页 | `web/src/pages/Setting/Ratio/DynamicPricingSettings.jsx` | `web/default/src/routes/_authenticated/system-settings/models/` 新增 section | 高 |
| Ranking 排行榜 | `web/src/pages/Ranking/index.jsx` | `web/default/src/routes/_authenticated/ranking/index.tsx` 新增路由 | 高 |
| TokenDept 诊断 UI | `web/src/components/settings/` 相关组件 | 集成到渠道/Token 管理页 | 中 |
| Dashboard 消耗时间范围 | `web/src/components/dashboard/` | 新前端 dashboard 组件扩展 | 中 |
| i18n 翻译 key | `web/src/i18n/locales/` | `web/default/src/i18n/` 对应文件 | 低（随功能迁移） |

## 工作阶段划分

### 阶段一：创建隔离分支 + 合并 upstream
1. 从 main 创建 `feature/upstream-sync-v1` 分支
2. 执行 `git merge upstream/main`
3. 解决 Git 冲突（预计主要在 `model/`、`controller/`、`relay/`、`web/src/` 等）
4. 验证后端编译通过：`go build ./...`

### 阶段二：数据库变更
1. 在测试环境执行手动 SQL（tokens.key 类型变更）
2. 启动服务验证 AutoMigrate 正常执行

### 阶段三：前端定制功能迁移
按优先级逐一在 `web/default` 中实现：
1. 动态定价设置页（TSX 重写）
2. Ranking 排行榜页（TSX 重写）
3. TokenDept 诊断 UI（集成到现有页面）
4. Dashboard 扩展
5. i18n 补充

### 阶段四：验证 + 合入
1. 前端构建验证：`cd web/default && bun run build`
2. 后端构建验证：`go build ./...`
3. 功能冒烟测试
4. 合入 main，推送 origin

## 风险与缓解

| 风险 | 概率 | 缓解措施 |
|------|------|---------|
| 冲突数量多，解决耗时 | 高 | 分文件逐一处理，优先保留本地定制逻辑 |
| 新前端缺少某些 API 对接 | 中 | 参考旧前端实现，复用后端 API |
| DB 变更影响生产 | 低 | 先在测试环境验证，有完整备份 |
| 新前端构建失败 | 低 | upstream 已有 CI 验证，构建应可通过 |

## 成功标准

- [ ] `go build ./...` 无错误
- [ ] `cd web/default && bun run build` 无错误
- [ ] 动态定价、Ranking、TokenDept 功能在新前端可用
- [ ] 生产数据库 AutoMigrate 正常，无数据丢失
- [ ] 合入 main 后推送 origin
