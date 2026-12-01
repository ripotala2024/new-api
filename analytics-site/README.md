# analytics-site · 独立镜像测试版

Go + DuckDB + Parquet + Redis，React/Tailwind 前端由 Vite 构建并通过 go:embed 打包入单个 Go 程序。设计：[V1.1](../tools/ranking-lab/design-analytics-site.md)。部署与镜像调试：[mirror-debug.md](docs/mirror-debug.md)。

`check`、`smoke` 保留 P1 离线入口；`serve` 必须显式选择 demo/mirror，镜像模式还需 isolated-readonly 确认及只读 PG DSN。Compose 默认 1 CPU/1GiB，Redis 独立，Portal 3004。当前仅镜像测试版，不接入 New API，不宣称生产性能或完整 parity。

已实现只读增量/修正与历史回扫、四类日志列表/详情、统计卡片与错误下钻、五维排行/Token模型明细、CSV 导出、Redis 结果缓存与预热、后台同步配置、快照校验/近期回退、独立管理员登录。完整真实规模、宽字段脱敏/媒体、统计旧口径、资源/I/O硬限速和恢复仍需实测。

## CNB 镜像构建

根目录 `.cnb.yml` 为分析站配置了独立的 `tag_push` 制品规则。推送新的 `analytics-site-*` 标签到 CNB 后，只构建 `linux/amd64` 镜像，并推送到独立的 `analytics-site` 镜像路径；只推送版本标签，不更新 `latest`。

```sh
git tag analytics-site-v0.1.0
git push cnb-sync analytics-site-v0.1.0
```

上面的版本标签会生成 `analytics-site:v0.1.0`。标签应指向已经包含所需代码和 `.cnb.yml` 的提交；不要在未准备发布的特性提交上复用同一个版本标签。

流水线会把同一个版本号（标签去掉 `analytics-site-` 前缀）写入程序：页面标题旁和页脚显示的版本、`/api/analytics/v1/status` 返回的 `version`、容器内 `analytics-site version` 的输出都与镜像标签一致。本地或 Compose 构建未传 `--build-arg VERSION=...` 时显示 `dev`。页面标题和侧栏使用部署配置的 `ANALYTICS_ENVIRONMENT_NAME`，为空时显示运行方式，不推断是正式还是测试环境。正式部署也可使用 `ANALYTICS_MODE=mirror`。

## PostgreSQL 健康检查与维护

系统设置 → PG 健康与维护提供当前只读源的状态诊断、参数、索引及维护方案。不会修改 PG 或 K3s；停服维护执行默认关闭；使用范围、证据等级及开启方式见 [PG 健康与维护](docs/pg-health.md)。

## K3s / Kuboard

固定节点 hostPath 方案的独立 YAML 位于 [`deploy/k3s/`](deploy/k3s/README.md)，可直接复制到 Kuboard 编辑使用。上一级 PVC 示例仅用于独立的 PVC 路线，不要混用。可选部署脚本读取相同清单，默认仅输出，不写入集群。

## Historical P1 notes

# analytics-site · P1B offline foundation

Authorized in PR #15, design in [V1.1](../tools/ranking-lab/design-analytics-site.md). No HTTP server, PostgreSQL connector, live synchronization, Portal, release, or production deployment exists here. The eventual React/Tailwind Vite bundle will be embedded at P4; do not create a placeholder online UI now.

- Config validates 120/300 seconds, 4,000,000 B/s, Asia/Shanghai, one DuckDB thread. IOPS is not approved yet (0 = disabled; 100 app ops/s remains candidate).
- Limits: bounded application pacing primitive, not wired to DuckDB internal I/O; not physical IOPS enforcement.
- DuckDB driver + local 100-row Parquet round-trip; checksum-only manifest/CURRENT prototype, single caller writer, no production semantic gate or GC.
- Redis required for explicit isolated smoke; no keys are flushed; no production configuration. Redis resource budget is independent.
- P1 dependency versions and checksums are pinned in go.mod/go.sum from successful isolated CI 45936109269 (amd64). Subsequent CI enforces read-only module builds and tidy consistency; arm64 still needs native validation.

Run in an isolated network-enabled development checkout:
```sh
cd analytics-site
go mod download
go mod verify
go mod tidy -diff
go test -mod=readonly ./...
go build -mod=readonly -o bin/analytics-site ./cmd/analytics-site
bin/analytics-site check
# start dedicated test Redis separately; never point this at production:
ANALYTICS_TEST_REDIS_URL=redis://127.0.0.1:6379/15 bin/analytics-site smoke
docker build -t analytics-site:p1-local .
docker run --rm --cpus=1 --memory=1g analytics-site:p1-local check
```

CI only builds/tests this branch and uses an isolated Redis service; no registry push. The smoke is synthetic evidence, not 1C1GiB continuous load or I/O acceptance. P2+ requires separate approval.

### Physical delta experiment

The smoke now also builds three immutable Parquet day files, applies a corrected event moving across a China-day boundary, reuses an untouched day, compares every narrow fixture row in the old and new manifest, and verifies no-op replay. The bounded (<=1000 rows) authoritative batch and staging use DuckDB SQL; old files are scanned for matching event identities, and checksum validation still reads all referenced files. No source discovery, tombstones, full log/rollup contract, hot micro-shards, production I/O pacing or scale guarantee is implemented by this experiment.

### Application I/O pacing fixture

The smoke now copies a 1 MiB synthetic file through the configured combined read/write token pacing budget (4,000,000 B/s by default), charging before each bounded read and write, with byte/op/duration metrics and checksum comparison. Partial writes and cancellation are tested. This proves a reusable paced application stream primitive only. DuckDB native COPY, filesystem writeback/fsync, Parquet source discovery and verification are not rate-controlled by this primitive. Do not claim actual sync disk or physical IOPS acceptance; P2 integration and real resource tests remain mandatory.

## Offline bootstrap

Build a directly mountable seed directory from an authorized, consistent frozen backup. Commands: `analytics-site bootstrap build|verify|rebind|source-id`. No Redis is needed for offline construction; online service retains its existing resource budget. See [offline bootstrap runbook](docs/bootstrap.md). This remains an isolated mirror-test implementation, not production acceptance.


## Snapshot backup to local/S3-compatible storage

The analytics data directory can be archived by published snapshot rather than copied wholesale. Set `ANALYTICS_BACKUP_TARGET=local` with `ANALYTICS_BACKUP_LOCAL_DIR`, or set it to `s3` and provide an S3-compatible endpoint, bucket, prefix, region, access key and secret key. MinIO, AWS S3 and OSS S3 endpoints are supported through the same path-style switch. The archive is a validated `tar.gz` containing only manifest-referenced immutable Parquet files and an explicit metadata allowlist; `spill`, `exports`, Redis and credentials are excluded. See [backup runbook](docs/backup.md) for CLI/API examples and the 5 GiB single-PUT limit.
