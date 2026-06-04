# 余额监控功能（Epic 3）

## 概述

ops-site 站点对上游 new-api 站点的用户配额进行轮询监控，三态阈值告警。

## 架构

- 后端：balancepoll cron 服务 + providerclient 路由
- 前端：/balance 页面，自动刷新
- 数据库：upstream_station / balance_threshold / balance_history

## 使用步骤

### 1. 添加上游站点

在 SQLite 直接插入或通过 admin UI：

```sql
INSERT INTO upstream_station (name, type, base_url, user_token_ref, enabled)
VALUES ('华东节点', 'new-api', 'https://api-east.example.com', 'east-token', 1);
```

### 2. 在 secret_store 注入 token

```sql
INSERT INTO secret_store (name, value)
VALUES ('east-token', '<encrypted-token>');
```

### 3. 配置阈值

```sql
INSERT INTO balance_threshold (station_id, sufficient_min, warning_min)
VALUES (1, 100.0, 50.0);
```

或前端 /balance 页面配置。

## API 端点

- `GET /api/v1/balance/stations` — 获取站点列表（含最新余额快照）
- `PUT /api/v1/balance/threshold/:id` — 更新阈值

## 前端路由

- `/balance` — 余额监控页面

## Cron 任务

- `balance_poll` — 每小时轮询所有已启用站点
- `balance_persistent_check` — 每 6 小时检查持续不足状态

## 状态分类规则

| 状态 | 条件 | 颜色 |
|------|------|------|
| sufficient | balance >= sufficient_min | 绿 |
| warning | warning_min <= balance < sufficient_min | 黄 |
| insufficient | balance < warning_min | 红 |

## 告警策略

- **跳变告警**（severity: high）：状态首次变为 insufficient 时触发
- **持续告警**（severity: critical）：6 小时内持续 insufficient 时触发
- **去重 key**：`balance:{station_id}:{type}`

## 数据库 Schema

### upstream_station

| 列 | 类型 | 说明 |
|----|------|------|
| id | INTEGER PK | 自增主键 |
| name | TEXT NOT NULL | 站点唯一名称 |
| type | TEXT NOT NULL | new-api / sub2api / custom |
| base_url | TEXT NOT NULL | 上游 API 根地址 |
| user_token_ref | TEXT NOT NULL | secret_store 中的 key 名 |
| enabled | INTEGER DEFAULT 1 | 是否参与轮询 |
| created_at / updated_at | DATETIME | 时间戳 |

### balance_threshold

| 列 | 类型 | 说明 |
|----|------|------|
| id | INTEGER PK | 自增主键 |
| station_id | INTEGER NOT NULL | 关联 upstream_station.id（唯一） |
| sufficient_min | REAL NOT NULL | sufficient 下限（>= 此值为绿） |
| warning_min | REAL NOT NULL | warning 下限（>= 此值为黄，< 为红） |
| created_at / updated_at | DATETIME | 时间戳 |

### balance_history

| 列 | 类型 | 说明 |
|----|------|------|
| id | INTEGER PK | 自增主键 |
| station_id | INTEGER NOT NULL | 关联 upstream_station.id |
| ts | DATETIME NOT NULL | 探测时间 |
| quota | REAL | 总配额（可 NULL） |
| used_quota | REAL | 已用配额（可 NULL） |
| balance | REAL | 当前余额（可 NULL） |
| currency | TEXT | 货币单位（可 NULL） |
| status | TEXT | sufficient / warning / insufficient（可 NULL） |
| source | TEXT NOT NULL | cron / manual |
| error_msg | TEXT | 探测失败时的错误信息（可 NULL） |
| created_at | DATETIME | 入库时间 |

## 迁移历史

| 迁移文件 | 内容 |
|----------|------|
| `20260602T000000_init_baseline.sql` | 12 张表基线（含旧 balance_threshold / balance_history schema） |
| `20260604000001_epic3_balance_schema.sql` | Epic 3：重建 balance_threshold / balance_history 为新 schema，新增 upstream_station |

## 验收清单

- [x] `upstream_station` 表可正常 CRUD
- [x] `balance_threshold` 三态判定逻辑（sufficient / warning / insufficient）
- [x] `balance_history` 记录每次轮询结果
- [x] `balancepoll.Poller.PollAll()` 遍历启用站点并落库
- [x] 跳变告警触发（status 首次变为 insufficient）
- [x] 持续不足告警触发（6h 内连续 insufficient）
- [x] 前端 `/balance` 页面渲染站点列表
- [x] 前端支持更新阈值（PUT /api/v1/balance/threshold/:id）
- [x] 所有 Go 单元测试通过（opsdb + balancepoll + providerclient）
- [x] 前端构建无报错（bun run build）
