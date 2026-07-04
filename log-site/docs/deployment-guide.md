# 生产部署与配置指南（k3s）

面向运维同学的端到端实操手册：在生产 k3s 上从零部署「多区域站消费日志中心化」的**中心库**与各**业务分站采集器**。

本指南只讲「怎么做」。设计原理、故障处置、对账阈值见同目录 [`operations.md`](operations.md)；Vector 采集器的技术细节见 [`../deploy/vector/README.md`](../deploy/vector/README.md)。

---

## 0. 架构一页图

```
  业务分站（各自独立 k3s / 本地 PG）              中心库集群（新加坡 k3s）
  ┌─────────────────────────────┐              ┌──────────────────────────────┐
  │ new-api 业务 Pod             │              │ ClickHouse StatefulSet (logs) │
  │   └─ 写本地 PG logs 表        │              │   ├─ consume_log（明细，去重）  │
  │      （带 site 列）           │              │   └─ consume_log_monthly（月度）│
  │ Vector Deployment (replicas1)│  跨境 HTTPS   │ ch-init Job（建表，幂等）       │
  │   └─ exec poll_logs.sh ──────┼─────────────▶│ backfill CronJob（重算月度）    │
  │      游标从中心 CH 按站反推    │              │ Metabase + 元数据 PG（看板）    │
  └─────────────────────────────┘              └──────────────────────────────┘
     每个业务站部署一套 Vector          三个站：zy-cn / zy-intl / lm
```

关键事实（部署前必读，细节见 operations.md 三条铁律）：
- Vector 每站 **replicas 恒为 1**，多副本会各自反推游标并发拉取放大重复。
- 中心表跨站 `id` 会重复，**查询/关联必须带 `site`**，游标反推也按站隔离。
- 月度表 `consume_log_monthly` **非实时**，由 backfill CronJob 定时重算，实时值非权威。

---

## 1. 前置条件

中心库集群（新加坡）：
- k3s 一套，有可用的 `StorageClass`（默认 `local-path` 即可，生产建议用带备份的存储）。
- 对外可达的入口（Ingress / LoadBalancer / NodePort），用于两个北京站跨境写入。**必须 TLS**。
- `kubectl` 已配置指向该集群。

每个业务分站：
- 本地 PG 可从站内网络访问，`logs` 表已含 `site` 列（Task 2 的 AutoMigrate 会自动加，业务 Pod 升级后生效）。
- 业务 Pod 已设置 `SITE_NAME` 环境变量（`zy-cn` / `zy-intl` / `lm`），使新日志 `logs.site` 落对应值。
- 站内可访问中心库入口地址。
- 一个可推送的镜像仓库（放 Vector 采集镜像）。

版本锁定：部署前把占位镜像 tag 换成具体 patch 版本（`clickhouse/clickhouse-server:24-alpine`、`metabase/metabase:v0.50.x`、`timberio/vector:0.39.0-alpine`）。

---

## 2. 部署中心库集群（新加坡）

严格按 manifest 编号顺序，前一步 Ready 再下一步。

### 2.1 命名空间

```bash
kubectl apply -f log-site/deploy/k8s/00_namespace.yaml
```

### 2.2 中心库凭据 Secret

`secret.example.yaml` 只含 Metabase 的示例。生产还需为 ClickHouse 与 Metabase 分别建 Secret。**不要把真实密码提交进 git**——用下面命令直接在集群里创建，或从密管系统注入。

ClickHouse 凭据（DDL Job、Vector、backfill CronJob 都会用到）：

```bash
kubectl -n log-site create secret generic clickhouse-secret \
  --from-literal=CH_USER='logs_writer' \
  --from-literal=CH_PASSWORD='<强随机密码>'
```

Metabase（参照 `secret.example.yaml`，替换占位值后 apply）：

```bash
kubectl -n log-site create secret generic metabase-secret \
  --from-literal=MB_DB_PASS='<Metabase元数据PG密码>' \
  --from-literal=MB_ENCRYPTION_SECRET_KEY='<32位以上随机串>'
```

> 若 `10_clickhouse-statefulset.yaml` 里 ClickHouse 启用了 users.xml/密码，请确认与 `clickhouse-secret` 一致。默认镜像的 `default` 用户无密码，生产务必设密码并对外只暴露 HTTPS。

### 2.3 ClickHouse StatefulSet + Service

```bash
kubectl apply -f log-site/deploy/k8s/10_clickhouse-statefulset.yaml
kubectl apply -f log-site/deploy/k8s/11_clickhouse-service.yaml
kubectl -n log-site rollout status statefulset/clickhouse --timeout=180s
```

确认 PVC 绑定：`kubectl -n log-site get pvc`。

### 2.4 建表（幂等 init Job）

DDL 通过 ConfigMap 挂载执行。若改过 `ddl/` 下的 SQL，先重新生成 ConfigMap（避免手抄漂移）：

```bash
bash log-site/deploy/k8s/gen-configmap.sh   # 重生成 20_ddl-configmap.yaml（含 01/02 两键）
kubectl apply -f log-site/deploy/k8s/20_ddl-configmap.yaml
kubectl apply -f log-site/deploy/k8s/21_init-job.yaml
kubectl -n log-site wait --for=condition=complete job/ch-init --timeout=120s
```

验证建表（应列出 `consume_log`、`consume_log_monthly`，**无** `consume_log_mv`）：

```bash
kubectl -n log-site exec statefulset/clickhouse -- \
  clickhouse-client --database logs -q "SHOW TABLES"
```

> DDL 幂等：删除 Job 重跑仍 Complete，表结构不变。

### 2.5 月度回填 CronJob

月度表无物化视图，靠定时重算保持新鲜。若改过 `backfill_monthly.sql`，先重生成内嵌 ConfigMap：

```bash
bash log-site/deploy/k8s/gen-backfill-configmap.sh   # 从 scripts/backfill_monthly.sql 生成
kubectl apply -f log-site/deploy/k8s/50_backfill-cronjob.yaml
```

确认 `concurrencyPolicy: Forbid`（全表 TRUNCATE+INSERT 不可并发）：

```bash
kubectl -n log-site get cronjob ch-backfill-monthly -o jsonpath='{.spec.concurrencyPolicy}{"\n"}'
```

首次可手动触发一次，验证月度表能被填充：

```bash
kubectl -n log-site create job --from=cronjob/ch-backfill-monthly backfill-manual-001
kubectl -n log-site wait --for=condition=complete job/backfill-manual-001 --timeout=120s
```

### 2.6 Metabase 看板

```bash
kubectl apply -f log-site/deploy/k8s/30_metabase-pg.yaml     # 元数据 PG
kubectl -n log-site rollout status deployment/metabase-pg --timeout=120s
kubectl apply -f log-site/deploy/k8s/31_metabase.yaml
kubectl -n log-site rollout status deployment/metabase --timeout=180s
```

Metabase 起来后在其 UI 里添加 ClickHouse 数据源（指向 `clickhouse` Service，database `logs`）。**建看板查询时务必按 `site` 分组/过滤**，月度数字以 `consume_log_monthly` 为准（延迟 = CronJob 周期）。

### 2.7 对外入口 + TLS（跨境必需）

为 ClickHouse 的 HTTP 端口（8123）配置带 TLS 的 Ingress 或 LoadBalancer，拿到公网地址如 `https://ch.example-sg.com:8123`。两个北京站将用它写入。**证书必须有效**——Vector 的 clickhouse sink 按 `https://` scheme 自动启用出境加密。

---

## 3. 部署业务分站采集器（每站一套）

三个站各做一遍，差异只在 `SITE_NAME` 与两个连接串。

### 3.1 构建并推送 Vector 采集镜像

采集镜像 = Vector + `psql` + `curl`（`poll_logs.sh` 依赖）。

```bash
docker build -t <registry>/log-site-vector:0.39.0 log-site/deploy/vector/
docker push <registry>/log-site-vector:0.39.0
```

把 `41_vector-deployment.yaml` 里的 `image: <registry>/log-site-vector:0.39.0` 换成实际地址。

### 3.2 每站的 Vector Secret

`vector-secret` 含本站的本地 PG 连接串与中心 CH 写入地址。**按站不同**：

```bash
# 示例：zy-cn（北京，走公网 HTTPS 到新加坡）
kubectl -n log-site create secret generic vector-secret \
  --from-literal=LOCAL_PG_DSN='postgres://reader:<pw>@<本站PG host>:5432/<db>?sslmode=require' \
  --from-literal=CENTRAL_CH_ENDPOINT='https://ch.example-sg.com:8123'
```

三站的取值差异：

| 站 | `SITE_NAME` | `CENTRAL_CH_ENDPOINT` | TLS |
|----|-------------|------------------------|-----|
| zy-cn（北京） | `zy-cn` | `https://ch.example-sg.com:8123`（公网） | 是（scheme 决定）|
| lm（北京） | `lm` | `https://ch.example-sg.com:8123`（公网） | 是 |
| zy-intl（新加坡，与中心同集群） | `zy-intl` | `http://clickhouse:8123`（内网 Service） | 否（同集群内网） |

> `LOCAL_PG_DSN` 指向本站本地 PG，给个**只读账号**即可（采集只 SELECT）。`CENTRAL_CH_ENDPOINT` 若带认证，把用户名密码放进 URL 或改用 CH sink 的 auth 配置 + secret。

### 3.3 部署 Vector

`SITE_NAME` 在 `41_vector-deployment.yaml` 的 env 里按站改（`zy-cn` / `zy-intl` / `lm`）。Vector 配置 + 轮询脚本走 ConfigMap；若改过 `vector.toml` 或 `poll_logs.sh`，按 `vector/README.md` 用 `--from-file` 重新生成 ConfigMap 避免漂移。

```bash
# ConfigMap（vector.toml + poll_logs.sh 两键，脚本以 0755 挂载）
kubectl -n log-site create configmap vector-config \
  --from-file=vector.toml=log-site/deploy/vector/vector.toml \
  --from-file=poll_logs.sh=log-site/deploy/vector/poll_logs.sh \
  --dry-run=client -o yaml | kubectl apply -f -
# 或直接 apply 已生成的 40_vector-configmap.yaml

kubectl apply -f log-site/deploy/vector/41_vector-deployment.yaml   # 已按本站改好 SITE_NAME
kubectl -n log-site rollout status deployment/vector --timeout=120s
```

> **务必确认 `replicas: 1` 与 `strategy: Recreate`**（铁律 1）。滚动更新会让两个实例并存、各自反推游标，放大跨境重复流量。

---

## 4. 部署后验证（每站接入后跑一遍）

### 4.1 采集器健康

```bash
kubectl -n log-site logs deployment/vector --tail=50
# 应看到周期性拉取；CH 不可达时日志显示跳过本轮、下周期重试（不是全量重拉）
```

### 4.2 数据到达中心库

在中心库确认该站数据在增长（**注意按 site 过滤**）：

```bash
kubectl -n log-site exec statefulset/clickhouse -- clickhouse-client --database logs -q \
  "SELECT site, count() FROM consume_log FINAL GROUP BY site"
```

### 4.3 对账（本地 PG vs 中心 CH）

用 `scripts/reconcile.sql`（改 `site`/`day` 参数）比对某站某日：中心 CH 已入库明细数 vs 本站本地 PG 当日 `type IN(2,6)` 计数。差值应随 5s 轮询在途趋零；持续 >0 触发告警（阈值见 operations.md）。

### 4.4 断网演练（上线前强烈建议）

停中心 CH → 业务站继续产日志 → Vector 磁盘缓冲暂存 → 恢复 CH → 数据补齐、无丢失、无重复（去重键收敛）。检查 buffer 使用率见 operations.md「跨境断网」。

---

## 5. 上线顺序建议

1. 先在中心库集群完成第 2 节全部，`e2e-verify.sh` 已在 CI 验证过全链路语义。
2. 先接**同集群的 zy-intl**（走内网、无跨境、最易排障）跑通，验证 4.1–4.3。
3. 再接北京两站 zy-cn / lm（跨境 HTTPS），逐站验证并做一次断网演练。
4. 全部接入后跑 4.4，确认对账阈值内，交接给日常运维（operations.md）。

---

## 6. 常见坑速查

| 现象 | 排查 |
|------|------|
| Vector 日志反复"跳过本轮" | 中心 CH 不可达：查入口 TLS 证书、网络、CH 是否 Ready |
| 中心库某站无数据 | Vector `SITE_NAME`/`LOCAL_PG_DSN` 配错；或本站业务 Pod 未设 `SITE_NAME` 导致 `logs.site` 为空 |
| 月度金额和明细对不上 | 月度表非实时，手动触发一次 backfill CronJob 再看；确认查询按 site 分组 |
| 跨境流量异常大 | 检查 Vector 是否被误改成多副本（铁律 1）；或曾长时间断连后追赶 |
| 两站数据串了 | 查询漏了 `site` 过滤（铁律 2）——跨站 `id` 会重复 |
| init Job 失败 | 看 `kubectl -n log-site logs job/ch-init`；DDL 幂等，修好可删 Job 重跑 |
段（`value: "zy-cn"`）按站修改，其余 env（`LOCAL_PG_DSN`/`CENTRAL_CH_ENDPOINT`）走上面的 `vector-secret`。

```bash
# 改好 SITE_NAME 与 image 后
kubectl apply -f log-site/deploy/vector/40_vector-configmap.yaml   # vector.toml + poll_logs.sh 两键
kubectl apply -f log-site/deploy/vector/41_vector-deployment.yaml  # PVC + Deployment(replicas 1, Recreate)
kubectl -n log-site rollout status deployment/vector --timeout=120s
```

确认 `replicas` 恒为 1、策略 Recreate：

```bash
kubectl -n log-site get deploy vector -o jsonpath='{.spec.replicas}/{.spec.strategy.type}{"\n"}'  # 期望 1/Recreate
```

> 若 `40_vector-configmap.yaml` 改过，需保证 `poll_logs.sh` 键内容与源脚本一致（详见 vector/README.md「生成 ConfigMap」）。ConfigMap 以 `defaultMode: 0755` 挂载，脚本才可执行。

### 3.4 单站验证

Vector 起来后，确认能反推游标并投递：

```bash
# 看日志有无报错（CH 查询失败会跳过本轮，属正常重试，不应持续刷错）
kubectl -n log-site logs deploy/vector --tail=50

# 在中心库确认该站数据在增长（务必带 site 过滤）
kubectl -n log-site exec statefulset/clickhouse -- clickhouse-client --database logs \
  -q "SELECT site, count() FROM consume_log FINAL WHERE site='zy-cn' GROUP BY site"
```

---

## 4. 上线检查清单（全部站部署后）

- [ ] 三站业务 Pod 均设 `SITE_NAME`，新消费日志 `logs.site` 落对应值（非空）。
- [ ] 中心库 `SHOW TABLES` = `consume_log` + `consume_log_monthly`，无 `consume_log_mv`。
- [ ] `ch-init` Job Complete；重复 apply 仍 Complete（幂等）。
- [ ] 三站 Vector `replicas=1`、策略 `Recreate`、Running 无 CrashLoop。
- [ ] 每站在中心库按 `site` 能查到递增数据，三站 `site` 值互不混淆。
- [ ] `ch-backfill-monthly` CronJob 已调度，`concurrencyPolicy=Forbid`；手动触发一次后月度表有数据。
- [ ] 跨境写入走 HTTPS（两个北京站），证书有效。
- [ ] 断网演练（见 operations.md「跨境断网」）：停中心 CH → 业务站继续产日志 → 恢复后数据补齐、无丢失、无重复。
- [ ] 对账探针 `reconcile.sql` 接入定时任务，阈值见 operations.md。
- [ ] Metabase 看板查询均按 `site` 分组/过滤，月度数字取自 `consume_log_monthly`。

---

## 5. 日常运维快速索引

| 场景 | 去哪看 |
|------|--------|
| 跨境断网、buffer 堆积 | operations.md → 故障处置 → 跨境断网 |
| 中心库重建、全量回灌 | operations.md → 故障处置 → 中心重建 |
| 月度表为空/异常 | operations.md → 月度表口径说明（可手动重跑 backfill_monthly.sql 自愈）|
| 对账差值告警阈值 | operations.md → 对账告警阈值 |
| Vector 游标/TLS/镜像细节 | deploy/vector/README.md |
| 改了 DDL / backfill SQL 后 | 本文 2.4 / 2.5（先跑 gen-*.sh 重生成 ConfigMap 再 apply）|

---

## 6. 回滚

采集层与中心库**对业务站零侵入**（业务只多写一个 `logs.site` 列，不影响既有写入时序）。回滚采集/中心库不影响业务：

```bash
# 停某站采集（不影响业务写本地 PG）
kubectl -n log-site scale deploy/vector --replicas=0

# 完全拆除中心库侧（保留 PVC 数据）
kubectl delete -f log-site/deploy/k8s/50_backfill-cronjob.yaml -f log-site/deploy/k8s/31_metabase.yaml \
  -f log-site/deploy/k8s/30_metabase-pg.yaml -f log-site/deploy/k8s/21_init-job.yaml
# 如需连数据一起删，再手动删 PVC（不可逆，先备份）
```

业务站的 `logs.site` 列可保留（无害）；如要移除需走业务侧 migration，非本子系统职责。
