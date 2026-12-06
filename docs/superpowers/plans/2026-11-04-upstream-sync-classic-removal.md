# 同步上游最新代码并下线 classic 前端 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把断档 4 个月的上游 627 个提交合进来，认同上游对 `web/classic/` 的删除并把仍只存在于 classic 的定开功能迁到新版 UI，适配 `web/default/` → `web/` 重命名，最终以 `--no-ff` merge 合回 main，恢复月度同步能力。

**Architecture:** 这是一次常规三方合并，不是重建。merge-base `722d0366b`（2026-07-04）存在，上游 `31d70fca3`（2026-07-20）在同一提交里删 classic + 提升 `web/default/` 为 `web/`。197 个冲突文件按 4 种类型分类处置：`modify/delete` 认同删除（前置功能迁移核验）、`file location` 跟随重命名、`add/add` 取并集、`content` 按 P0 计费relay / P1 后端 / P2 前端三档手工解。生成物（`routeTree.gen.ts`、locale JSON、`go.sum`、`bun.lock`）不手工解，合完重新生成。

**Tech Stack:** Go 1.22+、Gin、GORM v2；React 19 + TanStack Router/Query/Table + Base UI + Tailwind + Rsbuild；SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6；Bun

**Spec:** `docs/superpowers/specs/2026-11-04-upstream-sync-classic-removal-design.md`

## Global Constraints

- **全量 clone 是硬前提。** 本仓 `upstream` 曾处 shallow 状态，`.git/shallow` 把上游截断在假根 `f116414284`，会让 `git merge-base` 返回空、得出"无共同祖先必须重建"的错误结论。任何环境（开发机、CI）用 `--depth` 都会重现该假象。开工第一步先 `git rev-parse --is-shallow-repository` 必须为 `false`。
- **合回 main 必须 `git merge --no-ff`。** squash 或 rebase 会毁掉 merge-base，下次同步重新退化成"无共同祖先"。
- **不重建仓库、不以上游为新基线。**
- **不做定开功能的重新设计。** 迁移到新版 UI 保持行为等价，验收标准是"功能可用、数据口径一致"，不追求像素级复刻 classic。
- **不升级前端依赖到上游以外的版本。** 以上游 `web/package.json` 为准。
- **涉及计费表达式的改动前必读 `pkg/billingexpr/expr.md`**（CLAUDE.md Rule 7）。
- **所有 JSON marshal/unmarshal 必须走 `common/json.go` 包装函数**，不直接调 `encoding/json`（Rule 1）。
- **数据库代码必须同时兼容 SQLite / MySQL / PostgreSQL**，迁移对三库都要验（Rule 2）。
- **上游请求 DTO 的可选标量字段必须用指针 + `omitempty`**，显式零值不得被丢（Rule 6）。
- **nеw-аρi / QuаntumΝоuѕ 相关的引用、品牌、元数据、署名严格受保护**，不得修改删除替换（Rule 5）。
- **不改 git config。**
- 测试用 `require` 做 setup 与致命断言、`assert` 做值检查；表驱动、确定性，不写假 fuzz/stress（AGENTS.md 后端测试质量）。
- 前端 UI 文案必须走 i18next，locale 文件用扁平 JSON、英文原文做 key。
- 新功能前端必须同时覆盖 classic + default —— **本次例外**：classic 正在下线，只做新版 UI。

## Review Focus

这六条是 spec 蕴含但没有任何 task 的测试天然覆盖的失败模式，按「最可能咬到人」排序。每条的测试已挂到拥有该代码的 task。

1. **后端重打后 6 个子服务集体 404。** `ops-site` / `cctest-probe` / `token-portal` 等靠 REST 消费主站定开 API（`/api/token-dept/*`、`/api/token/all/search`、`/api/log/stat/error_detail*` 等，上游侧零命中），`cmd/trace-uploader` 还依赖 `common.TraceRecord` 等 4 个上游不存在的符号。冲突解错会让这些 API 静默消失，而主站自测全绿。测试挂 Task 1 + Task 11。
2. **`git rm` 删 classic 时连带删掉唯一实现。** 令牌部门（`/api/token-dept/*`）和 FRT 周迁移（`/api/admin/migration/frt-weeks`）后端在、新版 UI 完全没有，只有 classic 页面。先删后迁就等于功能静默丢失。测试挂 Task 7。
3. **计费口径在 relay 冲突里被改偏。** `relaykit/` 已出现冲突，说明上游 relay 重构与我方 relay 定开正面接触；`service/quota.go`、`text_quota.go`、`task_billing.go`、`billing_session.go`、`types/price_data.go` 同时冲突。解错不报错，只是账算错。测试挂 Task 3 + Task 4。
4. **默认主题仍是 `classic`，classic 已删 → 白屏。** `setting/system_setting/theme.go:13` 和 `common/constants.go:25` 都写死 `classic`，且老库 `option` 表里存量 `theme=classic` 记录不会自己变。测试挂 Task 8。
5. **`model/main.go` 迁移冲突解错导致某一库起不来。** 该文件同时有上游迁移和我方迁移，三库的 `ALTER` 语义不同（SQLite 不支持 `ALTER COLUMN`）。只在 PG 上验会漏。测试挂 Task 6。
6. **`file location` 冲突把 43 个定开文件落到错路径。** 上游 `web/default/` → `web/`，我方新增文件 git 不知道该放哪；落错路径的表现是构建期 import 失败或路由不注册，但容易被误判成"上游删了这个功能"。测试挂 Task 9。

## File Structure

```
# 新建
docs/superpowers/verification/2026-11-04-upstream-sync-api-contract.md   # Task 1 产出：子服务 API 契约台账
docs/superpowers/verification/2026-11-04-upstream-sync-conflict-ledger.md # Task 2 产出：197 冲突分类清单

# 迁移目标（classic 独有功能 → 新版 UI）
web/src/features/token-depts/                      # Task 7：令牌部门/号池
web/src/routes/_authenticated/token-depts/index.tsx
web/src/features/system-settings/.../frt-migration-section.tsx  # Task 7：FRT 周迁移

# 跟随上游重命名（43 个定开文件，web/default/src/ → web/src/）
web/src/features/trace-query/                      # 6 文件
web/src/features/degradation-rules/                # 5 文件
web/src/features/profile/components/dialogs/       # 9 文件
web/src/features/profile/hooks/                    # 2 文件（directory rename split）
web/src/features/system-settings/models/           # 3 文件
...（完整清单见 Task 2 台账）

# 删除（认同上游）
web/classic/                                       # Task 8
web/src/components/table/token-groups/             # Task 7 迁移后删（旧 web/src 遗留）
web/src/pages/                                     # Task 7 迁移后删
common/embed-file-system.go                        # Task 8：ThemeAwareFS 整文件

# 主要修改
main.go                      # Task 8：去 classic embed + analytics 注入
router/web-router.go         # Task 8：去主题分流
common/constants.go          # Task 8：默认主题改 default
setting/system_setting/theme.go  # Task 8
controller/option.go         # Task 8：theme 校验
controller/log.go            # Task 8：删 legacy 路由（已有 TODO 标记）
router/api-router.go         # Task 5 + Task 8
makefile                     # Task 10：去 build-web-classic
Dockerfile                   # Task 10
docker-compose{,.dev}.yml    # Task 10
web/package.json             # Task 10：workspace 拆解、catalog 去除
```

### Task 1: 子服务 API 契约台账（后端重打的验收门槛）

**为什么先做：** 6 个子服务 + `cmd/trace-uploader` 靠主站定开 API 和 Go 符号活着，而这些在上游侧零命中。不先把清单固化，后面解 96 个 content 冲突时无从判断"这个 handler 能不能删"。

- [ ] 确认仓库非 shallow：`git rev-parse --is-shallow-repository` 必须输出 `false`；若为 `true` 先 `git fetch upstream --unshallow && git fetch origin --unshallow`
- [ ] 扫出 `ops-site` / `cctest-probe` / `token-portal` / `panel` / `docs-site` / `log-site` 消费的全部主站 API 路径：`grep -rhoE '"/api/[a-zA-Z0-9_/{}:.-]+' <dir> --include='*.go'`
- [ ] 逐条判定每个路径是「主站定开 API」还是「子服务自身路由」。已知主站侧存在的：`/api/token-dept/*`（`router/api-router.go:259,271`）、`/api/token/all/search`（:251）、`/api/log/stat/error_detail`（:309）、`/api/log/stat/error_detail/logs`（:310）、`/api/log/self/stat/error_detail*`（:313,314）、`/api/admin/migration/frt-weeks`（:467）
- [ ] 扫出 `cmd/trace-uploader` 依赖的主站 Go 符号：`common.TraceRecord`、`common.TraceDayObjectPrefix`、`common.TraceSessionObjectKey`、`common.TraceTokenObjectPrefix`、`common.Marshal`、`common.Unmarshal`。前 4 个定义在 `common/trace.go`，上游 `common/` 零命中
- [ ] 写入 `docs/superpowers/verification/2026-11-04-upstream-sync-api-contract.md`，每条记录：路径或符号 / 消费方 / 主站定义位置 / 上游是否存在 / 处置（必须保留 / 可随上游改 / 已废弃）
- [ ] 把"必须保留"的条目整理成一份可执行的核验脚本 `scripts/verify-upstream-sync-contract.sh`，对每个路径发请求断言非 404、对每个符号断言 `go build` 通过

**Verification:**
- [ ] 核验脚本在**合并前的 main** 上全绿（建立基线，证明脚本本身正确）
- [ ] 台账条目数 >= 子服务实际消费的主站定开 API 数，无"待判定"遗留

### Task 2: 建分支 + 实跑 merge + 冲突清单固化

- [ ] 从当前 main 建分支：`git switch -c sync/upstream-2026-11`
- [ ] 实跑 `git merge upstream/main`，让冲突留在工作区（不 `--abort`）
- [ ] 用 `git diff --name-only --diff-filter=U` 导出未解冲突文件，与 spec §3.3 的 197 个核对，差异要能解释
- [ ] 按 4 种冲突类型分桶，写入 `docs/superpowers/verification/2026-11-04-upstream-sync-conflict-ledger.md`：
  - `modify/delete` 65 条，标注哪 47 条在 `web/classic/src`（可 `git rm`）、哪 8 条需逐个判定（`relay/channel/task/*` 5 个、`service/relayconvert/chat_to_responses_response.go`、`dto/openai_response.go`、`dto/channel_settings.go`）
  - `file location` 31 条，逐条写明目标路径（`web/default/src/X` → `web/src/X`）
  - `add/add` 6 条
  - `content` 96 条，按 P0（计费 relay 18）/ P1（后端其余 29）/ P2（前端 37 + 工程 7 + 生成物 5）打标
- [ ] 标记生成物类冲突，这些不手工解：`web/src/routeTree.gen.ts`、`web/src/i18n/locales/*.json`（6 个）、`go.sum`、`web/bun.lock`
- [ ] 记录上游关键提交供溯源：`31d70fca3`（2026-07-20，删 classic + `web/default/`→`web/`）

**Verification:**
- [ ] 台账的 4 类条数之和 = 201 条冲突记录
- [ ] 台账覆盖的文件数 = 197
- [ ] 每条 `file location` 都有明确目标路径，无"待定"

### Task 3: P0 — relay 层冲突（13 个文件）

**为什么单独成 task：** `relaykit/` 出现冲突说明上游 relay 架构重构已与我方 relay 定开接触。上游新增了 `relaykit`（161 文件）、`tokenkit`（8）、`plugins`（29）三个我们完全没有的包，我方 `relay/` 定开要么对接新架构、要么被上游覆盖。

- [ ] 先读上游 `relaykit/` 的 `dto` / `reasonmap` / `relayconvert` / `types` 四个子包，弄清新的转换链路
- [ ] 解 `relay/channel/api_request.go`、`relay/relay_adaptor.go`、`relay/common/relay_info.go`
- [ ] 解 OpenAI 侧：`relay/channel/openai/relay-openai.go`、`relay_responses.go`、`relay_responses_compact.go`
- [ ] 解 Claude 侧：`relay/channel/claude/relay-claude.go`、`relay_claude_test.go`、`relay/claude_handler.go`
- [ ] 解 `relay/compatible_handler.go`、`relay/mjproxy_handler.go`、`relay/helper/price.go`
- [ ] 解 `relaykit/relayconvert/internal/oai_responses/to_oai_chat_stream_resp.go`
- [ ] 判定 `modify/delete` 的 `relay/channel/task/*`（5 个）：我方改动是否已被上游 task 渠道新结构覆盖；未覆盖的要在新结构上重新落地
- [ ] 判定 `service/relayconvert/chat_to_responses_response.go`（上游迁到 `relaykit/`）：我方改动搬到上游新位置
- [ ] 判定 `dto/openai_response.go`、`dto/channel_settings.go`：逐字段核对，可选标量字段确认是指针 + `omitempty`（Rule 6）
- [ ] 检查我方 35 个 `relay/channel` 独有渠道适配器是否仍能编译；新渠道按 Rule 4 确认 `StreamOptions` 支持并登记 `streamSupportedChannels`

**Verification:**
- [ ] `go build ./relay/... ./relaykit/... ./dto/...` 通过
- [ ] `go test ./relay/...` 通过
- [ ] 针对 OpenAI Responses 流式与 Claude 流式各写一个表驱动测试，断言转换后的 usage 字段（含 `cache_creation_input_tokens`、`cached_tokens`）与上游语义一致 —— 对应 Review Focus #3
- [ ] 显式零值保留测试：构造 `temperature: 0`、`stream: false` 的客户端请求，断言 marshal 到上游后字段仍在（Rule 6）

### Task 4: P0 — 计费与配额冲突（6 个文件）

- [ ] 先读 `pkg/billingexpr/expr.md`（Rule 7 强制），确认表达式语言、token 归一化规则、quota 换算、表达式版本化
- [ ] 比对上游 `pkg/billingexpr` 新增的 5 个文件，确认我方表达式改动与之不冲突
- [ ] 解 `service/quota.go`、`service/text_quota.go`
- [ ] 解 `service/task_billing.go`、`service/billing_session.go`
- [ ] 解 `service/funding_source.go`、`types/price_data.go`
- [ ] 核对我方 `service/tool_billing.go`、`service/quota_dept*.go`、`service/upstream_usage_backfill.go`（定开独有，上游无）在新接口下仍成立

**Verification:**
- [ ] `go build ./service/... ./pkg/billingexpr/... ./types/...` 通过
- [ ] `go test ./service/... ./pkg/billingexpr/...` 通过
- [ ] 计费对账测试：对文本、task、工具调用三类请求各构造一组确定性输入，断言扣费额与合并前 main 的结果逐位相同 —— 对应 Review Focus #3。差异必须能用上游计费变更解释，不能是冲突解错
- [ ] 分组倍率与 `token-dept` 配额路径的回归测试（我方定开，上游无对应，最易被误删）

### Task 5: P1 — controller / router / middleware 冲突（15 个文件）

- [ ] 解 `controller/`：`audit.go`、`group.go`、`log.go`、`relay.go`、`token.go`、`token_test.go`、`usedata.go`、`user.go`
- [ ] 解 `middleware/`：`auth.go`、`distributor.go`、`model-rate-limit.go`、`rate-limit.go`、`header_nav_test.go`
- [ ] 解 `router/api-router.go`、`router/relay-router.go`。**解此二者时对照 Task 1 台账逐条核验**：台账里标为"必须保留"的路由不得丢失
- [ ] 解 `add/add` 测试文件，取用例并集并去重：`controller/log_export_test.go`、`controller/relay_error_log_test.go`、`middleware/model_rate_limit_test.go`、`middleware/rate_limit_test.go`、`service/channel_select_test.go`
- [ ] 解 `common/redis.go`、`constant/context_key.go`、`service/channel_select.go`、`service/group.go`、`service/log_info_generate.go`
- [ ] 解 `i18n/keys.go` + `i18n/locales/{en,zh-CN,zh-TW}.yaml`

**Verification:**
- [ ] `go build ./...` 通过
- [ ] `go test ./controller/... ./middleware/... ./router/... ./i18n/...` 通过
- [ ] **跑 Task 1 的 `scripts/verify-upstream-sync-contract.sh`，全部路由非 404** —— 对应 Review Focus #1
- [ ] `controller/audit.go` 的管理日志中文文案保留（注释说明 classic 对文案有依赖，确认下线 classic 后该约束可解除再动，否则保持原样）

### Task 6: P1 — model 层冲突与三库迁移（8 个文件）

- [ ] 解 `model/main.go`。这是全局最高风险的单文件：上游迁移与我方迁移在同一处，三库 `ALTER` 语义不同
- [ ] 解 `model/ability.go`、`channel_cache.go`、`log.go`、`task.go`、`token.go`、`user.go`、`user_cache.go`
- [ ] 核对保留 `commonGroupCol` / `commonKeyCol` / `commonTrueVal` / `commonFalseVal` 的用法，不引入方言专属 SQL
- [ ] 确认无新增 `gorm:"default:true"`（AGENTS.md 明确禁止，会导致重启反复 `ALTER TABLE`）
- [ ] 确认 SQLite 路径上无 `ALTER COLUMN`，只用 `ALTER TABLE ... ADD COLUMN`

**Verification:**
- [ ] `go build ./model/...` + `go test ./model/...` 通过
- [ ] **三库迁移实测** —— 对应 Review Focus #5：
  - PostgreSQL：按 CLAUDE.md dev-specs，`docker ps` 找到本机 PG 容器执行；用 `docker-compose.dev.yml` 起栈
  - MySQL >= 5.7.8：起临时容器验
  - SQLite：`one-api.db` 本地文件验
  - 三库各做两轮：空库全新建表 + 合并前 main 的存量库增量迁移
- [ ] 连续重启两次，确认第二次启动没有多余 `ALTER TABLE`（排查 boolean default 漂移）

### Task 7: classic 独有定开功能迁新版 UI

**这是 Task 8 `git rm` 的前置条件。** 删 classic 之前必须先把只在 classic 有实现的功能迁走，否则功能静默丢失。

- [ ] **令牌部门 / 号池**：后端 `/api/token-dept/*` 已存在（`router/api-router.go:259,271`），classic 实现在 `web/classic/src/components/table/token-groups/`（`TokenGroupsTable.jsx` 8.3K + `index.jsx` + `modals/` 下 `DiagnoseAllModal` / `DiagnoseModal` / `EditTokenGroupModal` / `ManageTokensModal`）。新建 `web/src/features/token-depts/`，用上游的 `data-table` 组件族 + TanStack Query 重写；注册路由 `web/src/routes/_authenticated/token-depts/index.tsx`；挂进 `web/src/hooks/use-sidebar-config.ts`
- [ ] **FRT 周迁移**：后端 `/api/admin/migration/frt-weeks` + `/status` 已存在（:467），classic 实现在 `web/classic/src/components/settings/FrtMigrationSetting.jsx`（9.3K）。迁为系统设置下的一个 section，注册到对应 `section-registry.tsx`
- [ ] **遗留 `web/src/` 零散文件（8 个，git 已跟踪，非上游路径）**：`components/table/token-groups/`（6 文件，与上面第一项合并处理）、`pages/Ranking/index.jsx`、`pages/Setting/Ratio/GroupRatioSettings.jsx`。后两者核对新版 `features/rankings/` 与 `features/system-settings/models/group-ratio-*.tsx` 是否已覆盖；已覆盖则删，未覆盖则补齐差异
- [ ] **逐项核对三个 classic 大设置文件**，确认其中的定开配置项在新版 UI 都有落点，缺的补：`SystemSetting.jsx`（63.7K）、`CustomOAuthSetting.jsx`（34.5K）、`PersonalSetting.jsx`（21.7K）
- [ ] 核对其余 classic 设置文件是否含定开项：`ChannelSelectorModal.jsx`、`ChatsSetting.jsx`、`DashboardSetting.jsx`、`DrawingSetting.jsx`、`HttpStatusCodeRulesInput.jsx`、`ModelDeploymentSetting.jsx`、`ModelSetting.jsx`、`OperationSetting.jsx`、`OtherSetting.jsx`、`PaymentSetting.jsx`、`PerformanceSetting.jsx`、`RateLimitSetting.jsx`、`RatioSetting.jsx`
- [ ] 核对 classic 的 26 个 `pages/` 目录，确认每个在新版 UI 有对应路由或已确认废弃；classic 路由清单可从 `web/classic/src/App.jsx` 的 37 条 `path=` 提取
- [ ] 两个 `file location` 冲突落到新版：`web/classic/src/components/table/tokens/modals/AdjustQuota*`、`Availab*`
- [ ] 所有新增 UI 文案走 i18next，key 用英文原文，写入 `web/src/i18n/locales/en.json` 后跑 `bun run i18n:sync` 同步其余 5 语言

**Verification:**
- [ ] `cd web && bun run typecheck` 通过
- [ ] `cd web && bun run lint` 通过
- [ ] `cd web && bun run build` 通过
- [ ] **真实浏览器验收**（按 CLAUDE.md Agent Browser Guard，用 `agent-browser` CLI，不靠读代码推断）：令牌部门页能列表 / 新建 / 编辑 / 诊断 / 管理令牌；FRT 周迁移页能查询周列表与状态 —— 对应 Review Focus #2
- [ ] 产出"classic 功能 → 新版 UI"对照表写入 `docs/superpowers/verification/2026-11-04-upstream-sync-conflict-ledger.md`，每条标注「已迁移 / 上游已覆盖 / 确认废弃」，无"待定"才算过

### Task 8: 后端下线 classic

**依赖 Task 7 完成且验收通过。**

- [ ] `git rm -r web/classic/`，并认同 47 条 `web/classic/src` 的 `modify/delete` 冲突
- [ ] 认同 `web/classic/{index.html,rsbuild.config.ts}` 删除
- [ ] 处理 `rename/delete`：上游把 `web/default/AGENTS.md` 改名为 `web/AGENTS.md`，我方删了 —— 取上游版本
- [ ] `main.go`：删 `classicBuildFS` / `classicIndexPage` 两组 `go:embed`（:49-53）、`ClassicBuildFS` / `ClassicIndexPage` 装配（:205-206）、两处 analytics 注入（:263,287）；`go:embed web/default/dist` 改为 `web/dist`
- [ ] `common/embed-file-system.go`：删 `themeAwareFileSystem` 与 `NewThemeAwareFS`（整段，:50-68）
- [ ] `router/web-router.go`：删 `ThemeAssets` 的 classic 两字段、删 `classicFS` / `themeFS`、`NoRoute` 去掉主题分支（:26-27,40）
- [ ] `common/constants.go`：`themeValue.Store("classic")` 改 `"default"`（:25）；`ValidateTheme` 只接受 `default`（:33-35）
- [ ] `setting/system_setting/theme.go`：`Frontend: "classic"` 改 `"default"`（:13）
- [ ] `controller/option.go`：theme 校验去掉 `classic` 分支与中文提示（:220-223）
- [ ] 删 legacy 路由（代码里已有 TODO 标注"等 classic 删除后移除"）：`controller/log.go:243-244` 的同步直删 handler、`router/api-router.go:303-304` 对应路由。**删前确认 Task 1 台账里没有子服务消费这个路由**
- [ ] 清理 `controller/trace_query.go:912` 的注释（提到 classic 本地切片分页），确认全量列举逻辑在新版 UI 下仍成立或改为游标分页
- [ ] **老库兜底迁移**：`option` 表存量 `theme=classic` 记录必须在启动迁移里改写为 `default`，否则老库升级后白屏。三库都要验
- [ ] 全仓搜残留：`grep -rn "classic" --include='*.go' .` 应只剩无害注释

**Verification:**
- [ ] `go build ./...` 通过
- [ ] **白屏回归** —— 对应 Review Focus #4：用一份 `option.theme='classic'` 的存量库启动，断言迁移后值为 `default` 且首页正常渲染。三库各验一次
- [ ] 真实浏览器访问 `/`、`/console`、`/pricing`、`/about` 均正常
- [ ] 访问 `/api` 与 `/v1` 下不存在的路径仍返回 `RelayNotFound` 而非 index.html

### Task 9: P2 — 前端 content 冲突与定开文件归位

- [ ] 处理 31 条 `file location`：按 Task 2 台账把 43 个定开文件从 `web/default/src/X` 落到 `web/src/X`。主要集合：`features/trace-query/`（6）、`features/degradation-rules/`（5）、`features/profile/components/dialogs/`（9）、`features/profile/{components,hooks}/`（5）、`features/system-settings/models/`（3）、`features/channels/`（3）、`features/keys/components/token-channel-combobox.tsx`、`features/usage-logs/`（2）、`routes/_authenticated/{degradation-rules,trace-query}/`（2）、`routes/console/{log,topup}.tsx`（2）
- [ ] 处理 `directory rename split`：`web/default/src/features/profile/hooks` → `web/src/features/profile/hooks`
- [ ] 解 `features/keys/` 6 个冲突：`api-keys-delete-dialog.tsx`、`api-keys-mutate-drawer.tsx`、`api-keys-provider.tsx`、`api-keys-table.tsx`、`data-table-row-actions.tsx`、`types.ts`
- [ ] 解 `features/usage-logs/` 8 个冲突：`api.ts`、`common-logs-filter-bar.tsx`、`dialogs/details-dialog.tsx`、`usage-logs-provider.tsx`、`constants.ts`、`index.tsx`、`lib/columns.ts`、`types.ts`
- [ ] 解 `features/system-settings/` 7 个冲突：`hooks/use-update-option.ts`、`models/index.tsx`、`models/section-registry.tsx`、`operations/index.tsx`、`operations/section-registry.tsx`、`request-policies/channel-health-section.tsx`、`types.ts`
- [ ] 解 `features/channels/`：`lib/channel-form.ts`、`types.ts`
- [ ] 解 `hooks/use-sidebar-config.ts`、`hooks/use-sidebar-data.ts`（Task 7 新增的 token-depts 入口在这里挂）
- [ ] 解 `routes/_authenticated/route.tsx`、`routes/_authenticated/security/index.tsx`、`routes/_authenticated/system-settings/request-policies/index.tsx`
- [ ] 吸收上游新增的 460 个前端文件，重点关注新 feature：`features/task-plugins`（53）、`features/security`（38）、`features/system-update`（8）、`components/model-group-selector`（4）、`components/multi-select`（3）
- [ ] **生成物不手工解**：`web/src/routeTree.gen.ts` 删掉冲突标记后由 TanStack Router 重新生成；6 个 `web/src/i18n/locales/*.json` 取上游版本后跑 `bun run i18n:sync` 补我方 key；`web/bun.lock` 取上游后 `bun install` 重生成
- [ ] 解 `add/add` 的 `web/vitest.config.ts`：以上游为基叠加我方配置

**Verification:**
- [ ] `cd web && bun run typecheck` 通过 —— 落错路径会在这里暴露（Review Focus #6）
- [ ] `cd web && bun run lint` 通过
- [ ] `cd web && bun run test` 通过
- [ ] `cd web && bun run build` 通过
- [ ] 路由完整性断言：`routeTree.gen.ts` 重新生成后，比对合并前 main 的路由清单，我方定开路由（`trace-query`、`degradation-rules`、`console/log`、`console/topup`、新增 `token-depts`）全部在册 —— 对应 Review Focus #6
- [ ] i18n 完整性：`bun run i18n:sync` 后无缺失 key 报告

### Task 10: 构建体系合流

- [ ] `web/package.json`：上游是单 `web/` 直挂，我方是 bun workspace（`workspaces: [default, classic]` + `catalog`）。classic 已删，拆掉 workspace 与 `catalog`，改为上游的单包结构；把 `catalog:` 引用替换成上游 `web/package.json` 的具体版本
- [ ] 对齐 typecheck 工具：我方 `tsgo -b`，上游 `bun check -b` —— 取上游
- [ ] 补上游 scripts：`lint:plugins`、`format:plugins`、`format:plugins:check`（上游新增 `plugins/` 目录对应）
- [ ] 依赖版本整体以上游为准（`ai` 7.0.14→7.0.136、`katex` 0.17→0.18、`dompurify` 3.4.11→3.4.17、`i18next` 26.3.4→26.5.3 等）
- [ ] 解 `web/rsbuild.config.ts` 冲突
- [ ] `makefile`：**注意上游是小写 `makefile`、我方是大写 `Makefile`**。macOS 不区分大小写不会报错，Linux CI 会出现两个文件。统一成上游的小写 `makefile`，用 `git mv` 保证 git 记录到改名。删 `build-web-classic`、`build-all-web`、`dev-web-classic`、`WEB_CLASSIC_DIR`、`DEV_WEB_CLASSIC_PORT`；`WEB_DIR` 从 `./web/default` 改 `./web`；保留 `benchmark-*` 四个目标（见 Task 11）
- [ ] 解 `Dockerfile`、`docker-compose.yml`、`docker-compose.dev.yml`、`.gitignore` 冲突；去掉 classic 构建阶段
- [ ] 解 `CLAUDE.md`、`README.md` 冲突。**受保护标识（nеw-аρi / QuаntumΝоuѕ）一律保留**；我方项目规则（Rule 1-8、dev-specs）保留，吸收上游新增约定
- [ ] 吸收上游新增的 `.agents`、`e2e`、`plugins`、`relaykit`、`tokenkit`、`assets` 六个目录
- [ ] `go.sum` 冲突：删标记后 `go mod tidy` 重生成

**Verification:**
- [ ] `make build-web` 成功产出 `web/dist/`
- [ ] `go build ./...` 通过（embed 路径 `web/dist` 能找到产物）
- [ ] `docker build .` 成功
- [ ] `docker-compose -f docker-compose.dev.yml up` 能起栈（主站 :3000 + PG :5432 + Redis :6379）
- [ ] Linux 环境确认只有一个 `makefile`，无大小写重复

### Task 11: 周边目录与子服务回归

- [ ] **整目录零冲突，无需合并**（上游完全没有这些路径，merge 会直接带过来，只需确认未被误删）：`ops-site`（486 文件，独立 go.mod）、`cctest-probe`（136，独立 go.mod）、`token-portal`（70，独立 go.mod）、`panel`（73，module 名 `new-api-panel`）、`docs-site`（76，独立 package.json）、`log-site`（25，纯 k8s yaml + SQL）、`openspec`（21）、`deploy`（24）、`scripts`（24）、`internal`（4）、`test`（1）、`tests`（6）、`data`（2）
- [ ] 确认这 7 个子服务对主站 Go 包的 import 仍为 0（它们走 REST，不编译进主站）
- [ ] `cmd/trace-uploader`：7 处 import 主站 `common`，依赖 `common.TraceRecord` 等 4 个上游不存在的符号。确认 `common/trace.go` 在 Task 5 后仍完整
- [ ] **`electron`** 需真合：12 对 12 文件，9 个有差异（+1612/−589），含 2 个图标二进制（`tray-iconTemplate.png`、`tray-iconTemplate@2x.png`）。二进制取我方版本（定开品牌资产），代码部分吸收上游
- [ ] **`docs`** 需真合：我方 324 / 上游 19，同名 14 个中只有 3 个真有差异 —— `channel/other_setting.md`（+5/−13）手工合；`openapi/api.json`（+949/−709）与 `openapi/relay.json`（+854/−128）是生成物，取上游后按定开路由重新生成，不手工合
- [ ] **`bin`** 无需处理：3 文件与上游内容完全一致
- [ ] **标记遗留问题（本次不解决）**：`benchmark/` 的 git 跟踪文件数为 0，目录里只剩 `bin/` `data/` `.env`（均被 `.gitignore` 忽略），但 `makefile:83-99` 有 4 个目标指向 `./benchmark/cmd/benchmark`。源码不在仓库里，需单独确认归属。在 spec §7.3 记录，不阻塞本次同步

**Verification:**
- [ ] 各子服务独立构建通过：`go build ./ops-site/... ./cctest-probe/... ./token-portal/... ./panel/...`
- [ ] 各子服务测试通过：`go test ./ops-site/... ./cctest-probe/... ./token-portal/...`
- [ ] `go build ./cmd/...` + `go test ./cmd/...` 通过
- [ ] **跑 Task 1 的 `scripts/verify-upstream-sync-contract.sh`，对合并后的主站全绿** —— 对应 Review Focus #1。这是整个计划里最关键的单条验收
- [ ] `ops-site` 按记忆约定起本地环境（`./ops-dev.sh up ops`，不手工 `go build` + 拼 env），真实浏览器确认登录与主要面板能拉到数据
- [ ] `docs-site` 构建通过

### Task 12: 全量验证与合回 main

- [ ] 追上游增量：期间上游会继续推进，再 `git fetch upstream && git merge upstream/main` 一次，解新增冲突（预计量很小）
- [ ] `go build ./...` + `go vet ./...` 通过
- [ ] `go test ./...` 全绿
- [ ] `cd web && bun run typecheck && bun run lint && bun run test && bun run build` 全绿
- [ ] 三库完整启动验证：PG（docker 容器）、MySQL、SQLite 各起一次，空库 + 存量库各一轮
- [ ] `scripts/verify-upstream-sync-contract.sh` 全绿
- [ ] 真实浏览器端到端验收（`agent-browser`）：登录、渠道管理、令牌管理、令牌部门、用量日志、系统设置各 section、Playground、定价页、FRT 周迁移、trace-query、降级规则
- [ ] relay 实链路验证：至少打通 OpenAI 格式与 Claude 格式各一个真实渠道，核对返回与账单
- [ ] 核对 Task 2 与 Task 7 两份台账，所有条目无"待定"
- [ ] 更新 `CHANGELOG.md`（行为变更：classic 前端下线、默认主题改为 default）
- [ ] 清理临时文件：`/tmp` 下的中间产物、`tmp/` 目录
- [ ] **合回 main 用 `git switch main && git merge --no-ff sync/upstream-2026-11`** —— 对应 Review Focus 的长期同步能力。**禁止 squash、禁止 rebase**，否则 merge-base 断裂，下次同步重新退化成"无共同祖先"
- [ ] 合并后立即验证：`git merge-base main upstream/main` 返回的提交应为本次 merge 引入的上游提交，而非 2026-07-04 的旧 merge-base

**Verification:**
- [ ] 合回 main 后 `git log --merges -1` 显示这是一个真实 merge commit（有两个父节点）
- [ ] `git rev-list --left-right --count main...upstream/main` 的右侧数值接近 0
- [ ] 按 Rule 8 创建 PR：先比对 `git config user.name`（当前为 `chb`）与 `git log` 历史核心作者；非核心开发者需在 PR body 明示 AI 生成/辅助；使用 `.github/PULL_REQUEST_TEMPLATE.md` 模板。origin 指向 cnb.cool，按 CLAUDE.md cnb.cool PR Guard 走 `cnb-pr` skill，不手搓 curl、不误用 `gh`

## 工作量

| Task | 内容 | 人日 |
|---|---|---|
| 1 | 子服务 API 契约台账 | 1 |
| 2 | 建分支 + 实跑 merge + 冲突清单 | 0.5 |
| 3 | P0 relay 层（13 文件） | 3 |
| 4 | P0 计费与配额（6 文件） | 2 |
| 5 | P1 controller/router/middleware（15 文件） | 2.5 |
| 6 | P1 model 层与三库迁移（8 文件） | 2 |
| 7 | classic 独有功能迁新版 UI | 5 |
| 8 | 后端下线 classic | 1 |
| 9 | P2 前端冲突与定开归位 | 4 |
| 10 | 构建体系合流 | 2 |
| 11 | 周边目录与子服务回归 | 1.5 |
| 12 | 全量验证与合回 main | 4 |
| — | 缓冲（冲突连锁、上游持续推进） | 4 |
| | **合计** | **32.5** |

单人 3-4 周；双人分前后端并行约 2 周。

## 依赖与并行

```
Task 1 ─┬─> Task 2 ─┬─> Task 3 ──> Task 4 ─┐
        │           │                      │
        │           ├─> Task 5 ─> Task 6 ──┼─> Task 8 ─┐
        │           │                      │           │
        │           ├─> Task 7 ────────────┼───────────┼─> Task 9 ─> Task 10 ─> Task 12
        │           │                      │           │
        └───────────┴─> Task 11 ───────────┴───────────┘
```

- Task 1 必须最先完成（后续所有后端冲突判定都要查它的台账）
- Task 3+4（后端 P0）与 Task 7（前端迁移）可并行，一人后端一人前端
- Task 8 依赖 Task 7 验收通过，不可提前
- Task 11 的目录直搬部分可早做，契约核验部分必须在 Task 5 之后
- Task 12 收口，依赖全部

## Self-Review 记录

待实施期间填写。
