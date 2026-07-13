# 数据源白名单：一行一 IP + 每行备注

- 日期：2026-07-13
- 范围：ops-site datasource 运营页（operate）的「SQL 执行 IP 白名单」弹窗
- 状态：已通过头脑风暴，待用户复核

## 背景

ops-site 数据源运营页可为每个站点主站配置「SQL 执行 IP 白名单」。当前白名单在弹窗中以单个 textarea、逗号分隔纯 IP/CIDR 的形式编辑，保存后经上游 `PUT /api/option/` 写入主站 option `SqlExecGlobalAllowedIPs`。主站中间件 `SqlIPWhitelist` 取 `c.ClientIP()` 与该列表做 CIDR 匹配（fail-closed：开关关或列表空则全拒）。

现存链路：

```
operate.html 弹窗(textarea 逗号串)
  → ops-site POST /api/operate/sql-exec/whitelist
  → upstream.Client.SetSqlExecWhitelist(csv)
  → 主站 PUT /api/option/ {key: SqlExecGlobalAllowedIPs, value: csv}
  → 主站 parseSqlExecCsvList → []string（纯 CIDR/IP）
```

## 目标

1. 白名单编辑改为「一行一个 IP/CIDR」。
2. 每行可写一段备注。
3. ~~针对单行 IP 做连通性测试~~ —— **已砍**。ops-site 发包时源 IP 恒为其自身出口 IP，无法冒充白名单中任意 IP，「针对某行测试」在物理上无意义。

## 关键约束

- 主站 option `SqlExecGlobalAllowedIPs` 只接受纯 IP/CIDR 逗号串；`parseSqlExecCsvList` 按逗号切分后逐项 trim。备注若写入该字段会污染主站解析。**故备注绝不进主站字段。**
- 主站为独立系统，本次不改主站。
- IP 的唯一权威源是主站；备注是 ops-site 本地附加数据。

## 数据模型（权威源分离）

- **主站** `SqlExecGlobalAllowedIPs`：格式不变，仍是纯 IP/CIDR 逗号串。IP 的唯一权威源。主站零改动。
- **ops-site 本地** 新增表 `ds_sqlexec_ip_notes`，存于现有 `datasourcestore`（`datasource.db`，ns=`datasource`），走幂等 `CREATE TABLE IF NOT EXISTS` 迁移：

```sql
CREATE TABLE IF NOT EXISTS ds_sqlexec_ip_notes (
    station_id  TEXT    NOT NULL,
    ip          TEXT    NOT NULL,
    note        TEXT    NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (station_id, ip)
);
```

备注按 `(station_id, ip)` 挂到具体 IP 上。`station_id` 与现有 operate 站点 id（TEXT）一致。

## 读路径（GET `/api/operate/sql-exec?id=` 增强）

1. 现有逻辑照旧向主站取 `SqlExecStatus`（enabled / whitelist / whitelist_empty）。
2. 将主站返回的 whitelist 串按逗号切分为 IP 列表。
3. 从本地表查该 `station_id` 下每个 IP 的 note，组装为数组返回：

```json
{
  "available": true,
  "enabled": true,
  "whitelist_empty": false,
  "whitelist": "1.2.3.0/24,10.0.0.1",
  "entries": [
    {"ip": "1.2.3.0/24", "note": "办公室出口"},
    {"ip": "10.0.0.1", "note": ""}
  ]
}
```

保留 `whitelist` 原串以兼容与回显，新增 `entries` 供表格渲染。

**一致性规则（主站 IP 为准，备注 join）**：
- 主站有的 IP 一律进 `entries`；本地无备注则 `note=""`。
- 本地有、主站已无的备注视为孤儿，不渲染（可选惰性清理：读时顺带删除孤儿行，非必须）。
- 有人绕过 ops-site 直改主站白名单时，新增 IP 照常显示（备注空），不丢 IP。

## 写路径（POST `/api/operate/sql-exec/whitelist` 增强）

请求体从 `{id, whitelist:"csv"}` 扩展为携带条目数组：

```json
{
  "id": "station-x",
  "entries": [
    {"ip": "1.2.3.0/24", "note": "办公室出口"},
    {"ip": "10.0.0.1", "note": ""}
  ]
}
```

后端处理：
1. 从 `entries` 抽出纯 IP 串（复用 `normalizeCSVList` 语义：trim、丢空项、逗号连接）。
2. 先写主站：`SetSqlExecWhitelist(csv)`。IP 是权威源，先保证落地。
3. 主站成功后 upsert 本地表：以 `(station_id, ip)` 为键写 `note` + `updated_at`；对本次提交中不再出现的 `(station_id, ip)` 行执行删除（保证删除某行时本地备注同步清理）。
4. 任一失败按现有「回显 message」套路提示；主站失败则不动本地。

兼容：保留对旧 `whitelist` 字段的解析作为回退（若 `entries` 缺省而 `whitelist` 存在），避免老前端缓存请求失败。

## 前端（`operate.html` 弹窗改造）

- 白名单弹窗主体从单 textarea 改为**表格**：每行两列（IP/CIDR、备注）+ 行内「删除」；底部「添加」。
- 添加/修改走**二级小弹窗**：填 IP/CIDR + 备注，确认后回填主表格。
- 主弹窗「保存白名单」时，把整张表收集为 `entries` 数组整体提交。
- 保存前前端做基础 IP/CIDR 格式校验：非法项拦下并高亮，避免脏值污染主站解析。

## 边界与不变量

- 空白名单语义不变：主站空 = 全拒（`whitelist_empty` 逻辑照旧）。
- 删除某行 = 主站 IP 串移除该 IP + 删本地对应备注行。
- 主站 `SqlExecGlobalAllowedIPs` 字段**绝不写入备注**，`parseSqlExecCsvList` 不被污染。
- 总开关（`SqlExecEnabled`）不受本次改动影响。

## 测试

- 后端：读路径 join（主站有本地无 / 本地孤儿 / 空白名单）、写路径拆分（IP 推主站 + 备注 upsert + 删除消失项 + 主站失败不动本地）、本地表迁移幂等。用 `testify/require`+`assert`，显式初始化本地库与 fake 上游 client。
- 前端：手工验证表格增删改、格式校验拦截、保存后回读一致。

## 非目标

- 不改主站任何代码。
- 不做连通性/发包测试。
- 不做白名单的分组、导入导出、批量粘贴等增强（YAGNI）。
