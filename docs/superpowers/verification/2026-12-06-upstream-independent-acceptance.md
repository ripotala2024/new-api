# 11 月上游同步：独立环境验收门禁（准备稿）

## 强制门禁

PR #47 保持 Draft。仅允许在 integration/upstream-2026-11-main-catchup 开发。禁止合并 main、开启自动合并、发布正式 tag/镜像、连接或部署生产。GitHub Actions 额度仍须由用户明确放开；本文件不代表批准。代码完善后，由用户单独搭建测试环境，全部验证并明确批准后才能考虑合并。

截至本文件创建，完整构建、真实数据库迁移、三站运行及实际候选与最新 main 的合并预览尚未通过，不是可上线结论。

## 固定候选与构建

- 记录 PR 的完整 head SHA、当时 main SHA、真实 merge-base、依赖锁文件、每个镜像 ID/digest、测试环境配置版本及日期。禁止仅用可变分支名或 latest 镜像作为验收证据。
- 若 main 或候选 SHA 变化，重新评估差异并重做受影响验收；禁止用历史内容等价基线冒充真实合并祖先。
- 在独立构建机上的干净、detached checkout 中构建三站，不推送生产仓库，不运行正式发布工作流。以下命令是待执行说明，不是构建结果。

```bash
# Set CANDIDATE to the reviewed full 40-character integration commit SHA.
test "$(git rev-parse HEAD)" = "$CANDIDATE"
test -z "$(git status --porcelain)"
docker build --label org.opencontainers.image.revision="$CANDIDATE" -t "integration-new-api:$CANDIDATE" -f Dockerfile .
docker build --build-arg VERSION="$CANDIDATE" --label org.opencontainers.image.revision="$CANDIDATE" -t "integration-ops:$CANDIDATE" -f ops-site/Dockerfile ops-site
docker build --build-arg VERSION="$CANDIDATE" --label org.opencontainers.image.revision="$CANDIDATE" -t "integration-analytics:$CANDIDATE" -f analytics-site/Dockerfile analytics-site
```

核对根工程 Go/Bun 和各子工程 Dockerfile 的工具链要求。禁止为临时过编译私自降级依赖或删除回归断言。构建后保存实际镜像 ID，必要时用独立测试镜像仓库/导入方式交付。

## 隔离原则

- 独立 K8s namespace、Service、Ingress、Secret、PVC、数据库、Redis 实例、Ops SQLite 和 Analytics DuckDB/快照目录。逐项检查渲染后的 YAML，不得复用默认生产 namespace、生产 Service 地址或 PV。只使用脱敏备份或专门合成数据，生产数据库不用于 fixture。
- 禁止实际钉钉通知、外部支付、真实 RPA 账号、跨站任务、破坏性清理与外部同步任务。使用测试账号和独立 mock 上游，必要时设置网络策略限制外连；部署前核查所有自动任务。
- Analytics 对独立 PostgreSQL 使用最小权限账户，逐项核查日志、身份及临时授权回执所需的表/列权限；不得为方便测试扩大为超级用户或授予整张含密钥配置表的无关读权。PAT、票据、下载凭证和数据库口令不得写入测试报告。
- 启动前备份独立库、Redis 状态、Ops 数据卷、账单文件和分析快照。回滚需恢复对应的数据库/数据卷快照并切回旧测试镜像，不假定旧二进制兼容迁移后的 schema。

## 待执行验收矩阵

| 门禁 | 证据与通过标准 |
| --- | --- |
| G1 完整历史 | 真实 merge-base、当前 main 与候选的只读 merge-tree 预览和冲突清单；冲突逐项有来源及处置记录，实际集成祖先明确 |
| G2 构建 | New API、relaykit、tokenkit、Ops、Analytics 后端与前端构建及测试通过；三站镜像可启动，生成的产物对应同一 SHA |
| G3 数据迁移 | SQLite、隔离 MySQL、PostgreSQL fixture；主库/独立日志库分别覆盖升级、重复启动、索引与字段保留；对旧数据抽样比对并验证备份恢复 |
| G4 鉴权 | 管理员/普通用户、PAT 失效与 scope 缺失、旧凭据退役边界、profile:read 与 usage:read 区分；iframe/trace receipt 跨用途和重复兑换拒绝、TTL 与会话撤销、源站错误不回退扩大权限 |
| G5 计费 | 预扣、结算、回查补偿、重复与乱序、并发、失败回滚；数据库回执严格匹配实际增量，used_quota 不因人工余额调整变化；Redis 开/关、批量落库开/关、缓存失效失败、跨部门/跨令牌并发分别对账；当前事务改动仅保证数据库侧，缓存和部门边界不得视为已解决 |
| G6 运管站 | 渠道启禁用、调额前后值和审计、日志链路查询、iframe 票据和权限、移动端以及测试告警；旧凭据与 PAT 走各自兼容路径 |
| G7 分析站与账单 | 旧账单历史、新账单导出、过期下载凭证、越权下载拒绝；大文件流式保存与不支持文件系统 API 浏览器的 16 MiB 回退边界；同步、排行、日志、错误聚类及嵌入联调；校核 DuckDB 源数据、时区、输入输出缓存用量和费用公式 |
| G8 运维 | 测试 Pod 资源限制与长时间同步、查询和导出并行，监测 OOM/耗时；执行升级失败、重新启动及快照恢复演练 |
| G9 人工签字 | 用户确认独立测试报告；单独记录针对明确候选 SHA 的合并授权。未授权保持 Draft |

CI 中的数据库 fixture、单元测试与历史预览只是证据来源；不能代替真实独立环境联调。每项验收填写 PASS/FAIL/BLOCKED、SHA、测试数据来源、复现步骤、日志位置、缺陷编号和确认人。任何 BLOCKED 或未复核缺陷不得算作通过。

## P7 契约检查入口

旧 `.superpowers/.../resolve_routes.py` 不在候选 Git 树内，缺失时原脚本会跳过路由检查。现使用 `go test -mod=readonly -count=1 ./router -run '^TestUpstreamPrivateRouteContract$'` 检查真实 Gin 注册表，不是鉴权或业务验收。`scripts/verify-upstream-sync-contract.sh` 的本地检查要求 Go 和已有前端 embed 产物；缺失依赖或构建失败即失败。可选 live 模式只面向隔离测试实例，要求 `BASE_URL`、有相应读取 scope 的管理员 `TOKEN`、`TOKEN_USER_ID`；检查 HTTP 200 和 JSON success，令牌列表须为 collection。禁止将生产凭据写入报告。没有执行 live 检查时不声称端到端通过。CI 三站镜像矩阵固定 PR head SHA，记录 revision 和 image ID，不发布。

## P8 钱包字段升级前置条件（必须在候选启动前完成）

官版新增 `ensureUserQuotaColumns` 要求 PostgreSQL/MySQL 的 `users.quota`、`users.used_quota`、`users.aff_quota`、`users.aff_history` 为 64 位整数；旧版及原同步基线的 User GORM 标签仍为 `type:int`，新装与重复启动存在不一致。候选已将四列声明为 `bigint`，AutoMigrate 后也执行同一检查；**保留升级前检查，不自动改旧库，不设置 `SKIP_64BIT_QUOTA_SCHEMA_CHECK` 绕过门禁。**

隔离测试环境中，先停止所有旧版本写入并备份数据库和相关卷；检查四列实际类型、nullable、default、索引/约束及行数/额度抽样。PostgreSQL 可用 `information_schema.columns` 按当前 schema 和 `table_name='users'` 查询；MySQL 同样按 `table_schema=DATABASE()` 查询。若为 32 位列，需先由 DBA 审核针对现有 schema 的 BIGINT 扩宽 DDL（保留原有 NULL/default/约束），在独立副本执行并比对四列数值与行数，确认后再启动候选。PostgreSQL ALTER TYPE 可能重写表并持有强锁；MySQL MODIFY COLUMN 可能重建表且需完整列定义。此处不提供未审阅生产 schema 的自动 DDL，不在真实生产库执行。回滚旧应用前验证其 AutoMigrate 不会将宽列改窄；不满足时仅恢复匹配的备份快照，不以旧版本直接连接已升级数据库。

新增的 `TestMigrationSchemaStability/*/wallet_64bit_columns` 通过独立命名 fixture 表测试建表、超过 32 位的四列数值保留和重复 AutoMigrate；需在现有 SQLite、PostgreSQL、MySQL fixture 工作流实跑。不是生产升级已通过。

## P9 PostgreSQL 日志统计保护（强制验收）

修复集成时损坏的迁移器正则与重复代码：以原 sync 完整官版迁移器重建，保留 MySQL decimal 默认值、PG CHAR 长度及唯一约束处理，仅叠加已有 PG float 别名和默认值归一化。保留 AutoMigrate 和真实结构差异迁移，不自动执行 ANALYZE。真实 PG fixture 先验证 request_id varchar(32) 扩宽至 64，生成 8192 行独立数据，再执行一次定向 ANALYZE；连续三次无变更 AutoMigrate 必须无 DDL，四列 pg_stats 必须持续存在，精确 request_id 查询必须保持现有索引及 Index Cond。三次之间严禁重新 ANALYZE 或强制禁用顺序扫描来掩盖问题。fixture 是事务内迁移测试，不等于三个真实 Pod 重启。独立环境仍需实际三次重启、逐次检查 DDL/pg_stats/执行计划，以及对真实发生类型变更的字段在必要时定向 ANALYZE（维护窗口）。
