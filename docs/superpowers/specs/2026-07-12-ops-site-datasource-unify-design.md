# ops-site 数据源设置统一 — 设计文档

- 日期：2026-07-12
- 范围：ops-site 三类数据源（运营站点 / 上游站点 / 关联系统）合并为统一「数据源设置」入口
- Tier：中等（多步依赖、启动加载改动、数据迁移、SK 加密变更、跨文件删除，有回滚成本）

## 1. 背景与目标

ops-site 当前有三类需要管理员输入/管理、又被系统内其他功能消费的数据源，分散在三个独立 feature 与三个 SQLite 库：

| 类别 | feature id | 语义 | 现菜单组 |
|---|---|---|---|
| 运营站点 | `station` | 我方自运营站点（主站/业务站），带管理员令牌，供全站调主站 API | 运维 |
| 上游站点 | `balance` | 对接的上游供应商，做余额监控（未来可扩展上游日志链路追踪） | 监控 |
| 关联系统 | `portal` | 关联系统导航书签（iframe 承载，无凭据） | 入口 |

目标：合并为一个统一的「数据源设置」菜单入口（放「运维」组），入口内以 Tab 页方式管理三类数据；后端存储也统一为单库多表；旧的三个菜单入口与 feature 包全部下线。

上游日志链路追踪（通过日志中的上游 request id 抓取上游原始日志）不在本次范围，另行设计。

## 2. 现状梳理（合并前）

| 维度 | ① 运营站点 station | ② 上游站点 balance | ③ 关联系统 portal |
|---|---|---|---|
| 存储层 | `internal/shell/stationstore/` | `internal/feature/balance/store.go` | `internal/feature/portal/store.go` |
| SQLite NS/库 | `station` → station.db | `balance` → balance.db | `portal` → portal.db |
| 主表 | `stations` | `balance_target` (+ balance_history + balance_daily) | `portal_sites` |
| SK 存储 | AES 加密（sk_cipher + sk_nonce） | **明文单列 sk** | 无凭据 |
| 后台 job | 无 | `balance.poll`(5min) + `balance.daily`(1h) + 阈值告警 | 无 |
| 系统内耦合 | **强**：`Deps.Stations`(Registry) + `Deps.Upstream` 全局引用；`serve.go` 启动硬加载 | 弱：仅自身监控 | 无 |
| API 前缀 | `/f/station/api/*` | `/f/balance/api/*` | `/f/portal/api/*` |
| 菜单机制 | feature 挂 `/f/<id>/`，nav 从 feature 列表生成；分组见 `internal/shell/server/group.go` | | |

关键约束：`stations` 表被 `buildDeps`（`cmd/ops-site/serve.go`）在启动时硬加载进 `station.Registry`，任何环节失败即 fail fast。合并必须保持这条加载链路正确。

## 3. 决策汇总（经用户逐条确认）

1. **合并深度**：存储也统一（最深方案）。
2. **存储粒度**：单库多表（不强合一张表）。
3. **迁移路径**：新建统一库 + 启动自动迁移存量数据；旧库保留为备份。
4. **UI 承载**：新建单个 `datasource` feature，内部顶部 Tab 切换三面板（合进同一 index.html）。
5. **旧菜单入口**：全下线，只留新入口。
6. **balance SK**：搬进统一库时顺手改成 AES 加密（复用 station 的 OPS_SECRET_KEY 加解密器）。
7. **历史数据**：上游 history/daily（趋势图数据源）全部迁移。
8. **旧代码包**：station/balance/portal 三个 feature 包物理删除；stationstore 包在切换加载路径后一并删除，crypto 抽取到 datasourcestore 复用。

## 4. 架构

```
internal/feature/datasource/          ← 新 feature（替代 station+balance+portal 的挂载）
  feature.go        — 实现 shell.Feature，挂 API + UI + jobs
  handler.go        — HTTP handler，按 tab 分组 CRUD（operate/upstream/linked）
  balance_job.go    — 沿用原 balance 的 poll/daily/alert 逻辑，读新库 ds_upstream_targets
  migrate.go        — 启动时从旧三库一次性迁移存量数据（幂等）
  ui/index.html     — 单页三 Tab（运营站点 / 上游站点 / 关联系统）

internal/shell/datasourcestore/       ← 新统一 store 层（单库多表）
  store.go          — NS="datasource"，Migrations() 返回三表 DDL，三类 CRUD
  crypto.go         — AES 加解密器（从 stationstore 抽取，OPS_SECRET_KEY）
```

统一库 `data/datasource.db`，三张表：

| 表 | 来源 | SK 存储 |
|---|---|---|
| `ds_operate_stations` | 原 stations | AES 加密（不变） |
| `ds_upstream_targets` (+ ds_upstream_history + ds_upstream_daily) | 原 balance 三表 | **改为 AES 加密** |
| `ds_linked_sites` | 原 portal_sites | 无凭据 |

## 5. 数据模型（DDL）

运营站点表（字段同原 stations）：
```sql
CREATE TABLE IF NOT EXISTS ds_operate_stations (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, base_url TEXT NOT NULL,
  uid INTEGER NOT NULL, sk_cipher BLOB NOT NULL, sk_nonce BLOB NOT NULL,
  is_default INTEGER NOT NULL DEFAULT 0, sort INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);
```

上游站点表（SK 由明文单列改为加密双列，其余照搬）：
```sql
CREATE TABLE IF NOT EXISTS ds_upstream_targets (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, base_url TEXT NOT NULL,
  sk_cipher BLOB NOT NULL, sk_nonce BLOB NOT NULL,
  threshold REAL NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0,
  contact_type TEXT NOT NULL DEFAULT '', contact TEXT NOT NULL DEFAULT '',
  invoice_type TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS ds_upstream_history (
  id INTEGER PRIMARY KEY AUTOINCREMENT, target_id INTEGER NOT NULL,
  balance REAL NOT NULL, ok INTEGER NOT NULL DEFAULT 1, err_msg TEXT,
  checked_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ds_upstream_history_target_ts
  ON ds_upstream_history(target_id, checked_at);
CREATE TABLE IF NOT EXISTS ds_upstream_daily (
  id INTEGER PRIMARY KEY AUTOINCREMENT, target_id INTEGER NOT NULL,
  date TEXT NOT NULL, open_balance REAL NOT NULL, close_balance REAL NOT NULL,
  consumed REAL NOT NULL DEFAULT 0, recharged REAL NOT NULL DEFAULT 0,
  min_balance REAL NOT NULL, UNIQUE(target_id, date)
);
```

关联系统表（照搬 portal_sites）：
```sql
CREATE TABLE IF NOT EXISTS ds_linked_sites (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, url TEXT NOT NULL,
  icon TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL
);
```

## 6. 迁移（migrate.go，启动时执行，幂等）

触发条件：新库对应表为空且旧库文件存在。流程：

1. **运营站点**：旧 station.db 的 stations 已是密文，直接读 sk_cipher/sk_nonce 原样 INSERT（BLOB 原样搬，无需重新加解密）。
2. **上游站点**：读旧 balance.db 的 balance_target（明文 sk）→ 用 OPS_SECRET_KEY 加密 → 写 ds_upstream_targets；history/daily 按新 target_id 映射搬运（先建 target 得新 id → 建 old_id→new_id 映射 → 搬 history/daily）。
3. **关联系统**：旧 portal.db 的 portal_sites 直接搬。
4. 迁移成功后旧库文件重命名为 `<ns>.db.migrated.bak`（保留备份，不删）。

幂等键：新表非空 或 存在 `.migrated.bak` 即跳过。

时序：迁移必须在 `buildDeps` 打开 datasource 库之后、`reg.Reload(...)` 之前完成（否则运营站点读不到）。

分级错误处理：
- 运营站点迁移失败 → fail fast（Deps.Stations 硬依赖，沿用现有语义）。
- 上游/关联迁移失败 → 记 error 日志，不中断启动，旧库不改名，下次重试。
- OPS_SECRET_KEY 缺失/不足 32 字节 → 沿用现有 fail fast。

## 7. Feature 组织与 API

新 feature：ID=`datasource`，Title=`数据源设置`，挂 `/f/datasource/`。

```
GET/POST/DELETE      /f/datasource/api/operate/*    ← 原 station API（含 sql-exec 开关归到此子路径）
GET/POST/PUT/DELETE  /f/datasource/api/upstream/*   ← 原 balance targets/trend/import/test
GET/POST/PUT/DELETE  /f/datasource/api/linked/*     ← 原 portal sites
GET                  /f/datasource/                 ← 单页 UI（三 Tab）
```

Jobs：`balance.poll` / `balance.daily` 由新 feature 的 `Jobs()` 返回，job 内读 ds_upstream_targets（解密 SK 查余额）。job 名保留不变，调度器无感知。

## 8. UI（ui/index.html 单页三 Tab）

- 顶部三 Tab 按钮：运营站点 / 上游站点 / 关联系统；下方内容区。
- 三块内容各自从原 index.html 迁入为一个 panel，共享页面壳（复用最近修的弹窗背景滚动锁等样式）。
- 默认激活「运营站点」Tab。
- Tab 状态用 URL hash（`#operate` / `#upstream` / `#linked`）记忆，刷新不丢。

## 9. 装配与菜单变更

- `cmd/ops-site/serve.go`：
  - features 列表移除 `stationfeat.NewFeature()`、`balance.NewFeature()`、`portal.NewFeature()`，加入 `datasource.NewFeature()`。
  - migrationsByNS 移除三个旧 NS，加入 `datasource.NS`。
  - `buildDeps`：station 库加载路径从 stationstore 切到 datasourcestore（读 ds_operate_stations → reg.Reload）；迁移在此前完成。
- `internal/shell/server/group.go`：`featureGroup` 删除 station/balance/portal 三条，新增 `"datasource": groupOps`（运维组）。

## 10. 保留 vs 删除

- 物理删除：`internal/feature/station/`、`internal/feature/balance/`、`internal/feature/portal/`。
- 物理删除：`internal/shell/stationstore/`（crypto 抽取到 datasourcestore 后）。迁移读旧 station.db 用原始 SQL + 新 crypto 解密，不依赖旧包。
- 旧库文件：保留为 `.migrated.bak`，是上游 SK 唯一明文回滚源，文档需提示。

## 11. 测试策略

testify require/assert，遵守 AGENTS.md 后端测试规范（保护真实契约，不做纯覆盖率/随机 fuzz/私有字段断言）。

1. 迁移正确性：造旧三库存量 → 迁移 → 断言新库三表记录数/字段一致；上游 SK 明文→密文后解密回原值；history/daily 按 target_id 正确映射。
2. 迁移幂等：连跑两次，第二次跳过，不重复插入。
3. SK 加解密往返：上游 SK 加密存储后 List/Get 解密等于原值。
4. CRUD 契约：operate/upstream/linked 三类增删改查行为不变（从旧 handler_test 迁移改接新 store）。
5. Registry 加载：buildDeps 从 ds_operate_stations 正确 reg.Reload，默认站点 id 正确。
6. balance job 读新库：poll job 从 ds_upstream_targets 取目标、解密 SK、写 history。

## 12. 执行顺序

1. 建 datasourcestore（store + crypto 抽取/复用 + 三表 Migrations）+ 单测。
2. 建 datasource feature 骨架（feature.go/handler.go），迁移三套 CRUD handler + balance job，改接新 store。
3. 写 migrate.go 启动迁移 + 幂等 + 旧库改名 + 测试。
4. 合并三套 UI 成单页三 Tab ui/index.html。
5. 改 serve.go（features 列表、migrationsByNS、buildDeps 加载路径）。
6. 改 group.go（featureGroup 增删）。
7. 物理删除 station/balance/portal feature 包 + stationstore 包。
8. 全量 go build + go test ./... + 人工验证三 Tab + 迁移。

## 13. 风险

- 迁移与 buildDeps 加载有先后依赖：迁移必须在 reg.Reload 之前。
- 上游 SK 一旦加密，旧 balance.db 的 `.migrated.bak` 是唯一明文回滚源。
- 三类 CRUD 合并到单 handler 后文件可能偏大，注意按 tab 拆分保持每文件聚焦（遵守 500 行/文件约束）。
