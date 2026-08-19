# Kimi 余额监控接入说明

ops-site 渠道余额监控支持 `kimi` 站点类型，直连 Kimi 开放平台官方接口查余额。

## 配置方式

在「数据源设置 → 运营站点」新增站点，站点类型选 `kimi`：

| 字段 | 填写说明 |
|------|---------|
| 名称 | 自定义（如 `Kimi 生产`） |
| 站点类型 | `kimi` |
| 查余额 SK | Kimi API Key（`sk-...`），从 [API 密钥页面](https://platform.kimi.com/console/api-keys) 生成 |
| Base URL | 可留空。后端固定用官方域名，此字段不参与请求 |
| 用户ID | 可留空/填 0。Kimi 接口不需要 |
| 阈值 | **单位为人民币元**，余额低于此值触发告警 |

## 余额单位

**Kimi 站点的余额与阈值都是人民币（RMB），按 API 原值存储，不做汇率换算。**

这与 `new-api` 类型不同（后者按 `quota / 500000` 折算为美元）。同一套监控里两种货币并存，填阈值时按该站点自己的货币口径填。展示层不做换算，数值即接口原值。

## 接口契约

- 端点：`GET https://api.moonshot.cn/v1/users/me/balance`
- 认证：`Authorization: Bearer {SK}`（注意带 `Bearer ` 前缀，与 new-api 的裸 SK 不同）
- 成功响应：

```json
{
  "code": 0,
  "status": true,
  "data": {
    "available_balance": 49.58894,
    "voucher_balance": 46.58893,
    "cash_balance": 3.00001
  }
}
```

取 `data.available_balance`（可用余额，含现金 + 代金券）。按 Kimi 说明，该值 ≤ 0 时无法调用推理 API。

- 采集频率：与其他站点一致，5 分钟一轮。新增站点后会立即触发一次采集，不用等一个周期。

## 错误行为

| 场景 | 行为 |
|------|------|
| SK 无效（401/403） | 记一条失败历史（`err_msg` 含 `auth failed`），按告警收敛规则发「查询失败」告警 |
| 业务错误（`code != 0` 或 `status=false`） | 记失败历史，错误信息带上游 `code` |
| 余额绝对值 > 1000 万元 | 拒绝入库（防异常数据），记失败历史 |
| 网络失败 | 记失败历史。Kimi 类型不重试（重试仅对 `rpa` 类型启用） |

失败不影响同轮其他站点采集（故障隔离）。首次采集就失败的新站点不发通用失败告警，与既有行为一致。

## 限制

- 该接口只返回余额，不返回今日/本月/累计消耗。日聚合的消耗数据由余额差值推算（余额下降计消耗、上升计充值），与页面直抓型 RPA 站点相比精度较低。
- 域名固定为 `api.moonshot.cn`，不支持自定义代理地址。若需要走代理，得改 `balance_job.go` 中的 `kimiBalanceEndpoint`。

## 相关代码

- 查询实现：`internal/feature/datasource/balance_job.go` 的 `QueryBalanceKimi`
- 类型路由：同文件 `PollJob.queryBalance`
- 类型白名单：`internal/shell/datasourcestore/upstream_store.go` 的 `normalizeSiteType`
