# tokenaggr 管理员调整令牌额度 — quickplan

> 路径：Bounded（aib A · 内置计划模式）。设计已于对话中获批，本文只记「做什么 / 改哪些文件 / 验证方式」。

## 做什么

ops-site 令牌归集页（`/f/tokenaggr/`）详情滑窗内新增「额度调整」区：管理员按**金额**增加/扣减某令牌额度，二次确认后落审计。

已定决策（对话中拍板）：

| 决策点 | 结论 |
|---|---|
| 主站写通道 | 复用现有 `PUT /api/token/all` 覆写端点，零主站改动 |
| 读字段方式 | 复用 `TokenSearch`，补解析缺失字段后按 ID 精确匹配 |
| 扣减下限 | 减至 < 0 报错拒绝，提示当前余额 |
| 审计落点 | 扩 ops-site `ops_audit` 加 `detail` 列 |

## 关键风险与对策

**1. 覆写会打成零值的字段（本次最易出事处）**

`decodeTokenPage`（`client.go:616`）当前不解析 6 个可写字段，而主站 `UpdateTokenAdmin`（`controller/token.go:683-699`）会把请求体字段全量覆盖到 `cleanToken`：

| 字段 | 覆写后果 |
|---|---|
| `groups` | 多分组令牌降级单分组，路由优先级丢失 |
| `smart_route_enabled` | 智能路由关闭，跨组降级重试失效 |
| `cross_group_retry` | auto 分组跨组重试失效 |
| `channel_route_enabled` / `channel_route_id` | 定向渠道路由丢失 |
| `dept_id` | 令牌脱离部门，部门额度统计错乱 |

对策：补齐解析 → 完整回填 → 只改 `remain_quota`。核心回归用例锁这一点。

**2. read-modify-write 竞态（已知残余风险，不隐瞒）**

调整期间该令牌若有消费，消费扣减会被覆写抹掉。收窄措施：读到写之间无额外网络往返；审计 `detail` 同时记 `before_quota` / `after_quota` 供事后对账。该风险写入代码注释 + CHANGELOG。

**3. 碰横切外壳（需理由）**

`shell.Deps`（`feature.go:33`）无审计入口、无当前登录用户。审计粒度需求要求 feature 能自写带 detail 的审计 → 需扩 `Deps`。这是铁律「改外壳要有充分理由」的例外，理由即审计粒度。

## 改哪些文件

### 后端

**`internal/shell/upstream/upstream.go`**
- `TokenRow` 补 6 字段：`Groups`、`SmartRouteEnabled`、`CrossGroupRetry`、`ChannelRouteEnabled`、`ChannelRouteID`、`DeptID`
- `Upstream` 接口加 2 方法：
  - `TokenGetByID(ctx, id int64) (TokenRow, error)`
  - `TokenUpdateQuota(ctx, row TokenRow, newQuota int64) error`

**`internal/shell/upstream/client.go`**
- `decodeTokenPage` 补解析上述 6 字段
- `TokenGetByID`：走 `TokenSearch` 翻页定位并精确匹配 `ID`；未命中回 `UpstreamError{Code:"not_found"}`
- `TokenUpdateQuota`：按 `row` 完整构造 PUT body，仅 `remain_quota` 换成 `newQuota`

**`internal/shell/authz/migrations.go`**
- `Migrations()` 尾部追加 `ALTER TABLE ops_audit ADD COLUMN detail TEXT`（`localstore.go:48` 已容忍 duplicate column，天然幂等）

**`internal/shell/authz/audit.go`**
- `AuditEntry` 加 `Detail string`；`WriteAudit` / `ListAudit` 带上该列（旧行 `detail` 为 NULL，扫描用 `sql.NullString` 归一化空串）

**`internal/shell/feature.go`**
- `Deps` 加 `Audit func(featureID, detail string, r *http.Request)`（nil 安全，feature 侧判空后调用）

**`cmd/ops-site/serve.go`**
- 装配 `Deps.Audit`：闭包内取 `currentUser` + 写 `authzStore.WriteAudit`。注意 `authzStore` 当前在 `buildDeps` 之后构造，需调整顺序或用后置注入（倾向后者：`deps.Audit` 在 `authzStore` 就绪后赋值，避免打乱既有初始化次序）

**`internal/shell/server/admin.go` + `admin_ui.html`**
- 审计表加「详情」列，渲染 `detail` JSON

### tokenaggr feature

**`types.go`** — 请求/响应 DTO：`QuotaDeltaReq{TokenID, DeltaAmount, Direction}`、`QuotaDeltaResp{BeforeQuota, AfterQuota, DeltaQuota, ...}`

**`handler.go`** — `QuotaDelta` handler：
1. 解析 body，`delta_amount <= 0` 拒绝
2. `TokenGetByID` 读完整行
3. `unlimited_quota == true` 拒绝
4. `CurrencyConfig` → `DisplayToQuota` 换算（后端二次换算，不信前端算的 quota）；TOKENS 模式按 quota 整数处理
5. 上限校验：跟随主站 `1000000000 * QuotaPerUnit`（`controller/token.go:635`）
6. 扣减致负拒绝，错误信息带当前余额金额展示
7. `TokenUpdateQuota` 写主站
8. 成功后 `deps.Audit` 写 detail

**`feature.go`** — 挂 `POST /api/quota-delta`；`Mount` 存下 `deps.Audit`

**`ui/index.html`** — 详情滑窗底部「额度调整」区：金额输入 + 增加/扣减按钮（带 `data-ops-write`）+ 实时「调整后预计余额」；点击走 `OpsUI.confirm({danger:true})`，文案含令牌名/方向/金额/前后余额；成功 `OpsUI.toast` + `load()` 刷表；`openDetail` 末尾调 `OpsPerm.applyReadonly('#detailBody')` 让 read 级账号自动禁用

**`CHANGELOG.md`** — 记录功能 + 竞态已知限制

## 验证方式

### 单测

- `upstream/client_test.go`
  - `decodeTokenPage` 解析含 `groups` 非空、`smart_route_enabled=true` 的行
  - **核心回归**：`TokenUpdateQuota` 构造的 PUT body 必须含全部 6 字段原值 + 正确 `remain_quota`
  - `TokenGetByID` 未命中回 `not_found`
- `tokenaggr/handler_test.go`
  - `delta=0` / 负数拒绝
  - `unlimited_quota` 令牌拒绝
  - 扣减超额拒绝且错误含余额
  - CNY / TOKENS 两种模式换算正确
  - 成功路径写审计且 detail 含 before/after
  - `Deps.Audit` 为 nil 时不 panic
- `authz/audit_test.go`
  - `detail` 读写往返
  - 旧库（无 detail 列）ALTER 后可读，旧行 detail 为空串

### 构建 + 回归

```
cd ops-site && go build ./... && go test ./...
```

`ops-site` 是独立 module，主站零改动，故不需跑主站测试。

### 真实验收

`./ops-dev.sh up ops` 起本地环境（见记忆 opssite-dev-startup），登录后进令牌归集页，对测试令牌做一次 +1 元 / -1 元，核对：
- 主站令牌额度变化正确
- `groups` / `smart_route_enabled` 等字段未被清零（重点核对多分组令牌）
- `/admin/` 审计页能看到带金额详情的记录

## 不做（YAGNI）

- 不做批量调整（需求未提）
- 不做调整历史独立页面（审计页已够）
- 不改主站任何代码
- 不做主站细粒度审计埋点（已选定只扩 ops-site 审计表）
