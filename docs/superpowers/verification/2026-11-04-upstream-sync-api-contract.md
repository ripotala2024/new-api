# 子服务 API 契约台账 — 上游同步验收门槛

状态：基线已建立
日期：2026-11-04
对应计划：`docs/superpowers/plans/2026-11-04-upstream-sync-classic-removal.md` Task 1
核验脚本：`scripts/verify-upstream-sync-contract.sh`

## 为什么有这份台账

6 个子服务靠 REST 消费主站 API，`cmd/trace-uploader` 直接 import 主站 `common` 包。
这些 API 和符号大部分在上游侧不存在 —— 解 96 个 content 冲突时，如果照上游
版本覆盖，这些入口会静默消失，而**主站自身的测试会全绿**，子服务却在运行时
集体 404。

这份台账把"哪些必须保留"固化下来，配套脚本让它可执行。

## 判定方法

路由存在性不是 grep 出来的。主站路由分散在 `router/` 下 9 个文件，且有三种
注册形式：

1. 直接注册 —— `apiRouter.GET("/x", h)`
2. 分组注册 —— `g := apiRouter.Group("/token")` 后 `g.GET("/all", h)`
3. 表驱动注册 —— `[]permissionRoute{{method, path}}` + `group.Handle(...)`，
   上游还多一层 `handlePermissionRoute(group, ...)` helper 间接

朴素 grep 对 2、3 全部漏判（实测：只扫 `api-router.go` 时 `/api/channel/*`
37 条路由全部漏掉，会误判成"双方都没有"）。

因此用 `.superpowers/sdd/.../resolve_routes.py` 做静态路由树解析，处理上述三种
形式 + 跨函数 `*gin.RouterGroup` 参数传递。解析结果：**我方 386 条，上游 381 条**。

解析器经 14 条已知路由抽样校验（13 真 1 假），全部命中。

匹配消费路径时按 Gin 语义处理参数占位符（`:id` 匹配任意非 `/` 段）。

## 一、REST API 契约（19 条消费路径）

### MUST-KEEP — 上游侧不存在，解冲突时必须保留（8 条）

| # | 路径 | 消费方 | 我方定义 | 上游 |
|---|---|---|---|---|
| 1 | `POST /api/sql/exec` | ops-site `upstream.SQLExec` | `router/api-router.go` | 无 |
| 2 | `POST /api/sql/query` | ops-site `upstream.SQLQuery` | `router/api-router.go` | 无 |
| 3 | `GET POST /api/sql/templates` | ops-site `sqltpl` List/Create | `router/api-router.go` | 无 |
| 4 | `GET PUT DELETE /api/sql/templates/:name` | ops-site `sqltpl` Get/Update/Delete | `router/api-router.go` | 无 |
| 5 | `PATCH /api/sql/templates/:name/toggle` | ops-site `sqltpl` Toggle | `router/api-router.go` | 无 |
| 6 | `POST /api/log/batch` | ops-site `upstream.LogBatchInsert` | `router/api-router.go` | 无 |
| 7 | `GET /api/token/all/search` | ops-site + token-portal `TokenSearch` | `router/api-router.go:251` | 无 |
| 8 | `GET /api/user/:id/groups` | token-portal `UserGroups` | `router/api-router.go` | 无 |

### follows-upstream — 双方都有，可随上游演进（11 条）

| 路径 | 消费方 | 注意 |
|---|---|---|
| `GET PUT /api/option/` | ops-site SqlExec 开关三方法 | 字段级差异需核对 |
| `GET PUT /api/channel/` | ops-site ChannelList/Disable/Enable | 上游 42 条 vs 我方 37 条 channel 路由，分页参数需核对 |
| `GET DELETE /api/log/` | ops-site DeleteLogs/ErrorLogList、token-portal LogList | 我方 `DELETE /api/log/` 是定开（上游无），见下 |
| `GET /api/log/stat` | token-portal LogStat | |
| `GET /api/user/search` | ops-site | |
| `GET /api/user/` | ops-site | |
| `GET /api/data/self` | ops-site QueryDailyConsume | |
| `GET /api/user/self` | ops-site QueryTotalConsume、balance_job | |
| `GET /api/pricing` | token-portal GroupModels | |
| `GET /api/status` | token-portal CurrencyConfig | |
| `GET /api/token/all` | ops-site | **见下方 FINDING-1，实际是 MUST-KEEP** |

## 二、FINDING-1：`/api/token/all` 会被上游参数路由静默劫持

这条比普通的"路由消失"更隐蔽，单独记。

- 我方：`tokenAdminRoute.GET("/all", controller.GetAllTokensAdmin)` —— 字面段 `all`
- 上游：无字面 `/api/token/all`，但有 `GET /api/token/:id`

Gin 的路由树里字面段优先于参数段，所以**只要我方 `/all` 还在，就仍然命中
`GetAllTokensAdmin`**。但如果解冲突时按上游版本覆盖掉 `tokenAdminRoute` 这一组，
请求不会 404，而是落到 `/api/token/:id`，把字符串 `"all"` 当 token ID 解析。

表现：ops-site 拿到的是一个参数解析错误或空结果，不是 404。**健康检查探活会
通过**，问题要到业务数据对不上才暴露。

同理需警惕我方这 5 条 `/api/token/all/*`（上游全无，且都会被 `/api/token/:id`
或 `/api/token/:id/key` 系列遮蔽）：

```
GET    /api/token/all
PUT    /api/token/all
DELETE /api/token/all/:id
POST   /api/token/all/:id/key
POST   /api/token/all/:id/quota
POST   /api/token/all/batch/keys
GET    /api/token/all/search
```

处置：`/api/token/all` 归入 MUST-KEEP，核验脚本对它断言响应**结构**而非仅状态码。

## 三、Go 符号契约（`cmd/trace-uploader`）

`cmd/trace-uploader` import 主站 `common` 包，依赖 6 个符号：

| 符号 | 我方定义 | 上游 | 处置 |
|---|---|---|---|
| `common.TraceRecord` | `common/trace.go` | 无 | MUST-KEEP |
| `common.TraceDayObjectPrefix` | `common/trace_object_key.go` | 无 | MUST-KEEP |
| `common.TraceSessionObjectKey` | `common/trace_object_key.go` | 无 | MUST-KEEP |
| `common.TraceTokenObjectPrefix` | `common/trace_object_key.go` | 无 | MUST-KEEP |
| `common.Marshal` | `common/json.go` | `common/json.go` | follows-upstream |
| `common.Unmarshal` | `common/json.go` | `common/json.go` | follows-upstream |

`common/trace.go` 与 `common/trace_object_key.go` 两个文件上游完全没有，
解 `common/` 冲突时不得按上游删除。

## 四、不消费主站 API 的子服务

核实后排除，无需纳入契约：

| 子服务 | 出站调用 | 结论 |
|---|---|---|
| `cctest-probe` | `{target_url}/v1/models`、`/v1/messages` 等 | 走 relay 对外协议，非主站管理 API。协议稳定，不受本次影响 |
| `panel` | `https://{registry}/v2/.../tags/list` | 调镜像 registry，与主站无关 |
| `docs-site` | 纯静态站 | 无 |
| `log-site` | 纯 k8s yaml + SQL | 无 |

注：`ops-site` 自身注册的路由（`/api/upstream/*`、`/api/monitor/*`、
`/api/operate/*`、`/api/console/*` 等）是它的**自有路由**，不是对主站的消费，
已排除。

## 五、与计划其他 Task 的衔接

- **Task 5**（router 冲突）：解 `router/api-router.go` 后必须跑核验脚本，
  8 条 MUST-KEEP + `/api/token/all` 全部非 404
- **Task 5**（删 legacy 日志路由）：计划里要删 `controller/log.go:243-244` 的
  同步直删 handler。**核实结论：ops-site `DeleteLogs` 正在消费
  `DELETE /api/log/?target_timestamp=`**，这条不能删，或删前必须改 ops-site。
  已在计划 Task 5 的对应步骤标注前置核验，此处确认该核验的答案是"有消费方"
- **Task 11**（子服务回归）：对合并后的主站跑同一份脚本
- **Task 3**（relay 冲突）：`common/trace.go`、`common/trace_object_key.go`
  不得按上游删除

## 六、FINDING-2：计划 Task 5 的一个步骤需要修正

计划 Task 5 写：

> 删 legacy 路由（代码里已有 TODO 标注"等 classic 删除后移除"）：
> `controller/log.go:243-244` 的同步直删 handler、`router/api-router.go:303-304`
> 对应路由。**删前确认 Task 1 台账里没有子服务消费这个路由**

台账的答案：**有消费方。** ops-site `internal/shell/upstream/client.go:221-223`
的 `DeleteLogs` 发 `DELETE /api/log/?target_timestamp=<sec>`。

所以该步骤的前置条件不成立，不能删。处置二选一，留给 Task 5 决策：

1. 保留该路由，把 TODO 注释改成"ops-site DeleteLogs 在用，不可删"
2. 先改 ops-site 走异步删除接口，再删主站 legacy 路由（跨服务改动，需单独计划）

建议选 1，本次同步不扩大范围。
