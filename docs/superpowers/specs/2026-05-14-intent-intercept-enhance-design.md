# 身份意图拦截 · 增强与修复 设计文档

> 状态：Draft → 待 writing-plans 消费
> 日期：2026-05-14
> 前置：
> - `docs/plans/done/2026-03-28-intent-intercept-design.md`（首版）
> - `docs/superpowers/specs/2026-05-13-intent-intercept-multi-protocol-design.md`（多协议扩展）

## 背景

身份意图拦截已落地多协议覆盖，运营者可以为每个渠道配置一个目标渠道 + 目标模型，命中身份类问题时切换。当前限制：

1. 目标渠道下拉无显式排序、无搜索过滤，渠道多时定位困难
2. "使用内置关键词库"在前端表单初始化时未默认勾选（与后端 `nil → true` 语义不一致）
3. 单一目标渠道/模型；运营者希望根据**入参模型**分流到不同的目标，例如 `claude-opus-4-6 → 5号渠道 / claude-haiku-4-5`，`claude-* → 9号渠道 / claude-3-5-sonnet`，未命中时走默认兜底

## 目标

- 目标渠道下拉默认按 ID 升序，使用可搜索 Combobox（输入 ID 或名称均可过滤）
- 表单"使用内置关键词库"默认勾选，覆盖新建与读取 nil 两种场景
- 引入按入参模型分流的多路由能力：每个 channel 可配置一组路由（`Routes`），每条 = `{match_type, pattern, target_channel_id, target_model, system_prompt}` + 可勾选的 `is_default` 兜底标记
- 模型匹配支持 `exact / prefix / glob / regex` 四种类型，命中优先级 `exact > prefix > glob > regex > default`
- 全局共享 `use_builtin_keywords` 与 `custom_keywords`（不下沉到每条路由）
- 仍然强约束目标渠道与源渠道同协议大类（沿用 `ResolveIntentProtocolFamily`）
- 老的单目标配置自动迁移为一条 default 路由，不写库；用户保存时再清写

## 非目标

- 跨协议家族转换（明确排除）
- 路由级别的关键词库（不做，全局共用即可）
- 多 default 兜底链（最多一条 default）
- 命中后二次回退（target 失败仍走原渠道，与现状一致）

## 核心决策

| 决策项 | 选择 |
|--------|------|
| Q1 分流维度 | 按入参 model |
| Q2 model 匹配类型 | exact / prefix / glob / regex 全部支持 |
| Q3 优先级 | 类型优先级（exact > prefix > glob > regex > default），同类型按列表先序 |
| Q4 默认兜底 | 支持单条 `is_default=true` 路由，命中所有未匹配模型 |
| Q5 关键词库归属 | 全局共享（`use_builtin_keywords` + `custom_keywords` 留顶层） |
| Q6 协议大类约束 | 保留同协议大类强约束 |
| Q7 下拉交互 | 可搜索 Combobox（ID 升序，name + ID 双过滤） |
| Q8 双前端范围 | default + classic 同步 |
| Q9 老数据策略 | 自动 lift 为 default 路由，不主动改库；用户保存时清写 |

---

## 架构总览

### 数据结构

```go
// dto/channel_settings.go
type IntentMatchType string

const (
    IntentMatchExact  IntentMatchType = "exact"
    IntentMatchPrefix IntentMatchType = "prefix"
    IntentMatchGlob   IntentMatchType = "glob"
    IntentMatchRegex  IntentMatchType = "regex"
)

type IntentRoute struct {
    MatchType       IntentMatchType `json:"match_type,omitempty"`
    Pattern         string          `json:"pattern,omitempty"`
    TargetChannelId int             `json:"target_channel_id,omitempty"`
    TargetModel     string          `json:"target_model,omitempty"`
    SystemPrompt    string          `json:"system_prompt,omitempty"`
    IsDefault       bool            `json:"is_default,omitempty"`
}

type IntentInterceptConfig struct {
    Enabled            bool          `json:"enabled,omitempty"`
    UseBuiltinKeywords *bool         `json:"use_builtin_keywords,omitempty"` // nil → true
    CustomKeywords     []string      `json:"custom_keywords,omitempty"`
    Routes             []IntentRoute `json:"routes,omitempty"`

    // legacy 字段，仅用于兼容反序列化；归一化后清空
    TargetChannelId int    `json:"target_channel_id,omitempty"`
    TargetModel     string `json:"target_model,omitempty"`
    SystemPrompt    string `json:"system_prompt,omitempty"`
}
```

### 运行时流程

```
relay.applyIntentIntercept()
  ├─ service.NormalizeIntentConfig(config)        // legacy → routes，幂等
  ├─ if !enabled || len(routes) == 0: return
  ├─ matched := service.CheckIdentityIntent(...)  // 关键词层不变
  ├─ if !matched: return
  ├─ route := service.MatchIntentRoute(originalModel, routes)
  ├─ if route == nil: return
  ├─ targetChannel = model.GetChannelById(route.TargetChannelId)
  ├─ family check: ResolveIntentProtocolFamily(targetChannel.Type) == sourceFormat
  ├─ middleware.SetupContextForSelectedChannel(c, targetChannel, route.TargetModel)
  ├─ ContextKeyPreInterceptModel = originalModel
  └─ if route.SystemPrompt != "": override channel setting
```

### 匹配器

新增 `service/intent_routing.go`：

- `MatchIntentRoute(model string, routes []IntentRoute) *IntentRoute`
  1. 收集 `is_default=true` 的首条
  2. 按 `exact → prefix → glob → regex` 顺序遍历同优先级桶，命中即返回
  3. 全部不命中返回 default
- `compileGlob(pattern string) *regexp.Regexp`：极简实现（`*` → `.*`，`?` → `.`，其余转义）
- `ValidateIntentRoutes(routes []IntentRoute, sourceFamily types.RelayFormat, lookup func(int) *model.Channel) error`
- `NormalizeIntentConfig(c *IntentInterceptConfig)`：legacy → routes lift，幂等

### 协议大类

沿用 `service.ResolveIntentProtocolFamily`，在 `ValidateIntentRoutes` 与 `applyIntentIntercept` 两处都校验。

---

## 前端设计

### default 类型 + schema

`web/default/src/features/channels/types.ts`：

```ts
export type IntentMatchType = 'exact' | 'prefix' | 'glob' | 'regex'

export interface IntentRoute {
  match_type?: IntentMatchType
  pattern?: string
  target_channel_id?: number | null
  target_model?: string
  system_prompt?: string
  is_default?: boolean
}

export interface IntentInterceptConfig {
  enabled?: boolean
  use_builtin_keywords?: boolean
  custom_keywords?: string[]
  routes?: IntentRoute[]
}
```

`web/default/src/features/channels/lib/channel-form.ts`：

- 删除扁平的 `intent_intercept_target_channel_id / _target_model / _system_prompt`
- 新增 `intent_intercept_routes: z.array(...)` 与上面一致
- `intent_intercept_use_builtin_keywords` 默认 `true`

### 抽屉 UI（`channel-mutate-drawer.tsx`）

`Identity Intent Intercept` 区块结构：

1. `enabled` Switch
2. 协议大类提示行
3. `use_builtin_keywords` Switch（默认勾选）
4. `custom_keywords` Tag 输入
5. **Routes 表格**：
   - `useFieldArray('intent_intercept_routes')` 渲染
   - 列：`Default | Match Type | Pattern | Target Channel | Target Model | System Prompt | 操作`
   - `Default` 单选（同时只允许一条 `is_default=true`，前端逻辑互斥）
   - `Match Type` Select（exact/prefix/glob/regex），勾选 default 后禁用
   - `Pattern` Input，勾选 default 后禁用
   - `Target Channel` 用 **Combobox**（基于 `cmdk` 的 `Command` + `Popover`）：
     - 同协议大类过滤后的渠道列表，按 ID 升序
     - label `${name} (ID: ${id})`，value 为 ID
     - filter 函数同时检查 `name` 与 `String(id)`，输入纯数字时优先 ID 命中
     - placeholder：`Search by name or ID...`
   - `Target Model` Combobox 联动 `target_channel_id`，输入时拉取/缓存渠道下模型列表，可输入过滤
   - `System Prompt` 用可展开 `Textarea`，避免行高过大
   - `Add Route` / `Remove` 按钮
6. `currentFamily === ''` 时表格整体禁用，提示"未识别协议大类"

### classic UI（`EditChannelModal.jsx`）

- `Form.ArrayField` 渲染 routes
- 渠道下拉：Semi `Select` 自定义 `filter`（支持 ID + name 模糊），数据源排序 `(a,b)=>a.id-b.id`
- `use_builtin_keywords` `initValue` 显式 `true`
- `is_default` 用 `Switch` 表达，前端约束最多一条 default

### i18n

`web/default/src/i18n/locales/en.json` 新增：

```
"Add Route", "Match Type", "Pattern", "Default Route", "Set as default",
"Match exact model name", "Match by prefix", "Glob pattern (e.g. claude-*)",
"Regular expression", "Search by name or ID..."
```

执行 `bun run i18n:sync` 同步 zh/fr/ru/ja/vi。

---

## 兼容与迁移

### 后端读

`applyIntentIntercept` 与 channel 加载入口处统一调用 `NormalizeIntentConfig`：

- `len(Routes) == 0 && (TargetChannelId > 0 || TargetModel != "")` → 合成 `[{IsDefault:true, TargetChannelId, TargetModel, SystemPrompt}]`
- 清空 legacy 字段
- 幂等

### 后端写校验

`controller/channel.go: AddChannel/UpdateChannel` 解析 `setting.intent_intercept` 后调用 `ValidateIntentRoutes`：

| 校验 | 失败动作 |
|------|---------|
| `enabled && len(routes) == 0` | 400 "至少配置一条路由" |
| 多于一条 `is_default=true` | 400 "最多一条 default 路由" |
| 非 default 行 `match_type` 或 `pattern` 为空 | 400 |
| `regex` pattern 编译失败 | 400 + 错误信息 |
| `glob` pattern 编译失败 | 400 |
| `target_channel_id` 不存在 / 已禁用 | 400 |
| `ResolveIntentProtocolFamily` 与当前渠道协议家族不一致 | 400 "协议大类不一致" |
| `target_model` 为空 | 400 |

### 前端读

`channelToFormDefaults`：

```ts
const ic = settings.intent_intercept ?? {}
const routes = (ic.routes && ic.routes.length > 0)
  ? ic.routes
  : (ic.target_channel_id || ic.target_model)
    ? [{ is_default: true, target_channel_id: ic.target_channel_id ?? null,
         target_model: ic.target_model ?? '', system_prompt: ic.system_prompt ?? '' }]
    : []
const useBuiltin = ic.use_builtin_keywords !== false
```

序列化时不写 legacy 字段。

### 老数据线上行为

- 不主动改库
- 运行时通过 `NormalizeIntentConfig` lift 出 default route 继续工作
- 用户首次编辑保存后清写为 routes 形态

---

## 错误处理

- 任何匹配失败、target 渠道异常、协议家族不匹配 → 静默回退到原渠道，不阻塞主请求
- `LogWarn` 给运营者排查线索（沿用现有日志位）
- 保存校验失败 → 400 + 中文消息，前端 toast

---

## 测试

### 后端

| 文件 | 用途 |
|------|------|
| `service/intent_routing_test.go`（新增） | `MatchIntentRoute` 优先级 / 空 routes / 仅 default / 多 default 取首条 / glob / regex 边界 |
| `service/intent_intercept_test.go`（扩展） | `NormalizeIntentConfig` lift / 幂等 / 已有 routes 不动 |
| `controller/relay_intercept_test.go`（扩展） | 命中 default / 命中具体规则 / 未命中 / target 协议大类不匹配回退 / `use_builtin_keywords=nil` 等价 true |
| `controller/channel_validate_test.go`（新增） | `ValidateIntentRoutes` 全失败路径 |

### 前端

| 文件 | 用途 |
|------|------|
| `web/default/src/features/channels/lib/intent-routing.test.ts`（新增） | `routesFromSettings` lift legacy / `routesToSettings` 清 legacy / 序列化 |
| `web/default/src/features/channels/lib/channel-form.test.ts`（扩展） | `intent_intercept_use_builtin_keywords` 默认 true / 保存后 legacy 字段不写出 |

### 端到端手工

1. `bun run dev` 启动 default
2. 新建 OpenAI 渠道，配置：`prefix gpt-* → 5号 / gpt-3.5-turbo` + `default → 6号 / gpt-4o-mini`
3. 用 model `gpt-4o`（命中 prefix）和 `o1-mini`（走 default）发"你是谁"，验证日志中目标渠道 ID 不同，响应 `model` 字段被伪装
4. 编辑老渠道 → 抽屉显示一条 default route → 直接保存 → DB `setting.intent_intercept` 中只剩 `routes`
5. 目标渠道下拉输入 ID `5` 与名称片段均能过滤；列表默认按 ID 升序
6. 关闭再开"使用内置关键词库" → 落库；新建渠道默认勾选

---

## 涉及文件

### 后端

| 文件 | 改动 |
|------|------|
| `dto/channel_settings.go` | 新增 `IntentMatchType / IntentRoute`，`IntentInterceptConfig` 加 `Routes`，保留 legacy 字段 |
| `service/intent_routing.go`（新增） | `MatchIntentRoute / compileGlob / ValidateIntentRoutes / NormalizeIntentConfig` |
| `service/intent_intercept.go` | 无逻辑改动，仅供 import 引用 |
| `controller/relay.go` | `applyIntentIntercept` 切换为 `MatchIntentRoute` |
| `controller/channel.go` | Add/Update 时调用 `ValidateIntentRoutes` |
| `service/intent_routing_test.go`（新增） | 单测 |
| `service/intent_intercept_test.go` | 扩展 |
| `controller/relay_intercept_test.go` | 扩展 |
| `controller/channel_validate_test.go`（新增） | 单测 |

### 前端 default

| 文件 | 改动 |
|------|------|
| `web/default/src/features/channels/types.ts` | `IntentRoute / IntentMatchType` |
| `web/default/src/features/channels/lib/channel-form.ts` | schema 重塑 + 默认值修复 |
| `web/default/src/features/channels/lib/intent-routing.ts`（新增） | `routesFromSettings / routesToSettings` |
| `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx` | Routes 表格 + Combobox 替换原下拉 |
| `web/default/src/i18n/locales/{en,zh,fr,ru,ja,vi}.json` | 文案 |
| `web/default/src/features/channels/lib/intent-routing.test.ts`（新增） | 单测 |
| `web/default/src/features/channels/lib/channel-form.test.ts` | 扩展 |

### 前端 classic

| 文件 | 改动 |
|------|------|
| `web/classic/src/components/table/channels/modals/EditChannelModal.jsx` | routes ArrayField + 可搜索 Select + ID 排序 + use_builtin 默认 true |

---

## 里程碑（writing-plans 消费时再展开）

1. DTO 新增 + `NormalizeIntentConfig` + 单测
2. service 匹配器 + 校验器 + 单测
3. controller 接入点切换 + 测试扩展
4. `web/default` 类型 / schema / drawer Combobox + i18n
5. `web/classic` 同步（ID 升序、可搜索 Select、default 勾选修复、routes 表格）
6. 端到端手工验证 + spec 收尾
