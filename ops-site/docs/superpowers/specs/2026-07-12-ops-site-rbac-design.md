# ops-site 用户体系与角色体系设计

- 日期：2026-07-12
- 状态：待用户审查
- 作者：AI 辅助生成
- 关联铁律：ops-site `CLAUDE.md`（外壳横切改动需充分理由）、根 `CLAUDE.md` Rule 5（品牌保护）

## 1. 背景与目标

当前 ops-site 认证是**单一 admin 账号**：`.env` 配 `OPS_ADMIN_USER` / `OPS_ADMIN_PASSWORD`，登录后签 HMAC cookie（`ops_session`，12h TTL）。授权层**不存在**——凡登录即全权，能看所有 feature、跑所有受控操作。所有主站操作复用 station 绑定的同一个 SK + uid，主站侧 `sql_exec_logs` 审计的 actor 永远是服务账号，**无法追溯到具体操作人**。

本设计引入：

1. **用户体系**：env bootstrap 超管 + 本地表多用户。
2. **角色体系**：角色可配，角色对每个 feature 授予「只读 / 读写 / 无权限」。
3. **审计到人**：本地审计表记录写操作的操作人、feature、方法、路径、station、响应码。

### 成功标准

- 多人各自登录，按角色只能看到有权的菜单（feature）。
- 只读用户能看能查，不能执行写操作（增删改）；无权用户看不到该菜单。
- 每一次写操作能在本地审计表追溯到具体 ops-site 用户名。
- env bootstrap 超管永远能登录（本地库损坏/清空也不受影响），拥有全部权限 + 用户/角色/审计管理权。

### 非目标（YAGNI）

- 不做 station 维度权限（能进菜单即可操作其下所有 station）。
- 不做 feature 内部子操作级细分（只到「菜单级 + 读/写两层」）。
- 不做密码复杂度策略、改密强制踢会话、cookie 主动吊销、权限缓存。
- 不做「POST 但语义为读」的例外（如 sqltpl 查询归为写权限）。
- 用户/角色/审计管理权**不下放**，仅 bootstrap 超管可用。

## 2. 权限模型

```
用户 (ops_user) ──role_id──> 角色 (ops_role)
角色 ──ops_role_perm──> { feature_id : read | write }   (无记录 = 无权限，菜单不显示)
env bootstrap 超管 ──> 不入表，硬编码全权（所有 feature write + 用户/角色/审计管理）
```

- **读/写判定靠 HTTP method**：`GET`/`HEAD` = 读，`POST`/`PUT`/`DELETE`/`PATCH` = 写。feature 零改动（现有 feature 已遵循 GET 读、POST 写）。
- **权限每请求查库，不进 cookie**：换取「改权限即时生效」，并带来安全红利——禁用/删除用户后，其存量 cookie 虽在有效期内，但下次请求查 `ops_user` 查不到或 `status=0`，中间件直接拒绝。

## 3. 数据模型

新增 `auth` 命名空间本地 SQLite（`localstore.DB("auth", migrations)`），三张业务表 + 一张审计表。均为裸 SQL DDL（遵循 localstore 幂等迁移约定）。

### 3.1 `ops_user` — 用户

| 列 | 类型 | 说明 |
|---|---|---|
| id | INTEGER PRIMARY KEY AUTOINCREMENT | |
| username | TEXT NOT NULL UNIQUE | 登录名 |
| password_hash | TEXT NOT NULL | bcrypt 哈希 |
| role_id | INTEGER NOT NULL | 逻辑外键 → ops_role.id |
| status | INTEGER NOT NULL DEFAULT 1 | 1=启用 0=禁用 |
| created_at | INTEGER NOT NULL | unix 秒 |
| updated_at | INTEGER NOT NULL | unix 秒 |

### 3.2 `ops_role` — 角色

| 列 | 类型 | 说明 |
|---|---|---|
| id | INTEGER PRIMARY KEY AUTOINCREMENT | |
| name | TEXT NOT NULL UNIQUE | 角色名 |
| created_at | INTEGER NOT NULL | |
| updated_at | INTEGER NOT NULL | |

### 3.3 `ops_role_perm` — 角色×feature 权限

| 列 | 类型 | 说明 |
|---|---|---|
| role_id | INTEGER NOT NULL | 逻辑外键 → ops_role.id |
| feature_id | TEXT NOT NULL | feature 的 ID，如 "channel" |
| level | TEXT NOT NULL | "read" 或 "write" |
| | | UNIQUE (role_id, feature_id) |

- 无记录 = 该角色对该 feature 无权限（菜单不显示）。

### 3.4 `ops_audit` — 审计日志

| 列 | 类型 | 说明 |
|---|---|---|
| id | INTEGER PRIMARY KEY AUTOINCREMENT | |
| ts | INTEGER NOT NULL | unix 秒 |
| username | TEXT NOT NULL | 操作人（ops 用户名或 bootstrap 超管名） |
| feature_id | TEXT | 操作的 feature |
| method | TEXT NOT NULL | HTTP 方法 |
| path | TEXT NOT NULL | 请求路径 |
| station | TEXT | 从 query `?station=` 取（仅记录，不做权限） |
| status_code | INTEGER | 响应码 |

- **只记写操作**（POST/PUT/DELETE/PATCH），读操作不记（避免噪音与表膨胀）。

### 3.5 设计决定与理由

1. **不建物理外键约束**：SQLite/跨库兼容 + 本地小表，删角色的级联在代码里处理，避免 DDL 复杂度。
2. **权限「有记录才有权」**：`ops_role_perm` 无该 feature 记录即无权，`level` 只区分 read/write。
3. **bootstrap 超管完全不入表**：代码判定，全权，本地库清空也能进。
4. **密码用 bcrypt**：`golang.org/x/crypto v0.48.0` 已在 ops-site（indirect，加 bcrypt 后转 direct），无需新增模块。密码哈希绝不出现在任何 API 响应。
5. **预置「只读」默认角色**：首次建库时自动插入一个名为「只读」的角色，对当前所有 feature 授予 `read`。超管可改可删（删除仍受「关联用户」拦截约束）。目的：让超管首次进来无需先建角色即可建用户。

## 4. 鉴权与中间件流程

### 4.1 登录流程改造

`auth.Manager.LoginHandler` 的 POST 分支改为两段校验：

1. 先比对 env bootstrap 超管（`OPS_ADMIN_USER`/`OPS_ADMIN_PASSWORD`，常数时间比较，保持现状）。
2. 不匹配则查 `ops_user`：bcrypt 校验密码 + 检查 `status=1`。

cookie 签名机制（`user|exp|sig`）与 TTL（12h）不变，`user` 语义为「用户名」。**role/权限不塞进 cookie**，每请求从库查。

### 4.2 中间件分层（在现有 `gate()` 上扩展）

```
请求
 ├─ 公开放行：/login /static/                       ← 不变
 ├─ Auth.Require：校验 cookie 合法性，拿到 username   ← 不变
 └─ 【新】权限中间件：
      ├─ bootstrap 超管？ → 全权放行
      ├─ 查 ops_user(username) → role_id → ops_role_perm
      │    └─ 查不到用户 / status=0 → 302 跳 /login（存量 cookie 失效）
      ├─ 路径 /f/<id>/... :
      │    ├─ 该 feature 无权限记录 → 403
      │    ├─ GET/HEAD 且 level∈{read,write} → 放行
      │    └─ 写方法 且 level=write → 放行；否则 403
      ├─ /api/nav /api/features → 按权限过滤，只返回有权 feature
      └─ /admin/... → 仅 bootstrap 超管；非超管 403
```

### 4.3 关键决定

1. **权限每请求查库**（可加进程内缓存，YAGNI 先不做）。
2. **菜单过滤在 `/api/nav` / `/api/features`**：前端 `shell-nav.js` 已从这两接口拿导航，只读/无权用户天然看不到无权菜单，**无需改前端**。
3. **403 vs 302**：无权访问 feature 返回 403（前端提示无权限）；未登录 / 用户失效返回 302 跳登录页。
4. **fail-closed**：auth 库损坏时 bootstrap 超管仍能登（不依赖库），非 bootstrap 用户一律拒绝并记 error log。

## 5. 用户/角色/审计管理界面

做成 `/admin/` 前缀的**外壳内建页**（非 `/f/<id>/` 普通 feature、不受 `OPS_FEATURES` 开关控制），仅 bootstrap 超管可进。vanilla 内嵌 UI，遵循铁律 11/12（统一 `OpsUI` 弹窗、表单模态禁点遮罩关闭）。侧栏为 bootstrap 超管单独显示「系统管理」入口，普通用户不显示。

### 5.1 用户管理 `/admin/users`

- 列表：用户名、所属角色、状态、创建时间（不返回 password_hash）。
- 新增：用户名 + 初始密码（非空、≥6 位）+ 选角色。
- 编辑：改角色、启用/禁用、重置密码。
- 删除：`OpsUI.confirm(danger:true)`。
- bootstrap 超管自身不在列表，不可删改。
- **建用户校验**：不允许创建与 `OPS_ADMIN_USER` 同名的用户，返回明确错误。

### 5.2 角色管理 `/admin/roles`

- 列表：角色名、已授权 feature 数、关联用户数。
- 新增/编辑：角色名 + feature 权限矩阵（每个 feature 三选一单选：无权限 / 只读 / 读写）。
- **权限矩阵动态从 `opts.AllFeatures` 生成**（取 `ID()`+`Title()`），新增 feature 自动出现，无需手维护清单。
- 删除：若仍有用户关联则拦截（提示「请先移走 N 个用户」），避免孤儿用户。

### 5.3 审计查看 `/admin/audit`

- 列表：时间、操作人、feature、方法、路径、station、响应码。
- 支持按操作人 / feature / 时间范围过滤（分页），倒序展示。
- 只读页面（审计记录不可编辑/删除）。

## 6. 安全细节与边界

- **密码**：bcrypt cost 10；初始密码非空 + ≥6 位；哈希绝不出现在响应。
- **会话**：HMAC 机制与 12h TTL 不变；禁用/删除用户靠「每请求查库」即时失效，无需吊销机制；改密不主动踢会话（YAGNI）。
- **审计写入时机**：权限中间件放行写请求后、执行前记一条（含 status_code 需在响应后回填，采用包装 ResponseWriter 捕获状态码）。
- **并发**：本地 SQLite，管理操作低频，复用 localstore 连接，无需额外锁。
- **审计保留**：审计表只增不删会无限增长。通过外壳的 `jobs` 机制起一个 interval-only 清理任务，删除 `ts` 早于 90 天的记录（出错只记 log + 跳过本轮，不中断调度，遵循铁律 3）。保留天数可后续做成 env 配置，先硬编码 90 天。
- **bootstrap 边界**：env 超管名与库内用户名不可重名（建用户时校验）。
- **fail-closed**：auth 库不可用时非 bootstrap 用户一律拒绝。

## 7. 实施影响面

### 改动外壳（横切，理由：引入全站鉴权体系，属合理横切）

- `internal/shell/auth/`：新增用户/角色/审计存储层 + 权限判定 + 登录双路径。
- `internal/shell/server/server.go`：`gate()` 扩展权限中间件；`/api/nav`/`/api/features` 按权限过滤；挂 `/admin/` 内建页。
- `cmd/ops-site/serve.go`：装配时为外壳建 `auth` 命名空间库句柄并注入 server。
- `internal/shell/server/static/shell-nav.js`：为 bootstrap 超管显示「系统管理」入口（其余无改动，菜单过滤在后端）。

### 不改动

- 所有 `internal/feature/*`：feature 零改动（读/写靠 method 判定、station 靠 query，均已就绪）。
- 前端各 feature UI：菜单过滤在后端 `/api/nav` 完成。

### 新增依赖

- `golang.org/x/crypto/bcrypt`（已在 ops-site 间接依赖，转 direct）。

## 8. 待实现里程碑（供后续 plan 拆解）

1. auth 存储层（四表 DDL、CRUD、bcrypt、首次建库预置「只读」角色）。
2. 登录双路径 + 权限中间件 + 菜单过滤。
3. `/admin/` 用户/角色/审计三页（后端 + vanilla UI）。
4. 审计写入（包装 ResponseWriter 捕获状态码）+ 90 天清理 job。
5. serve.go 装配 + shell-nav 入口 + 测试（登录、权限拦截、菜单过滤、审计、bootstrap 边界、fail-closed、预置角色、清理 job）。
