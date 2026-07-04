# 多区域站消费日志中心化 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 多个 new-api 区域业务站的逐条消费明细异步汇总到一个中心 ClickHouse，用于统一出账单与用量分析。

**Architecture:** 业务站零侵入（仅 `Log` 表加 `Site` 列）+ 本地 PG 同步写快 + 每站 Vector 增量读本地 `logs` 表跨境批量写中心 CH（磁盘缓冲不丢账单）+ 中心 CH 明细 180 天 TTL、月度聚合物化视图永久 + Metabase 出账单。中心侧基础设施以本仓内子项目 `log-site/` 形式存在（参照 `ops-site/` 范式）。

**Tech Stack:** Go 1.22+ / GORM v2（业务站）；ClickHouse ReplacingMergeTree + SummingMergeTree 物化视图；Vector（postgres source → clickhouse sink）；Metabase + 小 PostgreSQL 元数据库；k3s（StatefulSet/PVC/Service/Job/ConfigMap/Deployment）。

## Global Constraints

- 站点标识固定三值：`zy-cn`（智源国内/北京）、`zy-intl`（智源国际/新加坡）、`lm`（灵妙/北京）。
- 业务站 JSON marshal/unmarshal 必须走 `common/json.go` 包装函数，禁止直接用 `encoding/json`。
- 所有 DB 代码必须同时兼容 SQLite / MySQL≥5.7.8 / PostgreSQL≥9.6；新增列用 `default:''` + AutoMigrate，禁止 `ALTER COLUMN`、禁止 `default:true` 类会触发重复 ALTER 的 tag。
- 不改 `Log` 现有字段，不改写入时序，不碰请求主链路性能。
- 受保护标识 `new-api`、`QuantumNous` 一律不得修改/删除/重命名。
- Go 测试用 `github.com/stretchr/testify/require`（致命断言）与 `assert`（非致命）；表驱动、确定输入与精确期望。
- ClickHouse 明细表用 `ReplacingMergeTree` 按 `(site,created_at,request_id)` 去重；明细 TTL 180 天；月度表 `consume_log_monthly` 永久留存，由定时 backfill 从去重明细重算（设计修订 v2：不用物化视图——MV 对重投无法去重会致月度永久虚高）。
- k3s：ClickHouse 用 StatefulSet+PVC（有状态）；schema 初始化用幂等 Job + ConfigMap SQL（`CREATE ... IF NOT EXISTS`）；Vector 副本恒为 1（多副本会重复读游标）。
- 中心库表名 `consume_log` / `consume_log_monthly`；业务站源表名默认 `logs`。

---

## 阶段 A：业务站代码改动（本 new-api 仓）

### Task 1: SiteName 环境变量与初始化

**Files:**
- Create: `common/site_identity.go`
- Modify: `common/constants.go`（在 `NodeName` 声明附近新增 `SiteName` 变量，约 line 168 区块）
- Modify: `common/init.go:85`（在 `initNodeNameIdentity()` 调用后新增 `initSiteIdentity()`）
- Test: `common/site_identity_test.go`

**Interfaces:**
- Consumes: 无（读环境变量 `SITE_NAME`）
- Produces: `common.SiteName string`（全局变量，默认空串）；`common.initSiteIdentity()`（包内初始化函数，被 `common/init.go` 调用）

- [ ] **Step 1: 写失败测试**

```go
// common/site_identity_test.go
package common

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInitSiteIdentity_FromEnv(t *testing.T) {
	t.Setenv("SITE_NAME", "zy-cn")
	SiteName = ""
	initSiteIdentity()
	require.Equal(t, "zy-cn", SiteName)
}

func TestInitSiteIdentity_EmptyWhenUnset(t *testing.T) {
	os.Unsetenv("SITE_NAME")
	SiteName = ""
	initSiteIdentity()
	require.Equal(t, "", SiteName)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./common/ -run TestInitSiteIdentity -v`
Expected: FAIL — `undefined: initSiteIdentity` / `undefined: SiteName`

- [ ] **Step 3: 新增 SiteName 变量声明**

在 `common/constants.go` 的 `var NodeName = ""` 附近追加：

```go
// SiteName 区域站标识，用于多站日志汇总时区分来源站。
// 优先从 SITE_NAME 环境变量读取；留空时中心侧视为 unknown，不阻断写入。
// 注意：SiteName 是跨区域站标识，与 NodeName（站内节点/实例标识）语义不同，不可复用。
var SiteName = ""
```

- [ ] **Step 4: 新增 site_identity.go**

```go
// common/site_identity.go
package common

import "os"

// initSiteIdentity 从 SITE_NAME 环境变量初始化区域站标识。
// 每个区域站部署时注入固定值：zy-cn / zy-intl / lm。
func initSiteIdentity() {
	if v := os.Getenv("SITE_NAME"); v != "" {
		SiteName = v
	}
}
```

- [ ] **Step 5: 在 init.go 调用**

`common/init.go` 第 85 行 `initNodeNameIdentity()` 之后新增一行：

```go
	initNodeNameIdentity()
	initSiteIdentity()
```

- [ ] **Step 6: 运行测试确认通过**

Run: `go test ./common/ -run TestInitSiteIdentity -v`
Expected: PASS（两个用例）

- [ ] **Step 7: 提交**

```bash
git add common/site_identity.go common/site_identity_test.go common/constants.go common/init.go
git commit -m "feat(common): add SiteName identity from SITE_NAME env"
```

### Task 2: Log 表 Site 列与 createLog 注入

**Files:**
- Modify: `model/log.go`（`Log` struct 末尾加 `Site` 字段；`createLog` 注入）
- Test: `model/log_site_test.go`

**Interfaces:**
- Consumes: `common.SiteName`（Task 1 产出）；现有 `createLog(log *Log) error`、`ensureLogRequestId`、`LOG_DB`
- Produces: `Log.Site string`（新列，`gorm:"index;size:64;default:''"`）；`createLog` 在 `log.Site == ""` 时注入 `common.SiteName`

- [ ] **Step 1: 写失败测试**

```go
// model/log_site_test.go
package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestCreateLog_InjectsSiteWhenEmpty(t *testing.T) {
	setupLogTestDB(t) // 见 Step 说明：初始化内存 SQLite 并 AutoMigrate Log
	common.SiteName = "zy-cn"

	log := &Log{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o"}
	require.NoError(t, createLog(log))

	var got Log
	require.NoError(t, LOG_DB.Where("request_id = ?", log.RequestId).First(&got).Error)
	require.Equal(t, "zy-cn", got.Site)
}

func TestCreateLog_KeepsExplicitSite(t *testing.T) {
	setupLogTestDB(t)
	common.SiteName = "zy-cn"

	log := &Log{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o", Site: "lm"}
	require.NoError(t, createLog(log))

	var got Log
	require.NoError(t, LOG_DB.Where("request_id = ?", log.RequestId).First(&got).Error)
	require.Equal(t, "lm", got.Site, "已显式设置的 Site 不应被覆盖")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./model/ -run TestCreateLog_ -v`
Expected: FAIL — `Log` 无 `Site` 字段（编译错误）。若 `setupLogTestDB` 尚未存在，先在本测试文件内补最小实现：

```go
func setupLogTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Log{}))
	LOG_DB = db
	DB = db
}
```
（import：`"gorm.io/gorm"`、`"gorm.io/driver/sqlite"`；若项目已有等价 helper 则复用，勿重复定义）

- [ ] **Step 3: Log struct 加 Site 列**

`model/log.go` 的 `Log` struct，在 `Other` 字段之后追加：

```go
	Other             string `json:"other"`
	Site              string `json:"site" gorm:"index;size:64;default:''"`
```

- [ ] **Step 4: createLog 注入 Site**

```go
func createLog(log *Log) error {
	ensureLogRequestId(log)
	if log.Site == "" {
		log.Site = common.SiteName
	}
	return LOG_DB.Create(log).Error
}
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./model/ -run TestCreateLog_ -v`
Expected: PASS（两个用例）

- [ ] **Step 6: 三库 AutoMigrate 兼容性验证**

Run: `go build ./... && go vet ./model/`
Expected: 无错误。确认新列走 `AutoMigrate` 加列路径（`default:''`），无 `ALTER COLUMN`。

- [ ] **Step 7: 提交**

```bash
git add model/log.go model/log_site_test.go
git commit -m "feat(model): add Site column to Log and inject in createLog"
```

---

## 阶段 B：中心 ClickHouse（子项目 log-site/，参照 ops-site 范式）

### Task 3: 子项目骨架与 ClickHouse DDL（ConfigMap SQL）

**Files:**
- Create: `log-site/README.md`
- Create: `log-site/deploy/k8s/ddl/01_consume_log.sql`
- Create: `log-site/deploy/k8s/ddl/02_consume_log_monthly.sql`
- Create: `log-site/deploy/k8s/ddl/03_materialized_view.sql`

**Interfaces:**
- Consumes: 无
- Produces: 三段幂等 DDL，供 Task 5 的 init Job 通过 ConfigMap 挂载执行。表名 `consume_log` / `consume_log_monthly`，物化视图 `consume_log_mv`。

- [ ] **Step 1: 建子项目 README**

```markdown
# log-site — 多区域站消费日志中心

本仓内子项目，承载中心 ClickHouse + Metabase 的 k3s 部署与各业务站 Vector 采集配置。
业务站代码改动（Log.Site 字段）在主仓 common/ 与 model/，不在此目录。

- deploy/k8s/     — 中心侧 k3s manifest（ClickHouse / Metabase / init Job / ConfigMap）
- deploy/k8s/ddl/ — ClickHouse 建表与物化视图 SQL（幂等）
- deploy/vector/  — 各业务站 Vector 采集配置与 k3s manifest
```

- [ ] **Step 2: 明细表 DDL**

`log-site/deploy/k8s/ddl/01_consume_log.sql`：

```sql
CREATE TABLE IF NOT EXISTS consume_log
(
    site               LowCardinality(String),
    request_id         String,
    id                 Int64,
    user_id            Int32,
    created_at         DateTime,
    type               Int8,
    content            String,
    username           LowCardinality(String),
    token_name         String,
    model_name         LowCardinality(String),
    quota              Int64,
    prompt_tokens      Int32,
    completion_tokens  Int32,
    use_time           Int32,
    is_stream          UInt8,
    channel_id         Int32,
    token_id           Int32,
    `group`            LowCardinality(String),
    ip                 String,
    upstream_request_id String,
    other              String
)
ENGINE = ReplacingMergeTree
PARTITION BY toYYYYMM(created_at)
ORDER BY (site, created_at, request_id)
TTL created_at + INTERVAL 180 DAY
SETTINGS index_granularity = 8192;
```

- [ ] **Step 3: 月度聚合表 DDL**

`log-site/deploy/k8s/ddl/02_consume_log_monthly.sql`：

```sql
CREATE TABLE IF NOT EXISTS consume_log_monthly
(
    month       Date,
    site        LowCardinality(String),
    user_id     Int32,
    model_name  LowCardinality(String),
    `group`     LowCardinality(String),
    total_quota             Int64,
    total_count             Int64,
    total_prompt_tokens     Int64,
    total_completion_tokens Int64
)
ENGINE = SummingMergeTree
ORDER BY (month, site, user_id, model_name, `group`);
```

- [ ] **Step 4: ~~物化视图 DDL~~ → 不建物化视图（设计修订 v2）**

> **设计修订（v2）**：**不创建 `consume_log_mv` 物化视图。** 原设计用同步 MV 实时聚合到 `consume_log_monthly`，但经 Task 8 e2e 实测证实：MV 在每次 INSERT 时触发聚合，而采集链是「至少一次投递 + 明细去重」——明细表 `ReplacingMergeTree` 按 `(site,created_at,request_id)` 去重可收敛重复，但 MV 聚合的 grain `(month,site,user_id,model_name,group)` **不含 request_id，无法对重投去重**，`SummingMergeTree` 只会把重复投递的聚合行继续累加，导致月度金额**永久虚高且不自愈**。
>
> **修法**：删除 `03_materialized_view.sql`（不再有 MV）。`consume_log_monthly` 改为**纯 backfill 驱动**——由 Task 8 的 `backfill_monthly.sql`（`TRUNCATE` + 从 `consume_log FINAL` 去重明细重算）作为唯一写入路径，配合 Task 8 新增的 backfill CronJob 定时刷新。月度表语义因此与去重明细严格一致，无虚高。`consume_log_monthly` 表结构与引擎（`SummingMergeTree`，Step 3）保持不变——TRUNCATE+INSERT 单行/组写入下行为正确。
>
> 因此本任务 ddl/ 目录只产出 **两个** SQL：`01_consume_log.sql`、`02_consume_log_monthly.sql`。

- [ ] **Step 5: 本地起 CH 验证 DDL 可执行且幂等**

```bash
docker run -d --name ch-ddl-test -p 18123:8123 -p 19000:9000 clickhouse/clickhouse-server:24-alpine
sleep 8
for f in log-site/deploy/k8s/ddl/0*.sql; do
  cat "$f" | docker exec -i ch-ddl-test clickhouse-client --database default --multiquery
done
# 再跑一遍验证幂等（IF NOT EXISTS 不报错）
for f in log-site/deploy/k8s/ddl/0*.sql; do
  cat "$f" | docker exec -i ch-ddl-test clickhouse-client --database default --multiquery
done
docker exec ch-ddl-test clickhouse-client -q "SHOW TABLES"
docker rm -f ch-ddl-test
```
Expected: 两轮均无错误；`SHOW TABLES` 列出 `consume_log`、`consume_log_monthly`（不再有 `consume_log_mv`）。

- [ ] **Step 6: 提交**

```bash
git add log-site/README.md log-site/deploy/k8s/ddl/
git commit -m "feat(log-site): add ClickHouse DDL for consume_log and monthly rollup"
```

### Task 4: ClickHouse StatefulSet + PVC + Service

**Files:**
- Create: `log-site/deploy/k8s/00_namespace.yaml`
- Create: `log-site/deploy/k8s/10_clickhouse-statefulset.yaml`
- Create: `log-site/deploy/k8s/11_clickhouse-service.yaml`

**Interfaces:**
- Consumes: 无
- Produces: namespace `log-site`；CH StatefulSet（1 副本 + PVC）；Service `clickhouse`（:8123 HTTP、:9000 native）供 Vector 与 init Job、Metabase 连接。

- [ ] **Step 1: namespace**

`log-site/deploy/k8s/00_namespace.yaml`：

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: log-site
```

- [ ] **Step 2: ClickHouse StatefulSet（含 PVC 模板）**

`log-site/deploy/k8s/10_clickhouse-statefulset.yaml`：

```yaml
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: clickhouse
  namespace: log-site
spec:
  serviceName: clickhouse
  replicas: 1
  selector:
    matchLabels: { app: clickhouse }
  template:
    metadata:
      labels: { app: clickhouse }
    spec:
      containers:
        - name: clickhouse
          image: clickhouse/clickhouse-server:24-alpine
          ports:
            - { containerPort: 8123, name: http }
            - { containerPort: 9000, name: native }
          env:
            - { name: CLICKHOUSE_DB, value: logs }
          volumeMounts:
            - { name: data, mountPath: /var/lib/clickhouse }
          resources:
            requests: { cpu: "500m", memory: "1Gi" }
            limits:   { cpu: "2",    memory: "4Gi" }
          readinessProbe:
            httpGet: { path: /ping, port: 8123 }
            initialDelaySeconds: 10
            periodSeconds: 10
  volumeClaimTemplates:
    - metadata:
        name: data
      spec:
        accessModes: ["ReadWriteOnce"]
        resources:
          requests:
            storage: 50Gi
```

- [ ] **Step 3: ClickHouse Service**

`log-site/deploy/k8s/11_clickhouse-service.yaml`：

```yaml
apiVersion: v1
kind: Service
metadata:
  name: clickhouse
  namespace: log-site
spec:
  selector: { app: clickhouse }
  ports:
    - { name: http,   port: 8123, targetPort: 8123 }
    - { name: native, port: 9000, targetPort: 9000 }
```

- [ ] **Step 4: 校验 manifest 语法**

Run: `kubectl apply --dry-run=client -f log-site/deploy/k8s/00_namespace.yaml -f log-site/deploy/k8s/10_clickhouse-statefulset.yaml -f log-site/deploy/k8s/11_clickhouse-service.yaml`
Expected: 三个对象均 `created (dry run)`，无 schema 错误。（无集群时用 `kubectl apply --dry-run=client --validate=false` 退化校验 YAML 结构。）

- [ ] **Step 5: 提交**

```bash
git add log-site/deploy/k8s/00_namespace.yaml log-site/deploy/k8s/10_clickhouse-statefulset.yaml log-site/deploy/k8s/11_clickhouse-service.yaml
git commit -m "feat(log-site): add ClickHouse StatefulSet, PVC and Service"
```

### Task 5: schema 初始化 init Job + ConfigMap

**Files:**
- Create: `log-site/deploy/k8s/20_ddl-configmap.yaml`
- Create: `log-site/deploy/k8s/21_init-job.yaml`
- Create: `log-site/deploy/k8s/gen-configmap.sh`

**Interfaces:**
- Consumes: Task 3 的三段 DDL 文件；Task 4 的 Service `clickhouse`
- Produces: ConfigMap `ch-ddl`（含 3 段 SQL）；Job `ch-init`（幂等执行 DDL，成功后 Complete）。执行顺序保证：明细表→聚合表→物化视图（文件名 01/02/03 前缀排序）。

- [ ] **Step 1: ConfigMap 生成脚本（避免手抄 SQL 漂移）**

`log-site/deploy/k8s/gen-configmap.sh`：

```bash
#!/usr/bin/env bash
# 由 ddl/*.sql 生成 ConfigMap，保证 manifest 里的 SQL 与源文件一致。
set -euo pipefail
cd "$(dirname "$0")"
kubectl create configmap ch-ddl \
  --namespace log-site \
  --from-file=ddl/ \
  --dry-run=client -o yaml > 20_ddl-configmap.yaml
echo "已生成 20_ddl-configmap.yaml"
```

- [ ] **Step 2: 生成 ConfigMap manifest**

Run: `bash log-site/deploy/k8s/gen-configmap.sh`
Expected: 生成 `20_ddl-configmap.yaml`，`data` 段含 `01_consume_log.sql`、`02_consume_log_monthly.sql` 两个键（设计修订 v2：无 03_materialized_view.sql）。gen-configmap.sh 的 `--from-file` 若用 `ddl/` 目录整体挂载则自动只含现存两文件；若显式列举需同步去掉 03。

- [ ] **Step 3: init Job**

`log-site/deploy/k8s/21_init-job.yaml`：

```yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: ch-init
  namespace: log-site
spec:
  backoffLimit: 6
  template:
    spec:
      restartPolicy: OnFailure
      containers:
        - name: ch-init
          image: clickhouse/clickhouse-server:24-alpine
          command: ["/bin/sh", "-c"]
          args:
            - |
              set -e
              until clickhouse-client --host clickhouse --query "SELECT 1"; do
                echo "wait clickhouse..."; sleep 3
              done
              # 设计修订 v2：不再有 03_materialized_view.sql（月度表改纯 backfill 驱动，见 Task 3/8）
              for f in /ddl/01_consume_log.sql /ddl/02_consume_log_monthly.sql; do
                echo "apply $f"
                clickhouse-client --host clickhouse --database logs --multiquery < "$f"
              done
              echo "ddl applied"
          volumeMounts:
            - { name: ddl, mountPath: /ddl }
      volumes:
        - name: ddl
          configMap:
            name: ch-ddl
```

- [ ] **Step 4: 幂等性校验（本地 kind/k3d 或 dry-run）**

Run: `kubectl apply --dry-run=client -f log-site/deploy/k8s/20_ddl-configmap.yaml -f log-site/deploy/k8s/21_init-job.yaml`
Expected: ConfigMap 与 Job 均 `created (dry run)`。
若有本地 k3d：真实 `kubectl apply` 后 `kubectl -n log-site wait --for=condition=complete job/ch-init --timeout=120s` 应成功；删除 Job 重跑一次仍 Complete（DDL 幂等）。

- [ ] **Step 5: 提交**

```bash
chmod +x log-site/deploy/k8s/gen-configmap.sh
git add log-site/deploy/k8s/20_ddl-configmap.yaml log-site/deploy/k8s/21_init-job.yaml log-site/deploy/k8s/gen-configmap.sh
git commit -m "feat(log-site): add idempotent DDL init Job with ConfigMap"
```

### Task 6: Metabase + 元数据库 PostgreSQL

**Files:**
- Create: `log-site/deploy/k8s/30_metabase-pg.yaml`（元数据库 PG：Deployment+PVC+Service）
- Create: `log-site/deploy/k8s/31_metabase.yaml`（Metabase Deployment+Service）
- Create: `log-site/deploy/k8s/secret.example.yaml`

**Interfaces:**
- Consumes: Task 4 的 CH Service（Metabase 手动在 UI 添加 ClickHouse 数据源，指向 `clickhouse:8123`）
- Produces: Metabase 服务（:3000）；元数据库 PG Service `metabase-pg:5432`。Secret 提供 PG 密码与 Metabase 加密盐。

- [ ] **Step 1: Secret 示例（真实值不入库）**

`log-site/deploy/k8s/secret.example.yaml`：

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: metabase-secret
  namespace: log-site
type: Opaque
stringData:
  MB_DB_PASS: "change-me-metabase-pg-password"
  MB_ENCRYPTION_SECRET_KEY: "change-me-32+char-random-string"
```

- [ ] **Step 2: 元数据库 PostgreSQL**

`log-site/deploy/k8s/30_metabase-pg.yaml`：

```yaml
apiVersion: apps/v1
kind: Deployment
metadata: { name: metabase-pg, namespace: log-site }
spec:
  replicas: 1
  selector: { matchLabels: { app: metabase-pg } }
  template:
    metadata: { labels: { app: metabase-pg } }
    spec:
      containers:
        - name: postgres
          image: postgres:16-alpine
          env:
            - { name: POSTGRES_DB, value: metabase }
            - { name: POSTGRES_USER, value: metabase }
            - { name: POSTGRES_PASSWORD, valueFrom: { secretKeyRef: { name: metabase-secret, key: MB_DB_PASS } } }
            - { name: PGDATA, value: /var/lib/postgresql/data/pgdata }
          ports: [{ containerPort: 5432 }]
          volumeMounts: [{ name: data, mountPath: /var/lib/postgresql/data }]
          resources:
            requests: { cpu: "100m", memory: "256Mi" }
            limits:   { cpu: "500m", memory: "512Mi" }
      volumes:
        - name: data
          persistentVolumeClaim: { claimName: metabase-pg-pvc }
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: { name: metabase-pg-pvc, namespace: log-site }
spec:
  accessModes: ["ReadWriteOnce"]
  resources: { requests: { storage: 5Gi } }
---
apiVersion: v1
kind: Service
metadata: { name: metabase-pg, namespace: log-site }
spec:
  selector: { app: metabase-pg }
  ports: [{ port: 5432, targetPort: 5432 }]
```

- [ ] **Step 3: Metabase**

`log-site/deploy/k8s/31_metabase.yaml`：

```yaml
apiVersion: apps/v1
kind: Deployment
metadata: { name: metabase, namespace: log-site }
spec:
  replicas: 1
  selector: { matchLabels: { app: metabase } }
  template:
    metadata: { labels: { app: metabase } }
    spec:
      containers:
        - name: metabase
          image: metabase/metabase:v0.50.x
          ports: [{ containerPort: 3000 }]
          env:
            - { name: MB_DB_TYPE, value: postgres }
            - { name: MB_DB_DBNAME, value: metabase }
            - { name: MB_DB_PORT, value: "5432" }
            - { name: MB_DB_USER, value: metabase }
            - { name: MB_DB_HOST, value: metabase-pg }
            - { name: MB_DB_PASS, valueFrom: { secretKeyRef: { name: metabase-secret, key: MB_DB_PASS } } }
            - { name: MB_ENCRYPTION_SECRET_KEY, valueFrom: { secretKeyRef: { name: metabase-secret, key: MB_ENCRYPTION_SECRET_KEY } } }
          resources:
            requests: { cpu: "250m", memory: "512Mi" }
            limits:   { cpu: "1",    memory: "2Gi" }
          readinessProbe:
            httpGet: { path: /api/health, port: 3000 }
            initialDelaySeconds: 60
            periodSeconds: 15
---
apiVersion: v1
kind: Service
metadata: { name: metabase, namespace: log-site }
spec:
  selector: { app: metabase }
  ports: [{ port: 3000, targetPort: 3000 }]
```

- [ ] **Step 4: 校验 manifest**

Run: `kubectl apply --dry-run=client -f log-site/deploy/k8s/30_metabase-pg.yaml -f log-site/deploy/k8s/31_metabase.yaml`
Expected: 所有对象 `created (dry run)`。（`secret.example.yaml` 仅示例，不 apply；真实 Secret 由运维另建。）

- [ ] **Step 5: 提交**

```bash
git add log-site/deploy/k8s/30_metabase-pg.yaml log-site/deploy/k8s/31_metabase.yaml log-site/deploy/k8s/secret.example.yaml
git commit -m "feat(log-site): add Metabase and its metadata PostgreSQL"
```

---

## 阶段 C：Vector 采集（每业务站）

### Task 7: Vector 配置与 k3s Deployment

> **设计修订（v2）**：Vector 没有原生的「PostgreSQL 表增量轮询」source（已向 vectordotdev/vector 核实：只有 `postgresql_metrics` 采集系统指标、`postgres` sink 负责写入，都不能按游标读业务表的新行）。因此采集改用 Vector **原生 `exec` source** 调度一个轮询脚本：脚本从**中心 CH 按站反推游标** `max(id) WHERE site=<本站>`，据此增量拉本地 PG 的新行并输出 NDJSON，交给 clickhouse sink。
>
> **完整性保证**：游标来自中心 CH 的实际最大 id（幂等、自校正），脚本崩溃/重启都以 CH 已入库位置为准，不会漏读；重叠部分由 Task 3 明细表 `ReplacingMergeTree ORDER BY (site, created_at, request_id)` 去重键收敛（查询侧 `FINAL`）。这是「至少一次投递 + 去重」，查询侧不丢不重。
>
> **跨站 id 重复**：每站本地 PG 的 `logs.id` 各自自增，跨站会重复。故（a）游标反推必须带 `WHERE site=<本站>` 按站隔离；（b）中心表定位/去重键必须含 site（已具备）。绝不能用 id 单列跨站关联。
>
> **TLS 参数化**：TLS 随 `CENTRAL_CH_ENDPOINT` 的 scheme 决定——`https://` 自动启用出境加密，`http://`（zy-intl 同集群内网）不加密。无需单独开关，消除「配置写死 enabled=true 但 README 说可关」的矛盾。

**Files:**
- Create: `log-site/deploy/vector/poll_logs.sh`（按站反推游标 + 增量拉取 NDJSON）
- Create: `log-site/deploy/vector/Dockerfile`（vector alpine + psql + curl）
- Create: `log-site/deploy/vector/vector.toml`
- Create: `log-site/deploy/vector/40_vector-configmap.yaml`
- Create: `log-site/deploy/vector/41_vector-deployment.yaml`
- Create: `log-site/deploy/vector/README.md`

**Interfaces:**
- Consumes: 业务站本地 PG（表 `logs`，含 Task 2 的 `site` 列）；中心 CH HTTP 接口（Task 4 Service，跨集群走公网 https endpoint，同集群走内网 http）
- Produces: 每站一个 Vector Deployment（副本恒 1）+ PVC（磁盘缓冲）。按站通过环境变量 `SITE_NAME`、`LOCAL_PG_DSN`、`CENTRAL_CH_ENDPOINT` 注入。

- [ ] **Step 1: 轮询脚本（游标从中心 CH 按站反推）**

`log-site/deploy/vector/poll_logs.sh`：

```sh
#!/bin/sh
# 每轮：从中心 CH 反推本站已入库 max(id) 作为游标，增量拉本地 PG 新行，输出 NDJSON。
# 幂等自校正——游标以 CH 实际入库位置为准，崩溃/重启不漏读；重叠由 CH 去重键收敛。
set -eu
: "${SITE_NAME:?SITE_NAME required}"
: "${LOCAL_PG_DSN:?LOCAL_PG_DSN required}"
: "${CENTRAL_CH_ENDPOINT:?CENTRAL_CH_ENDPOINT required}"
LIMIT="${POLL_LIMIT:-5000}"

# 1) 按站反推游标（必须带 site 过滤：跨站 id 会重复）。CH 或网络异常时回退 0，靠去重兜底。
cursor=$(curl -sS --max-time 10 --data-binary \
  "SELECT ifNull(max(id),0) FROM logs.consume_log WHERE site='${SITE_NAME}'" \
  "${CENTRAL_CH_ENDPOINT}" 2>/dev/null || echo 0)
case "$cursor" in ''|*[!0-9]*) cursor=0 ;; esac

# 2) 本地 PG 增量取新行，每行一条 JSON = 一个事件（NDJSON）
psql "${LOCAL_PG_DSN}" -t -A -v ON_ERROR_STOP=1 -c \
"SELECT row_to_json(t) FROM (
   SELECT * FROM logs
   WHERE id > ${cursor} AND type IN (2,6)
   ORDER BY id
   LIMIT ${LIMIT}
 ) t"
```

- [ ] **Step 2: 采集镜像（vector + psql + curl）**

`log-site/deploy/vector/Dockerfile`：

```dockerfile
FROM timberio/vector:0.39.0-alpine
USER root
RUN apk add --no-cache postgresql-client curl
```
（README 说明：`docker build -t <registry>/log-site-vector:0.39.0 log-site/deploy/vector/` 后推送，Deployment 引用该镜像。脚本 `poll_logs.sh` 由 ConfigMap 以 0755 挂载，无需打进镜像。）

- [ ] **Step 3: Vector 配置（exec source + remap + clickhouse sink）**

`log-site/deploy/vector/vector.toml`：

```toml
data_dir = "/var/lib/vector"

[sources.local_log]
type = "exec"
mode = "scheduled"
command = ["/etc/vector/poll_logs.sh"]
scheduled.exec_interval_secs = 5

[sources.local_log.decoding]
codec = "json"                      # 每行 stdout 解析为一个 JSON 事件

[sources.local_log.framing]
method = "newline_delimited"

[transforms.tag_site]
type = "remap"
inputs = ["local_log"]
source = '''
.site = if is_null(.site) || .site == "" { "${SITE_NAME}" } else { .site }
'''

[sinks.central_ch]
type = "clickhouse"
inputs = ["tag_site"]
endpoint = "${CENTRAL_CH_ENDPOINT}"  # TLS 随 scheme：https=加密，http=明文（同集群内网）
database = "logs"
table = "consume_log"
skip_unknown_fields = true

[sinks.central_ch.batch]
max_events = 5000
timeout_secs = 10

[sinks.central_ch.buffer]
type = "disk"
max_size = 268435456                 # 256 MiB
when_full = "block"

[sinks.central_ch.request]
retry_attempts = 10
```

- [ ] **Step 4: ConfigMap（挂载 vector.toml + poll_logs.sh）**

`log-site/deploy/vector/40_vector-configmap.yaml`：

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: vector-config
  namespace: log-site
data:
  vector.toml: |
    # 内容与 vector.toml 一致；README 说明用 kubectl create configmap --from-file 生成避免漂移。
  poll_logs.sh: |
    # 内容与 poll_logs.sh 一致。
```
（README 说明：`kubectl create configmap vector-config --from-file=vector.toml=vector.toml --from-file=poll_logs.sh=poll_logs.sh --dry-run=client -o yaml` 生成，避免手抄漂移。）

- [ ] **Step 5: Vector Deployment（副本恒 1 + PVC + 脚本可执行挂载）**

`log-site/deploy/vector/41_vector-deployment.yaml`：

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata: { name: vector-data, namespace: log-site }
spec:
  accessModes: ["ReadWriteOnce"]
  resources: { requests: { storage: 5Gi } }
---
apiVersion: apps/v1
kind: Deployment
metadata: { name: vector, namespace: log-site }
spec:
  replicas: 1                      # 恒为 1：多副本会各自反推游标并发拉取，放大重复
  strategy: { type: Recreate }     # 避免滚动时两个实例并存
  selector: { matchLabels: { app: vector } }
  template:
    metadata: { labels: { app: vector } }
    spec:
      containers:
        - name: vector
          image: <registry>/log-site-vector:0.39.0   # 见 Dockerfile，含 psql+curl
          args: ["--config", "/etc/vector/vector.toml"]
          env:
            - { name: SITE_NAME, value: "zy-cn" }   # 按站改：zy-cn / zy-intl / lm
            - { name: LOCAL_PG_DSN, valueFrom: { secretKeyRef: { name: vector-secret, key: LOCAL_PG_DSN } } }
            - { name: CENTRAL_CH_ENDPOINT, valueFrom: { secretKeyRef: { name: vector-secret, key: CENTRAL_CH_ENDPOINT } } }
          volumeMounts:
            - { name: config, mountPath: /etc/vector }
            - { name: data, mountPath: /var/lib/vector }
          resources:
            requests: { cpu: "100m", memory: "128Mi" }
            limits:   { cpu: "500m", memory: "512Mi" }
      volumes:
        - name: config
          configMap:
            name: vector-config
            defaultMode: 0755        # poll_logs.sh 需可执行
        - name: data
          persistentVolumeClaim: { claimName: vector-data }
```

- [ ] **Step 6: README 记录按站部署差异**

`log-site/deploy/vector/README.md` 写明：
- 三站分别设 `SITE_NAME=zy-cn|zy-intl|lm`；`vector-secret` 含各站 `LOCAL_PG_DSN` 与 `CENTRAL_CH_ENDPOINT`。
- **TLS 随 endpoint scheme**：两个北京站用公网 `https://...:8123`（出境加密）；zy-intl 与中心同集群用内网 `http://clickhouse:8123`（不加密）。无独立 TLS 开关。
- **游标语义**：游标由中心 CH 按站 `max(id)` 反推，非本地 checkpoint；重建 CH 或清空某站数据会导致该站从头重拉（去重键收敛，安全但耗时）。
- **跨站 id 重复**：`logs.id` 站内自增、跨站重复，故游标反推与去重键均按 site 隔离；中心表查询严禁 id 单列跨站关联。
- 镜像构建：`docker build -t <registry>/log-site-vector:0.39.0 .` 并推送。

- [ ] **Step 7: 校验 Vector 配置与 manifest**

```bash
# exec 是 Vector 原生 source，validate 可离线通过
docker run --rm -v "$PWD/log-site/deploy/vector/vector.toml:/etc/vector/vector.toml" \
  -v "$PWD/log-site/deploy/vector/poll_logs.sh:/etc/vector/poll_logs.sh" \
  -e SITE_NAME=zy-cn -e LOCAL_PG_DSN=postgres://x -e CENTRAL_CH_ENDPOINT=https://x:8123 \
  timberio/vector:0.39.0-alpine validate --config /etc/vector/vector.toml
sh -n log-site/deploy/vector/poll_logs.sh   # shell 语法检查
kubectl apply --dry-run=client -f log-site/deploy/vector/40_vector-configmap.yaml -f log-site/deploy/vector/41_vector-deployment.yaml
```
Expected: `vector validate` 通过；`sh -n` 无语法错；manifest dry-run 无错。无 docker/kubectl 时退化为 `tomllib` 解析 vector.toml + `sh -n` + `yaml.safe_load_all` 校验结构。

- [ ] **Step 8: 提交**

```bash
git add log-site/deploy/vector/
git commit -m "feat(log-site): add Vector exec-source agent with CH-derived per-site cursor"
```

---

## 阶段 D：端到端验证、对账与回填

### Task 8: 端到端管道验证、对账探针与历史回填

**Files:**
- Create: `log-site/scripts/e2e-verify.sh`
- Create: `log-site/scripts/reconcile.sql`
- Create: `log-site/scripts/backfill_monthly.sql`
- Create: `log-site/docs/operations.md`

**Interfaces:**
- Consumes: 前述所有组件
- Produces: 端到端验证脚本；对账 SQL（本地 PG count vs 中心 CH count）；月度聚合回填 SQL；运维文档（部署顺序、故障处置）。

- [ ] **Step 1: 端到端脚本（本地 docker 全链路）**

`log-site/scripts/e2e-verify.sh`：起本地 CH → 建表 → 灌 N 条明细 → 断言中心 `count == N` → 重投同批 → 断言 count 不翻倍（ReplacingMergeTree `FINAL` 去重）→ 断言 `consume_log_monthly` 金额 = 明细 `sum(quota)`。

```bash
#!/usr/bin/env bash
set -euo pipefail
CH="docker exec -i ch-e2e clickhouse-client --database logs"
docker run -d --name ch-e2e -p 28123:8123 clickhouse/clickhouse-server:24-alpine; sleep 8
for f in log-site/deploy/k8s/ddl/0*.sql; do cat "$f" | $CH --multiquery; done
# 灌 3 条(含重复 request_id 一条)
$CH -q "INSERT INTO consume_log (site,request_id,id,user_id,created_at,type,quota,prompt_tokens,completion_tokens) VALUES ('zy-cn','r1',1,1,now(),2,10,5,5),('zy-cn','r2',2,1,now(),2,20,8,8),('zy-cn','r1',1,1,now(),2,10,5,5)"
DETAIL=$($CH -q "SELECT count() FROM consume_log FINAL")
SUM=$($CH -q "SELECT sum(quota) FROM consume_log FINAL")
# 设计修订 v2：无 MV，月度表由 backfill 重算（TRUNCATE + 从 FINAL 去重明细）。
# 重投批次后必须先跑 backfill 再断言——这正是验证「重投不使月度虚高」的关键。
$CH --multiquery < log-site/scripts/backfill_monthly.sql
MON=$($CH -q "SELECT sum(total_quota) FROM consume_log_monthly")
docker rm -f ch-e2e
echo "detail_rows=$DETAIL sum=$SUM monthly_sum=$MON"
test "$DETAIL" = "2"   # r1 去重后 2 条
test "$SUM" = "30"
test "$MON" = "30"     # backfill 重算后月度金额 == 去重明细 sum，重投不虚高
echo "E2E PASS"
```

- [ ] **Step 2: 运行端到端脚本**

Run: `bash log-site/scripts/e2e-verify.sh`
Expected: 末行 `E2E PASS`；`detail_rows=2`（去重生效）、`sum=30`、`monthly_sum=30`（backfill 重算后与去重明细一致）。脚本应额外覆盖：重投同批后，先读实时 `consume_log_monthly`（可能虚高，属预期），跑 `backfill_monthly.sql` 重算后再断言 == 30，证明重算口径纠正虚高。

- [ ] **Step 3: 对账探针 SQL**

`log-site/scripts/reconcile.sql`（运维定时跑，比对某站某日）：

```sql
-- 在中心 CH 执行：某站某日已入库明细数
SELECT site, toDate(created_at) AS d, count() AS ch_rows
FROM consume_log FINAL
WHERE site = {site:String} AND toDate(created_at) = {day:Date}
GROUP BY site, d;
-- 与业务站本地 PG 的 SELECT count(*) FROM logs WHERE site=... AND type IN(2,6) AND <当日> 比对，
-- 差值应在 scan_interval 在途范围内趋零；持续 >0 触发告警。
```

- [ ] **Step 4: 月度聚合回填 SQL**

`log-site/scripts/backfill_monthly.sql`（**月度表唯一写入路径**——设计修订 v2：无 MV，月度值一律由此重算）：

```sql
-- 幂等重算：清空后从去重明细 FINAL 全量重建，消除重投虚高。
TRUNCATE TABLE consume_log_monthly;
INSERT INTO consume_log_monthly
SELECT
    toStartOfMonth(created_at) AS month,
    site, user_id, model_name, `group`,
    sum(quota), count(), sum(prompt_tokens), sum(completion_tokens)
FROM consume_log FINAL
WHERE type IN (2,6)
GROUP BY month, site, user_id, model_name, `group`;
```

- [ ] **Step 5: 月度回填 CronJob（定时刷新月度表）**

`log-site/deploy/k8s/50_backfill-cronjob.yaml`：因无 MV，月度表需定时重算保持新鲜。CronJob（namespace log-site，如每小时）跑 clickhouse-client 执行 `backfill_monthly.sql`（挂载为 ConfigMap 或内联）。`concurrencyPolicy: Forbid`（重算是全表 TRUNCATE+INSERT，不可并发）；`successfulJobsHistoryLimit`/`failedJobsHistoryLimit` 设小值。验证：`kubectl apply --dry-run=client`；本地 CH 上手动跑一次 backfill 确认月度值正确。

- [ ] **Step 6: 运维文档**

`log-site/docs/operations.md` 覆盖：部署顺序（namespace → CH StatefulSet → 等 ready → init Job → 等 complete → Metabase → backfill CronJob → 各站 Vector；**无 MV，Vector 启动不再有前置依赖**）；跨境断网处置（Vector 磁盘缓冲自动补发，检查 buffer 使用率）；中心重建（从各站本地 `logs` 表 `id>0` 全量重扫回灌，再跑 backfill 重建月度表）；对账告警阈值；**月度表口径说明**：实时值非权威、以最近一次 backfill CronJob 结果为准，Metabase 月度看板数据延迟 = CronJob 周期。

- [ ] **Step 6: 提交**

```bash
chmod +x log-site/scripts/e2e-verify.sh
git add log-site/scripts/ log-site/docs/operations.md log-site/deploy/k8s/50_backfill-cronjob.yaml
git commit -m "test(log-site): add e2e verify, reconcile, backfill and monthly CronJob"
```

---

## 全链路验收清单（全部 Task 完成后）

- [ ] `go build ./... && go test ./common/ ./model/ -run 'Site|CreateLog_' -v` 全绿。
- [ ] 业务站设 `SITE_NAME` 后新消费日志 `logs.site` 落对应值；未设时为空串，AutoMigrate 不报错（SQLite/MySQL/PG 三库各验一次）。
- [ ] 中心 CH DDL 幂等：重复 apply init Job 仍 Complete，表结构不变。
- [ ] Vector 增量读→中心去重→月度 backfill 重算金额一致，重投不虚高（`e2e-verify.sh` PASS）。
- [ ] 断网演练：停中心 CH → 业务站继续产日志 → Vector buffer 暂存 → 恢复 CH → 数据补齐、无丢失、无重复。
- [ ] 未触碰 `Log` 现有字段、写入时序、`new-api`/`QuantumNous` 标识。

## 未决/交接事项

- 数据出境合规口径（两个北京站日志出境新加坡）需业务方确认；技术侧已启用 TLS。
- 镜像版本占位（`clickhouse/...:24-alpine`、`metabase:v0.50.x`、`vector:0.39.X`）在执行时锁定为具体 patch 版本。
- Metabase 数据源、看板需人工在 UI 配置（出账单报表、三站每日日志量看板）。
- 未来规模上升的升级路径（Vector→CDC、CH 单实例→集群、init Job→Operator）已在设计文档记录，本计划不实现。









