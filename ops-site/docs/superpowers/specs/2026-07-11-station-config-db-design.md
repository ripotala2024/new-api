# 站点配置与凭据入库 + ops-dev 缺省启动改造 — 设计

日期：2026-07-11
状态：已批准设计，待写实施计划

## 背景与目标

架构调整后，ops-site 的开发/调试方式变化：

1. `ops-dev` 缺省只启动 ops-site，不再关联启动本地 new-api（main-backend/main-frontend）。
2. ops-site 与上游各站通讯全部走「管理员系统访问令牌」；站点配置 + 凭据从
   `stations.yaml` + `.env(OPS_SK_*)` 迁入 ops-site 本地 DB。

DB 为唯一真源，**不做 yaml/env 迁移导入**（全新空表，运维手填三站：北京业务站 / 国内主站 / 国际主站）。
凭据 AES-GCM 加密落库，配置改动热重载生效。

## 现状（调研结论）

- 通讯链路已存在：`stations.yaml`（id/name/base_url/sk_env/uid）+ `.env(OPS_SK_*)`
  在启动期一次性经 `config.Load` → `station.Registry` → `upstream.NewClient` 装配。
- 上游请求头：`Authorization: Bearer <sk>` + `New-Api-User: <uid>`。
- 日志/渠道拉取已实现：report/dashboard 走主站 `/api/sql/exec` 模板
  （`report.error_logs_recent`、`dashboard.*`、`channels_list_all`），
  渠道启停走 `DisableChannel`/`EnableChannel`。
- **凭据类型硬约束**：主站 `/api/sql/*` 挂 `AdminAuth()` + `SqlIPWhitelist()`。
  `AdminAuth` 校验的 `Authorization` 是「系统访问令牌」（`model.ValidateAccessToken`，
  角色须 ≥ 管理员），不是渠道分发用的普通 API key。用错类型 401。
- `station.Registry` 当前是启动期静态注入，无运行期增删/重载。
- `localstore` 已是成熟本地存储：按命名空间(ns)分库 SQLite、幂等 DDL 迁移。
- ops-site 有自有 session 登录（`internal/shell/auth`）。

### 主站 SqlIPWhitelist 设置位置

- 存储：`setting/system_setting/sql_exec.go` 包级变量，由 `model.updateOptionMap` sync。
- 值来源：系统设置 option `SqlExecEnabled`(bool) + `SqlExecGlobalAllowedIPs`(CSV/CIDR)。
- 前端入口：`web/classic/src/components/settings/SystemSetting.jsx`。
- 校验：取 `c.ClientIP()` 判断是否落在 CIDR 列表；**空列表 = 全拒**。
- 属跨站运维配置（每个上游主站各设一次），不在 ops-site 代码范围，列为前置条件。

## 决策汇总

| 决策点 | 选择 |
|--------|------|
| 配置源模型 | DB 唯一源；不做 yaml/env 迁移导入（空表手填） |
| 凭据落库 | AES-GCM 加密存 |
| 加密密钥 | 新增独立 `OPS_SECRET_KEY`（与会话密钥解耦） |
| 生效方式 | 热重载（写操作后 `Registry.Reload`，无需重启） |
| API 鉴权 | ops-site 自有 session 鉴权（`internal/shell/auth`） |
| 概念拆分 | 「数据源站点」与「关联系统」彻底分开，各自独立 feature |
| portal 存储 | portal 也从 yaml 迁 DB，但**无凭据、明文存**（本就无秘密） |
| 交互 | SK「保持不变/更换令牌」分段；新增/编辑均带「连通测试」 |

## 两个概念的边界（原型确认）

经原型澄清，ops-site 里存在两个**根本不同**的「站点」概念，必须彻底分开，不可合并：

### 概念 A —— 数据源站点（本设计主体，新建 feature `station`）
- 本质：ops-site 抓日志/告警/渠道/报表的**上游主站**，经 `/api/sql` 拉数据。
- 必备：base_url + **管理员系统访问令牌(SK，AES 加密)** + uid。
- 已在用：渠道/报表/仪表盘页顶部「站点下拉」选的就是它（`station.Registry`）。
- 导航名「数据源站点」，归「配置」分组。

### 概念 B —— 关联系统（现有 feature `portal`，本次仅迁存储）
- 本质：纯 **iframe/跳转书签**，填任意 URL，iframe 嵌入或新窗口打开，只为快速跳转。
- 字段：name / url / icon / sort。**无令牌、不抓数据**。
- 目标站的二次登录（用户名密码）由运维手动输入，**ops-site 不存不管任何凭据**。
- 本次改造：存储从 `portal.yaml` 迁到 localstore DB（与 station 一致的存储层），
  但**明文存**（无秘密可加密），CRUD/UI 行为不变。

## 架构

```
[运行期] ops-site 页面/API ──增删改──▶ localstore ns="station"(SK 密文)
                                          │ Reload
                                          ▼
                                  station.Registry(内存快照,含明文SK)
                                          │ Get(id)
                                          ▼
             upstream.NewClient(base_url, SK, uid) → Bearer + New-Api-User → 主站 /api/sql
```

分层归属（均属 shell，不塞 feature）：

- `internal/shell/stationstore`（新）：DB CRUD + AES-GCM 加解密。
- `internal/shell/station`：`Registry` 增 `Reload`，读方法加锁。
- shell 根级 HTTP handler：3 个 admin API，挂 auth 中间件。
- ops-site web：站点管理页。

## 数据模型

localstore 命名空间 `station`，单表（幂等 DDL，登记进 `featureMigrations()`）：

```sql
CREATE TABLE IF NOT EXISTS stations (
  id          TEXT PRIMARY KEY,
  name        TEXT NOT NULL,
  base_url    TEXT NOT NULL,
  uid         INTEGER NOT NULL,
  sk_cipher   BLOB NOT NULL,
  sk_nonce    BLOB NOT NULL,
  is_default  INTEGER NOT NULL DEFAULT 0,
  sort        INTEGER NOT NULL DEFAULT 0,
  updated_at  INTEGER NOT NULL
);
```

## 组件

### stationstore（新包）

- `List() ([]Station, error)`：解密 SK，按 sort 返回。
- `Get(id) (Station, bool, error)`
- `Upsert(s Station) error`：加密 SK 写入；`is_default=1` 时清其他站默认位。
- `Delete(id) error`
- `crypto`：`seal(plaintext)→(cipher,nonce)` / `open(cipher,nonce)→plaintext`，
  AES-GCM，密钥从 `OPS_SECRET_KEY` 派生；每条独立 nonce。

### Registry 改造（internal/shell/station）

- 新增 `Reload(stations []Station)`：加锁替换内存快照(`stations`/`byID`/`defaultID`)。
- 现有 `Get`/`Default`/`All` 加读锁。
- 启动时 `stationstore.List()` → `Reload`；空表则空 registry（不报错）。

### HTTP API（shell 根级，ops-site session 鉴权）

- `GET  /api/admin/stations`：列表，SK **脱敏**（只回 `sk_masked`，绝不回明文）。
- `POST /api/admin/stations`：新增/更新。
  - SK 字段语义：**留空 = 保持原令牌**（不覆盖），非空 = 更换为新令牌。
- `DELETE /api/admin/stations/:id`
- `POST /api/admin/stations/:id/test`（或对未保存表单传 base_url+sk+uid 做即席测试）：
  **连通测试** —— 向上游发一次轻量 `/api/sql` 探测，验证 base_url 可达 + 令牌有效
  + 出口 IP 在上游白名单，回 `{ok, latency_ms, message}`。
- 写操作成功后调 `Registry.Reload()` → 热重载生效。
- 现有只读 `GET /api/stations`（下拉，不泄露 SK/base_url）保持不变。

### portal 迁 DB（概念 B）

- 新增 localstore ns `portal`，表 `portal_sites(id, name, url, icon, sort, updated_at)`，**无凭据字段、明文**。
- `internal/feature/portal` 存储层从读写 `portal.yaml` 改为读写该表；CRUD API 与 UI 行为保持不变。
- 与 station 是两张独立表、两个独立 feature，互不依赖。

### serve.go 装配改动

- `buildDeps` 去掉 `cfg.Stations` 装配，改注入 `stationstore` + 启动首次 `Reload`。
- `upstreamFor(id)` 仍从 `reg` 取（reg 已为热重载态），client 本身不改。

### 前端「数据源站点」页（ops-site web，新 feature ui）

- 导航：「配置」分组新增「数据源站点」项（feature id `station`），复用 `shell.css`。
- 列表列：排序/标识/名称/base_url/uid/SK 脱敏/默认/**连通状态**/操作(测试·编辑·删除)。
- 顶部统计卡：已配置数/默认站点/连通正常数/加密密钥状态。
- 新增/编辑弹窗（复用 `.ops-modal`）：
  - SK 输入用「保持不变 / 更换令牌」分段：默认保持，显示当前脱敏值；点更换才出输入框，
    留空 = 不改。明确提示必须是管理员「系统访问令牌」而非普通 API key。
  - 「连通测试」按钮：保存前可即席测，回显 ok/延迟/失败原因。
  - 站点标识（id）创建后不可改（主键）。
- 请求带 ops-site 登录态；保存成功后重取列表（后端已热重载）。

### ops-dev.py 缺省启动改造

- `_resolve_targets([])`：空 tokens 从 `["all"]` 改为 `["ops"]`。
- 缺省 `up`/`down`/`restart` 只作用 ops-site，不拉起本地 new-api。
- 显式 `up main` / `up all` 保留能力（只改缺省）；`main`/`all` 组定义保留。
- 更新脚本 usage 文案（顶部注释 + argparse epilog）。

## 错误处理

- `OPS_SECRET_KEY` 缺失/长度非法：启动 fail fast，明确报错。
- 解密失败（错误密钥/篡改密文/nonce）：GCM 认证失败，该站跳过并记 error 日志，不 panic。
- 空表启动：registry 为空，不报错；前端提示「未配置站点」。
- API 未登录：401。

## 测试

- `stationstore`：seal/open 往返；Upsert 加密落库 + List 解密一致；`is_default` 互斥；Delete。
- `crypto`：错误密钥/篡改密文/nonce → 解密失败。
- `Registry.Reload`：并发读+重载 `-race` 无竞争；重载后 Get/Default 反映新态。
- admin API handler：未登录 401；脱敏不泄露明文 SK；写后 registry 已更新。
- `serve.go buildDeps`：空表启动不报错；注入 stationstore 后 upstreamFor 取到热重载态。
- Go 测试用 `testify/require` + `assert`。

## 前置运维清单（非代码）

1. 三站各自主站：`SqlExecEnabled=true` + `SqlExecGlobalAllowedIPs` 加入 ops-site 出口 IP/网段。
2. 三站各建管理员账号「系统访问令牌」，填入 ops-site 站点管理页 SK 字段。
3. 令牌轮换使旧 SK 失效，轮换后需在页面更新。

## 范围与 YAGNI

- 不做 yaml/env 迁移导入（空表手填）。
- 不改 upstream client 请求逻辑（头/路径不变）。
- 不动主站 SqlIPWhitelist 代码（仅运维配置）。
- 连通测试为**手动触发**（新增/编辑时点按钮 + 列表状态列），不做后台定时自动探活（可后续迭代）。
- portal 迁 DB 只换存储层，不改其 CRUD/UI 行为，不加凭据字段。

## 原型

交互原型见 `.superpowers/brainstorm/`（本地，未入 git）：数据源站点列表页（含连通状态列）、
新增/编辑弹窗（SK 保持/更换分段 + 连通测试）。已与用户确认。
