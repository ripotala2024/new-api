# 设计文档：一令牌多分组（令牌级多分组 + 分组优先级路由）

> **2026-08-14 修订**：字段关系由「读侧拼接 [Group]+Groups」改为「写侧归一化保证 Groups[0]==Group」，见 `docs/superpowers/plans/2026-08-14-token-group-groups-invariant.md`。
>
> 状态：设计已与用户确认，待 spec 复审 → 实施计划。
> 关联：需求 `token令牌&分组优化.docx`；前置调研 `docs/superpowers/plans/2026-07-23-token-multi-group-discount-research.md`、`2026-07-24-token-multi-group-feasibility.md`。
> 术语：本文「分组」= 渠道分组（决定命中哪些渠道 + 折扣倍率）。

---

## 一、目标与范围

### 目标
将令牌由「只能关联一个分组」扩展为「一个默认分组 + 多个有序可用分组」。请求进入后，按分组排列顺序依次尝试，命中即锁定该分组的倍率与组内渠道路由。

### 明确不改动
- 分组倍率 / 渠道倍率逻辑（`setting/ratio_setting/group_ratio.go`、`HandleGroupRatio`）
- 分组内渠道路由（`model/ability.go` 的 priority + weight 加权随机）
- 四种计费模式（按量 / 按次 / 任务 / 阶梯表达式）的倍率叠乘
- 日志落库与使用日志渲染（`Log.Group` 已存实际命中分组）

### 本轮范围
- 后端：令牌多分组字段、跨组路由、鉴权透传、令牌 CRUD API
- 前端：**仅 `web/classic`（旧版 UI）**；`web/default` 本轮不改（后端 API 已为其预留，将来可直接接入）
- 限流：不改，继续按默认分组 `Group` 作 key

### 已确认的关键决策
| 决策点 | 选定方案 |
|--------|---------|
| 实现模式 | **独立多分组模式**（不重载 auto，新增判定分支） |
| 优先级表达 | **顺序即优先级**（有序数组，数组下标即优先级） |
| 越权校验 | **令牌可用分组必须 ⊆ 用户可用分组**，路由时取交集静默剔除 |
| 限流粒度 | **按令牌 / 默认分组限流**（现有逻辑不动） |
| 字段关系 | 不变式 `Groups[0] == Group`，由写侧 `NormalizeGroups()` 保证；路由候选队列 = `Groups` |

---

## 二、数据模型

`model/token.go` 的 Token struct，在 `CrossGroupRetry` 字段后新增：

```go
Groups string `json:"groups" gorm:"type:text"` // 有序可用分组 JSON 数组，不含默认 Group；空=未启用多分组
```

- **存储**：JSON 数组字符串，如 `["gpt_tier2","cheap"]`；空串或 `[]` 表示老令牌（未启用多分组）。
- **旧 `Group` 保留**为默认分组，语义不变。
- `Token.Update()` 的 `Select(...)` 列表追加 `"groups"`，否则更新丢字段。
- **新增方法** `func (token *Token) GetGroupsList() []string`：`common.Unmarshal` 解析 JSON，失败返回空切片。
- **三库兼容**：TEXT 列；SQLite 用 `ALTER TABLE ... ADD COLUMN`（`model/main.go` 现有迁移模式）；不使用 JSONB / 关联表。

---

## 三、路由候选队列构造

核心规则：**候选队列 = Groups ∩ GetUserUsableGroups(userGroup)**

```
候选队列 = Groups ∩ GetUserUsableGroups(userGroup)
```

- 写侧 `NormalizeGroups()` 已保证 `Groups[0] == Group`，默认分组天然在首位（最高优先级）。
- **交集实现越权校验**：令牌绑定但用户已无权访问的分组被静默剔除（与现有 `auth.go:432` 单分组校验精神一致）。
- `Groups` 为空仅出现在「无分组」令牌上（`Group` 也为空），此时令牌跟随用户默认分组。

---

## 四、channel_select.go 跨组路由改造

`service/channel_select.go` 的 `CacheGetRandomSatisfiedChannel`（现 L96）新增「多分组」判定分支，**与现有 auto 分支并列**：

```
if 令牌多分组(TokenGroups 非空):
    候选队列 = 第三节规则构造
    for i := autoGroupIndex; i < len(候选队列); i++:
        组 = 候选队列[i]
        channel = GetRandomSatisfiedChannel(组, 模型, priorityRetry, path, usedIds)
        if channel == nil:                    // 该组无此模型可用渠道
            SetContextKey(AutoGroupIndex, i+1); priorityRetry 归零; continue
        SetContextKey(ContextKeyAutoGroup, 组) // 复用现有 key → HandleGroupRatio 回填倍率
        selectGroup = 组
        // 组内失败重试：复用现有 priorityRetry >= RetryTimes 才切下一组的逻辑
        break
else:
    走现有 auto / 单分组分支（零改动）
```

### 关键设计：复用现有跨组状态机
多分组分支**复用** `ContextKeyAutoGroupIndex` / `ContextKeyAutoGroup` / `priorityRetry` 状态机，仅候选队列来源不同（令牌 `Groups` vs 用户 auto 全集）。

该状态机的行为「每组用完所有优先级层才切下一组」正是 docx「五、组内兜底优先、跨组兜底其次」的要求，因此免费复用。

### docx 强调的坑天然规避
切换分组只在两种情况发生：
1. `channel == nil`（当前组根本没有该模型的可用渠道）；
2. `priorityRetry` 耗尽（组内所有优先级层都试过）。

**单个渠道失败不会触发切组**——组内先按 priority 降级 + 同层加权随机兜底，组内彻底试完才跨组。

### 互斥约束
令牌的路由模式三选一：**单分组 / auto / 多分组**，同一请求内不混用（三者共用同一套 `AutoGroupIndex` 状态机）。

### 重试预算模型（策略甲：复用现有 auto，切组归零）

沿用现有 auto 机制的重试语义，**不新增跨组次数控制**：

- **每个分组独立享有完整的组内重试预算** `RetryTimes`。切换到下一个分组时，`channel_select.go` 执行 `param.SetRetry(0)` 将组内重试计数归零，配合 `ResetRetryNextTry()` 让外层 `relay.go:204 retryLoop` 的下一次 `IncreaseRetry()` 空转一次，避免归零后被立即 +1。
- **切组只发生在**：① 当前组无该模型可用渠道（`channel==nil`）；② 当前组组内重试耗尽（`priorityRetry >= RetryTimes`）。
- **无跨组总上限**：一次请求最多依次尝试候选队列里的全部分组，天然受"候选分组数量"限制。

**已知取舍（须知情）**：策略甲下，令牌绑定 N 个分组时，单次请求最坏上游调用次数约为 `N × (RetryTimes + 1)`。这是现有 auto 已有的行为，多分组会因 N 变大而放大重试延迟与上游压力。

**缓解**：前端「可用分组」配置处 + 用户文档提示——"绑定过多分组会放大失败重试的延迟"。本轮**不引入**跨组封顶或总预算共享（若后续压测发现延迟失控，再作为独立需求评估策略乙/丙）。

---

## 五、计费与倍率（完全不改）

- 命中分组后 `SetContextKey(ContextKeyAutoGroup, 组)`；`relay/helper/price.go:46 HandleGroupRatio` 读 `auto_group` 回填 `relayInfo.UsingGroup`。
- 倍率按最终命中分组取（专属倍率 `GetGroupGroupRatio` 优先，否则 `GetGroupRatio`），四种计费模式统一叠乘。
- 日志 `Log.Group = UsingGroup`（实际命中分组），`Other.group_ratio` / `user_group_ratio` 如实记录。
- classic / default 使用日志渲染不动。

**结论**：跨组兜底后由第 N 个分组成功完成请求，即按该分组倍率计费——这是现有机制的既定行为，本设计不新增任何计费代码。

---

## 六、鉴权透传

`middleware/auth.go`：

- `SetupContextForToken`（现 L516 附近）在设置 `ContextKeyTokenGroup` 后，新增：
  ```go
  common.SetContextKey(c, constant.ContextKeyTokenGroups, token.GetGroupsList())
  ```
- 现有单分组校验（L429-445）保持：默认分组 `Group` 仍按老逻辑校验并设 `UsingGroup`。
- 多分组的越权过滤放在 `channel_select` 取交集时做（第三节），鉴权层不重复。

`constant/context_key.go` 新增：
```go
ContextKeyTokenGroups ContextKey = "token_groups"
```

`service/channel_select.go` 的 `RetryParam` 新增字段 `TokenGroups []string`，由 `getChannel`（`controller/relay.go:334` 调用处）从 context 读取填充。

---

## 七、令牌 CRUD API（后端公共层，web/default 将来可复用）

`controller/token.go`：

- `AddToken`：`cleanToken` 构造时加 `Groups: token.Groups`。
- `UpdateToken`：`cleanToken.Groups = token.Groups`。
- 入参校验：`Groups` 反序列化成功、每个分组 ∈ 用户可用分组（越权拦截）。

**三层校验分工（不重复、不矛盾）**：
- `controller/token.go`（写入）：拦截把无权分组写进 `Groups`。
- `service/channel_select.go`（路由）：候选队列与用户可用分组取交集，二次保险（防用户权限事后收回）。
- `middleware/auth.go`（鉴权）：仅校验默认分组 `Group`（现有逻辑），**不重复**校验 `Groups`，避免与上面两层冗余。

---

## 八、前端（仅 web/classic）

**本轮仅改 `web/classic`（React18 / Semi Design）；`web/default` 不动。**

- 令牌编辑弹窗：
  - 保留原「令牌分组」单选（默认分组，非必填）。
  - 新增「可用分组」入口：多选 + 拖拽排序（顺序=优先级），选项来源=用户可用分组接口。
  - 默认展示：原绑定的默认分组置顶显示，可继续添加其他分组。
  - **提示文案**：可用分组入口附近提示"绑定过多分组会放大失败重试的延迟"（对应第四节重试预算取舍）。
  - 提交时 `groups` 序列化为 JSON 数组字符串。
- i18n：`web/classic/src/i18n/locales/zh.json` + `en.json` 补充「可用分组」「拖拽排序优先级」等 key（flat JSON，英文键）。

---

## 九、迁移兼容与限流

- **零数据迁移**：`Groups` 为空的老令牌，`channel_select` 走现有单分组分支，行为完全不变。
- **限流不改**：`middleware/model-rate-limit.go:135` 继续用默认 `Group`（或回退 UserGroup）作限流 key，即「按令牌 / 默认分组限流」。

---

## 十、测试计划

table-driven + testify（`require` 用于 setup/fatal，`assert` 用于值校验）：

1. **候选队列构造**：默认分组置顶、含重复时去重、与用户可用分组取交集越权剔除、空 Groups 退化为 [Group]。
2. **跨组路由**：
   - 多分组含相同渠道相同模型时，倍率归属**最终命中分组**；
   - 组内兜底优先于跨组（单渠道失败不切组，priorityRetry 耗尽才切）；
   - 当前分组无该模型可用渠道时跳过该组。
   - **重试预算（策略甲）**：切组时组内重试计数归零，每组独立满额重试；验证 N 组场景下切组归零、`ResetRetryNextTry` 空转生效、无跨组死循环。
3. **兼容**：`Groups` 空令牌行为与改动前逐字节一致。
4. **越权**：令牌绑定用户无权分组，写入时被拦截 + 路由时被交集剔除。
5. **DB 兼容**：`groups` 列在 SQLite / MySQL / PostgreSQL 的 AutoMigrate 与读写。

---

## 十一、改动文件清单

| 层 | 文件 | 改动 |
|----|------|------|
| 模型 | `model/token.go` | 加 `Groups` 字段 + `GetGroupsList()` + Update Select |
| 迁移 | `model/main.go` | AutoMigrate 覆盖新列（GORM 自动，SQLite ADD COLUMN） |
| 常量 | `constant/context_key.go` | 加 `ContextKeyTokenGroups` |
| 鉴权 | `middleware/auth.go` | `SetupContextForToken` 透传多分组 |
| 路由 | `service/channel_select.go` | `RetryParam.TokenGroups` + 多分组分支 |
| 路由入口 | `controller/relay.go` | `getChannel` 填充 `RetryParam.TokenGroups` |
| API | `controller/token.go` | AddToken/UpdateToken 支持 `groups` + 越权校验 |
| 前端 | `web/classic/.../令牌编辑弹窗` | 可用分组多选 + 拖拽排序 |
| i18n | `web/classic/src/i18n/locales/{zh,en}.json` | 新增 key |
| 测试 | `service/channel_select_test.go` 等 | 见第十节 |

**明确不动**：`group_ratio.go`、`price.go`、`quota.go`、`ability.go`、`log.go`、`log_info_generate.go`、`model-rate-limit.go`、`web/default/`。
