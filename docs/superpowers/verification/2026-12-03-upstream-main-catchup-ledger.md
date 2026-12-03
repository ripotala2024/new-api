# 2026-12-03 main catch-up：基线、增量及验收台账

状态：Phase 1 文件树复核完成；Phase 2–3 独立服务源码已精确迁移，配套排行工具及既有 CI 已迁移。完整 Git merge-tree 预演和 Phase 2–6 功能验收仍未完成。该台账不代表可合并或可生产部署。

## 基线与历史

- main: 536e4a615bbadcc23035f46c43b306b4a81fd45a
- sync/upstream-2026-11: 46eee8827f8cf3e0b7d2720ede777b7fca4ea5c2
- GitHub compare 返回真实共同祖先 ca86f03f32d84a11a13f803eb708fd7d41d9f48b，main ahead=2930、behind=2710。
- 同步分支 2026-11-13 合并 e0348acbc575f508ca6b3dbe41fffabf20b62ebc 的第二父提交为 8d1aaf4831455605e3491c08ffbc829767b1d048。
- main 内容等价基线 640e3313ee9393ef37eea7d484a0c2408f56bee6；GitHub compare 证实各自为对应 HEAD 的祖先。两基线父提交 SHA 不同，日期及提交说明相同。完整递归树比较（含 mode、SHA，无截断）只发现 .env.local 差异；未读取该文件内容。历史重写的具体操作未证实。
- 最新同步分支已删除根 .env.local 并调整开发凭据生成、权限与 loopback 绑定，不得复活。
- GitHub 完整文件树复核：934 条 main 增量路径，855 无同路径重叠，79 同路径重叠；34 双方修改、2 main 删除而同步分支修改、43 同步分支原路径删除而 main 修改。注意：这不是 Git 文本冲突数，也不覆盖重命名和跨文件语义冲突。
- analytics-site 331 条增量，sync/旧基线均无该目录；main subtree c9ccfd4e49aac88b701bd71fada88f8155ec0af7。
- ops-site 355 条增量，sync 与两等价基线 subtree 完全相同（47c1ae9fea6dd115e6986482d70ce10ee5cd0ce0）；main subtree dccb6fa43b6db63a4c5b066a52593365270af1ed。
- 本轮固定为已合入 main 的功能，不纳入开放 PR #16/#33/#35/#42/#43/#44/#46；尤其 #46 Advisor 不修改、不合并。
- 当前执行环境不能解析 github.com，未能 clone 私仓或执行实际 git merge-tree / 构建测试；以下为可继续执行的命令和台账。独立目录通过 GitHub Git Data 对象迁移后需复核 tree SHA，不等于功能验收。Ops-site go.mod replace 指向根模块；三服务契约与构建为硬门禁。

## 复用已有约束与台账

- [原设计](../specs/2026-11-04-upstream-sync-classic-removal-design.md)
- [原实施计划](../plans/2026-11-04-upstream-sync-classic-removal.md)
- [API 契约](2026-11-04-upstream-sync-api-contract.md)（扩充分析站 PG schema、兼容日志、签名、账单、追踪）
- [历史冲突台账](2026-11-04-upstream-sync-conflict-ledger.md)（原 197 文件/201 条记录不可当作本轮数据）
- [Classic 迁移台账](2026-11-05-task7-migration-ledger.md)

## 完整 Git 环境的只读预演

在独立完整 clone 中 fetch origin；禁止 shallow。固定 SHA、禁止直接改 main/sync。

```bash
git fetch origin
git rev-parse --is-shallow-repository
git merge-base 46eee8827f8cf3e0b7d2720ede777b7fca4ea5c2 536e4a615bbadcc23035f46c43b306b4a81fd45a
git diff --name-status 8d1aaf4831455605e3491c08ffbc829767b1d048 640e3313ee9393ef37eea7d484a0c2408f56bee6
# 在 Git 支持 --merge-base 的版本分别执行；exit 1 表示有冲突，保留输出及退出码
git merge-tree --write-tree 46eee8827f8cf3e0b7d2720ede777b7fca4ea5c2 536e4a615bbadcc23035f46c43b306b4a81fd45a
git merge-tree --write-tree --merge-base=640e3313ee9393ef37eea7d484a0c2408f56bee6 46eee8827f8cf3e0b7d2720ede777b7fca4ea5c2 536e4a615bbadcc23035f46c43b306b4a81fd45a
git diff --name-status -M 640e3313ee9393ef37eea7d484a0c2408f56bee6 536e4a615bbadcc23035f46c43b306b4a81fd45a
```

不要把等价内容基线当成真正 Git 祖先。对每个实际冲突记录路径、类别、保留理由、测试、证据；尤其跟随脚本和 web 目录重定位，禁止重新引入 Classic、旧 dto 或硬编码开发凭据。生成物按同步分支规范重建。

## 分阶段与历史记录方案

1. 创建独立 integration 分支；台账、源码移植、契约、核心、UI、验收分别提交。
2. 迁移两个完整 subtree，验证目录 SHA 与 main 完全一致（后续兼容修复应记录差异）。检查生产脚本、安全设置及跨服务依赖后才能认为完成；只移植代码不是测试通过。
3. 核心以同步分支 RelayKit/TokenKit、计费表达式、任务插件架构为准。按语义迁移日志、断流回查/冲正/幂等、拒绝日志、鉴权、账单、统计；核对新增文件引用的已改签名及三库迁移。先阅读 pkg/billingexpr/expr.md。
4. UI 统一 web/src；对 56 条旧目录增量做功能台账，不照搬 Classic，也不覆盖上游鉴权。主站已经移走的运营入口以 main 业务决策为准。
5. 其余脚本、CI、docs、工具逐项审查；尤其 scripts/service.sh、scripts/registry.sh 删除与 scripts/manage/ 新路径必须保留同步分支安全变更；不要复活 .env.local。
6. 完整真实 merge-tree 预演、逐项冲突/增量核对、构建和回归完成后，在 integration 分支以普通 git merge --no-ff --no-commit 固定的 main SHA，依据经过审查的最终集成树逐项解决 Git 真实冲突（包括重复历史）；核实 index 无未合并条目、merge parents 和最终 tree，运行完整验收后 commit。不要在台账未完成时使用 -s ours 或提前制造双父提交。最终 PR 使用 merge commit（不 squash、不 rebase），确保 main 固定 SHA 成为 sync 后续真实祖先。待用户确认后才操作目标分支或生产 main。

## 后续验收（未执行）

- root Go build/test；relaykit、tokenkit 独立 GOWORK=off go build/test；三库升级迁移、回滚。
- billing 对账（动态/阶梯表达式、预扣、结算、失败、跨站回查、冲正重复提交、缓存）；检查真实用量与账变、日志一致。
- web/ Bun 构建、类型、i18n 同步、路由生成、真实浏览器测试、无 Classic。
- analytics-site 独立 Docker build、现有 qa/ PostgreSQL/Redis 隔离 fixture，历史导入/断点/快照/GC/COS/资源预算与 PG 字段契约。
- ops-site build/test 与嵌入会话回归，权限、来源、追踪、余额、监控、通知；API 契约脚本。
- K3s dry-run、升级及回退，在隔离环境不接生产凭据；不部署生产。
- Advisor #46 基线稳定后独立迁移到 RelayKit 与新版 UI。

## 2026-12-03 分阶段实施记录

| 阶段 | 提交 | 实际状态 |
|---|---|---|
| 1 | eac40b86bfe20847ac11dde3ffa21ea67febe4ef | 文件树复核及初版台账，真实 Git 预演未获得结果 |
| 2 | be2f13967ab4d07219123d4cc713d1e5fb779a68 | analytics-site 完整目录树迁入，核验 SHA 与固定 main 完全一致；接口/构建/运行验收待执行 |
| 3 | 1b83a6179af3ad11e72f6bb3159a5a30270a0a0f | ops-site 完整目录树迁入，核验 SHA 与固定 main 完全一致；接口/构建/运行验收待执行 |
| 2/6 | cfe3675a6ee416893ada35a4413bada088dd6c42 | tools/ranking-lab 完整迁入（32 条增量） |
| 6 | 2765bf87b509867bfda2e1c927bef92b2a6a4090 | 6 个原有独立服务 CI 工作流精确迁入；仅 CI/隔离 fixture 验证，不是生产部署 |
| 1/6 | d8a25ec3d4c12617d55ad16792a6e737acb6ad3d | 新增仅针对本集成 PR 的完整 Git 历史只读预演工作流，执行两种 merge-tree 并上传 path-only 证据；执行结果待查 |

以上通过非强制更新写入 integration 分支。保留同步分支原核心代码与 RelayKit/TokenKit、新版 UI、dev 安全配置；没有写入 main、同步目标分支或 PR #46。

724/934 条增量完成源码级精确迁移（686 条独立服务增量、32 条排行工具、6 条原有 CI）。其余 210 条（含全部 79 条重叠路径）待核对、迁移或有理由明确排除。此数字不是冲突解决率。根 .env.local 仍不在集成树；分析站 K3s Secret 模板的凭据项为空，运管站示例中的非空密码/密钥字段未引入新的非空值；完整 secrets 安全扫描未执行。

新增预演工作流是本次实施额外增加的取证工具，尚未获得真实仓库运行结果。该工作流不修改远端分支，只读取 Git 对象；归档内容为冲突路径和分类。测试结果必须来自该集成候选 SHA 对应的真实运行；不能用 main、其他 PR 的成功替代。PR 必须保持 Draft，直到 210 条剩余项、真实冲突、三服务契约、核心计费及三库/UI/部署验收全部收口，并建立 main 真实父提交关系。

## 248 条独立目录以外的增量路径（含 38 条已迁移）

M=修改、A=新增、D=删除。以下包括 79 条同路径重叠和 169 条其余路径，不能因为无同路径重叠就假定可直接复制。同步目录之外未迁移的路径以此表为核查起点。

| 路径 | main 状态 | 类型/处置 | 状态 |
|---|---|---|---|
| `.claude/skills/ops-site-dingtalk-publish/README.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `.claude/skills/ops-site-dingtalk-publish/SKILL.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `.claude/skills/ops-site-dingtalk-publish/scripts/publish.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `.cnb.yml` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `.env.example` | M | 双方修改 | 待核对 |
| `.github/workflows/analytics-embed-cache.yml` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `.github/workflows/analytics-k3s-package.yml` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `.github/workflows/analytics-low-memory-stress.yml` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `.github/workflows/analytics-mirror.yml` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `.github/workflows/analytics-p1.yml` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `.github/workflows/ops-analytics-embed.yml` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `.gitignore` | M | 双方修改 | 待核对 |
| `CHANGELOG.md` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `common/hash.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `common/redis.go` | M | 双方修改 | 待核对 |
| `common/redis_hash_cache_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `constant/context_key.go` | M | 双方修改 | 待核对 |
| `controller/bill_export.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/bill_export_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/channel_authz.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/channel_authz_test.go` | M | 双方修改 | 待核对 |
| `controller/log.go` | M | 双方修改 | 待核对 |
| `controller/log_export_test.go` | M | 双方修改 | 待核对 |
| `controller/log_usage_lookup.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/log_usage_reconciliation.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/log_usage_reconciliation_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/relay.go` | M | 双方修改 | 待核对 |
| `controller/relay_error_log_test.go` | M | 双方修改 | 待核对 |
| `controller/token.go` | M | 双方修改 | 待核对 |
| `controller/token_admin_groups_test.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `controller/token_test.go` | M | 双方修改 | 待核对 |
| `docs/api-rejection-logs.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/api/usage-backfill-reconciliation.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/bugs/analytics-environment-version-display/bug-record.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/bugs/analytics-environment-version-display/diagnosis-evidence.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/bugs/ops-site-login-redirect-tests/bug-record.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/bugs/ops-site-login-redirect-tests/diagnosis-evidence.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/bugs/ops-site-proxy-head-conflict/bug-record.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/bugs/ops-site-proxy-head-conflict/diagnosis-evidence.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/features/analytics-backup-task/docs-impact.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/features/analytics-backup-task/feature-spec.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/features/analytics-backup-task/tasks.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/maintenance/2026-11-27-PG维护测试报告与检修手册.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/redis-partial-cache-fix.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/superpowers/plans/2026-11-25-bill-export.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `docs/superpowers/specs/2026-10-19-cctest-probe-portal-design.md.local-draft.bak` | A | 非重叠路径（仍需语义核对）；检查是否废弃，不盲目纳入 | 待核对 |
| `docs/扣费异常预警与调账联调说明.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `go.mod` | M | 双方修改 | 待核对 |
| `go.sum` | M | 双方修改；重新生成 | 待核对 |
| `manage.sh` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `middleware/auth.go` | M | 双方修改 | 待核对 |
| `middleware/auth_rejection_log_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `middleware/distributor.go` | M | 双方修改 | 待核对 |
| `middleware/trace_interceptor.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `middleware/trace_interceptor_test.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `middleware/utils.go` | M | 双方修改 | 待核对 |
| `model/auth_cache_integrity_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/bill_export.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/channel.go` | M | 双方修改 | 待核对 |
| `model/channel_estimate_token_billing_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/log.go` | M | 双方修改 | 待核对 |
| `model/log_batch.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `model/log_usage_lookup.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `model/log_usage_lookup_recovery.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/log_usage_lookup_test.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `model/log_usage_reconciliation.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/log_usage_reconciliation_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/main.go` | M | 双方修改 | 待核对 |
| `model/postgres_migrator_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/request_rejection_log.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `model/system_task.go` | M | 双方修改 | 待核对 |
| `model/token.go` | M | 双方修改 | 待核对 |
| `model/token_dept_cache.go` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `relay/channel/gemini/relay-gemini.go` | M | 双方修改 | 待核对 |
| `relay/channel/openai/estimate_token_billing_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `relay/channel/openai/relay-openai.go` | M | 双方修改 | 待核对 |
| `relay/channel/openai/relay_responses.go` | M | 双方修改 | 待核对 |
| `relay/common/relay_info.go` | M | 双方修改 | 待核对 |
| `repro/billing_drift/claude_usage_backfill_repro.py` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `router/api-router.go` | M | 双方修改 | 待核对 |
| `router/log_export_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `router/log_usage_reconciliation_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/README.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/backup/cos-backup.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/backup/newapi-pg-backup.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/backup/pg-archive-benchmark.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/backup/pg-oss-transfer.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/build.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/check_claude_latency.py` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/check_responses_cached_tokens.py` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/cluster.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/common.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/cos-backup.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/database/migrate_materialized_columns.sql` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/database/pg-channel-export.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/database/pg-channel-import.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/debug/.env.example` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/debug/repro-deepseek-reasoning-content.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/diagnostics/check_claude_latency.py` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/diagnostics/check_responses_cached_tokens.py` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/diagnostics/fetch-self-ranking.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/diagnostics/reproduce_quota_overdraft.py` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/diagnostics/test-self-ranking.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/gum-shim.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/deploy-analytics-site.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/new-api-maintenance.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/new-api-pg-verified-maintenance.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/pg-cleanup-drop-zy.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/pg-cleanup-keep-zy.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/pg-migrate-exclude-zy.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/pg-purge-monitor.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/pg-purge-user39.NOTES.md` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/maintenance/pg-purge-user39.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/build.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/cluster.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/common.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/gum-shim.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/migrate.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/ops.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/registry.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/manage/service.sh` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/migrate.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/migrate_materialized_columns.sql` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/newapi-pg-backup.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/ops.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-archive-benchmark.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-channel-export.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-channel-import.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-cleanup-drop-zy.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-cleanup-keep-zy.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-migrate-exclude-zy.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-oss-transfer.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-purge-monitor.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-purge-user39.NOTES.md` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/pg-purge-user39.sh` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/registry.sh` | D | main删除/sync修改 | 待核对 |
| `scripts/reproduce_quota_overdraft.py` | D | 非重叠路径（仍需语义核对） | 待核对 |
| `scripts/service.sh` | D | main删除/sync修改 | 待核对 |
| `service/bill_export.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_diagnostics.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_diagnostics_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_files.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_retention_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_snapshot.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_snapshot_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_summary.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/bill_export_summary_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/billing.go` | M | 双方修改 | 待核对 |
| `service/estimate_token_billing_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/log_export_format.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/log_info_generate.go` | M | 双方修改 | 待核对 |
| `service/quota.go` | M | 双方修改 | 待核对 |
| `service/system_task.go` | M | 双方修改 | 待核对 |
| `service/text_quota.go` | M | 双方修改 | 待核对 |
| `service/upstream_usage_backfill.go` | M | 双方修改 | 待核对 |
| `service/upstream_usage_backfill_test.go` | M | 双方修改 | 待核对 |
| `service/usage_helpr.go` | M | 双方修改 | 待核对 |
| `service/usage_reconciliation.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `service/usage_reconciliation_test.go` | A | 非重叠路径（仍需语义核对） | 待核对 |
| `token-portal/web/src/features/token-query/components/LogFilters.tsx` | M | 非重叠路径（仍需语义核对） | 待核对 |
| `tools/ranking-lab/README.md` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/design-analytics-site.md` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/design-phase2.md` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase1-implementation-status.md` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase1-log-compatibility.md` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase1_low_resource.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase1_mixed_rollup.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase1_scale_gate.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase3_gg.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase3_h3.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase3_incremental.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/phase3_real.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/ranking_lab.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/requirements-pg.txt` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/requirements.txt` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/run-phase3.sh` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/run.sh` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/scripts/analytics-source-schema.sql` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/scripts/mirror_export.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/scripts/pg_ranking_benchmark.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/scripts/test_pg_ranking_benchmark.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_cli_wrappers.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase1_checkpoint.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase1_low_resource.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase1_mixed_rollup.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase1_scale_gate.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase3_gg.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase3_h3.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase3_incremental.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_phase3_real.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/test_ranking_lab.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `tools/ranking-lab/validate.py` | A | 非重叠路径（仍需语义核对） | 已精确迁移，待验收 |
| `web/classic/src/App.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/layout/SiderBar.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/channels/ChannelsColumnDefs.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/tokens/modals/EditTokenModal.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/usage-logs/UsageLogsActions.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/usage-logs/UsageLogsColumnDefs.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/usage-logs/UsageLogsFilters.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/usage-logs/components/UsageLogsDateRangePicker.jsx` | A | 非重叠路径（仍需语义核对） → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/components/table/usage-logs/index.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/constants/console.constants.js` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/helpers/log.js` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/helpers/render.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/hooks/channels/useChannelsData.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/hooks/common/useSidebar.js` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/hooks/usage-logs/useUsageLogsData.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/en.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/fr.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/ja.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/ru.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/vi.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/zh-CN.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/i18n/locales/zh-TW.json` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/pages/BillCenter/billExport.check.mjs` | A | 非重叠路径（仍需语义核对） → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/pages/BillCenter/billExport.js` | A | 非重叠路径（仍需语义核对） → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/pages/BillCenter/index.jsx` | A | 非重叠路径（仍需语义核对） → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/pages/Setting/Operation/SettingsSidebarModulesAdmin.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/classic/src/pages/Setting/Personal/SettingsSidebarModulesUser.jsx` | M | 原路径移除/重定位 → 新版功能核对，禁止恢复Classic | 待核对 |
| `web/default/src/features/bill-exports/api.ts` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/api.ts | 待核对 |
| `web/default/src/features/bill-exports/components/bill-coverage-dialog.tsx` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/components/bill-coverage-dialog.tsx | 待核对 |
| `web/default/src/features/bill-exports/components/bill-export-form.tsx` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/components/bill-export-form.tsx | 待核对 |
| `web/default/src/features/bill-exports/components/bill-export-history.tsx` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/components/bill-export-history.tsx | 待核对 |
| `web/default/src/features/bill-exports/hooks.ts` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/hooks.ts | 待核对 |
| `web/default/src/features/bill-exports/index.tsx` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/index.tsx | 待核对 |
| `web/default/src/features/bill-exports/model.test.ts` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/model.test.ts | 待核对 |
| `web/default/src/features/bill-exports/model.ts` | A | 非重叠路径（仍需语义核对） → web/src/features/bill-exports/model.ts | 待核对 |
| `web/default/src/features/channels/components/data-table-row-actions.tsx` | M | 原路径移除/重定位 → web/src/features/channels/components/data-table-row-actions.tsx | 待核对 |
| `web/default/src/features/channels/lib/channel-actions.ts` | M | 原路径移除/重定位 → web/src/features/channels/lib/channel-actions.ts | 待核对 |
| `web/default/src/features/channels/types.ts` | M | 原路径移除/重定位 → web/src/features/channels/types.ts | 待核对 |
| `web/default/src/features/usage-logs/components/common-logs-filter-bar.tsx` | M | 原路径移除/重定位 → web/src/features/usage-logs/components/common-logs-filter-bar.tsx | 待核对 |
| `web/default/src/features/usage-logs/components/common-logs-header-actions.tsx` | M | 原路径移除/重定位 → web/src/features/usage-logs/components/common-logs-header-actions.tsx | 待核对 |
| `web/default/src/features/usage-logs/components/common-logs-stats.tsx` | M | 原路径移除/重定位 → web/src/features/usage-logs/components/common-logs-stats.tsx | 待核对 |
| `web/default/src/features/usage-logs/components/dialogs/details-dialog.tsx` | M | 原路径移除/重定位 → web/src/features/usage-logs/components/dialogs/details-dialog.tsx | 待核对 |
| `web/default/src/features/usage-logs/constants.ts` | M | 原路径移除/重定位 → web/src/features/usage-logs/constants.ts | 待核对 |
| `web/default/src/features/usage-logs/index.tsx` | M | 原路径移除/重定位 → web/src/features/usage-logs/index.tsx | 待核对 |
| `web/default/src/features/usage-logs/lib/format.ts` | M | 原路径移除/重定位 → web/src/features/usage-logs/lib/format.ts | 待核对 |
| `web/default/src/features/usage-logs/lib/utils.ts` | M | 原路径移除/重定位 → web/src/features/usage-logs/lib/utils.ts | 待核对 |
| `web/default/src/features/usage-logs/types.ts` | M | 原路径移除/重定位 → web/src/features/usage-logs/types.ts | 待核对 |
| `web/default/src/hooks/use-sidebar-data.ts` | M | 原路径移除/重定位 → web/src/hooks/use-sidebar-data.ts | 待核对 |
| `web/default/src/i18n/locales/en.json` | M | 原路径移除/重定位 → web/src/i18n/locales/en.json | 待核对 |
| `web/default/src/i18n/locales/fr.json` | M | 原路径移除/重定位 → web/src/i18n/locales/fr.json | 待核对 |
| `web/default/src/i18n/locales/ja.json` | M | 原路径移除/重定位 → web/src/i18n/locales/ja.json | 待核对 |
| `web/default/src/i18n/locales/ru.json` | M | 原路径移除/重定位 → web/src/i18n/locales/ru.json | 待核对 |
| `web/default/src/i18n/locales/vi.json` | M | 原路径移除/重定位 → web/src/i18n/locales/vi.json | 待核对 |
| `web/default/src/i18n/locales/zh.json` | M | 原路径移除/重定位 → web/src/i18n/locales/zh.json | 待核对 |
| `web/default/src/i18n/static-keys.ts` | M | 原路径移除/重定位 → web/src/i18n/static-keys.ts | 待核对 |
| `web/default/src/routes/_authenticated/bills/index.tsx` | A | 非重叠路径（仍需语义核对） → web/src/routes/_authenticated/bills/index.tsx | 待核对 |
