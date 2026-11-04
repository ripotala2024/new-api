# 同步上游最新代码并下线 classic 前端 — 设计方案

状态：待实施
日期：2026-11-04
Tier：3（2-4 周多 story）

实测依据：本文所有数字均来自 2026-11-04 在本仓的实测，命令与输出见
§3「事实基准」。`git merge-tree` 预演未改动工作区。

## 1. 要解决什么

上次同步上游是 2026-07-04（merge-base `722d0366b`），已断档 4 个月。
期间上游推进了 627 个提交，其中 `31d70fca3`（2026-07-20，
`refactor(auth): replace dashboard sessions with stateless tokens`）做了一次
结构性变更：**同一个提交里删除了 `web/classic/`，并把 `web/default/` 提升为
`web/`**。

我方 `main` 在这 4 个月里推进了 2085 个提交，其中相当一部分定开落在
`web/classic/`（上游已删）和 `web/default/`（上游已改名）。后端默认主题
至今仍是 `classic`（`setting/system_setting/theme.go:13`、
`common/constants.go:25`）。

所以这次同步要同时完成三件事：

- 把上游 627 个提交合进来
- 认同上游对 classic 的删除，把仍只存在于 classic 的定开功能迁到新版 UI
- 适配 `web/default/` → `web/` 的目录重命名

做完之后，回到 2026 上半年的月度 merge 节奏（§9）。

## 2. 不做什么

- **不重建仓库、不以上游为新基线**。共同祖先存在，这是一次常规三方合并。
- **不 squash、不 rebase 合回 main**。见 §9.1，这会毁掉 merge-base。
- **不做定开功能的重新设计**。迁移到新版 UI 时保持行为等价，UI 还原度以
  "功能可用、数据口径一致" 为准，不追求像素级复刻 classic。
- **不升级前端依赖到上游以外的版本**。按上游 `web/package.json` 为准。
- **不动 `benchmark/` 的源码归属问题**（§7.3 只做标记，不在本次解决）。
- **不改 git config、不改受保护的项目标识**（new-api / QuantumNous）。

## 3. 事实基准

### 3.1 必读：shallow 陷阱

本仓的 `upstream` remote 曾处于 shallow 状态，`.git/shallow` 把上游历史截断在
一个假根 `f116414284`（2026-08-18）上。在该状态下：

```
git merge-base HEAD upstream/main   → 空，rc=1
git rev-list --count upstream/main  → 427
git rev-list --left-right --count HEAD...upstream/main → 8124  427
```

这会让人得出"两边无共同祖先、必须重建"的错误结论。实际执行
`git fetch upstream --unshallow` 后：

```
git merge-base HEAD upstream/main   → 722d0366b
git rev-list --count upstream/main  → 6666
git rev-list --left-right --count HEAD...upstream/main → 2085  627
```

**任何参与本次同步的环境（开发机、CI）都必须全量 clone。** 用
`--depth` 的环境会重现上述假象。

### 3.2 分叉规模

| 项 | 值 |
|---|---|
| merge-base | `722d0366b` `fix(classic): fix classic web build failures` 2026-07-04 08:47 |
| 我方独有提交 | 2085 |
| 上游独有提交 | 627 |
| 上游 HEAD | `ba5f73677` 2026-11-03 19:33 |
| 断档时长 | 4 个月 |

### 3.3 冲突规模（`git merge-tree --write-tree` 预演）

197 个冲突文件，201 条冲突记录：

| 冲突类型 | 条数 | 性质 |
|---|---|---|
| `CONFLICT (content)` | 96 | 真正要手工解 |
| `CONFLICT (modify/delete)` | 65 | 上游删了、我方改过；其中 47 个在 `web/classic/src` |
| `CONFLICT (file location)` | 31 | 上游 `web/default/` → `web/` 重命名所致 |
| `CONFLICT (add/add)` | 6 | 双方各自新增同名文件 |
| `CONFLICT (directory rename split)` | 2 | `web/classic/src/helpers`、`web/default/src/features/profile/hooks` |
| `CONFLICT (rename/delete)` | 1 | `web/default/AGENTS.md` → `web/AGENTS.md`（我方删了） |

`content` 冲突的目录分布：

| 目录 | 数 | 目录 | 数 |
|---|---|---|---|
| `web` | 37 | `router` | 2 |
| `relay` | 12 | `types` | 1 |
| `service` | 8 | `relaykit` | 1 |
| `model` | 8 | `constant` | 1 |
| `controller` | 8 | `common` | 1 |
| `middleware` | 5 | 根文件* | 7 |
| `i18n` | 4 | | |

\* `.gitignore` / `CLAUDE.md` / `Dockerfile` / `README.md` / `go.sum` /
`makefile` / `docker-compose{,.dev}.yml`

## 4. 冲突处置策略

按类型分四种处置方式，不逐文件自由裁量。

### 4.1 `modify/delete` — 认同上游删除（65 条）

47 条在 `web/classic/src`，另有 `web/classic/{index.html,rsbuild.config.ts}`、
`web/default/{package.json,index.html}`、`web/AGENTS.md`。

处置：`git rm` 认同删除。**前提是先完成 §5 的功能迁移核验** —— 删除前必须
确认该文件承载的定开功能已在新版 UI 有对应实现，或确认该功能已废弃。

剩余非 web 的 `modify/delete`：

- `relay/channel/task/*`（5 个）— 上游重构了 task 渠道，需确认我方改动是否
  已被上游新结构覆盖
- `service/relayconvert/chat_to_responses_response.go` — 上游迁到 `relaykit/`
- `dto/openai_response.go`、`dto/channel_settings.go` — 需核对字段

这 8 条**不能机械 `git rm`**，要逐个判定定开改动的去向。

### 4.2 `file location` — 跟随上游目录重命名（31 条）

全部由 `web/default/` → `web/` 引起。我方在 `web/default/src/` 下新增的定开
文件（43 个，§5.2）git 不知道该放到哪里。

处置：统一落到上游新路径 `web/src/`，保持相对子路径不变。例如
`web/default/src/features/trace-query/index.tsx` → `web/src/features/trace-query/index.tsx`。

两个 `directory rename split` 同理：

- `web/default/src/features/profile/hooks` → `web/src/features/profile/hooks`
- `web/classic/src/helpers` → 随 classic 一起删除

### 4.3 `add/add` — 逐个合并（6 条）

5 个是 Go 测试文件，1 个是 `web/vitest.config.ts`：

```
controller/log_export_test.go
controller/relay_error_log_test.go
middleware/model_rate_limit_test.go
middleware/rate_limit_test.go
service/channel_select_test.go
web/vitest.config.ts
```

处置：测试文件取并集（两边的用例都保留，按 AGENTS.md 的后端测试质量要求
剔除重复断言同一分支的用例）；`vitest.config.ts` 以上游为基，叠加我方必要配置。

### 4.4 `content` — 手工解（96 条）

分三档优先级：

**P0 — 计费与 relay（风险最高，单独验证）**

```
relay/channel/api_request.go              relay/claude_handler.go
relay/channel/claude/relay-claude.go      relay/common/relay_info.go
relay/channel/claude/relay_claude_test.go relay/compatible_handler.go
relay/channel/openai/relay-openai.go      relay/helper/price.go
relay/channel/openai/relay_responses.go   relay/mjproxy_handler.go
relay/channel/openai/relay_responses_compact.go
relay/relay_adaptor.go
relaykit/relayconvert/internal/oai_responses/to_oai_chat_stream_resp.go
service/billing_session.go  service/quota.go      service/text_quota.go
service/task_billing.go     service/funding_source.go
types/price_data.go
```

`relaykit/` 出现冲突说明上游 relay 层重构已与我方 relay 定开正面接触。
按 CLAUDE.md Rule 7，涉及计费表达式的改动前必读 `pkg/billingexpr/expr.md`。

**P1 — 后端其余（29 条）**

`controller/`（8）、`model/`（8）、`middleware/`（5）、`service/`（3：
`channel_select.go`、`group.go`、`log_info_generate.go`）、`router/`（2）、
`common/redis.go`、`constant/context_key.go`、`i18n/`（4）。

`model/main.go` 要特别注意迁移逻辑的三库兼容（CLAUDE.md Rule 2）。

**P2 — 前端与工程文件（37 + 7 条）**

前端集中在三块：`features/keys`（6）、`features/usage-logs`（8）、
`features/system-settings`（7），加 `hooks/use-sidebar-{config,data}.ts`、
`routeTree.gen.ts`、6 个 i18n locale JSON。

`routeTree.gen.ts` 是 TanStack Router 生成物，不手工解，合完后重新生成。
6 个 locale JSON 用 `bun run i18n:sync` 收口，不手工解。

## 5. classic 独有定开功能迁移

这是本次工作量的主体之一，也是 §4.1 `git rm` 的前置条件。

### 5.1 必须迁移（后端已有、新版 UI 完全缺失）

| 功能 | 后端 | classic 前端 | 新版 UI |
|---|---|---|---|
| 令牌部门 / 号池 | `/api/token-dept/*`（`router/api-router.go:259,271`） | `web/classic/src/components/table/token-groups/` 4 文件 | 缺失 |
| FRT 周迁移 | `/api/admin/migration/frt-weeks{,/status}`（`router/api-router.go:467`） | `settings/FrtMigrationSetting.jsx`（9.3K） | 缺失 |

核验方式：`grep -rn "token-dept\|admin/migration" web/default/src` 当前为空。

### 5.2 遗留 `web/src/` 零散文件（8 个，git 已跟踪）

仓库里存在一个游离的顶层 `web/src/`（非 `web/default/src`，是历史遗留）：

```
components/table/token-groups/{TokenGroupsTable,index}.jsx
components/table/token-groups/modals/{DiagnoseAll,Diagnose,EditTokenGroup,ManageTokens}Modal.jsx
pages/Ranking/index.jsx
pages/Setting/Ratio/GroupRatioSettings.jsx
```

注意：上游重命名后 `web/src/` 正是新版 UI 的位置，**这 8 个 jsx 会和上游的
`web/src/` 直接撞目录**。处置：这些是 classic 形态的组件，随 classic 一并
删除，其功能并入 §5.1 的 token-dept 迁移。

### 5.3 需逐项核对、不假设已覆盖

classic 的几个大配置文件里可能藏有新版 UI 没有的定开配置项，必须逐项比对
而非整体判断：

| 文件 | 大小 |
|---|---|
| `web/classic/src/components/settings/SystemSetting.jsx` | 63.7K |
| `web/classic/src/components/settings/CustomOAuthSetting.jsx` | 34.5K |
| `web/classic/src/components/settings/PersonalSetting.jsx` | 21.7K |
| `web/classic/src/components/settings/OtherSetting.jsx` | 18.7K |
| `web/classic/src/components/settings/PaymentSetting.jsx` | 11.4K |

核对口径：以 classic 侧实际调用的 `/api/option` key 为清单，逐 key 确认新版
UI 有对应入口。缺失的补，已废弃的记录在案。

### 5.4 我方在 `web/default/` 的定开文件（43 个，跟随重命名）

这些不需要"迁移"，只需跟随 §4.2 落到 `web/src/`。清单见
`git ls-tree -r --name-only HEAD:web/default/src` 与上游 `web/src` 的差集，
主要是：`features/degradation-rules/`（5）、`features/trace-query/`（6）、
`features/profile/components/dialogs/`（9）、`features/profile/hooks/`（2）、
`features/system-settings/models/`（3）、`features/channels/`（3）、
`features/keys/components/token-channel-combobox.tsx`、
`features/usage-logs/`（2）、`routes/`（4）。

## 6. 后端下线 classic

耦合面很小，10 个文件约 30 处引用：

| 文件 | 处置 |
|---|---|
| `main.go:43-53,205-206,263,287` | 删 `classicBuildFS` / `classicIndexPage` 两组 embed 与 analytics 注入 |
| `common/embed-file-system.go:50-68` | 整个 `themeAwareFileSystem` + `NewThemeAwareFS` 删除 |
| `router/web-router.go:17-45` | `ThemeAssets` 退化为单 FS，删主题分流分支 |
| `common/constants.go:25,33-41` | 默认主题 `classic` → `default`；theme 取值收敛为单值或整体移除 |
| `setting/system_setting/theme.go:13` | `Frontend: "classic"` → `"default"` |
| `controller/option.go:220-223` | theme 校验：拒绝 `classic`，错误文案同步改 |
| `controller/log.go:243-244` + `router/api-router.go:303-304` | 删 legacy 同步删除路由（代码里已有 TODO 标记"待 classic 移除后删"） |
| `controller/audit.go:50`、`controller/trace_query.go:912` | 注释提到 classic，按实际行为更新注释 |

**升级兼容**：已有部署的数据库里 `Theme` 选项值可能是 `classic`。需要在
option 读取侧做兜底归一（读到 `classic` 当 `default`），否则老库升级后
前端 404。这一条不能漏。

## 7. 周边目录处置

### 7.1 整目录直搬，零冲突

这些目录上游完全没有，对主站 Go 包的 import 数为 0，各自独立 module：

| 目录 | 跟踪文件 | module |
|---|---|---|
| `ops-site` | 486 | `github.com/QuantumNous/new-api/ops-site` |
| `cctest-probe` | 136 | `github.com/QuantumNous/new-api/cctest-probe` |
| `token-portal` | 70 | `github.com/QuantumNous/new-api/token-portal` |
| `panel` | 73 | `github.com/QuantumNous/new-api-panel` |
| `docs-site` | 76 | 独立 package.json |
| `log-site` | 25 | 纯 k8s yaml + SQL |
| `openspec` / `deploy` / `scripts` / `internal` / `test` / `tests` / `data` | 82 | — |

这些目录不出现在 197 个冲突文件里，merge 会直接带过来，无需额外动作。

### 7.2 子服务 API 契约（真正的隐患）

子服务代码零冲突，但**运行时依赖定开后端 API**。实测这些路径在上游 `router/`
里零命中：

| 路径 / 符号 | 上游 | 我方 | 消费方 |
|---|---|---|---|
| `/api/token-dept/*` | 0 | `api-router.go:259,271` | ops-site |
| `/api/token/all/search` | 0 | `api-router.go:251` | token-portal |
| `/api/log/stat/error_detail{,/logs}` | 0 | `api-router.go:309-310` | ops-site |
| `/api/log/self/stat/error_detail{,/logs}` | 0 | `api-router.go:313-314` | token-portal |
| `common.TraceRecord` / `TraceDayObjectPrefix` / `TraceSessionObjectKey` / `TraceTokenObjectPrefix` | 0 | `common/trace.go` | `cmd/trace-uploader`（7 处 import） |

含义：§4.4 解 `router/api-router.go` 和 `common/` 冲突时，这些路由和符号
**不可丢**。必须先产出契约台账（Plan 第一步），作为后端冲突解决的验收门槛，
否则后端合完一跑，6 个子服务集体 404。

### 7.3 需真合但量小

| 目录 | 情况 | 处置 |
|---|---|---|
| `bin` | 3 文件，与上游**完全一致** | 无动作 |
| `electron` | 12 对 12，9 文件有差异（+1612/−589，含 2 个图标二进制） | 逐文件解 |
| `docs` | 我方 324 / 上游 19，同名 14 个中仅 3 个有差异 | 见下 |

`docs` 的 3 个差异文件：`channel/other_setting.md`（+5/−13）、
`openapi/api.json`（+949/−709）、`openapi/relay.json`（+854/−128）。
两个 openapi JSON 是生成物，取上游版本后按定开路由重新生成，不手工 merge。

**`benchmark/` 异常**：`git ls-files benchmark` 为 0，目录里只剩被 gitignore 的
`bin/` `data/` `.env`，但 `Makefile:83-99` 有 4 个目标指向
`./benchmark/cmd/benchmark`。源码不在仓库里。本次只做标记并在 Plan 里留
确认项，不扩大范围去恢复。

## 8. 构建体系合流

我方与上游在前端工程结构上已分叉，各有 1 个冲突文件要解：

| 项 | 我方 | 上游 |
|---|---|---|
| 目录结构 | `web/` bun workspace（`default` + `classic`） | 单 `web/` 直挂 |
| 版本锚 | `web/package.json` 的 `catalog:`（16 个依赖） | 直接写版本号 |
| typecheck | `tsgo -b` | `bun check -b` |
| Makefile | `Makefile`（大写 M） | `makefile`（小写 m） |

处置：

- 删 `web/package.json`（workspace 根），`web/default/` 内容提升为 `web/`，
  `catalog:` 引用全部展开为上游的具体版本号
- typecheck 统一到上游的 `bun check -b`
- **Makefile 大小写**：macOS 文件系统大小写不敏感，本地看不出问题，但
  Linux CI 会同时看到两个文件。必须显式统一为上游的 `makefile`，并把我方
  的 `build-web-classic` / `dev-web-classic` / `build-all-web` 目标删除、
  `WEB_DIR` 改为 `./web`
- `Dockerfile` / `docker-compose{,.dev}.yml` 各 1 个冲突，去掉 classic 构建阶段
- 依赖版本整体跟随上游（`ai` 7.0.14 → 7.0.136、`katex` 0.17 → 0.18、
  `dompurify` 3.4.11 → 3.4.17、`i18next` 26.3.4 → 26.5.3 等）

## 9. 做完之后的同步能力

### 9.1 合回 main 必须用 merge，不能 squash / rebase

本次同步分支合回 `main` 时：

```
git checkout main
git merge --no-ff sync/upstream-2026-11
```

squash 或 rebase 会让这次合并不在历史里留下双亲，merge-base 就断在
`722d0366b` 不动，下次同步又要重新面对 4 个月以上的分叉。

### 9.2 节奏决定难度

本次 197 个冲突对应 627 个上游提交 / 4 个月。历史上月度同步时（2026-05-07、
05-23、06-05、06-17、06-26、07-04 共 6 次）冲突量是现在的零头。

做完本次后按月 merge 一次，每次约 50-80 个上游提交，预期 20-40 个冲突文件，
半天到一天。**`classic` 删除 + `web/default` → `web/` 这种一次性结构变更
过掉之后不会再有。**

### 9.3 环境约束

把"本仓必须全量 clone、禁止 `--depth`"写进团队文档与 CI 配置。见 §3.1。

## 10. 不变量

合并前后必须成立，作为验收门槛：

1. **受保护标识不变** — `new-api` / `QuantumNous` 的所有引用、license、
   module path、Docker 镜像名一字不改（CLAUDE.md Rule 5）
2. **子服务 API 契约不丢** — §7.2 表中的全部路由与 Go 符号在合并后仍存在
   且行为等价
3. **计费口径不变** — 同一请求在合并前后产生的 quota 扣减一致；
   `pkg/billingexpr` 的表达式求值结果一致
4. **三库兼容** — SQLite / MySQL / PostgreSQL 三库 AutoMigrate 均成功，
   无重复 `ALTER TABLE`
5. **老库可升级** — `Theme=classic` 的存量数据库升级后能正常访问（§6 兜底）
6. **定开功能零丢失** — §5.1、§5.3 核对出的功能项在新版 UI 全部可用
7. **merge-base 推进** — 合回 main 后 `git merge-base main upstream/main`
   指向本次合并点，不再是 `722d0366b`

## 11. 风险

| 风险 | 影响 | 缓解 |
|---|---|---|
| `relay/` + `relaykit/` 架构重构撞定开 | P0，计费可能静默算错 | 单独 story 先做、先验证；对账用真实请求比对合并前后 quota |
| classic 大配置文件藏未发现的定开项 | 中，功能静默丢失 | §5.3 以 option key 为清单逐项核对，不靠肉眼扫文件 |
| 子服务 API 在解冲突时被误删 | 高，6 个子服务 404 | §7.2 契约台账作为 Plan 第一步，全程当 checklist |
| `Theme=classic` 存量库升级后白屏 | 高，线上事故 | §6 option 读取侧兜底归一，并在 staging 用 classic 主题的库实测升级 |
| Makefile 大小写在 Linux CI 炸 | 中 | §8 显式统一，CI 上验证而非只在 macOS 验证 |
| 同步期间上游继续推进 | 中，需二次 rebase | 固定上游 ref 为 `ba5f73677` 做本次合并；收尾时再追一次增量 |
| `benchmark/` 源码缺失 | 低 | §7.3 只标记，不在本次范围 |

## 12. 工作量

| # | 工作项 | 人日 |
|---|---|---|
| 1 | 子服务 API 契约台账（§7.2）+ 建分支实跑 merge 固化冲突清单 | 1.5 |
| 2 | `modify/delete` 认同删除（§4.1，47 个 classic + 8 个需判定） | 1 |
| 3 | classic 独有定开迁新版 UI（§5.1 + §5.2 + §5.3 核对） | 5 |
| 4 | `file location` + `add/add` + `rename split`（§4.2、§4.3） | 2 |
| 5 | P0 计费与 relay content 冲突（§4.4） | 5 |
| 6 | P1 后端其余 content 冲突（§4.4） | 4 |
| 7 | P2 前端 content 冲突（§4.4） | 4 |
| 8 | 后端下线 classic + 老库兜底（§6） | 1 |
| 9 | 构建体系合流（§8） | 2 |
| 10 | `electron` / `docs` 真合（§7.3） | 1 |
| 11 | 全量验证：Go test、前端 typecheck/vitest、三库迁移、agent-browser 真机 | 4 |
| 12 | 缓冲 | 4 |
| | **合计** | **≈ 34.5 人日** |

单人 3-4 周，前后端双人并行约 2 周。

## 13. Story 切分建议

按可独立验收切 6 个 story，顺序有依赖：

| Story | 内容 | 依赖 |
|---|---|---|
| S1 | 契约台账 + 分支建立 + 冲突清单固化 | — |
| S2 | P0 计费与 relay 冲突 + 对账验证 | S1 |
| S3 | P1 后端冲突 + 下线 classic + 老库兜底 | S1, S2 |
| S4 | classic 独有功能迁新版 UI | S1 |
| S5 | P2 前端冲突 + `file location` + 构建体系合流 | S3, S4 |
| S6 | `electron`/`docs` 收尾 + 全量验证 + 追上游增量 + 合回 main | S2-S5 |

S2 和 S4 可并行（一个后端一个前端）。
