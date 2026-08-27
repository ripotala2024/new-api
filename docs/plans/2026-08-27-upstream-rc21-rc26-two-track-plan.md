# 上游升级双轨实施计划：rc.21 传统 UI 基线 + rc.26 新 UI 分支

## 0. 目标与边界

### 目标 A：主干升级到最后一个传统 UI 版本

- 基线：当前 `main`，HEAD `c29825a7b619d99f11f0ebaa8a31b4af974c4c38`。
- 上游目标：`v1.0.0-rc.21`，commit `bde9b2f44887d34ec54799ae191d50f97914359e`。
- 结果：保留 `web/classic` 与 `web/default` 双 UI、保留所有本地业务定制，`VERSION` 写为 `v1.0.0-rc.21`。
- 交付方式：从 `main` 建 `upgrade/upstream-rc21-classic`，验收后通过 PR 合回 `main`；禁止直接在 `main` 解冲突。

### 目标 B：建立同步最新上游的新 UI 分支

- 当前上游最新稳定目标：`v1.0.0-rc.26`，commit `8f6961c675932f406260ff0c218bc2aa0603e9b2`（2026-08-26）。
- 结果：采用上游扁平化单 UI 结构 `web/`，删除 `web/classic`，迁移并保留本地业务功能，`VERSION` 写为 `v1.0.0-rc.26`。
- 交付方式：从“目标 A 已完成并验收的提交”建立 `upgrade/upstream-rc26-new-ui`。如果目标 A 尚未合回 `main`，先做 stacked branch；目标 A 合并后，再把更新后的 `main` 合入该分支一次。不要重做 rc.21 冲突，也不要在大规模解冲突后 rebase。
- 该分支保持独立，不自动合回 `main`，待新 UI 功能对齐和专项验收后再决策。

### 明确不做

- 本计划不部署、不改生产数据库、不推送镜像、不删除本地定制功能。
- 不用 `ours`/`theirs` 批量覆盖冲突；每个冲突按业务语义解决。
- 不追逐持续变化的 `upstream/main`。开工时重新确认最新 Release；确认后锁定 tag + commit，整个周期只对该不可变目标工作。
- 不覆盖仓库现有同名 tag。仓库存在本地定制 tag，使用自定义 ref 或 commit SHA 获取上游目标。

## 1. 已核实的现状与规模

- 当前 `HEAD` 与 rc.21/rc.26 的共同祖先均为 `722d0366b727b82fced878af902e48363626b2fb`（2026-07-04）。
- 当前分叉相对共同祖先有约 1905 个本地提交。
- rc.21 相对当前 `HEAD` 尚有 83 个上游提交；三点差异约 387 文件、31,947 行新增、8,659 行删除。
- rc.26 相对当前 `HEAD` 尚有 205 个上游提交；三点差异约 2,168 文件、85,006 行新增、164,285 行删除。
- rc.21 合并演练得到 36 个实际冲突文件。
- 在“先 rc.21、再 rc.26”的顺序演练中，第二阶段约 135 个冲突（`AA 3 / AU 27 / DU 1 / UD 52 / UU 52`），其中约 100 个位于 `web/`。实际数量会随目标 A 的最终冲突决议略有变化。
- 上游删除传统 UI 的边界提交是 `31d70fca393ff2e09bbae012af2e3ccefdd389a1`（2026-07-20）；该提交同时引入 dashboard stateless token/session control，不能把它当成单纯目录删除。

## 2. 分支拓扑与检查点

```text
main @ c29825a7b
  \
   upgrade/upstream-rc21-classic  -- merge rc.21 --> 验收 --> PR --> main
                              \
                               upgrade/upstream-rc26-new-ui
                                 -- merge rc.26
                                 -- 删除 classic / 扁平化 web
                                 -- 迁移本地功能
                                 -- 独立验收，不直接合 main
```

每条线都在 `.claude/worktrees/` 下建立独立 worktree。目标 B 不得与目标 A 共用目录、构建缓存或未提交工作区。

建议记录以下不可变检查点：

1. `BASE_LOCAL=c29825a7b619d99f11f0ebaa8a31b4af974c4c38`
2. `UPSTREAM_RC21=bde9b2f44887d34ec54799ae191d50f97914359e`
3. `UPSTREAM_RC26=8f6961c675932f406260ff0c218bc2aa0603e9b2`
4. 目标 A 的最终验收 commit（目标 B 必须从它派生）

获取上游时使用 `git fetch --no-tags upstream ...`，避免同名 tag clobber。合并前确认 `git status` 干净，并用 `git show -s` 核对目标 SHA。

## 3. 目标 A：合并 rc.21 并保留传统 UI

### A1. 准备与基线测试

1. 从当前 `main` 创建 `upgrade/upstream-rc21-classic` 和独立 worktree。
2. 在合并前先跑当前基线：
   - `go test ./...`
   - `cd web && bun install --frozen-lockfile`
   - `cd web/default && bun run typecheck && bun run test && bun run build`
   - `cd web/classic && bun run lint && bun run build`
   - `docker build` 或项目现有等效构建命令
3. 将现有失败记录为 baseline；不得把预存失败误归因给升级，也不得以“原来就失败”为由忽略新增失败。
4. 先阅读 `pkg/billingexpr/expr.md`，因为冲突涉及 quota、task billing、tiered pricing。

### A2. 合并方式

1. 使用一个显式 merge commit 合入 rc.21，不 cherry-pick 83 个提交，不 squash 上游历史。
2. 第一轮只分类冲突，不立刻逐文件拍板：
   - 后端业务与数据兼容
   - 计费与额度
   - relay/provider
   - 部署与环境变量
   - `web/default`
   - `web/classic`
   - i18n/生成文件
3. 每解决一组冲突，运行对应包测试或前端检查，形成小检查点；最后再创建正式 merge commit。

### A3. 已知 36 个冲突及处理原则

#### 后端/部署（11 个）

- `controller/user.go`
- `docker-compose.dev.yml`
- `docker-compose.yml`
- `model/ability.go`
- `model/channel_cache.go`
- `relay/channel/api_request.go`
- `relay/channel/claude/relay-claude.go`
- `relay/channel/claude/relay_claude_test.go`
- `service/quota.go`
- `service/task_billing.go`
- `service/text_quota.go`

处理要求：

- `controller/user.go`：保留本地用户分组、管理员编辑他人令牌、`record_trace` 等扩展；同时吸收 rc.21 的用户/权限修复。以 API 合约和权限边界为准，不以文件版本为准。
- `model/ability.go`、`model/channel_cache.go`：保留本地缓存失效语义和多分组能力；验证缓存刷新、渠道状态变更、模型能力更新。
- `service/quota.go`、`service/task_billing.go`、`service/text_quota.go`：逐项对照预消费、结算、退款、缓存 token、tiered expression；保留本地业务扩展并吸收 rc.21 的饱和计算/越界修复。必须增加或保留回归测试，不能只让编译通过。
- relay 冲突：保持可选标量显式 `0/false` 的 pointer + `omitempty` 语义；JSON 编解码继续走 `common.*`。
- Compose：以本地服务拓扑为主，保留双实例、PostgreSQL、Redis、`trace-uploader`、本地环境变量和健康检查；逐项补入 rc.21 新增配置，禁止用上游 compose 整文件覆盖。
- 数据库代码必须同时兼容 SQLite、MySQL、PostgreSQL。

#### Classic UI（10 个）

- `web/classic/rsbuild.config.ts`
- `web/classic/src/helpers/index.js`
- `web/classic/src/i18n/locales/en.json`
- `web/classic/src/i18n/locales/fr.json`
- `web/classic/src/i18n/locales/ja.json`
- `web/classic/src/i18n/locales/ru.json`
- `web/classic/src/i18n/locales/vi.json`
- `web/classic/src/i18n/locales/zh-CN.json`
- `web/classic/src/i18n/locales/zh-TW.json`
- 另有状态输出中的 locale/路径项，最终以 `git diff --name-only --diff-filter=U` 为准。

处理要求：classic 是目标 A 的正式产物，不允许“先删掉减少冲突”。保留本地页面、路由、日志/令牌/轨迹功能，并合入 rc.21 的构建与翻译修复。运行 classic i18n 检查，确认所有语言 JSON 有效。

#### Default UI（15 个）

- `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx`
- `web/default/src/features/keys/components/api-keys-columns.tsx`
- `web/default/src/features/keys/components/api-keys-mutate-drawer.tsx`
- `web/default/src/features/keys/components/api-keys-table.tsx`
- `web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx`
- `web/default/src/features/usage-logs/components/common-logs-filter-bar.tsx`
- `web/default/src/features/usage-logs/components/dialogs/details-dialog.tsx`
- `web/default/src/features/usage-logs/components/usage-logs-provider.tsx`
- `web/default/src/features/usage-logs/index.tsx`
- `web/default/src/features/usage-logs/types.ts`
- `web/default/src/i18n/locales/en.json`
- `web/default/src/i18n/locales/fr.json`
- `web/default/src/i18n/locales/ja.json`
- `web/default/src/i18n/locales/ru.json`
- `web/default/src/i18n/locales/vi.json`
- `web/default/src/i18n/locales/zh.json`

说明：演练输出按 porcelain 解析时计数与列举存在一项偏差；执行者必须以实际 `git diff --name-only --diff-filter=U` 为唯一清单，完成标准是该命令为空。

处理要求：保留本地 token multi-group、usage log、group ratio 等功能；吸收 rc.21 的类型、交互和布局修复。不要把 classic JSX 逻辑复制到 default；两端继续使用各自现有组件体系。

### A4. 版本与文档

1. 所有冲突解决、测试通过后，将根目录 `VERSION` 从错误的 `v1.0.0-rc.4` 更新为 `v1.0.0-rc.21`。
2. 更新 `CHANGELOG.md`：记录“上游基线升级到 rc.21、仍保留 classic/default 双 UI”，列出关键兼容性修复；不声称已支持 rc.22+。
3. 检查所有版本消费点：`scripts/common.sh`、`scripts/registry.sh`、Docker 构建参数、release workflow；禁止再写第二份手工版本常量。

### A5. 验收门槛

#### 自动化

- `gofmt` 仅针对变更 Go 文件。
- `go test ./...` 全量通过；至少单独复跑 `controller`、`model`、`service`、`relay/...` 冲突相关测试。
- `web/default`：typecheck、test、lint、build。
- `web/classic`：lint、eslint（若现有脚本可用）、build、i18n 检查。
- 根工作区 `bun install --frozen-lockfile` 不产生 lockfile 漂移。
- Docker 镜像成功构建，二进制同时嵌入 `web/default/dist` 与 `web/classic/dist`。
- SQLite、MySQL、PostgreSQL 的迁移/核心 model 测试全部通过；至少用本地 Docker PostgreSQL 做完整启动 smoke。

#### API/业务回归

- 登录、登出、OAuth 回调和支付回跳。
- 普通用户/管理员令牌增删改查、管理员编辑他人令牌、可用分组、smart route。
- 渠道增删改查、状态切换、模型能力和缓存刷新。
- 普通/流式/任务请求的预消费、结算、退款、缓存 token 计费。
- usage logs、login logs、ranking、错误码统计/IP 下钻、导出。
- trace capture/query/download、FRT 迁移管理、degradation rules。
- `ops-site` 与 `token-portal` 的启动及对主站 API 调用。

#### 真浏览器

分别将前端设置切到 `classic` 与 `default`，用真实浏览器验证：登录、仪表盘、令牌、渠道、日志、系统设置、轨迹、排名、登录日志。检查刷新深链、静态资源、移动端基本导航。前端验收不能只看编译结果。

### A6. 目标 A 完成定义

- rc.21 merge commit 可追溯。
- `git diff --name-only --diff-filter=U` 为空，工作区干净。
- `VERSION=v1.0.0-rc.21`。
- 双 UI 均可构建、可运行、关键功能通过浏览器验收。
- 本地定制服务与数据库迁移未丢失。
- PR 只包含 rc.21 升级，不夹带 rc.22+ 或新 UI 删除工作。

## 4. 目标 B：同步 rc.26、删除传统 UI、启用新 UI

## B1. 开工前置条件

1. 必须从目标 A 的“已验收 commit”派生，复用其 36 个冲突决议。
2. 建立功能对齐矩阵，字段至少包括：功能、当前后端 API、classic 状态、default 状态、目标新 UI 状态、负责人、测试用例、验收结果。
3. 先冻结 rc.26 目标 SHA。若开工时有更新 Release，由负责人一次性决定是否换目标；换目标后重新做冲突演练和估算，执行中不滚动升级。
4. 第二阶段约 135 个冲突是基线估算，不作为按文件机械清零的工作量承诺。

## B2. 推荐实施顺序

### B2.1 后端先行

先解决非 `web/` 冲突并使 Go 测试恢复，再做 UI：

- auth/session：`middleware/auth.go`、`model/user*.go`、`controller/user.go`、router。
- token/group：`controller/token.go`、`model/token.go`、`service/group.go`、本地 token-dept API。
- billing：`service/billing_session.go`、`service/funding_source.go`、`service/quota.go`、`service/text_quota.go`。
- relay/relaykit：Claude、OpenAI Responses、handler、`relaykit/dto` 与本地 relay 扩展。
- rate limit/channel select：middleware 与 service。
- compose、Go dependencies、migration。

处理原则：以上游 rc.26 的安全修复和协议结构为底座，把本地业务扩展重新落到新结构中；不要长期保留两套同义实现。

### B2.2 单 UI 骨架切换

以 rc.26 的目录结构和构建链为准：

1. 将上游 `web/` 扁平化应用作为唯一前端基座。
2. 将本地 `web/default/src` 改动按功能迁入新的 `web/src`；当前仓库已经存在少量本地 `web/src` 文件，逐文件与 rc.26 同路径实现合并，禁止直接覆盖。
3. `web/classic` 暂时作为只读功能参照；功能矩阵全部完成后再删除整个目录。
4. 根 `web/package.json` 从 workspace 包切到单应用；统一 `web/bun.lock`、Rsbuild、TypeScript、Vitest、i18n、format/lint 配置。
5. `main.go` 改为仅 embed `web/dist`；`router/web-router.go` 改为单套 assets；删除 `ClassicBuildFS`、`ClassicIndexPage`、双 index 注入。
6. 删除 `common/embed-file-system.go` 中 theme-aware FS；清理 `GetTheme`、`SetTheme`、`ThemeAwarePath` 及 `setting/system_setting/theme.go` 的双 UI 分流。
7. 支付/OAuth/Telegram 等返回路径使用 rc.26 的新路由（例如 `/wallet`、`/usage-logs`、`/profile`），为历史书签或外部回调补必要的兼容 redirect 测试，不继续保留全局 theme switch。
8. 更新 `Dockerfile`、`scripts/registry.sh`、CI/release/electron workflow、`.dockerignore`、构建脚本和文档中的 `web/default`/`web/classic` 路径。
9. 对数据库里已有 `Frontend=classic/default` 配置做向前兼容：旧值不能导致启动失败；API 不再暴露无效的传统 UI 选择。优先忽略/迁移旧 option，不做破坏性删列。

### B2.3 本地功能迁移优先级

以下功能必须逐项落到新 `web/src`，不能因为删除 classic 而静默丢失：

**P0：生产核心**

- 管理员/普通用户 token CRUD；管理员编辑他人 token。
- token 可用分组、多分组、smart route、token-dept 管理与诊断。
- 渠道编辑、状态切换、模型选择与本地自定义字段。
- usage logs：统计卡、筛选、错误码明细、IP 下钻、导出、物化列展示。
- billing/dynamic pricing、group ratio、group rename、tag rename、usable-group rules。
- 登录/auth/session，以及支付/OAuth 返回路径。

**P1：运维与审计**

- login logs。
- ranking。
- trace capture、trace query、OSS 列表/下载、用户级 `record_trace`。
- FRT 分周迁移管理 UI。
- degradation rules。
- token key reveal/batch reveal 等管理员操作。

**P2：体验和配置**

- dashboard 本地统计与模块。
- 可配置 HTML title。
- sidebar/navigation 本地入口。
- i18n 六语种及中英文变体。
- 本地表格、筛选、折叠、列选择等体验增强。

迁移策略：优先以现有 `web/default` 的 React 19/Base UI 实现为来源；classic 只用于发现 default 缺失的业务能力，禁止把 Semi Design 组件机械搬到新 UI。

### B2.4 auth/session 专项

删除 classic 的提交与 stateless dashboard token/session control 同批进入，必须独立评审：

- 验证登录 token 的签发、续期、注销、并发 session 限制和 Redis 缓存。
- 验证管理员权限、角色/分组变更后无需旧 session 残留。
- 验证 `ops-site` 自有“粘贴主站管理员令牌”登录、cookie fallback、schema-assert/bootstrap；不得被 dashboard session 改造破坏。
- 验证 `token-portal` 与主站 API 的认证方式。
- 不把本地 session 兼容逻辑混进 UI 迁移提交；单独提交、单独测试，便于审阅和回退。

### B2.5 数据与协议专项

- 对比 rc.21→rc.26 的 model/AutoMigrate 变化与本地 token-dept、login log、FRT 物化列迁移。
- 在 SQLite/MySQL/PostgreSQL 三套空库和从 rc.21 快照升级的非空库上测试。
- 所有迁移必须幂等；多实例同时启动不应重复破坏 schema。
- relaykit/Responses/Claude 改造需跑 golden/转换测试；检查 explicit zero、工具调用、缓存 token、thinking、stream usage。
- billing 用固定输入输出测试覆盖预消费、结算、退款和异常中断，不使用随机/睡眠型测试。

## B3. 建议提交切分

不要制造一个“135 个冲突全部解决”的巨型提交。建议顺序：

1. `merge: sync upstream v1.0.0-rc.26`（保留 merge 关系，允许尚有后续语义修复）
2. `fix(auth): reconcile stateless sessions with local integrations`
3. `fix(billing): reconcile rc26 settlement with local billing rules`
4. `fix(relay): port local relay behavior onto rc26 relaykit`
5. `refactor(web): adopt flattened single-frontend build`
6. `feat(web): port token and channel customizations`
7. `feat(web): port logs ranking and trace features`
8. `feat(web): port pricing migration and degradation settings`
9. `chore(web): remove classic frontend after parity validation`
10. `chore(version): set upstream baseline to v1.0.0-rc.26`
11. `docs: document rc26 migration and classic UI removal`

如果 merge 未完成前无法提交，至少在工作记录中按上述分组维护冲突决议，merge commit 后立即拆分语义修复提交。

## B4. 验收门槛

### 自动化

- `go test ./...`、受影响包定向测试、Go 格式与静态检查。
- `cd web && bun install --frozen-lockfile` 后：`bun run typecheck`、`bun run test`、`bun run lint`、`bun run format:check`、`bun run build`。
- i18n sync/check 后工作区无意外 diff。
- Docker 镜像只生成并 embed `web/dist`；最终镜像和二进制不含 `web/classic/dist`。
- 全仓检索不得再有有效构建/运行引用：`web/classic`、`web/default/dist`、`ClassicBuildFS`、`NewThemeAwareFS`、`Frontend=classic`。历史文档可保留明确标注的迁移说明。
- SQLite/MySQL/PostgreSQL：空库初始化 + rc.21 数据快照升级。

### 真浏览器/API

- 用新 UI 跑完目标 A 的全部核心场景。
- 逐行签署功能对齐矩阵，尤其是 classic-only 功能。
- 刷新所有深链，验证 `/wallet`、`/usage-logs`、`/profile`、系统设置、trace、ranking、login logs。
- 验证桌面与移动端导航、权限隐藏、错误处理和 i18n。
- 对比 rc.21 classic 环境与 rc.26 新 UI 环境的关键 API 请求/响应及账单结果。

### 集成服务

- `ops-site`、`token-portal`、`trace-uploader` 继续构建和启动。
- Compose 双实例、PG、Redis、健康检查和本地网络不回退。
- 分支镜像只能使用专属 tag，不能推送/覆盖 `latest`。

## B5. 目标 B 完成定义

- 分支完整包含 rc.26 commit，`VERSION=v1.0.0-rc.26`。
- `web/classic` 已删除，唯一 UI 是扁平化 `web/`，构建/运行链无旧路径。
- P0/P1/P2 功能矩阵全部有明确状态；P0/P1 不允许缺失，P2 如延期必须由负责人显式批准并建后续任务。
- 本地 `ops-site`、`token-portal`、trace、token-dept、billing、日志与迁移能力保留。
- 三数据库、后端全量测试、前端检查、Docker 构建、真实浏览器验收通过。
- 该分支未直接合入 `main`，未部署生产。

## 5. 评审与人员切分

建议至少四个工作包，可并行但由一名集成负责人统一合并：

1. **集成负责人**：分支、上游 merge、冲突台账、版本和最终构建。
2. **后端负责人**：auth、billing、relaykit、token/group、DB migration。
3. **前端负责人**：单 UI 骨架及本地功能迁移；维护功能对齐矩阵。
4. **QA/运维负责人**：三数据库、Docker/Compose、ops-site/token-portal、真实浏览器回归。

关键评审闸门：

- Gate A1：rc.21 后端冲突解决完成。
- Gate A2：双 UI 与版本验收完成，才允许 PR 合 main。
- Gate B1：rc.26 后端恢复绿灯。
- Gate B2：单 UI 构建链完成，但 classic 尚未删除。
- Gate B3：功能矩阵全绿后才删除 classic。
- Gate B4：专项 QA 完成后，才讨论是否将新 UI 分支合入 main。

## 6. 回退策略

- 目标 A：保留升级前 `main` SHA；若 PR 合并后出现严重问题，优先 revert 该 merge commit，不使用 `reset --hard` 或 force-push。
- 目标 B：完全隔离在独立分支，回退即停止该分支；不得为了简化回退改写 `main` 历史。
- 数据库验证只对测试库/快照执行。进入任何生产迁移前，另行制定备份、灰度和回滚方案并获得明确批准。
- 删除 classic 前保留最后一个“单 UI 已迁移但 classic 尚未删除”的可构建 commit，便于功能对照和二分。

## 7. 交付物

目标 A：

- rc.21 merge PR。
- 36 个冲突的决议记录。
- 自动化/浏览器/三数据库测试报告。
- `VERSION=v1.0.0-rc.21` 与 `CHANGELOG.md`。

目标 B：

- `upgrade/upstream-rc26-new-ui` 独立分支或 Draft PR。
- 本地功能对齐矩阵。
- auth/billing/relay/UI 迁移评审记录。
- classic 删除清单与旧路径检索结果。
- 自动化/浏览器/三数据库/集成服务测试报告。
- `VERSION=v1.0.0-rc.26` 与迁移说明。
