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

配额调整（`/api/token/*/quota`）新版 UI 已有 2 个消费方，Task 7 需核对功能
是否等价（classic 侧 `AdjustQuotaModal` 的批量语义是否已覆盖），不等价则补。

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
