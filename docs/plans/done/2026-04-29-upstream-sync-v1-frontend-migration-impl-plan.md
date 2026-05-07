# upstream 全量同步 + v1.0 前端迁移实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 将 upstream/main 的 206 个提交全量合并到本地，解决冲突，并将本地定制功能（动态定价、Ranking、TokenDept）迁移到新前端 web/default。

**Architecture:** 在隔离分支 `feature/upstream-sync-v1` 上执行合并 + 冲突解决 + 前端迁移，验证通过后合入 main。后端定制文件（TokenDept、Ranking、动态定价等）在冲突解决阶段保留；前端定制功能用 TSX 在新前端 `web/default` 中重新实现。

**Tech Stack:** Go 1.22+, GORM, Gin | React 18, TanStack Router, Radix UI, Tailwind CSS, Zustand, TypeScript | Bun, PostgreSQL

---

## 阶段一：创建隔离分支 + 合并 upstream

### Task 1: 创建隔离分支

**Files:**
- 无文件变更，纯 git 操作

**Step 1: 确认当前状态**

```bash
cd /data/new-api
git status
git log --oneline -3
```

Expected: 在 main 分支，工作区干净（pg_data/ 是 untracked，正常）

**Step 2: 创建并切换到隔离分支**

```bash
git checkout -b feature/upstream-sync-v1
```

Expected: `Switched to a new branch 'feature/upstream-sync-v1'`

**Step 3: 确认分支**

```bash
git branch
```

Expected: `* feature/upstream-sync-v1` 高亮

---

### Task 2: 执行 upstream 合并

**Files:**
- 合并会影响大量文件，冲突在后续 Task 中逐一解决

**Step 1: 执行合并（预期会有冲突）**

```bash
git merge upstream/main --no-edit
```

Expected: 输出大量 `CONFLICT` 行，最后显示 `Automatic merge failed; fix conflicts and then commit the result.`

**Step 2: 查看冲突文件列表**

```bash
git diff --name-only --diff-filter=U
```

记录冲突文件列表，后续 Task 逐一处理。

---

### Task 3: 解决后端冲突 — model/ 目录

**Files:**
- Modify: `model/main.go`（AutoMigrate 列表冲突）
- Modify: `model/token.go`（key 字段类型冲突）
- Modify: `model/topup.go`（新增 payment_provider 字段）
- Modify: `model/log.go`（日志类型相关）
- Keep: `model/token_dept.go`（本地新增，保留）
- Keep: `model/ranking.go`（本地新增，保留）
- Keep: `model/token_stats.go`（本地新增，保留）

**Step 1: 解决 model/main.go 冲突**

打开 `model/main.go`，找到 `AutoMigrate` 调用处的冲突标记。

规则：
- 保留 upstream 新增的模型（`TopUp`、`SubscriptionPlan` 等）
- 保留本地新增的模型（`TokenDept`、`Ranking` 等）
- 删除冲突标记 `<<<<<<<`、`=======`、`>>>>>>>`

**Step 2: 解决 model/token.go 冲突**

`key` 字段冲突：本地是 `char(48)`，upstream 是 `varchar(128)`。
选择 upstream 的 `varchar(128)`（支持更长 legacy token）：

```go
Key string `json:"key" gorm:"type:varchar(128);uniqueIndex"`
```

**Step 3: 解决其余 model/ 冲突**

对每个冲突文件：
- upstream 新增的字段/逻辑：保留
- 本地新增的字段/逻辑：保留
- 两边都修改同一行：优先保留本地逻辑，同时纳入 upstream 的改进

**Step 4: 标记 model/ 冲突已解决**

```bash
git add model/
```

---

### Task 4: 解决后端冲突 — controller/ 目录

**Files:**
- Modify: `controller/option.go`（设置项相关）
- Modify: `controller/token.go`（token 相关）
- Modify: `controller/topup.go`（充值相关）
- Keep: `controller/ranking.go`（本地新增）
- Keep: `controller/token_dept.go`（本地新增）
- Keep: `controller/token_stats.go`（本地新增）

**Step 1: 逐一解决 controller/ 冲突**

对每个冲突文件，原则同 Task 3：
- 本地新增的 controller 文件（ranking.go、token_dept.go、token_stats.go）直接保留
- 有冲突的文件：保留双方的改动，手动合并

**Step 2: 标记解决**

```bash
git add controller/
```

---

### Task 5: 解决后端冲突 — relay/、service/、setting/ 目录

**Files:**
- Modify: `relay/helper/price.go`（定价逻辑）
- Keep: `relay/helper/price_dynamic.go`（本地新增）
- Modify: `service/quota.go`、`service/text_quota.go`
- Keep: `service/intent_intercept.go`（本地新增）
- Keep: `setting/ratio_setting/dynamic_pricing.go`（本地新增）
- Keep: `setting/tag_usable_groups.go`（本地新增）

**Step 1: 解决 relay/helper/price.go 冲突**

本地新增了动态定价调用逻辑，upstream 也修改了 price.go。
保留双方改动，确保动态定价入口不丢失。

**Step 2: 解决 service/ 冲突**

`service/quota.go` 和 `service/text_quota.go` 有 upstream 的分层计费修复，保留。

**Step 3: 标记解决**

```bash
git add relay/ service/ setting/
```

---

### Task 6: 解决前端冲突 — web/src/ 目录

**Files:**
- Modify: `web/src/` 下有冲突的文件

**Step 1: 查看 web/src/ 冲突文件**

```bash
git diff --name-only --diff-filter=U | grep "^web/src/"
```

**Step 2: 解决策略**

`web/src/` 是旧前端，新前端是 `web/default/`。对于 `web/src/` 的冲突：
- 本地定制的组件/页面：保留本地版本（`git checkout --ours web/src/path/to/file`）
- upstream 对旧前端的修改：可以忽略（因为旧前端将被新前端替代）

```bash
# 对 web/src/ 下所有冲突文件，优先保留本地版本
git checkout --ours web/src/
git add web/src/
```

**Step 3: 解决其他零散冲突**

```bash
git diff --name-only --diff-filter=U
```

对剩余冲突文件逐一处理，原则：保留本地定制逻辑 + 纳入 upstream 的 bug 修复。

**Step 4: 完成合并提交**

```bash
git add -A
git commit -m "chore: merge upstream/main (v1.0 frontend + 206 commits)

- 全量合并 upstream/main，含 v1.0 新前端 web/default
- 保留本地定制：TokenDept、Ranking、动态定价、意图拦截
- tokens.key 类型变更待手动执行 SQL

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 7: 验证后端编译

**Files:**
- 无文件变更，验证步骤

**Step 1: 编译后端**

```bash
cd /data/new-api
go build ./...
```

Expected: 无错误输出，命令正常退出

**Step 2: 如有编译错误，逐一修复**

常见问题：
- import 路径冲突：检查 `go.mod` 是否有变化
- 类型不匹配：检查冲突解决时是否引入了不一致的类型
- 函数签名变更：对照 upstream 的改动调整调用方

**Step 3: 运行后端测试**

```bash
go test ./model/... ./service/... ./relay/... -count=1 -timeout 60s
```

Expected: 所有测试通过（或仅有需要 DB 连接的测试跳过）

---

## 阶段二：数据库变更

### Task 8: 执行手动 DB 变更

**Files:**
- 无代码文件变更，纯 SQL 操作

**Step 1: 找到 PostgreSQL 容器**

```bash
docker ps | grep postgres
```

记录容器 ID 或名称。

**Step 2: 执行 tokens.key 类型变更**

```bash
docker exec -it <容器名> psql -U <用户名> -d <数据库名> -c \
  "ALTER TABLE tokens ALTER COLUMN key TYPE varchar(128);"
```

Expected: `ALTER TABLE`

**Step 3: 验证变更**

```bash
docker exec -it <容器名> psql -U <用户名> -d <数据库名> -c \
  "\d tokens" | grep " key "
```

Expected: `key | character varying(128) | ...`

**Step 4: 备注**

`users.created_at`、`users.last_login_at`、`top_ups.payment_provider` 这三列由 AutoMigrate 在服务启动时自动添加，无需手动操作。

---

## 阶段三：前端定制功能迁移到 web/default

> 新前端技术栈：TanStack Router（文件路由）、Radix UI + shadcn/ui 组件、Tailwind CSS、Zustand、TypeScript
>
> 参考模式：`web/default/src/features/system-settings/models/` 下的现有 section 实现

### Task 9: 了解新前端 API 调用模式

**Files:**
- Read: `web/default/src/lib/api.ts`
- Read: `web/default/src/features/system-settings/api.ts`
- Read: `web/default/src/features/usage-logs/api.ts`

**Step 1: 阅读 API 工具函数**

```bash
cat web/default/src/lib/api.ts
```

了解 `api.get/post/put/delete` 的用法，这是新前端统一的 HTTP 客户端。

**Step 2: 阅读一个完整的 feature 实现**

```bash
cat web/default/src/features/system-settings/models/ratio-settings-card.tsx
```

了解：如何调用 API、如何使用 Radix UI 组件、如何用 Tailwind 写样式。

---

### Task 10: 迁移动态定价设置页到新前端

**Files:**
- Create: `web/default/src/features/system-settings/models/dynamic-pricing-card.tsx`
- Modify: `web/default/src/features/system-settings/models/section-registry.tsx`
- Reference: `web/src/pages/Setting/Ratio/DynamicPricingSettings.jsx`（旧实现）

**Step 1: 创建动态定价 Card 组件**

在 `web/default/src/features/system-settings/models/dynamic-pricing-card.tsx` 中实现：

```tsx
import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { api } from '@/lib/api'
import { toast } from 'sonner'

const PLACEHOLDER = JSON.stringify({
  'gemini-2.5-pro': {
    model: 'gemini-2.5-pro',
    tiers: [
      { min_input_tokens: 0, max_input_tokens: 32000, input_ratio: 1, output_ratio: 1 },
      { min_input_tokens: 32001, max_input_tokens: 200000, input_ratio: 2, output_ratio: 2 },
      { min_input_tokens: 200001, max_input_tokens: -1, input_ratio: 4, output_ratio: 4 },
    ],
  },
}, null, 2)

interface DynamicPricingCardProps {
  defaultValue?: string
}

export function DynamicPricingCard({ defaultValue = '' }: DynamicPricingCardProps) {
  const { t } = useTranslation()
  const [value, setValue] = useState(defaultValue)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    setValue(defaultValue)
  }, [defaultValue])

  async function handleSave() {
    // 验证 JSON
    try {
      if (value.trim()) JSON.parse(value)
    } catch {
      toast.error(t('Invalid JSON format'))
      return
    }
    setSaving(true)
    try {
      await api.put('/api/option/', { key: 'DynamicPricing', value })
      toast.success(t('Saved successfully'))
    } catch {
      toast.error(t('Save failed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Dynamic Pricing')}</CardTitle>
        <CardDescription>
          {t('Configure tiered pricing rules based on input token count. Use -1 for max_input_tokens to indicate no upper limit.')}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        <Textarea
          value={value}
          onChange={(e) => setValue(e.target.value)}
          placeholder={PLACEHOLDER}
          className="font-mono text-sm min-h-[400px]"
        />
        <Button onClick={handleSave} disabled={saving}>
          {saving ? t('Saving...') : t('Save')}
        </Button>
      </CardContent>
    </Card>
  )
}
```

**Step 2: 注册到 section-registry**

修改 `web/default/src/features/system-settings/models/section-registry.tsx`，在 `MODELS_SECTIONS` 数组末尾添加：

```tsx
// 在文件顶部 import 区域添加：
import { DynamicPricingCard } from './dynamic-pricing-card'

// 在 MODELS_SECTIONS 数组末尾添加：
{
  id: 'dynamic-pricing',
  titleKey: 'Dynamic Pricing',
  descriptionKey: 'Configure tiered pricing rules by input token count',
  build: (settings: ModelSettings) => (
    <DynamicPricingCard
      defaultValue={settings['DynamicPricing'] ?? ''}
    />
  ),
},
```

**Step 3: 更新 ModelSettings 类型（如需要）**

检查 `web/default/src/features/system-settings/types.ts`，确认 `ModelSettings` 包含 `DynamicPricing` 字段，如没有则添加：

```ts
DynamicPricing?: string
```

**Step 4: 验证构建**

```bash
cd /data/new-api/web/default
bun run build 2>&1 | tail -20
```

Expected: 无 TypeScript 错误，构建成功

**Step 5: 提交**

```bash
cd /data/new-api
git add web/default/src/features/system-settings/models/
git commit -m "feat(frontend): 迁移动态定价设置页到新前端 web/default

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 11: 迁移 Ranking 排行榜页到新前端

**Files:**
- Create: `web/default/src/features/ranking/index.tsx`
- Create: `web/default/src/features/ranking/api.ts`
- Create: `web/default/src/features/ranking/types.ts`
- Create: `web/default/src/routes/_authenticated/ranking/index.tsx`
- Modify: `web/default/src/routes/_authenticated/route.tsx`（添加导航项）
- Reference: `web/src/pages/Ranking/index.jsx`（旧实现）

**Step 1: 创建 API 层**

`web/default/src/features/ranking/api.ts`:

```ts
import { api } from '@/lib/api'

export interface RankingParams {
  type: 'user' | 'token' | 'group' | 'model' | 'channel'
  period: string
  limit: number
  start_time?: string
  end_time?: string
}

export interface RankingItem {
  name: string
  quota: number
  request_count: number
  [key: string]: unknown
}

export async function getRanking(params: RankingParams): Promise<RankingItem[]> {
  const res = await api.get<{ data: RankingItem[] }>('/api/ranking', { params })
  return res.data.data ?? []
}
```

**Step 2: 创建 Ranking 主组件**

`web/default/src/features/ranking/index.tsx`：

实现与旧前端等价的功能：
- Tabs：用户/令牌/分组/模型/渠道排行（管理员可见全部，普通用户只见令牌/分组/模型）
- 时间范围选择：今日/本周/本月/近7天/近30天/近90天/近180天/全部/自定义
- Top N 选择：50/100/200
- 数据表格：名称、消耗额度、请求次数
- 本地过滤器（搜索框）
- 错误细分折叠列（管理员可见）

使用新前端组件：
- `@/components/ui/tabs` — Tabs
- `@/components/ui/select` — Select
- `@/components/ui/input` — Input
- `@/components/ui/table` — Table
- `@/components/ui/collapsible` — 折叠列

**Step 3: 创建路由文件**

`web/default/src/routes/_authenticated/ranking/index.tsx`:

```tsx
import { createFileRoute } from '@tanstack/react-router'
import { Ranking } from '@/features/ranking'

export const Route = createFileRoute('/_authenticated/ranking/')({
  component: Ranking,
})
```

**Step 4: 添加导航项**

找到新前端的侧边栏导航配置文件（通常在 `web/default/src/components/layout/` 或 `web/default/src/lib/nav.ts`），添加 Ranking 入口：

```bash
grep -r "usage-logs\|channels\|dashboard" web/default/src/components/layout/ --include="*.tsx" -l
```

在找到的导航配置文件中，参照现有导航项格式添加 Ranking。

**Step 5: 验证构建**

```bash
cd /data/new-api/web/default
bun run build 2>&1 | tail -20
```

**Step 6: 提交**

```bash
cd /data/new-api
git add web/default/src/features/ranking/ web/default/src/routes/_authenticated/ranking/
git commit -m "feat(frontend): 迁移 Ranking 排行榜页到新前端 web/default

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 12: 迁移 TokenDept 诊断 UI 到新前端

**Files:**
- Create: `web/default/src/features/token-dept/diagnose-dialog.tsx`
- Modify: `web/default/src/features/keys/` 相关文件（集成诊断入口）
- Reference: `web/src/components/settings/` 中 TokenDept 相关组件

**Step 1: 查看旧前端 TokenDept 诊断组件**

```bash
grep -r "TokenDept\|token_dept\|diagnose" web/src/ --include="*.jsx" -l
```

阅读找到的文件，了解诊断功能的 API 调用和 UI 逻辑。

**Step 2: 创建诊断 Dialog 组件**

`web/default/src/features/token-dept/diagnose-dialog.tsx`：

实现诊断弹窗，调用 `/api/token_dept/diagnose` 接口，展示：
- 部门额度状态
- 模型权限检查结果
- 警告信息

使用 `@/components/ui/dialog` 组件。

**Step 3: 集成到 Keys 页面**

在 `web/default/src/features/keys/` 中找到 Token 列表的操作按钮区域，添加"诊断"按钮，点击打开诊断 Dialog。

**Step 4: 验证构建并提交**

```bash
cd /data/new-api/web/default && bun run build 2>&1 | tail -10
cd /data/new-api
git add web/default/src/features/token-dept/
git commit -m "feat(frontend): 迁移 TokenDept 诊断 UI 到新前端 web/default

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

### Task 13: 补充 i18n 翻译 key

**Files:**
- Modify: `web/default/src/i18n/` 下的翻译文件（如存在）
- Reference: `web/src/i18n/locales/zh-CN.json`、`web/src/i18n/locales/en.json`

**Step 1: 查看新前端 i18n 结构**

```bash
find web/default/src -name "*.json" | grep -i i18n | head -10
# 或
ls web/default/src/i18n/ 2>/dev/null || ls web/default/public/locales/ 2>/dev/null
```

**Step 2: 提取本地定制功能的翻译 key**

```bash
grep -r "t('" web/default/src/features/ranking/ web/default/src/features/token-dept/ \
  web/default/src/features/system-settings/models/dynamic-pricing-card.tsx \
  --include="*.tsx" | grep -o "t('[^']*')" | sort -u
```

**Step 3: 在翻译文件中补充缺失的 key**

对照旧前端的翻译文件，在新前端对应的翻译文件中补充中英文翻译。

**Step 4: 提交**

```bash
git add web/default/src/i18n/
git commit -m "feat(i18n): 补充动态定价、Ranking、TokenDept 翻译 key

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## 阶段四：验证 + 合入 main

### Task 14: 全量构建验证

**Files:**
- 无文件变更，验证步骤

**Step 1: 后端全量构建**

```bash
cd /data/new-api
go build ./...
```

Expected: 无错误

**Step 2: 后端测试**

```bash
go test ./model/... ./service/... ./relay/helper/... -count=1 -timeout 120s
```

Expected: 所有测试通过

**Step 3: 新前端构建**

```bash
cd /data/new-api/web/default
bun install
bun run build
```

Expected: 构建成功，`dist/` 目录生成

**Step 4: 检查构建产物嵌入**

```bash
cd /data/new-api
grep -r "web/dist\|web/default/dist" --include="*.go" | head -5
```

确认 Go embed 指令指向正确的构建产物目录。

---

### Task 15: 合入 main + 推送

**Files:**
- 无文件变更，纯 git 操作

**Step 1: 确认分支状态**

```bash
cd /data/new-api
git log --oneline -5
git status
```

Expected: 工作区干净，所有变更已提交

**Step 2: 切回 main 并合入**

```bash
git checkout main
git merge feature/upstream-sync-v1 --no-ff -m "feat: 全量合并 upstream v1.0 + 前端迁移

- 合并 upstream/main 206 个提交（含 v1.0 全新前端 web/default）
- 保留本地定制：TokenDept、Ranking、动态定价、意图拦截
- 迁移定制功能到新前端：动态定价设置页、Ranking 排行榜、TokenDept 诊断
- tokens.key 类型已手动变更为 varchar(128)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

**Step 3: 推送到 origin**

```bash
git push origin main
```

**Step 4: 清理分支（可选）**

```bash
git branch -d feature/upstream-sync-v1
```

---

## 检查清单

合并完成后逐项确认：

- [ ] `go build ./...` 无错误
- [ ] `go test ./...` 通过（或仅 DB 相关测试跳过）
- [ ] `cd web/default && bun run build` 无错误
- [ ] `tokens.key` 列类型已变更为 `varchar(128)`
- [ ] 服务启动后 AutoMigrate 正常（`users.created_at`、`users.last_login_at`、`top_ups.payment_provider` 自动添加）
- [ ] 动态定价设置页在新前端可访问
- [ ] Ranking 排行榜在新前端可访问
- [ ] TokenDept 诊断功能在新前端可用
- [ ] 已推送到 origin/main

## 回滚方案

如合并后出现问题：

```bash
# 回滚到合并前的 main
git checkout main
git reset --hard <合并前的 commit hash>
git push origin main --force-with-lease
```

数据库回滚（如 AutoMigrate 出问题）：
- 新增的列（`created_at`、`last_login_at`、`payment_provider`）可以 `ALTER TABLE DROP COLUMN` 删除
- `tokens.key` 类型回滚：`ALTER TABLE tokens ALTER COLUMN key TYPE char(48);`（数据不丢失，但超过 48 字符的 key 会被截断）
