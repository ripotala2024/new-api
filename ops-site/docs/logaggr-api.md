# ops-site 日志查询与统计接口

本文说明日志归集页（`logaggr`）的数据接口，供其他工程直接复用。

## 1. 先看结论

日志归集页展示的「访问次数、耗时、首字、RPM / TPM」来自目标 new-api 的：

```http
GET /api/log/stat
```

日志列表来自：

```http
GET /api/log/
```

额度换算配置来自：

```http
GET /api/status
```

有两种接入方式：

| 方式 | 适用场景 | 鉴权方式 |
| --- | --- | --- |
| 直接调用 new-api | 其他工程已有目标站点地址和 SK | new-api 管理员 access token + `New-Api-User` |
| 调用 ops-site 代理 | 不希望其他工程持有各站点 SK，复用 ops-site 站点注册表 | ops-site 的 `ops_session` 会话 Cookie |

推荐其他后端工程直接调用 new-api REST API；推荐浏览器或不应接触 SK 的服务调用 ops-site 代理接口。

## 2. 调用链

```text
其他工程 / 浏览器
        │
        ├─ 直接模式：GET new-api /api/log/、/api/log/stat、/api/status
        │
        └─ ops-site 模式：GET ops-site /f/logaggr/api/*?station=<站点 ID>
                              │
                              └─ ops-site 根据 station 读取 base_url + SK + UID
                                      │
                                      └─ 代理到目标 new-api
```

ops-site 不直连主站数据库。站点凭证来自本地运营站点注册表，SK 加密存储；前端不会拿到 SK。

## 3. 直接调用 new-api

### 3.1 鉴权要求

`/api/log/` 和 `/api/log/stat` 都要求目标 new-api 的 `AdminAuth`。请求必须带：

```http
Authorization: Bearer <目标站点管理员 access token>
New-Api-User: <access token 所属用户 ID>
```

这里的 access token 通常就是管理员用户的 admin-sk。要求如下：

- SK 所属用户角色至少为 `Admin`；不需要使用 `Root`，除非部署策略要求；
- `New-Api-User` 必须是该 SK 所属用户的 ID；
- SK 不要放在 URL、查询参数或日志中；
- 该日志功能不需要 relay/真实调用权限。

`/api/status` 是公开状态接口，但如果通过 ops-site 上游客户端访问，客户端仍会统一附带上述两个请求头。

### 3.2 `GET /api/log/`：分页日志列表

请求：

```http
GET https://<new-api>/api/log/?type=2&start_timestamp=1735689600&end_timestamp=1735776000&p=1&page_size=20
```

查询参数：

| 参数 | 类型 | 说明 |
| --- | --- | --- |
| `type` | int | 日志类型：`0` 全部，`1` 充值，`2` 消费，`3` 管理，`4` 系统，`5` 错误 |
| `start_timestamp` | int64 | 起始 Unix 时间戳，单位为秒，包含下限 |
| `end_timestamp` | int64 | 结束 Unix 时间戳，单位为秒 |
| `username` | string | 用户名过滤；支持主站的模糊匹配语义 |
| `token_name` | string | 令牌名过滤 |
| `model_name` | string | 模型名过滤；支持主站的模糊匹配语义 |
| `channel` | int | 渠道 ID，`0` 表示不过滤 |
| `group` | string | 分组过滤 |
| `request_id` | string | 当前请求 ID，精确匹配 |
| `upstream_request_id` | string | 上游请求 ID，精确匹配 |
| `stream_status` | string | 流状态过滤 |
| `ip` | string | IP 过滤 |
| `p` | int | 页码，从 `1` 开始 |
| `page_size` | int | 每页条数；当前主站分页上限为 `100` |

时间戳必须传 Unix 秒，不要传毫秒。响应是 new-api 标准 envelope：

```json
{
  "success": true,
  "message": "",
  "data": {
    "items": [
      {
        "id": 123,
        "user_id": 7,
        "created_at": 1735770000,
        "type": 2,
        "content": "",
        "username": "alice",
        "token_name": "业务令牌",
        "model_name": "gpt-4o",
        "quota": 1200,
        "prompt_tokens": 100,
        "completion_tokens": 30,
        "use_time": 8,
        "is_stream": true,
        "channel": 12,
        "channel_name": "OpenAI",
        "token_id": 33,
        "group": "default",
        "ip": "10.0.0.8",
        "request_id": "req_xxx",
        "upstream_request_id": "up_req_xxx",
        "other": "{\"frt\":1200}"
      }
    ],
    "total": 146607,
    "page": 1,
    "page_size": 20
  }
}
```

日志类型常量：

```text
1=充值  2=消费  3=管理  4=系统  5=错误
```

`other` 是 JSON 字符串，可能包含 `frt`、`admin_info`、倍率、流状态等扩展字段。`use_time` 单位为秒；`other.frt` 单位为毫秒。

### 3.3 `GET /api/log/stat`：统计卡片数据

请求：

```http
GET https://<new-api>/api/log/stat?type=2&start_timestamp=1735689600&end_timestamp=1735776000
```

支持的查询参数：

```text
type
start_timestamp
end_timestamp
username
token_name
model_name
channel
group
stream_status
```

该统计接口不支持 `request_id`、`upstream_request_id` 和 `ip` 过滤；需要按请求 ID 查日志时使用 `/api/log/`。

响应：

```json
{
  "success": true,
  "message": "",
  "data": {
    "quota": 123456789,
    "rpm": 176,
    "tpm": 8119800,
    "use_time_avg": 14.2,
    "use_time_min": 0.1,
    "use_time_max": 1322.0,
    "use_time_p50": 7.0,
    "use_time_p95": 51.0,
    "use_time_p99": 116.0,
    "frt_avg": 4300,
    "frt_min": 100,
    "frt_max": 306200,
    "frt_p50": 2400,
    "frt_p95": 14300,
    "frt_p99": 27900,
    "total": 146607,
    "success_count": 146561,
    "failed_count": 47,
    "unknown_count": 303,
    "stream_error_count": 0,
    "error_codes": [
      { "code": 429, "count": 12 }
    ],
    "use_time_hist": [],
    "frt_hist": []
  }
}
```

字段单位：

| 字段 | 单位 / 含义 |
| --- | --- |
| `quota` | 主站内部额度单位，不是直接的人民币金额 |
| `rpm` | 请求次数 / 分钟 |
| `tpm` | Token 数 / 分钟 |
| `use_time_*` | 总耗时，单位秒 |
| `frt_*` | 首字延迟，单位毫秒 |
| `total` | 匹配的日志总数 |
| `success_count` / `failed_count` / `unknown_count` | 成功、失败、未知数量 |
| `error_codes` | HTTP 错误码分布，`code` 为错误码，`count` 为次数 |

截图中的「首字 4.3s」实际来自 `frt_avg=4300`，前端将毫秒除以 `1000` 后展示。

### 3.4 `GET /api/status`：额度展示配置

请求：

```http
GET https://<new-api>/api/status
```

只需读取响应中的这些字段：

```json
{
  "success": true,
  "message": "",
  "data": {
    "quota_per_unit": 500000,
    "quota_display_type": "CNY",
    "usd_exchange_rate": 7.2,
    "custom_currency_symbol": "",
    "custom_currency_exchange_rate": 0
  }
}
```

常用换算规则：

```text
CNY：quota / quota_per_unit * usd_exchange_rate
USD：quota / quota_per_unit
TOKENS：直接展示 quota，不换算
CUSTOM：quota / quota_per_unit * custom_currency_exchange_rate
```

## 4. 调用 ops-site 代理接口

### 4.1 公共前提

所有接口都以 ops-site 地址为基准：

```text
https://<ops-site>
```

调用方需要先登录 ops-site，并携带会话 Cookie：

```http
Cookie: ops_session=<ops-site 登录会话>
```

这里的 `ops_session` 只是 ops-site 登录态，不是 new-api 的 admin-sk。浏览器同源调用时会自动携带 Cookie；跨域服务调用需要自行处理登录态或改用直接 new-api 模式。

### 4.2 `GET /api/stations`：站点下拉列表

```http
GET https://<ops-site>/api/stations
```

响应不包含 SK 和主站地址：

```json
{
  "stations": [
    { "id": "cn", "name": "智源业务站" }
  ]
}
```

### 4.3 `GET /f/logaggr/api/query`：代理日志列表

```http
GET https://<ops-site>/f/logaggr/api/query?station=cn&type=2&p=1&page_size=20
```

`station` 为必填的 ops-site 站点 ID。其他查询参数与 `/api/log/` 基本一致：

```text
type
start_timestamp
end_timestamp
username
token_name
model_name
channel
group
request_id
upstream_request_id
stream_status
p
page_size
```

当前代理响应会去掉 new-api envelope，直接返回：

```json
{
  "items": [],
  "total": 0,
  "page": 1,
  "page_size": 20
}
```

注意：当前 logaggr 代理不转发 `ip` 参数；如需 IP 过滤，请直接调用 new-api `/api/log/`。

### 4.4 `GET /f/logaggr/api/stat`：代理统计

```http
GET https://<ops-site>/f/logaggr/api/stat?station=cn&type=2&start_timestamp=1735689600&end_timestamp=1735776000
```

支持参数：

```text
type
start_timestamp
end_timestamp
username
token_name
model_name
channel
group
stream_status
```

响应直接返回统计对象，不带 `success/message/data` 外层：

```json
{
  "total": 146607,
  "success_count": 146561,
  "failed_count": 47,
  "unknown_count": 303,
  "use_time_avg": 14.2,
  "frt_avg": 4300,
  "rpm": 176,
  "tpm": 8119800
}
```

### 4.5 `GET /f/logaggr/api/currency`：代理额度配置

```http
GET https://<ops-site>/f/logaggr/api/currency?station=cn
```

响应直接返回配置对象：

```json
{
  "quota_per_unit": 500000,
  "quota_display_type": "CNY",
  "usd_exchange_rate": 7.2,
  "custom_currency_symbol": "",
  "custom_currency_exchange_rate": 0
}
```

### 4.6 `GET /f/logaggr/api/trace`：请求链路

该接口供日志详情使用：

```http
GET https://<ops-site>/f/logaggr/api/trace?station=cn&request_id=req_xxx&upstream_request_id=up_req_xxx&id=123
```

参数：

| 参数 | 说明 |
| --- | --- |
| `station` | 当前业务站点 ID |
| `request_id` | 当前日志的请求 ID；有值时查询当前站点的完整重试链 |
| `upstream_request_id` | 上游请求 ID；用于到标记为「主站」的站点继续查询 |
| `id` | 当前点击的日志 ID，用于标记 `is_current` |

响应：

```json
{
  "nodes": [
    {
      "id": 123,
      "kind": "local",
      "depth": 0,
      "station_id": "cn",
      "station_name": "智源业务站",
      "is_current": true,
      "request_id": "req_xxx",
      "upstream_request_id": "up_req_xxx"
    },
    {
      "id": 456,
      "kind": "main",
      "depth": 1,
      "station_id": "main",
      "station_name": "主站",
      "is_current": false,
      "group_upstream_id": "up_req_xxx"
    }
  ],
  "errors": []
}
```

`kind` 含义：

```text
local   当前业务站发起侧日志
main    主站接收侧日志
missing 没查到对应主站日志的占位节点
```

该接口可能访问多个标记为主站的 station；某个主站查询失败时，已命中的节点仍会返回，错误写入 `errors`。

## 5. curl 示例

### 5.1 直接调用 new-api 统计

```bash
NEW_API='https://new-api.example.com'
ADMIN_SK='sk-REDACTED'
ADMIN_UID='1'

curl --fail-with-body -G "$NEW_API/api/log/stat" \
  -H "Authorization: Bearer $ADMIN_SK" \
  -H "New-Api-User: $ADMIN_UID" \
  --data-urlencode 'type=2' \
  --data-urlencode 'start_timestamp=1735689600' \
  --data-urlencode 'end_timestamp=1735776000' \
  --data-urlencode 'model_name=%gpt%'
```

### 5.2 直接调用 new-api 日志列表

```bash
curl --fail-with-body -G "$NEW_API/api/log/" \
  -H "Authorization: Bearer $ADMIN_SK" \
  -H "New-Api-User: $ADMIN_UID" \
  --data-urlencode 'type=2' \
  --data-urlencode 'p=1' \
  --data-urlencode 'page_size=20' \
  --data-urlencode 'request_id=req_xxx'
```

### 5.3 调用 ops-site 代理统计

```bash
OPS_SITE='https://ops.example.com'
OPS_SESSION='REDACTED'

curl --fail-with-body -G "$OPS_SITE/f/logaggr/api/stat" \
  -H "Cookie: ops_session=$OPS_SESSION" \
  --data-urlencode 'station=cn' \
  --data-urlencode 'type=2' \
  --data-urlencode 'start_timestamp=1735689600' \
  --data-urlencode 'end_timestamp=1735776000'
```

## 6. 常见错误

| 现象 | 原因 |
| --- | --- |
| new-api 返回 `401` | 缺少 `Authorization`、`New-Api-User`，或 UID 与 SK 所属用户不匹配 |
| new-api 返回权限不足 | SK 所属用户不是 `Admin` 角色 |
| ops-site 返回 `302 /login` | 缺少或过期的 `ops_session` |
| ops-site 返回 `403 forbidden` | ops-site 当前账号没有 `logaggr` 功能读权限 |
| 统计值是 0 | 时间戳单位错误、筛选条件没有匹配日志，或把 ops-site 的裸响应误当成 new-api envelope |
| 统计卡片有值但列表为空 | `/api/log/stat` 和 `/api/log/` 是两次独立请求，筛选参数或上游数据状态可能不同 |

## 7. 实现参考

- ops-site 前端请求：`ops-site/internal/feature/logaggr/ui/index.html`
- ops-site 代理 handler：`ops-site/internal/feature/logaggr/handler.go`
- ops-site 上游客户端：`ops-site/internal/shell/upstream/client.go`
- new-api 日志路由：`router/api-router.go`
- new-api 日志控制器：`controller/log.go`
