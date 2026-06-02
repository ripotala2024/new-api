# ops-site — AI 实施铁律

> 本文件仅作用于 `ops-site/` 子目录及其后代。在 `ops-site/` 下工作的任何 AI agent **必须**先读完本文 + `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md` 再写代码。
> 主站根 `CLAUDE.md` 仍然适用（前后端栈选型、commonGroupCol 等通用规则）；本文是 ops-site 子站的**叠加约束**。

## 必读文档（按顺序）

1. `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md` — 架构权威单一来源（1300+ 行）
2. `docs/bmad/prd/prd-ops-site-20260602/prd.md` + `addendum.md` + `.decision-log.md` — 产品需求 + 显式决策记录
3. `docs/bmad/briefs/brief-ops-site-20260602/brief.md` — 项目背景与目标
4. `ops-site/prototypes/html/*.html` — 6 张原型页面（视觉与交互**唯一**真值）
5. 根 `CLAUDE.md` — 主站通用规则

## 10 条铁律（违反 = PR 一票拒绝）

### 后端

1. **先读架构再写代码**：先读上方 5 份必读文档，再动键盘
2. **主站调用走 `internal/upstream/`**：禁止裸用 `net/http` 调主站；必经 `adminclient` / `sqlexecclient` / `providerclient` 三个包
3. **周期任务走 `cron.RegisterJob`**：禁止 `time.NewTicker` / 自起 goroutine 跑周期；所有 cron 自动落 `cron_run_history`
4. **写主站前必先 `auditor.Write`**：audit 失败 = 整体失败；顺序刚性，不许"先调主站再补审计"
5. **secret 必经 `secret.Get(name)`**：禁从 env 直读业务 secret（仅主密钥 `OPS_SITE_SECRET_KEY` 例外）
7. **表/列变更走 `migrations/`**：禁 GORM AutoMigrate 在生产；DDL 文件命名 `<UTC-timestamp>_<purpose>.sql`，顺序执行禁回退

### 前端

6. **图表走主题化包装**：禁止在 `pages/` / `features/` 直接 `import @visactor/*` / `echarts`；必经 `features/<domain>/components/charts/` 包装
8. **反馈走自定义组件**：禁止 `window.alert` / `window.confirm` / `window.prompt`；必经 `lib/notify.ts`（Toast）/ `lib/confirm.ts`（确认框）；禁止在 `pages/` / `features/` 直接 `import { toast } from 'sonner'`

### 边界

9. **prod 模式网络白名单**：`OPS_SITE_MODE=prod` 时 `OPS_SITE_MAIN_STATION_URL` 等出站目标 IP 必须落在 RFC1918 私网或 `OPS_SITE_PROD_ALLOWED_CIDRS`；启动期 fail-fast。dev 模式允许公网（远程联调）
10. **不写主站库**：ops-site 自身配置/数据 只能落 `.env` 或 ops-site 自有 SQLite（`OPS_SITE_DB_PATH`，默认 `./data/ops-site.db`）；禁止写主站 PG/MySQL；主站只读访问统一走 `internal/upstream/sqlexecclient/`（HTTP），spec 反射快照置于 `internal/schemaassert/mainstation_spec.go`

## 配置分层速查（D5.2.2）

| 维度 | 走 `.env` | 走自有 SQLite |
|---|---|---|
| 修改频次 | 极少（重启生效） | 频繁（运行时立即生效） |
| 修改人 | chb / 运维 | 操作员（Web 界面 + 审计） |
| 内容 | 主密钥 / 寻址 / 模式开关 / 限速 | 业务规则 / 阈值 / 卡片 / 告警目标 / 文案 |
| 进 git | `.env.example` 进，真实 `.env` 不进 | `./data/` 不进 git |

新配置项决策树：
```
启动期就需要？
├─ Yes → 运维机器层面？
│   ├─ Yes → .env
│   └─ No (业务级) → system_config
└─ No (运行时可调) → system_config
```

## 关键 env 变量

```env
OPS_SITE_MODE=prod                          # dev | prod；缺省 prod
OPS_SITE_PORT=3001
OPS_SITE_DB_PATH=./data/ops-site.db
OPS_SITE_ARCHIVE_DIR=./data/archive
OPS_SITE_SECRET_KEY=<≥32 byte>              # 业务 secret 加解密主密钥
OPS_SITE_MAIN_STATION_URL=https://main.internal
OPS_SITE_PROD_ALLOWED_CIDRS=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=<token>      # 仅首次启动 bootstrap
OPS_SITE_SQLEXEC_MAX_CONCURRENCY=4          # SqlExec 客户端并发上限（Story 0.3）
OPS_SITE_SQLEXEC_TIMEOUT_MS=5000            # 单次 SQL 执行超时（Story 0.3）
OPS_SITE_LOG_LEVEL=info
OPS_SITE_HTTP_TIMEOUT_MS=5000
OPS_SITE_RATE_LIMIT_PER_IP=60
OPS_SITE_CRON_FAIL_THRESHOLD=3              # 连续失败告警阈值（Story 0.5）
OPS_SITE_CRON_STRICT_THRESHOLD=false        # 严格阈值模式（Story 0.5）
OPS_SITE_CRON_JOB_DEFAULT_TIMEOUT_SEC=60   # job 超时秒数（Story 0.5）
OPS_SITE_CRON_SHUTDOWN_GRACE_SEC=30        # shutdown 等待（Story 0.5）
```

## 项目骨架速查

```
ops-site/
├── cmd/ops-site/main.go            # 启动入口，仅 wire + run
├── internal/
│   ├── config/                     # .env 加载 + 网络边界守门 (D5.2.1)
│   ├── server/                     # gin engine + middleware
│   ├── handler/<domain>/           # HTTP handler，每域一包
│   ├── service/<domain>/           # 业务服务，事务边界
│   ├── repo/opsdb/                 # 自有 SQLite (12 张表 + migrations + GORM model)
│   │                               # 注：原 repo/mainstation/ 已废弃 — 主站读取走 sqlexecclient HTTP，
│   │                               # spec 反射快照归入 internal/schemaassert/mainstation_spec.go
│   ├── upstream/{adminclient,sqlexecclient,providerclient}/
│   ├── cron/                       # CC-2 统一调度
│   ├── alert/                      # CC-4 告警分发
│   ├── audit/                      # CC-3 审计
│   ├── secret/                     # CC-5 secret 加密
│   └── schemaassert/               # W0 PoC 兜底
├── migrations/                     # 自有 SQLite DDL
├── docs/openapi.yaml               # API 文档
└── web/                            # 前端（复制主站 web/default 骨架）
```

## 12 张自有表（D1.1）

`portal_link` / `degradation_rule` / `probe_history` / `error_aggregation` / `balance_threshold` / `balance_history` / `alert_rule` / `alert_history` / `cron_run_history` / `audit_log` / `secret_store` / `system_config`

保留：90 天滚动（5 张历史表）+ `audit_log` / `secret_store` 永久。

## W0 PoC 通过门槛

任一项不达标 → W0 不算结束、W1 不允许启动：

1. **K1 schema 漂移**：12 张主站表的 `schemaassert` 比对 = 0 项 diff
2. **K2 admin API**：disable channel + 改 token 各成功一次，端到端 < 3s
3. **K3 SqlExecAPI**：4 个 SQL 模板各一次成功，错误率 0
4. **K4 cron 框架**：dummy job 跑 5 次全成功 + history 全部落库
5. **K5 告警通道**：钉钉 / 邮件 / webhook 各一条 + dedup 生效
6. **K6 鉴权**：主站登录 → ops-site → audit_log actor 落库正确

## 实施顺序

1. **W0 PoC** → chb sign-off → 进 W1
2. **W1 共享基础设施**：cron / alerter / auditor / secret / 登录转发 / OpenAPI skeleton
3. **W2-W6 六页 FR**：Portal → Channel → Dashboard → Balance → Token → ModelTest
4. **W7 硬交付验证**：chb 关主站探活 + 1 周观察 → V1 GA

## 红线总结

写代码前问自己 3 个问题：

1. 我读架构文档了吗？
2. 我违反 10 条铁律的哪一条？
3. 我修改的内容在 22 FR 的哪一条上？写不出来 = 不要写代码
