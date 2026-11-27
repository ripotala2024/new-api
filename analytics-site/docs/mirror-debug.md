# Analytics Site 独立镜像测试版

此分支只供隔离镜像站调试，不可连接生产 PG，不替换 New API 路由，不执行生产迁移。PG 是单一显式数据源，所有 Portal 查询只读 Parquet/DuckDB；Redis 为必需独立组件。当前角色只有独立管理员。镜像测试版完整主要操作路径已实现，尚未完成生产规模、权限及源功能逐字段 parity。

## 1. 先运行演示版（无需 PG）

```bash
git checkout feat/ranking-duckdb-lab
cd analytics-site/deploy
cp .env.example .env
chmod 600 .env
# 编辑 .env，填写强管理员密码；保持 ANALYTICS_MODE=demo。
docker compose -p analytics-demo --env-file .env up -d --build
docker compose -p analytics-demo logs -f analytics
```

浏览器访问 http://127.0.0.1:3004；远程镜像站建议 SSH 隧道或 TLS 反向代理。默认只监听宿主 127.0.0.1，不直接暴露公网。HTTP 测试时 ANALYTICS_INSECURE_HTTP=1；正式 TLS 入口改为 0。不要把真实密码/DSN 写到 Git、聊天、诊断输出或镜像层。

## 2. 镜像 PG 验证

先确认实际单 PG 是否包含 public.logs/login_logs/midjourneys/tasks/channels/users，使用 tools/ranking-lab/scripts/analytics-source-schema.sql 只读检查字段。若业务库和日志库分离，停止并确认范围，不新增第二数据源。为镜像创建只读 SELECT 角色（管理员在镜像执行），禁止授予写入权限。所有源查询有只读事务和超时。默认假定 common/login/task 为秒、drawing submit_time 为毫秒（与旧 classic 页面一致）；实际字段不符会报错，不静默推断。任务 private_data 不读取；日志文本默认关闭，结构化详情白名单，图片/视频仅标记可用性，不转发可能含凭证的 URL。

将独立的 .env（如 .env.mirror，chmod 600）设置：
- ANALYTICS_MODE=mirror
- ANALYTICS_MIRROR_ACK=isolated-readonly
- ANALYTICS_MIRROR_PG_DSN=镜像只读角色 DSN（容器可达）
- ANALYTICS_LOCAL_SITE=稳定的来源站 ID
- ANALYTICS_ADMIN_PASSWORD=强密码
- ANALYTICS_REDIS_NAMESPACE=独立名称
- 初次建议 ANALYTICS_INITIAL_DAYS=1 或 7；30 天和接近 8M 需后续实测。
- 费率/QuotaPerUnit 按镜像实际设置配置，不能把默认 USD 当主站人民币金额。
- ANALYTICS_INSECURE_HTTP 仅私有 SSH 隧道测试开启。

```bash
docker compose -p analytics-mirror --env-file .env.mirror up -d --build
docker compose -p analytics-mirror logs -f analytics
curl http://127.0.0.1:3004/healthz
curl http://127.0.0.1:3004/readyz
```

如演示站仍运行，使用另一端口或先停止演示服务；两种模式禁止共用数据卷。服务启动后打开数据源与同步，查看 inventory、各表水位、覆盖截至、最近错误。初始导入按有界页快速追赶；进入稳定状态按默认120秒刷新。后台可调同步间隔、修正窗口、4 MB/s 应用估算预算和应用操作数，保存后持久化。Redis 256MB 容器/128MB cache 仅为候选，可独立调整。首次数据准备未完成时 Portal 可登录查看状态，分析接口明确拒绝未覆盖窗口。

## 3. 验证清单

1. 四类日志与 New API 对照：时间、筛选、分页、空值、详情、CSV 24列、倍率/缓存、状态变更。用户端旧接口暂不切换。
2. 最近 1/7/30 天统计及五维榜、Token模型明细、错误码/IP下钻；核对 snapshot_id 与同窗口数据。
3. 连续3轮以上新增/回填，暂停/恢复、手动同步、修正窗口外的历史回扫；旧 snapshot 查询不应混入新数据。
4. 快照校验、暂停同步后近期版本回退、进程退出再恢复；导入失败不得推进已发布水位。
5. 记录 CPU/cgroup 内存与 OOM、真实 IOPS/吞吐、磁盘写放大、查询耗时、PG I/O/等待，验证 1C1GiB 与 4MB/s。容器 CPU/memory 是硬限制，应用层预算仍是估算，不能宣称 DuckDB 原生 I/O 已硬限速。宿主支持时可复制 compose.io-limit.example.yaml 并设置真实块设备，以读写总计4MB/s为例；不要修改 PG 容器的限速。
6. 失败反馈请提供脱敏的状态、时间、snapshot_id、日志、PG schema 及 resource probe 输出；禁止上传完整敏感日志或凭据。

## 4. 已知边界

测试版先实现独立可操作主要功能，不能宣布生产验收。冷查询当前可能读取窗口内精确窄事实；历史移日/任意久远原位更新、删除、复杂请求状态、精确旧统计语义需真实样本验证。同步预算不是硬物理设备保证；大规模持续刷新、完整明细字段与旧权限、真实媒体预览、源数据重建/归档回收和自动 GC 尚未验收。CSV 5万行/64MB 临时上限，避免1GiB OOM；超限提示缩短范围。完整重建使用独立数据卷并保留旧卷；不自动删除历史数据。K8s 示例仅供镜像环境调整，先创建独立 Redis 和 Secret，勿用于生产 namespace。分支 CI 使用临时合成 PostgreSQL/Redis，并不证明真实镜像性能。
