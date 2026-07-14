# 使用日志 · 错误码分布增强 + 错误码明细弹窗 设计文档

- 日期：2026-07-14
- 范围：classic 前端（React18 + Semi）+ Go 后端
- 关联页面：使用日志页 → 详细统计展开区 → 卡片1「访问次数 / 错误码分布」

## 1. 背景与现状

使用日志页详细展开区有三张统计卡：卡片1「访问次数」（含错误码分布）、卡片2「耗时」、卡片3「首字」。数据全部来自后端 `GET /api/log/stat`（管理员）/ `GET /api/log/self/stat`（普通用户），聚合逻辑在 `model/log.go`。

现状要点（已核实）：

- 卡片1 组件：`web/classic/src/components/table/usage-logs/LogStatCards.jsx`
  - 访问计数：`sumVisitCounts`（`model/log.go`），成功=type2 / 失败=type5 / 其它=其余 type，脱钩 type 下拉筛选，保留 time/user/model/channel/group。
  - 错误码分布：`sumErrorCodes`，仅 type=5，按 `Other.status_code` 分组降序取前 5（`errorCodeTopN=5`），渲染成 `{code} × {count}` 的纯 `<span>`（126-146 行），当前**不可点击**。
- 流异常定义（项目既有权威定义）：`IsStream=true` 且 `Other.stream_status.status="error"`，此类记录 type=2（计入成功），常量 `streamErrorOtherPattern = '%"status":"error"%'`，过滤函数 `applyStreamStatusFilter`。写入逻辑见 `service/log_info_generate.go:appendStreamStatus`。
- 错误日志的 `status_code`：由 `controller/relay.go:421` 把 `err.StatusCode` 写进 `other["status_code"]`。
- **IP 落库约束**：错误日志（`RecordErrorLog`，`model/log.go:316`）与消费日志的 IP **仅在用户开启 `RecordIpLog` 设置时才落库**，否则 `Ip=""`。
- 项目**无 IP 归属地能力**：Log 表只有 `ip string` 字段，无国家/地区字段。

## 2. 目标

两块独立能力：

1. **卡片1 增强**：错误码分布区新增「流异常 × N」特殊条目。流异常算成功、不算失败，此处只计数展示，不改变成功/失败归类，也不并入 `error_codes` 数组。
2. **错误码明细弹窗**：点击任一错误码小卡片（含「流异常」条目）弹出 Semi Modal，按 IP 逐行显示 `IP / 错误次数 / 成功次数 / 错误占比 / 来源地区`，Top 50 IP 按错误次数降序。

## 3. 交付边界（YAGNI）

- 本次仅改 classic 主题（default 主题日志详情结构不同且无此错误码分布区，不在本次范围）。
- 不做地区维度二次聚合（地区只附在 IP 行上，不单独出「地区分布」）。
- 不缓存 ip2region 结果（xdb 内存查询足够快，≤50 次/弹窗）。
- xdb 数据文件内置 embed（约 11MB），随仓库提交、编译进二进制。

## 4. 后端设计

### 4.1 卡片1 流异常计数

`model/log.go`：

1. `Stat` 结构新增字段：
   ```go
   StreamErrorCount int `json:"stream_error_count"`
   ```
2. 在 `sumVisitCounts` 的聚合 SELECT 中追加一列（复用 `streamErrorOtherPattern`，LIKE 四库通用），零额外 DB 往返：
   ```sql
   COALESCE(SUM(CASE WHEN type = 2 AND other LIKE '%"status":"error"%' THEN 1 ELSE 0 END), 0) stream_error_count
   ```
   同步在 scan 结构体加 `StreamErrorCount int` 并回填 `stat.StreamErrorCount`。
3. `controller/log.go` 两处 stat 响应（`GetLogsStat` / `GetLogsSelfStat`）加 `"stream_error_count": stat.StreamErrorCount`。

口径说明：流异常本已计入 `success_count`，此字段只是同一批数据里的独立计数，不改变任何既有归类。

### 4.2 弹窗明细聚合接口

新增：
- `GET /api/log/error_detail`（管理员）
- `GET /api/log/self/error_detail`（普通用户，强制 `user_id=当前登录用户`）

请求参数：
- `code`：错误码。整数如 `500`；特殊值字符串 `stream_error` 表示流异常条目。
- scope 筛选：`start_timestamp / end_timestamp / model_name / username / token_name / channel / group`，与卡片1 完全一致，复用 `applyStatScopeFilters`。

聚合 SQL（按 IP 分组，单次查询出错误数 + 成功数）：
```sql
SELECT ip,
  COALESCE(SUM(CASE WHEN <错误条件> THEN 1 ELSE 0 END),0) AS error_count,
  COALESCE(SUM(CASE WHEN type=2 THEN 1 ELSE 0 END),0)    AS success_count
FROM logs
WHERE <scope 筛选>
GROUP BY ip
HAVING <错误条件聚合> > 0
ORDER BY <错误条件聚合> DESC
LIMIT 50
```

`<错误条件>` 两种：
- 普通错误码：`type=5 AND buildStatusCodeExtractExpr() = <code>`（复用现有跨库提取表达式）。
- 流异常：`type=2 AND other LIKE '%"status":"error"%'`。

口径（对应「该码错误 + 该IP总成功」）：
- 错误次数 = 该 IP 命中 `<错误条件>` 的条数。
- 成功次数 = 该 IP 全部 type=2 成功条数。
- 错误占比 = `error_count / (error_count + success_count)`，前端计算展示。

跨库注意：
- `GROUP BY ip`、`buildStatusCodeExtractExpr()`、LIKE 均四库通用。
- PG 不允许 `HAVING` / `ORDER BY` 引用 SELECT 别名，须用完整表达式（参照 `sumErrorCodes:877`）。

### 4.3 ip2region 地区解析

- 新增依赖 `github.com/lionsoul2014/ip2region/binding/golang`。
- 新建包 `common/ipregion/`：
  - `//go:embed` 内置 `ip2region.xdb`（约 11MB）。
  - 启动时基于完整 xdb 字节构建单例 `Searcher`（`NewWithBuffer`，全量载入内存、并发安全读）。
  - `Lookup(ip string) string`：返回「国家·省·市」。ip2region 原生返回 `国家|区域|省|市|ISP` 五段，取国家/省/市三段拼为 `国家·省·市`，缺省段跳过。
  - 初始化失败或 `ip=""`/非法 IP → 返回空串（降级），不 panic。
- 接口拿到 Top 50 IP 后逐个 `Lookup`（内存查询，无 IO），拼进响应。空 IP 行地区留空。

### 4.4 响应结构

```go
type ErrorDetailRow struct {
    Ip           string `json:"ip"`
    ErrorCount   int    `json:"error_count"`
    SuccessCount int    `json:"success_count"`
    Region       string `json:"region"`
}
// 返回 { "success": true, "data": [ ...rows ] }
```

### 4.5 路由

`router/` 中注册两条新路由，鉴权中间件沿用现有 `/api/log/stat` 与 `/api/log/self/stat` 同款（管理员 vs 登录用户）。

## 5. 前端设计（classic）

### 5.1 `LogStatCards.jsx` 卡片1

- 错误码分布区（126-146 行）每个错误码 `<span>` 加 `onClick`、`cursor:pointer`、hover 态，点击回调 `onErrorCodeClick(ec.code)`。
- 数组末尾追加「流异常」特殊条目：仅当 `stat.stream_error_count > 0` 渲染，文案 `{t('流异常')} × {stream_error_count}`，样式用 `--semi-color-warning`（橙，区分于红色错误码——它不是失败），点击回调 `onErrorCodeClick('stream_error')`。
- 新增 prop `onErrorCodeClick`，父层透传。

### 5.2 新建 `modals/ErrorDetailModal.jsx`

- 遵循现有 `modals/ParamOverrideModal.jsx` 模式：Semi `Modal` + `Table`。
- props：`visible / onCancel / code` + 当前 scope 筛选参数（从父层日志查询条件取，保证与卡片1 同口径）。
- `visible && code` 变化时 `useEffect` 拉 `GET /api/log/(self/)error_detail`，`loading` 态用 Table loading。
- Table 5 列：
  - `IP`：空 IP 显示 `t('未记录 IP')`。
  - `错误次数`
  - `成功次数`
  - `错误占比`：前端算 `error/(error+success)`，`toFixed(1)%`；分母为 0 显示 `--`。
  - `来源地区`：空显示 `—`。
- 标题动态：普通码 `t('错误码明细')` + code；流异常 `t('流异常明细')`。
- 管理员/普通用户走对应接口，判定沿用现有 stat 请求同款逻辑。

### 5.3 父层接线

- logsData hook 新增 `showErrorDetailModal`、`errorDetailCode` 状态与 `openErrorDetailModal(code)`。
- 透传 `onErrorCodeClick={openErrorDetailModal}` 给 `LogStatCards`。
- `index.jsx` 挂 `<ErrorDetailModal {...logsData} />`（与现有 4 个弹窗并列，40-43 行）。

### 5.4 i18n

`web/classic/src/i18n/locales/*.json` 新增 key（按 classic 现有约定补 zh/en 等语言）：
`流异常`、`错误码明细`、`流异常明细`、`未记录 IP`、`来源地区`、`错误次数`、`成功次数`、`错误占比`、`IP`。

## 6. 错误处理

- ip2region 初始化失败 → `Lookup` 返回空、地区列 `—`，不阻断弹窗；启动记 warn，不 panic。
- 弹窗接口 DB 报错 → 标准 `{success:false, message}`，前端 Table 空态 + 错误提示。
- 非法 `code`（非整数且非 `stream_error`）→ 后端 400。
- 普通用户 self 接口强制限定自身 userId。

## 7. 测试

后端表驱动测试（testify，沿用 `model/log_stat_cards_test.go` fixture 模式）：

1. `stream_error_count`：造 type=2 含 `stream_status.status=error` / type=2 正常 / type=5，断言只数流异常那条，且不影响 success/failed 归类。
2. 弹窗聚合：造多 IP、多 type 记录，断言按 IP 分组的 error_count/success_count 正确、降序、Top 50 截断、空 IP 归一行、`stream_error` 与普通码两条路径口径正确。
3. ip2region `Lookup`：已知公网 IP 断言国家·省·市非空；私有/非法 IP 断言降级为空。

跨库：聚合 SQL 在 SQLite（测试默认）跑通；PG alias-in-HAVING 用完整表达式规避。

前端：classic 无测试框架，靠 `bun run build` 编译校验 + 手动验证。

验证：起 `docker-compose.dev.yml`（PG）→ 造 type=5 多 status_code + type=2 流异常日志（开启 RecordIpLog）→ 点错误码卡片验证弹窗、点流异常条目验证、验证空 IP 行与地区解析。

## 8. 影响面

- 后端：
  - `model/log.go`：`Stat` 加 `StreamErrorCount`、`sumVisitCounts` 加列、新增弹窗聚合函数。
  - `controller/log.go`：stat 响应加字段、新增 2 个 handler。
  - `router/`：注册 2 条路由。
  - 新增 `common/ipregion/`（含 embed `ip2region.xdb`）。
  - `go.mod` / `go.sum`：新增 ip2region 依赖。
- 前端：
  - `LogStatCards.jsx`、新增 `modals/ErrorDetailModal.jsx`、`index.jsx`、logsData hook、classic i18n locales。

## 9. 遵循的项目约束

- JSON 统一走 `common.*`（`common/json.go`）。
- 数据库三库兼容（SQLite/MySQL/PG），优先 GORM，raw SQL 处理方言差异。
- 保护性标识（new-api / QuantumNous）不改动。
- 依赖锁定版本；embed 交付不引入运行期外部请求（无隐私外泄）。
