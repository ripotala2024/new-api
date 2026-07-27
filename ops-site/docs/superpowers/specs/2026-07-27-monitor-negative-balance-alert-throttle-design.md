# 余额负数显示 + 报警收敛 设计文档

- 日期：2026-07-27
- 范围：ops-site `internal/feature/datasource`（余额监控 / 上游站点）+ `internal/shell/datasourcestore` + `internal/feature/alert`
- 状态：设计已批准，待实施

## 1. 背景与根因

**现象一（负数报错）**：被监控上游站点欠费时，`/api/user/self` 返回负 quota。`balance_job.go` 的 `QueryBalance` 在 `rawQuota < 0` 时直接返回 error，导致余额进不了库，余额监控页与上游站点页只能显示"采集失败"，看不到实际欠费金额。

**现象二（报警轰炸）**：上述报错走 `pollTarget` 失败分支，"采集失败告警"的发送条件是"存在历史成功记录"（`prevState != ""`）——对欠费站点恒成立，于是**每 5 分钟一条钉钉**，无任何收敛。RPA 验证码告警、登录失效告警同样每轮必发。仅"余额跌破阈值"告警有 ok→below 边沿去重。

两个现象同源：负数被当异常拒绝 → 每轮都是失败 → 失败告警无收敛。

## 2. 需求决策记录

| 决策点 | 结论 |
|---|---|
| 收敛节奏 | 第 1 次立即；第 2 次距上次发送 ≥5 分钟；第 3 次距上次发送 ≥30 分钟；此后静默 |
| "处理"定义 | 条件消失自动重置 **加** 页面人工"确认静默"按钮，两者都要 |
| 收敛范围 | 余额跌破 / 采集失败 / RPA 验证码 / RPA 登录失效 4 类统一收敛，按 (站点, 告警类型) 维度 |
| 状态机位置 | datasource 业务层 + SQLite 库表持久化（方案 B），ack 重启不丢 |

## 3. 设计

### 3.1 负余额显示修复

**后端 `balance_job.go` `QueryBalance`**：
- 删除 `rawQuota < 0` 报错分支。
- 防异常校验改为对称限幅：`|float64(rawQuota)| > maxRawQuota` 才报错（防上游返回异常数据，正负同权）。
- 负 quota 正常换算（quota=-5000000 → -10 USD），照常写 history、进趋势与日聚合。

**语义保持不变**：
- `StateOf` 不改：threshold>0 时负余额必然 below；threshold<=0 保持"0=不告警"。
- `ComputeConsume` 不改：差值分解天然支持负值序列（-5 → -8 记 3 消耗）。

**前端 `monitor.html`**：
- `:175` `money`、`:211` `m` 两个格式化函数改为 `v==null ? '—' : '$'+v.toFixed(2)`，0 与负数如实显示（修复 0 显示 '—'、负数显示 '—' 的瑕疵）。
- `:179` 行余额颜色：`balance < 0` 恒用 `bal-warn` 红色（threshold=0 未配告警时欠费也要显眼）。
- 展开面板"余额跑道"：余额 ≤ 0 显示"已欠费"，不算剩余天数。

`upstream.html` 连接测试对负数天然兼容，不改。RPA 抓取路径无负数拒绝逻辑，不改。

### 3.2 收敛状态机

**新表 `alert_state`**（datasource 命名空间 SQLite，经 `Feature.Migrations()` 追加建表，铁律 4）：

```sql
CREATE TABLE IF NOT EXISTS alert_state (
  target_id  INTEGER NOT NULL,
  alert_type TEXT    NOT NULL,  -- balance | query_failed | captcha | auth_expired
  first_at   INTEGER NOT NULL,  -- 本轮首报时刻（秒）
  last_at    INTEGER NOT NULL,  -- 最近一次实际发送时刻（秒）
  sent_count INTEGER NOT NULL,  -- 已发送次数 1..3
  acked      INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (target_id, alert_type)
);
```

**门控三操作**（datasource 包内 `alertGate`，`datasourcestore` 提供行级读写）：

- `Allow(targetID, type, now) (ok bool, seq int)`：
  - 无记录 → 建记录 `sent_count=1, first_at=last_at=now`，放行（第 1 报）。
  - `acked=1` 或 `sent_count>=3` → 拦截。
  - `sent_count=1` 且 `now-last_at >= 300` → 更新 `sent_count=2, last_at=now`，放行（第 2 报）。
  - `sent_count=2` 且 `now-last_at >= 1800` → 更新 `sent_count=3, last_at=now`，放行（第 3 报）。
  - 其余拦截。计时基准 = 距上一次实际发送的间隔（T0 → ≥T0+5m → ≥前次+30m），5 分钟轮询下自然对齐轮询点。
- `Resolve(targetID, type)`：删除记录 = 条件消失自动重置，下次触发重新走 1→2→3。
- `Ack(targetID)`：该站点全部活跃告警 `acked=1`，提前静默；记录仍由 Resolve 在条件消失时清除。

**`pollTarget` 四个发送点全部改走门控**：
- 失败分支：验证码 → `Allow(id, "captcha")`；登录失效 → `Allow(id, "auth_expired")`；通用失败 → `Allow(id, "query_failed")`（保留现有"从未成功过的新站点不发失败告警"前置条件）。
- 成功分支：先 `Resolve` 三类失败告警（采集恢复 = 条件消失）；`state=ok` → `Resolve(balance)`；`state=below` → `Allow(id, "balance")` 决定发不发。

**有意的行为变化**（已获批准）：
1. 余额告警从"ok→below 边沿只报 1 次"变为"below 持续期最多报 3 次（1 → +5m → +30m）"。
2. 新站点首采即 below 会立即告警（现状因无 prev 记录不报）。`ShouldAlert` 函数删除，gate 的"无记录=首报"承担边沿检测；`TestStateOfAndShouldAlert` 相应改造。

**告警文案**：4 类 Markdown 尾部追加第 N 报标注（`alert` 包函数追加尾注参数或新增包装），如：`> 第 2/3 次提醒，此后静默至恢复或人工确认。`

### 3.3 ack 交互与 API

- `POST /api/monitor/ack/{id}`：调 `Ack(targetID)`，返回 `{ok:true}`。挂在 datasource feature 现有路由组。
- 列表接口 `upstreamHandler.List` 每行带出活跃告警摘要：`alerts: [{type, sent_count, acked, last_at}]`，一次查询带出，监控页零额外请求。
- `monitor.html`：行上有活跃未确认告警 → 显示「🔕 确认静默」按钮，经 `window.OpsUI.confirm` 二次确认（铁律 11，禁原生 confirm）；已确认 → 灰色"已确认"标；操作后就地刷新。

### 3.4 错误处理

- gate 读写 SQLite 失败：记 log 后**放行发送**（宁可多报不可漏报），不中断轮询。
- ack API 对不存在的站点 ID 返回 404；无活跃告警时 ack 为幂等空操作。
- job 内告警发送失败照旧仅 `logger.Warn`，不影响采集主流程（铁律 3：job 出错只记 log + 跳过本轮）。

## 4. 测试计划

testify + 表驱动（项目测试规范）：

1. **gate 单测**：首报立即放行 / 5 分钟门槛前拦后放 / 30 分钟门槛前拦后放 / 3 次封顶 / ack 拦截 / Resolve 后重新首报。注入 `nowFunc` 控制时钟。
2. **QueryBalance**：负 quota → 返回负余额且无错（回归主目标）；越界负数（<-maxRawQuota）仍报错。
3. **pollTarget 集成**（spy notify）：below 持续 10 轮只发 3 条且间隔符合门槛；恢复 ok 再跌破 → 重新三报；失败→成功 → 失败类告警被 Resolve。
4. **ComputeConsume** 负值序列回归。
5. ack API handler 测试：ack 后 Allow 拦截、List 返回 acked 状态。

## 5. 改动面清单

| 文件 | 动作 |
|---|---|
| `internal/feature/datasource/balance_job.go` | QueryBalance 负数放行；pollTarget 接入 gate；删 ShouldAlert |
| `internal/feature/datasource/alert_gate.go`（新） | Allow / Resolve / Ack 门控逻辑 |
| `internal/shell/datasourcestore/`（新增 alert_state 读写） | 表 CRUD + Migrations 追加 DDL |
| `internal/feature/datasource/upstream_handler.go` | List 带 alerts 摘要；ack 路由 |
| `internal/feature/alert/alert.go` | Markdown 第 N 报尾注 |
| `internal/feature/datasource/ui/monitor.html` | 格式化修复、负数红显、欠费跑道、ack 按钮 |
| 对应 `*_test.go` | 见测试计划 |

预估：后端 ~300 行 + 前端 ~60 行 + 测试 ~250 行。
