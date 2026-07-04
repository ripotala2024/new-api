# log-site Vector 采集器

每个业务站旁部署一个 Vector（副本恒为 1），从本站本地 PostgreSQL 的 `logs` 表增量拉取消费日志，
跨境批量写入中心 ClickHouse `logs.consume_log` 表。采集方式为 Vector 原生 `exec` source 调度
`poll_logs.sh` 脚本（Vector 没有原生的 PostgreSQL 表增量轮询 source，`postgresql_metrics` 只采集
系统指标，`postgres` sink 只负责写入，均无法按游标读业务表新行）。

## 三站部署差异

| 站点 | `SITE_NAME` | `CENTRAL_CH_ENDPOINT` |
|---|---|---|
| zy-cn | `zy-cn` | `https://<公网域名>:8123`（出境加密） |
| zy-intl | `zy-intl` | `http://clickhouse:8123`（与中心同集群，内网直连） |
| lm | `lm` | `https://<公网域名>:8123`（出境加密） |

`LOCAL_PG_DSN` 与 `CENTRAL_CH_ENDPOINT` 均通过 `vector-secret`（各站单独创建，不入库、不硬编码）以
`secretKeyRef` 注入，`SITE_NAME` 直接写在 Deployment env 中按站修改。

## TLS 随 endpoint scheme 决定

`CENTRAL_CH_ENDPOINT` 用 `https://` 时 clickhouse sink 自动走加密连接（两个北京站 zy-cn / lm
经公网出境）；用 `http://`（zy-intl 与中心同集群走内网）则明文直连。没有单独的 TLS
开关字段，避免"配置写死 enabled=true 但文档说可以关掉"的自相矛盾——scheme 即开关。

## 游标语义（幂等自校正，非本地 checkpoint）

`poll_logs.sh` 每轮先向中心 CH 查询 `SELECT ifNull(max(id),0) FROM logs.consume_log WHERE
site='${SITE_NAME}'` 反推游标，再用该游标增量拉本地 PG 的新行。游标以 CH 的实际入库位置为准：

- Vector/Pod 崩溃重启不会漏读——游标永远来自 CH 已确认写入的位置。
- 查询或网络异常时脚本回退 `cursor=0`（保守重拉），重叠部分由中心表的
  `ReplacingMergeTree ORDER BY (site, created_at, request_id)` 去重键收敛，查询侧加 `FINAL`
  即可拿到去重结果。这是"至少一次投递 + 幂等去重"，不丢不重。
- 重建 CH 表或清空某站在 CH 中的数据，会导致该站游标归零、从头重拉全部本地 PG 历史——是安全
  的（去重键兜底），但耗时，操作前请评估数据量。

## 跨站 id 重复：三条铁律

1. 每站本地 PG 的 `logs.id` 各自独立自增，**跨站会重复**，绝不能用 `id` 单列跨站关联或去重。
2. 游标反推 SQL 必须带 `WHERE site='${SITE_NAME}'` 按站隔离，否则会拉到别站的游标导致漏读/串站。
3. 中心表定位与去重键必须含 `site`（`ORDER BY (site, created_at, request_id)`），任何新增查询
   或运维脚本都不得省略 `site` 条件。

## 磁盘缓冲大小（256 MiB + 32 字节）

`sinks.central_ch.buffer.max_size` 设为 `268435488`，而不是 256 MiB 的精确值 `268435456`。
经 `vector validate` 实测确认：Vector 0.39.0 的 disk buffer 会拒绝恰好 256 MiB 的取值，报错
`parameter 'max_buffer_size' was invalid: must be greater than or equal to 268435488 bytes`
（disk buffer 需要额外 32 字节内部开销）。`268435488` 是满足该约束的最小值，实际容量仍约等于
256 MiB，不影响缓冲语义。

## 镜像构建

```bash
docker build -t <registry>/log-site-vector:0.39.0 log-site/deploy/vector/
docker push <registry>/log-site-vector:0.39.0
```

`poll_logs.sh` 不打进镜像，由 ConfigMap 以 `defaultMode: 0755` 挂载到 `/etc/vector/poll_logs.sh`，
更新脚本无需重新构建镜像。

## 生成 ConfigMap（避免手抄漂移）

`40_vector-configmap.yaml` 由以下命令生成，禁止手工编辑其 `data` 字段：

```bash
cd log-site/deploy/vector
kubectl create configmap vector-config \
  --namespace log-site \
  --from-file=vector.toml=vector.toml \
  --from-file=poll_logs.sh=poll_logs.sh \
  --dry-run=client -o yaml > 40_vector-configmap.yaml
```

## 部署

1. 按站创建 `vector-secret`（含该站 `LOCAL_PG_DSN`、`CENTRAL_CH_ENDPOINT`）。
2. 构建并推送镜像，将 `41_vector-deployment.yaml` 中的 `<registry>/log-site-vector:0.39.0`
   替换为实际镜像地址。
3. 修改 `41_vector-deployment.yaml` 中 `SITE_NAME` 为本站值（`zy-cn` / `zy-intl` / `lm`）。
4. `kubectl apply -f 40_vector-configmap.yaml -f 41_vector-deployment.yaml`。
