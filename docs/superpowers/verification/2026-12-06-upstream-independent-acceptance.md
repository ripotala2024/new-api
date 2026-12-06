# 11 月上游同步独立环境交付与验收

## 强制门禁

PR #47 保持 Draft。集成代码提交至 `integration/upstream-2026-11-main-catchup`。独立环境由用户创建并验收。全量 CI 使用隔离 fixture 和非发布构建。仅在用户明确批准指定候选后才允许合并 main。

以 PR #47 中的完整候选 SHA、对应 CI 结果和镜像制品清单作为交付记录。早期候选 `c2bc3a667f3be4edaa089fe60fc85880a22917b6` 的八项历史 CI 不适用于后续候选。隔离集群中的 G3–G9 由实际执行人填写，未执行项记为待验证。

### 12 月官版增量升级

- 官版 `6e40d9a639ff048ac4e0ac6634b724a8c16215cb` 比 11 月 3 日基线 `ba5f7367797566175a6cd97a748d430af3602a01` 多 90 个提交。旧私有同步父节点 `39d2ae67556241c985d81a0abce26ae019e9e330` 的目录树与该官版基线一致。按实际旧祖先预演有 511 个冲突路径，按等价内容基线预演有 38 个。G1 同时核验固定私有主干和本轮官版提交均为候选的真实祖先。
- `pluginkit` 加入独立 Go 模块构建、测试和网关镜像依赖。复测旧即梦平台 `51` 续跑、Sora `1/55` 签名播放、七牛 `659` 单次结算及新增请求插件的停止与退款。三站验收沿用现有路由和凭据检查。
- 启动前备份旧敏感词选项、请求插件配置和数据库。候选在主节点把旧敏感词选项迁入 `request-filter` 插件后清理旧键。独立副本须核对重启幂等、实际拦截行为与快照回滚。Redis 鉴权缓存使用新签名及键布局，升级前排空旧实例写入，再验收用户、旧 SK、PAT 及批量结算场景。真实旧库、多节点和真实上游继续按 G3–G9 验收。

## 固定候选与构建

- 在交付记录中填写 PR head 完整 SHA、集成的 main 完整 SHA、真实 merge-base、合并提交双亲及树 SHA、各 CI 运行链接、测试配置版本及日期。锁文件和 Dockerfile 随同一 SHA 固定。
- 若 main 或候选 SHA 变化，重新评估差异并重做受影响验收；禁止用历史内容等价基线冒充真实合并祖先。
- 在三站镜像 CI 下载 `integration-<服务>-<SHA>-linux-amd64` 制品。每份制品含同名 `.tar.gz`、`SHA256SUMS`、`image.json` 和 `version.txt`。在制品目录执行 `sha256sum -c SHA256SUMS`，确认归档完整、镜像身份、修订标签、架构和程序版本。若使用独立测试仓库，另记录实际推送后的 manifest digest，部署使用 `仓库/镜像@sha256:…`。镜像 ID、仓库摘要和归档校验和须分别保存。

| 服务 | CI 镜像引用 | 程序版本读法 | 端口与启动检查 |
| --- | --- | --- | --- |
| New API | `integration-new-api:$CANDIDATE` | `--version` 或 `/api/status` 的 `data.version` | `3000`，`/api/status` |
| 运管站 | `integration-ops-site:$CANDIDATE` | `version` | `3002`，登录页及 SQLite 初始化 |
| 分析站 | `integration-analytics-site:$CANDIDATE` | `version` 或 Portal 页面版本 | `3004`，`/healthz` 存活、`/readyz` 快照就绪 |

需要 ARM64 时，在对应架构的独立构建机从同一提交重建。用干净的 Git 快照作为 Docker 上下文，避免带入开发凭据、缓存和用户文件。为重建镜像重新记录本地镜像 ID、归档校验和与架构，执行启动和验收。以下示例需要 BuildKit，按目标节点设置 `TARGET_PLATFORM` 为 `linux/amd64` 或 `linux/arm64`。

```bash
set -euo pipefail
[[ "$CANDIDATE" =~ ^[0-9a-f]{40}$ ]]
test "$(git rev-parse --verify "$CANDIDATE^{commit}")" = "$CANDIDATE"
build_dir="$(mktemp -d)"
git archive "$CANDIDATE" | tar -x -C "$build_dir"

docker build --platform "$TARGET_PLATFORM" --build-arg VERSION="$CANDIDATE" \
  --label "org.opencontainers.image.revision=$CANDIDATE" \
  -t "integration-new-api:$CANDIDATE" "$build_dir"
docker build --platform "$TARGET_PLATFORM" --build-arg VERSION="$CANDIDATE" \
  --label "org.opencontainers.image.revision=$CANDIDATE" \
  -t "integration-ops-site:$CANDIDATE" "$build_dir/ops-site"
docker build --platform "$TARGET_PLATFORM" --build-arg VERSION="$CANDIDATE" \
  --label "org.opencontainers.image.revision=$CANDIDATE" \
  -t "integration-analytics-site:$CANDIDATE" "$build_dir/analytics-site"

test "$(docker run --rm "integration-new-api:$CANDIDATE" --version)" = "$CANDIDATE"
test "$(docker run --rm "integration-ops-site:$CANDIDATE" version)" = "ops-site $CANDIDATE"
test "$(docker run --rm "integration-analytics-site:$CANDIDATE" version)" = "analytics-site $CANDIDATE"
for service in new-api ops-site analytics-site; do
  docker image inspect "integration-$service:$CANDIDATE" \
    --format '{{.Id}} {{.Os}}/{{.Architecture}} {{index .Config.Labels "org.opencontainers.image.revision"}}'
done
```

在目标测试节点用 `sudo k3s ctr -n k8s.io images import <单个镜像归档>` 导入已校验制品。检查 `sudo k3s ctr -n k8s.io images ls` 中的真实引用，部署清单填写同一引用并设置 `imagePullPolicy: Never`。混合集群将工作负载固定到已导入且架构匹配的节点。从独立测试仓库拉取时使用固定摘要和同 namespace 的拉取凭据。保存 Pod 的 `image` 与运行时 `imageID`，按所用导入/拉取路径与制品记录比对。[K3s 镜像导入文档](https://docs.k3s.io/add-ons/import-images)

## 隔离原则

- 独立 K8s namespace、Service、Ingress、Secret、PVC、数据库、Redis 实例、Ops SQLite 和 Analytics DuckDB/快照目录。逐项检查渲染后的 YAML，不得复用默认生产 namespace、生产 Service 地址或 PV。只使用脱敏备份或专门合成数据，生产数据库不用于 fixture。
- 禁止实际钉钉通知、外部支付、真实 RPA 账号、跨站任务、破坏性清理与外部同步任务。使用测试账号和独立 mock 上游，必要时设置网络策略限制外连；部署前核查所有自动任务。
- Analytics 对独立 PostgreSQL 使用最小权限账户，逐项核查日志、身份及临时授权回执所需的表/列权限；不得为方便测试扩大为超级用户或授予整张含密钥配置表的无关读权。PAT、票据、下载凭证和数据库口令不得写入测试报告。
- 启动前备份独立库、Redis 状态、Ops 数据卷、账单文件和分析快照。回滚需恢复对应的数据库/数据卷快照并切回旧测试镜像，不假定旧二进制兼容迁移后的 schema。

## 独立 K3s 部署顺序

1. 使用专用 kubeconfig/context 和新 namespace。记录 context、namespace UID、节点架构、数据库版本和镜像引用。创建隔离 PostgreSQL、Redis、PVC 或专用宿主目录，先验证网络只连接测试服务。准备合成记录或脱敏还原副本，保留原始旧版本快照。若主库与日志库分离，先核对分析站的固定 PG 来源能否读取所需日志、身份和授权回执。
2. 将下列模板复制到测试配置目录，逐项替换 namespace、镜像、Service、Secret、数据卷、节点和 Ingress。根 `deploy/k3s/kustomization.yaml` 包含其他环境的资源，独立环境只使用本表所列模板及实际需要的服务。

   | 服务 | 模板与覆盖值 |
   | --- | --- |
   | New API | `deploy/k3s/{deployment,service,configmap}.yaml`。替换镜像、数据及日志宿主目录、`registry-secret`。独立创建 `new-api-secret`，键名匹配 `sql-dsn`、`session-secret`。其他敏感测试值用 Deployment 的 `secretKeyRef` 逐项引用。单副本完成首次迁移，再按用例增加测试副本。 |
   | 运管站 | `ops-site/deploy/k8s/{deployment,service,configmap,secret.example}.yaml`。替换镜像、SQLite 卷和拉取凭据。初始配置禁用 RPA 任务，移除共享 Chromium profile 的挂载和卷。默认 NodePort `30002` 改为 `ClusterIP` 并删除 `nodePort`，另建测试 HTTPS Ingress。 |
   | 分析站 | 使用同 SHA 的 `analytics-site/deploy/k3s-install.zip`。专用集群从测试仓库按摘要拉取时，可用安装器选择测试 context、新 namespace、私有配置目录、专用节点与 PG/Redis，经「生成部署 YAML」和「检查安装目标」后提交。若要避免固定 NodePort `32004`、固定宿主路径 `/data/analytics-site` 或标签总是拉取策略，使用同目录 `{statefulset,service,configmap,secret.example,config-access,ingress.example}.yaml` 手工渲染。替换专用卷和 nodeSelector，宿主目录权限为 `65532:65532` / `0700`。仅保留单副本写入。管理 Service 改为 `ClusterIP` 并删除 `nodePort`，保留 headless Service 和本 namespace 的专用 RBAC。 |

3. 先备份并完成下文的数据库前置检查。逐批在测试目标做服务端 dry-run，再提交经审核的资源，启动顺序为 PG/Redis、New API、分析站、运管站。将各站的 Ingress 限于测试入口，校对 Host、TLS 与代理覆盖的 `X-Forwarded-Proto`。空分析仓库先通过 Pod 端口转发验证登录及 PG/Redis 连接，确认来源后恢复测试同步，首份快照生成且 `/readyz` 成功后再开放测试流量。

```bash
kubectl --context "$K3S_CONTEXT" -n "$TEST_NAMESPACE" apply --dry-run=server -f "$REVIEWED_MANIFEST_DIR"
kubectl --context "$K3S_CONTEXT" -n "$TEST_NAMESPACE" rollout status deploy/new-api --timeout=5m
kubectl --context "$K3S_CONTEXT" -n "$TEST_NAMESPACE" rollout status statefulset/analytics-site --timeout=10m
kubectl --context "$K3S_CONTEXT" -n "$TEST_NAMESPACE" rollout status deploy/ops-site --timeout=5m
kubectl --context "$K3S_CONTEXT" -n "$TEST_NAMESPACE" get pods \
  -o 'custom-columns=NAME:.metadata.name,NODE:.spec.nodeName,IMAGE:.spec.containers[*].image,IMAGE_ID:.status.containerStatuses[*].imageID'
```

4. 在运管站登记独立的 New API 管理地址和对应的分析站 HTTPS 地址。两站使用不同可信 HTTPS Origin。登记测试账号，验证新旧凭据、角色和来源绑定后再开放专项用例。仅在指定阶段启用相应开关，外部上游和通知均指向测试替身。

## 配置差异

| 位置 | 测试配置与升级检查 |
| --- | --- |
| New API 数据与会话 | `SQL_DSN`、可选 `LOG_SQL_DSN` 和 `REDIS_CONN_STRING` 使用专用服务。`SESSION_SECRET` 同环境副本一致且稳定，需解密旧测试配置时保留对应 `CRYPTO_SECRET`。HTTPS 使用 `SESSION_COOKIE_SECURE=true`、精确的 `SESSION_COOKIE_TRUSTED_URL` 及显式 `TRUSTED_PROXIES`。先验证旧密码校验，再测试 `ACCOUNT_PASSWORD_HASH_ALGORITHM=argon2id`。 |
| New API 计费与导出 | 分别记录 `BATCH_UPDATE_ENABLED`、`BATCH_UPDATE_INTERVAL` 和 Redis 的测试值。配置持久测试目录 `BILL_EXPORT_DIR`、稳定的 `BILL_EXPORT_SOURCE_KEY`、专用 `BILL_EXPORT_RETENTION_DAYS` 和 `BILL_EXPORT_MAX_BYTES`。错误样本验收时启用 `ERROR_LOG_ENABLED`。`TRACE_ENABLED` 和 `UPDATE_TASK` 保持关闭直至相应专项；核查还原的数据库 Option 是否覆盖启动设置。 |
| 运管站 | 创建测试 `OPS_ADMIN_USER`、`OPS_ADMIN_PASSWORD`、`OPS_SESSION_KEY`、`OPS_SECRET_KEY`，后两项至少 32 字节并单独备份。站点 PAT 或 SK 及 UID 由数据源注册管理。`OPS_DINGTALK_WEBHOOK` 及账单、错误告警专用 Webhook 在通知专项前留空。小程序账号审批和应用凭据使用后台管理。`OPS_DINGTALK_CLIENT_ID` 等历史变量仅用于首次导入。 |
| 分析站数据和权限 | `ANALYTICS_MODE=mirror`、`ANALYTICS_MIRROR_ACK=isolated-readonly`、唯一 `ANALYTICS_LOCAL_SITE`。`ANALYTICS_MIRROR_PG_DSN`、`ANALYTICS_REDIS_URL`、`ANALYTICS_REDIS_NAMESPACE`、`ANALYTICS_ADMIN_PASSWORD` 与 `ANALYTICS_CONFIG_MASTER_KEY` 均由测试 Secret 提供。初始设置 `ANALYTICS_START_PAUSED=1`、`ANALYTICS_INSECURE_HTTP=0`、`ANALYTICS_PG_MAINTENANCE_ENABLED=0`、`ANALYTICS_BACKUP_TARGET=none`。历史导入、清理和备份用隔离副本验证。 |
| 分析站对客、预算和缓存 | 联调对客 API 时指定 `ANALYTICS_CUSTOMER_API_ENABLED`、固定 HTTPS `ANALYTICS_CUSTOMER_API_AUTH_ORIGIN` 和已核验的 `ANALYTICS_CUSTOMER_API_SOURCE_FROM`。核对 Portal 持久化设置的覆盖及 `ANALYTICS_CONFIG_LOCKED`。默认模板限制 1 CPU / 1 GiB，DuckDB 为 400 MiB / 1 线程。记录资源限制、工作集、落盘、Pod 重启和缓存命中。 |

## 凭据过渡、备份和回滚

在隔离环境保留一份旧版 SK 及 UID，读取实际 `LegacyAccessTokenRetireAt` 验证过渡窗口。主站迁移和分析站只读权限就绪后，升级分析站和运管站，再为相同测试站点配置最小权限 PAT。按照 [PAT 专项说明](2026-12-06-upstream-pat-cutover.md) 验证管理权限、追踪回查、嵌入票据和账单读写。退役负例使用可丢弃的独立副本。所有回归证据须遮蔽 PAT、短期票据、下载凭证和会话。

停止旧测试实例写入及后台任务，为主库和独立日志库制作一致快照，保存对应的旧镜像与配置版本。分别备份 Redis 状态、运管站 SQLite、分析站快照与控制目录、加密密钥及账单文件。SQLite 用停写后的卷快照或在线备份，检查 WAL 及附属库完整性。先在空白目标恢复一次，抽样比对行数、钱包四列、账单校验和、运管站密文解密及分析站快照来源绑定。

回滚时关闭测试流量，暂停同步和导出，停止三站写入并保存失败现场。将升级后的卷留作取证，用旧快照恢复新测试卷和数据库，切回相匹配的镜像、配置和测试凭据。按依赖顺序恢复并重新验证登录、历史数据、账单与额度后再开放测试流量。对 Argon2id 密码、64 位额度、独立日志库和分析站快照格式分别使用代表性数据演练。

## 待执行验收矩阵

| 门禁 | 证据与通过标准 |
| --- | --- |
| G1 完整历史 | 核对合并提交双亲、审计树 SHA、固定 main 的真实祖先关系及最终差异。验证 `git merge-base`、`git merge-tree --write-tree` 和 PR 当前 base/head，发现主干新增变更时重审受影响内容 |
| G2 构建 | New API、relaykit、tokenkit、Ops、Analytics 后端与前端构建及测试通过；三站镜像可启动，生成的产物对应同一 SHA |
| G3 数据迁移 | SQLite、隔离 MySQL、PostgreSQL fixture；主库/独立日志库分别覆盖升级、重复启动、索引与字段保留；对旧数据抽样比对并验证备份恢复 |
| G4 鉴权 | 管理员/普通用户、PAT 失效与 scope 缺失、旧凭据退役边界、profile:read 与 usage:read 区分；iframe/trace receipt 跨用途和重复兑换拒绝、TTL 与会话撤销、源站错误不回退扩大权限 |
| G5 计费 | 预扣、结算、回查补偿、重复与乱序、并发、失败回滚；数据库回执严格匹配实际增量，used_quota 不因人工余额调整变化；Redis 开/关、批量落库开/关、缓存失效失败、跨部门/跨令牌并发分别对账；当前事务改动仅保证数据库侧，缓存和部门边界不得视为已解决 |
| G6 运管站 | 渠道启禁用、调额前后值和审计、日志链路查询、iframe 票据和权限、移动端以及测试告警；旧凭据与 PAT 走各自兼容路径 |
| G7 分析站与账单 | 旧账单历史、新账单导出、过期下载凭证、越权下载拒绝；大文件流式保存与不支持文件系统 API 浏览器的 16 MiB 回退边界；初次同步、断点续跑、排行、日志、错误聚类及嵌入联调；抽样 Claude、GPT 和国产模型的输入/输出、缓存用量与代入数值后的费用公式，核对 DuckDB 来源和时区 |
| G8 运维 | 测试 Pod 资源限制与长时间同步、查询和导出并行，监测 OOM/耗时；执行升级失败、重新启动及快照恢复演练 |
| G9 人工签字 | 用户确认独立测试报告；单独记录针对明确候选 SHA 的合并授权。未授权保持 Draft |

CI 中的数据库 fixture、单元测试与历史预览只是证据来源；不能代替真实独立环境联调。每项验收填写 PASS/FAIL/BLOCKED、SHA、测试数据来源、复现步骤、日志位置、缺陷编号和确认人。任何 BLOCKED 或未复核缺陷不得算作通过。

### 三站与计费专项验收

| 区域 | 必测场景和证据 |
| --- | --- |
| New API 前端 | 在浏览器分别登录普通用户、管理和 root，检查旧链接导向、仪表盘、令牌编辑、日志筛选及下载、大文件流式保存与会话过期。用 HTTP 结果、展现与数据库行交叉核对，管理员和普通用户在同一浏览器重新登录后检查缓存隔离。 |
| 运管站与钉钉 | 核对新版与 `/f` 旧路由、经营总览、日志、嵌入、移动宽度与小程序内高度；测试授权审批、免登、切后台再进入及会话续期；验证渠道状态切换、余额调额与审计记录。测试账号和应用由隔离租户提供。 |
| 分析站 | 用同一测试日期和数据范围逐项对照独立页面与嵌入页面。验证预热状态、冷/热查询、错误下钻、公式、脱敏日志和账单下载。清理、作废和删除只对特意生成的 fixture 数据操作，记录读写授权和拒绝结果。 |
| 钱包、令牌与部门 | 记录初始余额、请求 ID、历史日志、预扣、结算、退款和实际 SQL 钱包/令牌/部门额度变化，分别用有限令牌、无限令牌、不同部门与同一账号并发。人工调额只改变应调字段，验证 `used_quota` 与真实用量一致。 |
| 对账与故障 | 对成功、失败、断流、重复回查、乱序补偿分别核对服务回执、消耗日志和余额变化。覆盖 Redis 有/无和批量开/关，在真实 PG、MySQL 上测试多个 Pod 同时预扣、批处理 drain、缓存驱逐和重启、提交结果未知和恢复。记录 Redis 值、DB 值及积压是否最终对齐。 |

计费的历史风险见 [Issue #87](https://github.com/ripotala2024/new-api/issues/87)。Redis 丢失时回填的 SQL 余额可能缺少其他 Pod 未落库的扣费，进程内队列在异常退出时可能丢失待写数据。升级验收需覆盖实际计划使用的配置组合。任一组合重现余额不一致、超扣或退款遗漏，即将对应 G5 标为 FAIL，记录影响范围和复现证据，待修复或明确确认可接受的部署边界。

### 证据登记

| 项目 | 提交候选交付时填写 |
| --- | --- |
| Git | 候选完整 SHA、固定 main 完整 SHA、合并双亲、目录树 SHA |
| 自动化 | 每项 CI 链接、运行 head SHA、检查结论、fixture 数据库/Redis 版本、产物名称 |
| 镜像 | 三个归档校验和、各镜像 ID/架构/版本、可选测试仓库摘要、节点/Pod imageID |
| 待验证 | 独立三站启动、旧库正常升级及真实 Pod 三轮重启、PAT 浏览器实测、计费对账、1 GiB 性能、备份恢复、人工签字 |
| 已知风险 | #87 多 Pod 批量一致性，旧 Qiniu 渠道类型/任务归属，隔离 PG 窄授权，版本回退与数据迁移后的兼容范围 |

在环境验收报告为 G1–G9 各留一行，并写明测试数据、复现命令和实际输出、PASS/FAIL/BLOCKED、证据链接和验收人。精确区分 fixture 和实际独立集群的结果。

## P7 契约检查入口

旧 `.superpowers/.../resolve_routes.py` 不在候选 Git 树内，缺失时原脚本会跳过路由检查。现使用 `go test -mod=readonly -count=1 ./router -run '^TestUpstreamPrivateRouteContract$'` 检查真实 Gin 注册表，不是鉴权或业务验收。`scripts/verify-upstream-sync-contract.sh` 的本地检查要求 Go 和已有前端 embed 产物；缺失依赖或构建失败即失败。可选 live 模式只面向隔离测试实例，要求 `BASE_URL`、有相应读取 scope 的管理员 `TOKEN`、`TOKEN_USER_ID`；检查 HTTP 200 和 JSON success，令牌列表须为 collection。禁止将生产凭据写入报告。没有执行 live 检查时不声称端到端通过。CI 三站镜像矩阵固定 PR head SHA，记录 revision 和 image ID，不发布。

## P8 钱包字段升级前置条件（必须在候选启动前完成）

官版新增 `ensureUserQuotaColumns` 要求 PostgreSQL/MySQL 的 `users.quota`、`users.used_quota`、`users.aff_quota`、`users.aff_history` 为 64 位整数；旧版及原同步基线的 User GORM 标签仍为 `type:int`，新装与重复启动存在不一致。候选已将四列声明为 `bigint`，AutoMigrate 后也执行同一检查；**保留升级前检查，不自动改旧库，不设置 `SKIP_64BIT_QUOTA_SCHEMA_CHECK` 绕过门禁。**

隔离测试环境中，先停止所有旧版本写入并备份数据库和相关卷；检查四列实际类型、nullable、default、索引/约束及行数/额度抽样。PostgreSQL 可用 `information_schema.columns` 按当前 schema 和 `table_name='users'` 查询；MySQL 同样按 `table_schema=DATABASE()` 查询。若为 32 位列，需先由 DBA 审核针对现有 schema 的 BIGINT 扩宽 DDL（保留原有 NULL/default/约束），在独立副本执行并比对四列数值与行数，确认后再启动候选。PostgreSQL ALTER TYPE 可能重写表并持有强锁；MySQL MODIFY COLUMN 可能重建表且需完整列定义。此处不提供未审阅生产 schema 的自动 DDL，不在真实生产库执行。回滚旧应用前验证其 AutoMigrate 不会将宽列改窄；不满足时仅恢复匹配的备份快照，不以旧版本直接连接已升级数据库。

新增的 `TestMigrationSchemaStability/*/wallet_64bit_columns` 通过独立命名 fixture 表测试建表、超过 32 位的四列数值保留和重复 AutoMigrate；需在现有 SQLite、PostgreSQL、MySQL fixture 工作流实跑。不是生产升级已通过。

### 七牛视频类型 659 与旧任务迁移

私有七牛视频的新类型为 `659`，上游 Sub2API 继续使用 `59`。在确认来源的旧库快照上先做只读预检，再演练对已确认的七牛渠道与任务同步迁移 `channels.type` 和 `tasks.platform`。候选启动前核对旧编号的处置，随后验证管理端、历史查询、在途任务轮询和结算。仍存在未迁移的七牛渠道、归属不明记录或无法处理的未结任务时，G3/G5 保持 BLOCKED。[类型登记、预检与回滚](2026-12-06-upstream-channel-type-59-preflight.md)

## P9 PostgreSQL 日志统计保护（强制验收）

修复集成时损坏的迁移器正则与重复代码：以原 sync 完整官版迁移器重建，保留 MySQL decimal 默认值、PG CHAR 长度及唯一约束处理，仅叠加已有 PG float 别名和默认值归一化。保留 AutoMigrate 和真实结构差异迁移，不自动执行 ANALYZE。真实 PG fixture 先验证 request_id varchar(32) 扩宽至 64，生成 8192 行独立数据，再执行一次定向 ANALYZE；连续三次无变更 AutoMigrate 必须无 DDL，四列 pg_stats 必须持续存在，精确 request_id 查询必须保持现有索引及 Index Cond。三次之间严禁重新 ANALYZE 或强制禁用顺序扫描来掩盖问题。fixture 是事务内迁移测试，不等于三个真实 Pod 重启。独立环境仍需实际三次重启、逐次检查 DDL/pg_stats/执行计划，以及对真实发生类型变更的字段在必要时定向 ANALYZE（维护窗口）。
