# 余额监控功能（Epic 3）

## 概述

ops-site 站点对上游 new-api 站点的用户配额进行轮询监控，三态阈值告警。

## 架构

- 后端：balancepoll cron 服务 + providerclient 路由
- 前端：/balance 页面，自动刷新
- 数据库：upstream_station / balance_threshold / balance_history

## 使用步骤

推荐全程在前端 `/balance` 页面操作：

1. **添加上游站点**：「新增站点」按钮 → 填写名称 / 类型（new-api、sub2api、rpa、kimi）/
   Base URL / 访问 token。token 明文仅在提交时传输，后端加密存入 secret_store
   （引用名 `upstream_station_token_<id>`），此后不再回显。

   各类型的取数方式与货币口径不同，接入前先看对应说明：
   - `new-api`：`/api/user/self` 的 `quota / 500000`，美元
   - `sub2api`：`/v1/usage` 官方接口，美元 → `sub2api-balance-integration.md`
   - `kimi`：Kimi 开放平台接口，人民币 → `kimi-balance-integration.md`
   - `rpa`：无官方接口的站点，CDP 浏览器抓页面，货币由 `rpa_currency` 指定
2. **验证 token**：站点行内「查询」按钮手动轮询一次（source=manual），无需等小时级 cron。
3. **配置阈值**：站点行内「阈值」按钮设置 sufficient_min / warning_min。

所有站点/阈值变更都会写入 audit_log（actor / before / after）。

<details>
<summary>兼容路径：SQLite 直接插入（不推荐，留作排障参考）</summary>

```sql
INSERT INTO upstream_station (name, type, base_url, user_token_ref, enabled)
VALUES ('华东节点', 'new-api', 'https://api-east.example.com', 'east-token', 1);

INSERT INTO secret_store (name, value)
VALUES ('east-token', '<encrypted-token>');

INSERT INTO balance_threshold (station_id, sufficient_min, warning_min)
VALUES (1, 100.0, 50.0);
```

注意：secret_store.value 必须是主密钥加密后的密文，手工插入需配合 bootstrap 工具。
</details>

## API 端点

- `GET /api/v1/balance/stations` — 获取站点列表（含最新余额快照）
- `POST /api/v1/balance/stations` — 新建站点（token 入 secret_store，写审计）
- `PUT /api/v1/balance/stations/:id` — 更新站点（token 留空不更换，写审计）
- `DELETE /api/v1/balance/stations/:id` — 删除站点（级联清理阈值与 secret，写审计）
- `POST /api/v1/balance/stations/:id/poll` — 手动单站余额查询（source=manual）
- `PUT /api/v1/balance/threshold/:id` — 更新阈值（写审计）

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
| type | TEXT NOT NULL | new-api / sub2api / rpa / kimi（空值归一为 new-api） |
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
