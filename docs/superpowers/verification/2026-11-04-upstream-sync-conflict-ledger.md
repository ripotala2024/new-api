# 上游同步冲突台账

状态：merge 已实跑，冲突留在工作区未解
日期：2026-11-04
分支：`sync/upstream-2026-11`（worktree `.claude/worktrees/upstream-sync`）
对应计划：`docs/superpowers/plans/2026-11-04-upstream-sync-classic-removal.md` Task 2
前置台账：`2026-11-04-upstream-sync-api-contract.md`（Task 1）

## 溯源

| 项 | 值 |
|---|---|
| merge-base | `722d0366b`（2026-07-04） |
| 我方起点 | `af5a671a6`（Task 1 提交） |
| 上游目标 | `upstream/main` |
| 关键提交 | `31d70fca3`（2026-07-20）同一提交内删 `web/classic/` 并把 `web/default/` 提升为 `web/` |
| merge 原始输出 | `.superpowers/sdd/<plan>/merge-output.txt` |

## 冲突总量（实测，已订正 spec 记述）

| 类型 | 条数 |
|---|---|
| content | 96 |
| modify/delete | 65 |
| file location | 31 |
| add/add | 6 |
| directory rename split | 2 |
| rename/delete | 1 |
| **合计冲突记录** | **201** |
| **涉及文件（`--diff-filter=U`）** | **197** |

### 订正：合计是 201，不是 342

设计文档 §3.3 与计划 Task 2 验收项都写"342 条冲突记录"。**实测 201。**
分类条数（96/65/31/6/2/1）全部与 spec 一致，且相加恰为 201 —— 342 是总数算错，
分类数据没错。`git merge-tree` 复算同为 201，且无重复行。

197 这个文件数是对的（201 条记录里有 4 条与其他记录共享文件）。

Task 2 的验收项"4 类条数之和 = 342"按 **201** 执行。

## 一、content 96 条（按优先级分桶）

### P0 — 计费与 relay，22 条

本次最高风险区。上游新增 `relaykit/` 做 relay 重构，与我方计费定开正面相撞。

```
relay/channel/api_request.go
relay/channel/claude/relay-claude.go
relay/channel/claude/relay_claude_test.go
relay/channel/openai/relay-openai.go
relay/channel/openai/relay_responses.go
relay/channel/openai/relay_responses_compact.go
relay/claude_handler.go
relay/common/relay_info.go
relay/compatible_handler.go
relay/helper/price.go
relay/mjproxy_handler.go
relay/relay_adaptor.go
relaykit/relayconvert/internal/oai_responses/to_oai_chat_stream_resp.go
service/billing_session.go
service/channel_select.go
service/funding_source.go
service/group.go
service/log_info_generate.go
service/quota.go
service/task_billing.go
service/text_quota.go
types/price_data.go
```

解冲突口径：计费语义以我方为准，relay 协议适配以上游为准。
`service/quota.go`、`service/text_quota.go`、`service/billing_session.go`、
`types/price_data.go` 是预扣/结算口径所在，不得按上游覆盖。

### P1 — 后端其余，29 条

```
common/redis.go                  controller/audit.go
constant/context_key.go          controller/group.go
controller/log.go                controller/relay.go
controller/token.go              controller/token_test.go
controller/usedata.go            controller/user.go
i18n/keys.go                     i18n/locales/en.yaml
i18n/locales/zh-CN.yaml          i18n/locales/zh-TW.yaml
middleware/auth.go               middleware/distributor.go
middleware/header_nav_test.go    middleware/model-rate-limit.go
middleware/rate-limit.go         model/ability.go
model/channel_cache.go           model/log.go
model/main.go                    model/task.go
model/token.go                   model/user.go
model/user_cache.go              router/api-router.go
router/relay-router.go
```

`router/api-router.go` 解完必须跑 `scripts/verify-upstream-sync-contract.sh`
（Task 1 的 8 条 MUST-KEEP + FINDING-1）。

`model/main.go` 含迁移入口，三库差异在 Task 6。

### P2 — 前端 29 条 + 工程 7 条

工程类 7 条：

```
.gitignore  CLAUDE.md  Dockerfile  README.md
docker-compose.dev.yml  docker-compose.yml  makefile
```

前端 29 条散在 `web/`，与 file location 的 31 条一起在 Task 9 处理。

### 生成物 9 条 — 不手工解

重新生成，不逐行解：

```
go.sum                              -> go mod tidy
web/bun.lock                        -> bun install
web/src/routeTree.gen.ts            -> 路由生成（TanStack Router）
web/src/i18n/locales/{en,fr,ja,ru,vi,zh}.json  -> 6 个，按 key 合并
```

合计校验：22 + 29 + 29 + 7 + 9 = **96** ✓

## 二、modify/delete 65 条

我方改过、上游删了。

| 分类 | 条数 | 处置 |
|---|---|---|
| `web/classic/src/**` | 47 | `git rm`，但**硬依赖 Task 7 验收通过**（见下方 FINDING-3） |
| `web/classic/` 其他 | 2 | 同上 |
| 非 `web/` | 8 | 逐个判定，明细如下 |

8 条需逐个判定：

```
dto/channel_settings.go
dto/openai_response.go
relay/channel/task/ali/adaptor.go
relay/channel/task/ali/constants.go
relay/channel/task/doubao/adaptor.go
relay/channel/task/gemini/adaptor.go
relay/channel/task/gemini/dto.go
service/relayconvert/chat_to_responses_response.go
```

前 7 条涉及视频/任务类渠道（ali/doubao/gemini task adaptor），我方近期对
Veo、Grok Imagine 的定开都落在这一带，不能直接接受上游删除。
`service/relayconvert/chat_to_responses_response.go` 被上游移到
`relaykit/relayconvert/`，属搬迁而非删除，在 Task 3 对照新位置。

## 三、file location 31 条（逐条目标路径，无待定）

### 24 条机械归位：`web/default/src/X` → `web/src/X`

git 建议的目标路径即正确路径，Task 9 直接采用：

```
features/channels/components/drawers/target-channel-combobox.tsx
features/channels/lib/intent-routing.test.ts
features/channels/lib/intent-routing.ts
features/degradation-rules/api.ts
features/degradation-rules/components/aggressive-warning-modal.tsx
features/degradation-rules/components/edit-rule-modal.tsx
features/degradation-rules/components/rule-list.tsx
features/degradation-rules/index.tsx
features/degradation-rules/types.ts
features/keys/components/token-channel-combobox.tsx
features/system-settings/models/dynamic-pricing-card.tsx
features/system-settings/models/rename-group-api.ts
features/system-settings/models/rename-group-dialog.tsx
features/trace-query/api.ts
features/trace-query/components/TraceDetail.tsx
features/trace-query/components/TraceList.tsx
features/trace-query/index.tsx
features/trace-query/styles.css
features/trace-query/types.ts
features/usage-logs/components/columns/login-logs-columns.tsx
features/usage-logs/components/login-logs-filter-bar.tsx
routes/_authenticated/degradation-rules/index.tsx
routes/_authenticated/trace-query/index.tsx
```

外加 1 条根文件：`web/default/vitest.config.ts` → `web/vitest.config.ts`
（与 add/add 的 `web/vitest.config.ts` 是同一文件两种冲突，见 §四）

### 7 条 git 建议不可采信 —— 来自 `web/classic/`

git 的重命名探测把 classic 的 `.jsx` 往新版 UI 目录里塞。这是启发式猜测，
不是语义判断：目标目录在上游侧装的是新版 `.tsx`，把 classic JSX 放进去只会
制造一个既不被路由引用、又污染目录结构的死文件。

| classic 源文件 | git 建议目标（**不采用**） | 实际处置 |
|---|---|---|
| `components/table/tokens/modals/AdjustQuotaModal.jsx` | `web/src/features/system-settings/request-policies/` | 见 FINDING-3 |
| `components/table/tokens/modals/AvailableGroupsModal.jsx` | 同上 | 见 FINDING-3 |
| `pages/Setting/Ratio/DynamicPricingSettings.jsx` | `web/src/routes/_authenticated/usage-logs/` | 见 FINDING-3 |
| `pages/Setting/Ratio/components/GroupImpactModal.jsx` | 同上 | 见 FINDING-3 |
| `pages/Setting/Ratio/components/RenameGroupModal.jsx` | 同上 | 见 FINDING-3 |
| `pages/Setting/Ratio/components/TagRenameModal.jsx` | 同上 | 见 FINDING-3 |
| `pages/Setting/Ratio/components/TagUsableGroupRules.jsx` | 同上 | 见 FINDING-3 |

## 四、add/add 6 条

双方各自新增同名文件。5 个是测试，1 个是 vitest 配置：

```
controller/log_export_test.go
controller/relay_error_log_test.go
middleware/model_rate_limit_test.go
middleware/rate_limit_test.go
service/channel_select_test.go
web/vitest.config.ts
```

测试类取并集（双方用例都保留，重名用例按行为核对）。
`web/vitest.config.ts` 同时是 file location 的目标，以上游版本为基准合入我方
新增配置项。

## 五、directory rename split 2 条

```
web/classic/src/helpers              -> 上游拆到多个目录，无多数派
web/default/src/features/profile/hooks -> 同
```

`web/classic/src/helpers` 随 classic 整体下线处理（Task 8），不需要找目标。
`web/default/src/features/profile/hooks` 需在 Task 9 逐文件判定去向。

## 六、rename/delete 1 条

```
web/default/AGENTS.md -> 上游重命名为 web/AGENTS.md，我方已删
```

处置：保持删除。我方的 agent 约定在根 `CLAUDE.md`，不需要 `web/AGENTS.md`。

## 七、FINDING-3：classic 是 7 个定开后端 API 的唯一前端

**这是计划未识别的第三个阻塞项**，与已知的「令牌部门」「FRT 周迁移」并列。

上述 7 个 classic 文件调的后端 API，经 Task 1 的路由树核验：

| API | 我方后端 | 上游后端 | classic 消费 | 新版 UI 消费 |
|---|---|---|---|---|
| `/api/group/impact` | 有 | 无 | 1 文件 | **0** |
| `/api/group/delete` | 有 | 无 | 1 文件 | **0** |
| `/api/group/delete/preview` | 有 | 无 | 1 文件 | **0** |
| `/api/tag/rename` | 有 | 无 | 1 文件 | **0** |
| `/api/tag/rename/preview` | 有 | 无 | 1 文件 | **0** |
| `/api/token/:id/quota` | 有 | 无 | 5 文件 | 2 文件 |
| `/api/token/all/:id/quota` | 有 | 无 | 5 文件 | 2 文件 |

前 5 条在新版 UI 零消费方 —— 删掉 classic 就等于下线这 5 个后端能力的全部
入口。其中 `/api/group/*` 系列来自最近一次提交 `a15ed306a`
（分组删除/取消勾选补影响预警与级联清理），是刚上线的功能。

**对计划的影响：Task 7 的迁移清单要从 2 项扩到 3 项。**

原计划 Task 7 只列了令牌部门（`/api/token-dept/*`）与 FRT 周迁移
（`/api/admin/migration/frt-weeks`）。现补第 3 项：

- 分组影响预警与级联删除（`/api/group/impact`、`/api/group/delete`、
  `/api/group/delete/preview`）
- 标签重命名（`/api/tag/rename`、`/api/tag/rename/preview`）

Task 8（`git rm` classic 47+2 个文件）的前置从「Task 7 两项验收通过」改为
**三项全部验收通过**。

~~配额调整（`/api/token/*/quota`）新版 UI 已有 2 个消费方，Task 7 需核对功能
是否等价（classic 侧 `AdjustQuotaModal` 的批量语义是否已覆盖），不等价则补。~~

**上面这段已订正（2026-11-05 批量核对）。** 「2 个消费方」是误记：在 `1fec5ea9b`
上按端点字面量复核，命中的两个文件是
`web/default/src/features/system-settings/billing/section-registry.tsx` 与
`web/default/src/lib/currency.ts` —— 两者都只是出现 `/quota` 子串，**均不调用**
`/api/token/:id/quota`。新版 UI 对该端点的真实消费方是 **0**。
故配额调整是缺口，不是「待核对等价性」。详见第十节 GAP-1。

## 八、与后续 Task 的衔接

| Task | 从本台账取 | 阻塞关系 |
|---|---|---|
| Task 3 | P0 22 条中的 relay 部分 + modify/delete 的 8 条 | — |
| Task 4 | P0 中 `service/quota.go`、`text_quota.go`、`billing_session.go`、`types/price_data.go` | — |
| Task 5 | P1 中 `router/api-router.go`、`controller/*`；解完跑契约脚本 | 注意 Task 1 FINDING-2：`DELETE /api/log/` 不可删 |
| Task 6 | P1 中 `model/*` 8 条 | 三库实测需真实环境 |
| Task 7 | FINDING-3 的第 3 项迁移需求 | 阻塞 Task 8 |
| Task 8 | modify/delete 的 47+2 条 classic | **硬依赖 Task 7 三项验收** |
| Task 9 | file location 24 条机械归位 + content 前端 29 条 + rename split 1 条 | — |

## 九、当前工作区状态

merge 冲突**保留在工作区未解**，未 commit、未 abort。

```
分支:   sync/upstream-2026-11
worktree: .claude/worktrees/upstream-sync
未解冲突: 197 文件
```

恢复干净状态：`git merge --abort`（本台账与契约脚本已提交，不受影响）。

> **注：第九节已过期。** merge 早已落地为 `aab414854`，HEAD 现为 `4d8b19bd3`，
> 工作区干净。保留此节仅作当时状态的记录。

## 十、classic 功能 → 新版 UI 对照表（Task 7 批量核对，2026-11-05）

计划 Task 7 要求的批量核对，本节即其产出。**每条标注「已迁移 / 上游已覆盖 /
确认废弃 / 缺口」，无「待定」。**

### 核对方法

classic 源码已不在工作区，参照码取自 `1fec5ea9b`。核对不逐行读 jsx（63.7K 的
`SystemSetting.jsx` 读一遍既慢又漏），而是**以 option key 为对比维度** —— classic
与新版设置页最终都落到后端 `option` 表的同一批 key，key 的有无即功能的有无。

1. 从 `components/settings/`（17 文件）+ `pages/Setting/`（51 文件）抽 classic
   读写的 key：`useState({...})` 声明、`field=` / `name=`、`updateOption('X')`、
   `key: 'X'` 四种形态 → **384 个唯一 key**
2. 从 `web/src` 全树抽新版暴露的 key：`settings.X` / `settings['x.y']`、嵌套 key
   字面量、类型声明里的 `X: string|boolean|number`、`key: 'X'`、`name="X"`
   → **645 个 key**
3. 差集 → 逐条在 `web/src` 全树 grep 复核（排除 `__tests__`），零命中的再逐条
   读 classic 原码定性 + 查后端是否仍在支持
4. `pages/`（27 目录）与 `App.jsx`（37 条 `path=`）另行逐条映射到 `web/src/routes`
   的 71 个路由文件

**易错点（踩过）**：classic 的表单 `field` 名常与后端字段名不同（例如
`notificationEmail` → `notification_email`、`warningType` → `notify_type`），
差集里的「零命中」必须换成**后端字段名**再查一遍，否则会把已迁移的判成缺口。
PersonalSetting 的 7 个 key 全部属于这种情况。

**另一处易错点**：classic 把 option key 藏在模块级常量里（`LEGAL_PRIVACY_POLICY_KEY
= 'legal.privacy_policy'`、`KEY_RULES = 'channel_affinity_setting.rules'` 等 7 个），
抽出来的是常量名而非 key 值，必须回原文解析。这 7 条解析后全部已覆盖。

### 核对范围与结论汇总

| 维度 | 数量 | 结论 |
|---|---|---|
| classic option key | 384 | 380 有落点，**4 个缺口**（见下） |
| `pages/` 目录 | 27 | 全部有落点（含 8 个需人工定性的，已逐个确认） |
| `App.jsx` 路由 | 37 | 全部有落点 |
| 大设置文件 | 3 | SystemSetting / CustomOAuthSetting / PersonalSetting 全部已覆盖 |
| 其余设置文件 | 13 + `pages/Setting/` 51 | 已覆盖，除缺口 GAP-4 |
| 遗留 `web/src` `.jsx` | 8 | 6 可删 / 1 可删 / **1 不可删**（见下） |

### 4 个缺口（后端活着，新版 UI 零入口）

#### GAP-1 令牌余额调整 —— 缺口

| 项 | 内容 |
|---|---|
| 后端 | `POST /api/token/:id/quota`（`api-router.go:296`，`AdjustTokenQuotaSelf`）<br>`POST /api/token/all/:id/quota`（`:308`，`AdjustTokenQuotaAdmin`） |
| classic | `components/table/tokens/modals/AdjustQuotaModal.jsx`（4.5K） |
| 新版 UI | **0** —— `features/keys/` 24 个文件无任何 `/quota` 的 POST |
| 判定 | **缺口** |

**关键语义（补实现时必须跟随）**：classic 的注释明写「刻意只提供增加/扣减而没有
改为某个值」—— 余额是并发热字段，「改为」语义要先读当前值再写回，读到的值在管理员
填写期间可能被扣费改变，覆盖写会把那笔扣费抹掉（少扣费）。增量语义由后端用 SQL
原子表达式落库，与并发扣费天然不冲突。**补 UI 时不得改成「设为」输入框。**

请求体 `{mode: 'add'|'subtract', value, remark}`，`value` 是 quota 原始单位
（classic 经 `displayAmountToQuota` 换算）。前端两道校验：`value > 0`；
`subtract` 模式下不超过 `remain_quota`。响应 `data.remain_quota` 是调整后余额。

管理员视图走 `/all/:id/quota`，且 classic 额外用 `adminView && isAdmin()` 双重
判定，避免普通用户误打 admin 接口。

#### GAP-2 智能路由开关 `smart_route_enabled` —— 缺口

| 项 | 内容 |
|---|---|
| 后端 | `model/token.go:36` 字段 + `:400` Update 白名单（注释标「为我方」）+ `service/channel_select.go:58,193` 真在用 + `controller/token.go:435,564,948` 三处回传 |
| classic | `components/table/tokens/modals/AvailableGroupsModal.jsx:158` 的 Switch |
| 新版 UI | **0** |
| 判定 | **缺口** |

**这是 4 个里影响最隐蔽的一个。** 语义（`channel_select.go:58-60` 原文）：控制
多分组令牌（`len(TokenGroups)>1`）的跨组行为 —— `true` = 组内优先级耗尽后切下一个
支持该模型的候选组；`false` = **锁定首个匹配组，组内耗尽即返回错误**。

字段默认 `false`。于是在新版 UI 建出来的多分组令牌一律是「锁定首组」行为，
用户没有任何办法开启降级重试，而这恰是配多分组的主要动机。

新版的 `features/keys/components/auto-group-order-editor.tsx` 只管 `auto_groups`
的成员与顺序，**不含这个开关** —— 两者不是一回事，不能互相替代。

#### GAP-3 消耗排行榜 —— 缺口

| 项 | 内容 |
|---|---|
| 后端 | `GET /api/log/ranking`（`api-router.go:385`，AdminAuth）<br>`GET /api/log/ranking/export`（`:386`，AdminAuth，CSV 导出）<br>`GET /api/log/self/ranking`（`:387`，UserAuth）<br>实现 `controller/ranking.go`（含 `rankingSemaphore` 并发闸） |
| classic | `pages/Ranking/index.jsx`，路由 `/console/ranking`（`App.jsx:310`） |
| 新版 UI | **0** —— 三个端点在 `web/src` 全树零命中 |
| 判定 | **缺口** |

**易混点，务必注意**：新版有 `features/rankings/` + 路由 `/rankings`，但它调的是
**上游的 `GET /api/rankings`**（`api-router.go:45`，`controller.GetRankings`），
是「模型热度榜 / 市场份额」那种站点公开榜单。我方这三个端点是**管理员与用户的
消耗额排行**（按令牌/用户维度列消耗金额、总 Token、输入/输出/缓存读取），
两者数据源、鉴权、用途全不同。看到 `features/rankings/` 存在就判「已覆盖」是错的。

因此 `web/src/pages/Ranking/index.jsx` **是本缺口的唯一现存实现与唯一参照码，
本缺口关闭前不得删除**（修正台账原先「可删」的表述）。

#### GAP-4 补全倍率锁定 `CompletionRatioMeta` —— 缺口

| 项 | 内容 |
|---|---|
| 后端 | `controller/option.go:106` 在 `GetOptions` 里合成下发（由 `buildCompletionRatioMetaValue` 从 8 个倍率 key 收集模型名，逐个取 `ratio_setting.GetCompletionRatioInfo`）<br>`setting/ratio_setting/model_ratio.go:451` `CompletionRatioInfo{Ratio, Locked}`，`Locked` 来自 `getHardcodedCompletionModelRatio` 的硬编码表 |
| classic | `pages/Setting/Ratio/hooks/useModelPricingEditorState.js:110,143` 解析 → `components/ModelPricingEditor.jsx:480-530` 渲染锁定横幅、禁用开关与输入框、`extraText` 提示固定倍率值 |
| 新版 UI | **0** —— `models/model-pricing-{core,sheet,snapshots}.ts*` 全树无 `locked` |
| 判定 | **缺口** |

后果：对硬编码锁定补全倍率的模型（如 `gpt-4o-2024-05-13` 锁 3），新版定价表单
既不禁用补全价格输入、也不提示倍率被后端固定。管理员填进去的值会被后端在计费时
**默默忽略**，而 UI 上看起来像是保存成功了。属于「静默失效」类问题。

classic 侧的三处表现都要跟随：锁定横幅、`disabled` 态、以及「后端固定倍率：X。
该字段仅展示换算后的价格」的说明文案。

### 已迁移 / 上游已覆盖（逐块核实，非推测）

| classic 来源 | 新版落点 | 判定 |
|---|---|---|
| `PersonalSetting.jsx` 全部通知项（`notificationEmail` / `warningType` / `warningThreshold` / `acceptUnsetModelRatioModel` / `upstreamModelUpdateNotifyEnabled` / `webhookUrl` / `webhookSecret` / `barkUrl` / `gotify*` / `recordIpLog`） | `features/profile/{types.ts,lib/user-settings.ts,components/tabs/notification-tab.tsx}` | 已迁移 |
| `PersonalSetting.jsx` 账号操作（改密 `original_password` / `set_new_password*`、删号 `self_account_deletion_confirmation`、邮箱/微信验证码绑定） | `features/security/components/dialogs/{change-password,delete-account,email-bind,wechat-bind}-dialog.tsx` | 已迁移 |
| `pages/ModelDeployment/` + `ModelDeploymentSetting.jsx`（io.net 集群管理） | `features/models/components/deployments-table.tsx` + `features/models/api.ts`（15 个 `/api/deployments/*` 调用，与 `api-router.go:487-502` 对齐） | 已迁移 |
| `OtherSetting.jsx` 的 `legal.user_agreement` / `legal.privacy_policy`（藏在模块常量里） | `web/src` 4 文件 + 路由 `/user-agreement`、`/privacy-policy` | 已迁移 |
| `SettingsChannelAffinity.jsx` 的 5 个 `channel_affinity_setting.*`（藏在 `KEY_*` 常量里） | `web/src` 4 文件 | 已迁移 |
| `pages/Setting/Ratio/` 的 `GroupRatio` / `UserUsableGroups` / `TagUsableGroups` / `GroupGroupRatio` / `AutoGroups` / `group_ratio_setting.group_special_usable_group` | `features/system-settings/models/` 下 7–22 个文件分别消费；`TagUsableGroups` 的编辑宿主由 Task 7 第 3 项新建（`tag-usable-groups-editor.tsx`） | 已迁移 |
| `AvailableGroupsModal.jsx` 的多分组成员与顺序 | `features/keys/components/auto-group-order-editor.tsx`（**仅成员与顺序**，开关部分见 GAP-2） | 部分已迁移 |
| `pages/{Forbidden,NotFound}/` | `routes/(errors)/{403,404}.tsx`（另有 401/500/503） | 上游已覆盖 |
| `pages/{Home,Pricing,Setup,About,Chat,Chat2Link,Playground,Dashboard}/` | 同名 `features/` + 对应路由 | 上游已覆盖 |
| `pages/LoginLog/` | `features/usage-logs/`（4 文件含 login-log 维度） | 上游已覆盖 |
| `pages/Midjourney/` | `features/usage-logs/components/columns/drawing-logs-columns.tsx` | 上游已覆盖 |
| `pages/TraceQuery/` | `features/trace-query/` + `routes/_authenticated/trace-query/` | 已迁移（Task 9 归位） |
| `ApiInfo` / `Announcements` / `FAQ` / `UptimeKumaUrl` / `UptimeKumaSlug` | 后端 `model/frontend_option_migration.go` 启动时自动迁为 `console_setting.*`（含 FAQ 的 `title/content` → `question/answer` 字段改名、50 条截断、Uptime 的 URL+slug 合并为 groups 数组）；新版消费 `console_setting.*` | 上游已覆盖 + 后端自动迁移 |

### 确认废弃

| key | 依据 |
|---|---|
| `CheckUpdate` | classic `OtherSetting.jsx:84` 的本地 loading 旗标，不是 option。全仓 `*.go` 零命中 |
| `FrontendTheme` | 同上（`:85`）。全仓 `*.go` 零命中 |
| `PreConsumedQuota` | 后端 `common/constants.go:139` 注释原文：「retained for old option clients; token reservations now use `quota_setting.pre_consume_multiplier` and the estimated input cost」。新版已暴露 `quota_setting.pre_consume_multiplier`（`models/index.tsx` 附近）。旧 key 仅为老客户端兼容保留，不应在新 UI 暴露 |
| `theme.frontend` | classic 已删，后端 `controller/option.go:265` 已改为只接受 `default`，`model/frontend_option_migration.go` 启动时把存量非 default 值改写为 default |
| `historyTimestamp` / `okText` / `preset` / `default` / `tag_name` 等 | 抽取噪声，非 option key（表单本地 state、Modal 配置项、组件 prop） |

### 待你拍板 1 条

| key | 情况 | 我的倾向 |
|---|---|---|
| `performance_setting.upstream_bind_client_context` | 后端字段活着（`setting/performance_setting/config.go:31`，`relay/channel/api_request.go:343,374` 在用），classic `SettingsPerformance.jsx:396` 有开关，新版 performance section 只暴露 8 个 key、不含它 | **确认不接入**。后端注释原文「默认 false，作为 A/B 对照的安全回退项，需手动开启才级联 cancel 上游」—— 这是运维侧的灰度回退开关，不是面向用户的功能项，留 option 层手工改即可。若你认为运维需要 UI，再补 |

### 遗留 `web/src` 8 个 `.jsx` 的去留

| 文件 | 判定 |
|---|---|
| `components/table/token-groups/` 6 个 | **可删** —— 已被 `features/token-depts/`（Task 7 第 1 项，`064787c1b`）完整取代 |
| `pages/Setting/Ratio/GroupRatioSettings.jsx` | **可删** —— 管的 6 个 key 全部已在 `features/system-settings/models/` 下有落点（逐个 grep 确认：7–22 个消费文件） |
| `pages/Ranking/index.jsx` | **不可删** —— 见 GAP-3，它是消耗排行榜的唯一现存实现与参照码 |

注：`copyright:check` 会报后两个文件缺版权头，属基线预存问题，与去留判定无关。

### 对 Task 8 的影响：后端下线项上游已基本完成

核对期间的意外发现 —— 计划 Task 8 列的后端改动，合流 `aab414854` 后多数已不存在
或已改好，**Task 8 剩余工作量远小于计划描述**：

| 计划项 | 实际状态 |
|---|---|
| `setting/system_setting/theme.go:13` 默认主题改 default | **文件已删** |
| `common/constants.go:25` `themeValue.Store("classic")` + `:33-35` `ValidateTheme` | **已无此代码** |
| `main.go` 删 `classicBuildFS` / `classicIndexPage` embed 与装配、两处 analytics 注入 | **已无 classic 引用** |
| `common/embed-file-system.go` 删 `themeAwareFileSystem` / `NewThemeAwareFS` | **已无 classic 引用** |
| `router/web-router.go` 去主题分流 | **已无 classic 引用** |
| `controller/option.go` theme 校验去 classic 分支 | **已改好** —— `:265` 改为只接受 `default`，带 `controller/theme_compat_test.go` 锁定 |
| **老库兜底迁移**（存量 `theme=classic` 改写，否则升级白屏） | **已有** —— `model/frontend_option_migration.go` 的 `normalizeRetiredThemeOption()`：缺记录则建 default、非 default 则改写；带 `model/frontend_option_migration_test.go`（fixture 用 `Value: "classic"`） |
| `git rm -r web/classic/` | 已提前执行（计划记作 SEQUENCING ERROR） |

全仓 `grep -rn --include='*.go' -i classic` 仅剩 **7 个文件**，全为注释或测试数据：
`plugins/xai_responses_test.go`（测试用例名里的 "classic model"，与前端无关）、
`controller/option.go:267`（错误文案）、`controller/log.go:359-360`（TODO 注释）、
`controller/audit.go:73`（注释）、`controller/theme_compat_test.go`、
`controller/trace_query.go:912`（注释）、`model/frontend_option_migration_test.go`。

**Task 8 实际剩余**：
1. 删 legacy 路由 —— `controller/log.go:243` 附近的同步直删 handler（`:359-360`
   已有 TODO 标注「remove once the classic frontend is removed」）+ `api-router.go`
   对应路由。删前须确认 Task 1 台账的 FINDING-2（`DELETE /api/log/` 不可删）
2. 清理 `controller/trace_query.go:912` 的注释，并确认全量列举在新版 UI 下仍成立
3. 三库白屏回归实测（迁移逻辑已有，但未实测）
4. `go build ./...` + 路由兜底验证
