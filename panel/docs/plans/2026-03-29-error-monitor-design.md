# Panel 错误监控大盘设计文档

> 日期：2026-03-29
> 状态：设计阶段

## 1. 概述

在 Panel 工程中新增一个"错误监控"页面，从旁路监测 new-api 的错误日志。核心能力：

- 错误日志分级展示（1/2/3 级）
- 智能告警（根据值班状态自动调整告警方式）
- 监控大盘（实时错误流 + 统计趋势）

## 2. 架构决策

| 决策项 | 选择 | 理由 |
|--------|------|------|
| 数据来源 | 直连 new-api 的 PostgreSQL | 最简单，`logs` 表结构完善，纯旁路不侵入 |
| 监控方式 | 后端定时轮询（30 秒） | 对运维告警延迟可接受，无需改 new-api |
| Panel 存储 | SQLite | 轻量独立，挂 PV 即可，不依赖外部数据库 |
| 通知发送 | 复用 new-api 通知系统 | 读取 new-api 数据库中的通知配置，调用同款逻辑发送 |
| 前端实时推送 | WebSocket | Panel 后端推送新错误到前端，无需手动刷新 |

## 3. 数据层设计

### 3.1 数据源：new-api `logs` 表（只读）

查询条件：`type = 5`（错误日志），读取字段：

- `id`, `created_at` — 定位和去重
- `channel_id`, `channel_name` — 通道信息
- `model_name` — 模型
- `token_name`, `username`, `group` — 用户信息
- `content` — 错误描述
- `other` — JSON 字段，包含 `error_type`、`error_code`、`status_code`、`admin_info` 等

轮询策略：每 30 秒查询 `id > last_seen_id` 的新记录。

### 3.2 Panel SQLite 表

#### `alert_rules` — 告警规则配置

```sql
CREATE TABLE alert_rules (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    error_code TEXT NOT NULL,          -- 错误码（如 invalid_api_key）
    error_type TEXT,                   -- 错误类型（如 channel:*）
    status_code INTEGER,              -- HTTP 状态码
    keyword TEXT,                     -- 关键词匹配
    level INTEGER NOT NULL DEFAULT 3, -- 分级：1/2/3
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

#### `duty_config` — 值班配置

```sql
CREATE TABLE duty_config (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    manual_override INTEGER DEFAULT 0,    -- 手动覆盖：0=未覆盖, 1=强制有人, 2=强制无人
    work_start TEXT DEFAULT '09:00',      -- 工作时间开始
    work_end TEXT DEFAULT '18:00',        -- 工作时间结束
    work_days TEXT DEFAULT '1,2,3,4,5',   -- 工作日（1=周一）
    timezone TEXT DEFAULT 'Asia/Shanghai',
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

#### `alert_history` — 告警发送记录

```sql
CREATE TABLE alert_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    log_id INTEGER NOT NULL,           -- 对应 new-api logs.id
    channel_id INTEGER,
    error_code TEXT,
    level INTEGER NOT NULL,
    notify_type TEXT,                   -- 发送方式：email/sms/dingtalk 等
    status TEXT DEFAULT 'sent',        -- sent/failed/merged
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

#### `alert_throttle` — 防骚扰状态

```sql
CREATE TABLE alert_throttle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    throttle_key TEXT NOT NULL UNIQUE,  -- channel_id:error_code 组合
    last_alert_at DATETIME NOT NULL,
    count_in_window INTEGER DEFAULT 1,
    window_start DATETIME NOT NULL
);
```

## 4. 错误分级引擎

### 4.1 分级规则

**1级（紧急）：**

| 分类 | 匹配条件 |
|------|---------|
| AutoBan 错误码 | `invalid_api_key`, `account_deactivated`, `billing_not_active`, `Arrearage` |
| AutoBan 错误类型 | `insufficient_quota`, `authentication_error`, `permission_error`, `forbidden` |
| AutoBan 关键词 | `credit balance too low`, `organization disabled`, `exceeded current quota`, `not authorized` |
| 不可重试断连 | HTTP 504, 524 |
| 频率升级 | 同一通道 5 分钟内 2 级错误 ≥ 10 次 |

**2级（需及时关注）：**

| 分类 | 匹配条件 |
|------|---------|
| 可重试 5xx | HTTP 500, 501, 502, 503, 505-523, 525-599 |
| 上游请求失败 | `do_request_failed`, `empty_response`, `bad_response`, `bad_response_body` |
| 响应超时 | `channel:response_time_exceeded` |
| 响应异常 | `bad_response_status_code`, `read_response_body_failed` |

**3级（低优先级）：**

| 分类 | 匹配条件 |
|------|---------|
| 用户侧错误 | `invalid_request`, `sensitive_words_detected`, `prompt_blocked` |
| 格式问题 | `convert_request_failed`, `bad_request_body`, `read_request_body_failed` |
| 用户配额 | `insufficient_user_quota` |

### 4.2 分级优先级

1. 先查 `alert_rules` 表中的自定义规则（管理员可覆盖默认分级）
2. 再按上述默认规则匹配
3. 未匹配到的错误默认为 3 级

### 4.3 频率升级机制

- 统计窗口：5 分钟（可配置）
- 升级阈值：同一通道 2 级错误累计 ≥ 10 次（可配置）
- 升级后该通道后续错误视为 1 级，直到窗口重置

## 5. 告警与值班机制

### 5.1 值班状态判断（优先级从高到低）

1. **手动覆盖** — `duty_config.manual_override`：强制有人(1) / 强制无人(2)
2. **时间段规则** — 当前时间在 `work_start ~ work_end` 且为 `work_days` 中的工作日
3. **兜底** — 视为无人值班

### 5.2 告警策略

| 级别 | 有人值班 | 无人值班 |
|------|---------|---------|
| 1级 | 邮件 + 页面弹窗 + 声音 | 短信 + 邮件 + 页面弹窗 |
| 2级 | 页面高亮显示 | 页面高亮 + 邮件 |
| 3级 | 页面正常显示 | 页面正常显示 |

### 5.3 防骚扰机制

- **告警间隔**：同一通道同一错误码，最少间隔 5 分钟（可配置）
- **频率上限**：1 级告警每小时最多 N 条短信/邮件（可配置，默认 10）
- **告警合并**：短时间内（如 1 分钟）同类错误合并为一条通知，附带错误计数

### 5.4 通知发送

- 读取 new-api 数据库 `options` 表中的通知配置（SMTP、钉钉 Webhook、微信等）
- 复用 new-api 的通知发送逻辑（邮件、钉钉、微信、Telegram、Webhook、Gotify）
- 告警发送记录写入 Panel SQLite 的 `alert_history` 表

## 6. 前端监控大盘

### 6.1 页面布局

```
┌─────────────────────────────────────────────────────────┐
│  [值班状态灯 🟢] [手动切换]              [告警配置 ⚙️]   │
├──────────┬──────────┬──────────┬────────────────────────┤
│  1级错误  │  2级错误  │  3级错误  │                        │
│  🔴 3     │  🟠 27   │  ⚪ 142  │   近24小时趋势折线图     │
│  近1小时   │  近1小时  │  近1小时  │                        │
├──────────┴──────────┴──────────┴────────────────────────┤
│  筛选栏：[级别 ▼] [通道 ▼] [时间范围 ▼] [搜索...]       │
├─────────────────────────────────────────────────────────┤
│  时间         级别   错误码              通道    模型     │
│  14:32:01    🔴 1   invalid_api_key     GPT-4o  gpt-4o  │
│  14:31:45    🟠 2   bad_response        Claude  claude  │
│  14:31:12    ⚪ 3   invalid_request     —       —       │
│  ...                                                     │
│  [点击展开 → 完整错误详情、request_id、admin_info]       │
└─────────────────────────────────────────────────────────┘
```

### 6.2 交互细节

- **实时推送**：WebSocket 连接 Panel 后端，新错误自动插入列表顶部
- **声音提醒**：1 级错误到达时播放告警音（可静音）
- **弹窗通知**：1 级错误触发浏览器 Notification API 弹窗
- **展开详情**：点击错误行展开，显示完整 `other` JSON 字段内容
- **筛选**：支持按级别、通道、模型、时间范围组合筛选

### 6.3 告警配置页面

独立页面或侧边抽屉，包含：

- **分级规则管理**：查看/编辑/新增错误码与级别的映射
- **值班时间段配置**：工作日、起止时间、时区
- **防骚扰参数**：告警间隔、频率上限
- **频率升级阈值**：窗口时长、触发次数

## 7. 后端模块划分

```
panel/internal/
├── monitor/
│   ├── poller.go          — 轮询 new-api 数据库，拉取新错误日志
│   ├── classifier.go      — 错误分级引擎
│   ├── alerter.go         — 告警判断 + 发送（含防骚扰、合并）
│   ├── duty.go            — 值班状态判断
│   ├── notifier.go        — 通知发送（复用 new-api 通知配置）
│   └── websocket.go       — WebSocket 推送给前端
├── handler/
│   ├── monitor.go         — 监控页面 API（错误列表、统计、筛选）
│   ├── alert_config.go    — 告警配置 CRUD API
│   └── duty.go            — 值班状态 API
└── store/
    └── sqlite.go          — SQLite 初始化 + 数据访问层
```

## 8. API 端点

```
GET    /api/monitor/errors          — 错误列表（分页、筛选）
GET    /api/monitor/stats           — 统计概览（各级别计数、趋势数据）
WS     /api/monitor/ws              — WebSocket 实时推送

GET    /api/monitor/duty            — 获取值班状态和配置
PUT    /api/monitor/duty            — 更新值班配置
POST   /api/monitor/duty/override   — 手动切换值班状态

GET    /api/monitor/rules           — 获取告警规则列表
POST   /api/monitor/rules           — 新增告警规则
PUT    /api/monitor/rules/:id       — 更新告警规则
DELETE /api/monitor/rules/:id       — 删除告警规则

GET    /api/monitor/alerts          — 告警发送历史
```

## 9. 配置项

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `NEWAPI_DB_DSN` | — | new-api PostgreSQL 连接串（只读） |
| `MONITOR_POLL_INTERVAL` | `30s` | 轮询间隔 |
| `MONITOR_SQLITE_PATH` | `/data/monitor.db` | SQLite 文件路径 |
| `ALERT_THROTTLE_INTERVAL` | `5m` | 同类告警最小间隔 |
| `ALERT_HOURLY_LIMIT` | `10` | 每小时最大告警数 |
| `FREQUENCY_UPGRADE_WINDOW` | `5m` | 频率升级统计窗口 |
| `FREQUENCY_UPGRADE_THRESHOLD` | `10` | 频率升级触发次数 |

## 10. 前端新增文件

```
panel/web/src/
├── pages/
│   ├── Monitor.tsx            — 监控大盘主页面
│   └── AlertConfig.tsx        — 告警配置页面
├── components/monitor/
│   ├── ErrorStatsBar.tsx      — 顶部统计卡片（1/2/3 级计数）
│   ├── ErrorTrendChart.tsx    — 24 小时趋势折线图
│   ├── ErrorList.tsx          — 错误流列表（含展开详情）
│   ├── ErrorFilter.tsx        — 筛选栏
│   ├── DutySwitch.tsx         — 值班状态指示灯 + 手动切换
│   └── AlertSound.tsx         — 告警声音控制
└── hooks/
    └── useMonitorWS.tsx       — WebSocket 连接 hook
```

## 11. 依赖项

### 后端

- `github.com/lib/pq` 或 `pgx` — 连接 new-api PostgreSQL（只读）
- `github.com/mattn/go-sqlite3` — Panel 本地 SQLite
- `github.com/gorilla/websocket` — WebSocket 推送

### 前端

- `recharts` 或 `@visactor/vchart` — 趋势图（Semi Design 生态优先用 VChart）
- 其余复用 Panel 已有依赖（React、Semi UI、Vite）

## 12. 风险与注意事项

1. **数据库连接安全** — Panel 连 new-api PG 必须用只读账号，避免误写
2. **轮询性能** — `logs` 表数据量大时，确保 `id > last_seen_id` 查询走索引（`id` 是主键，天然有索引）
3. **通知配置读取** — new-api 的 `options` 表结构可能变化，需要做好兼容
4. **SQLite 并发** — Panel 单实例部署，SQLite 并发写入不是问题；如果未来多副本需要换存储
5. **时区处理** — 值班时间判断、错误时间展示统一用 `Asia/Shanghai`，配置可调
