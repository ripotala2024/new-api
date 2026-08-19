# sub2api 余额监控接入说明

ops-site 渠道余额监控支持 `sub2api` 站点类型，直连 [sub2api](https://github.com/Wei-Shaw/sub2api) 自建站点的网关接口查余额，不依赖 RPA 浏览器抓取。

## 配置方式

在「数据源设置 → 渠道余额监控」新增站点，站点类型选 `sub2api`：

| 字段 | 填写说明 |
|------|---------|
| 名称 | 自定义（如 `OneBool`） |
| 站点类型 | `sub2api` |
| 查余额 SK | 站点的**网关 API Key**（`sk-...`），在站点「API 密钥」页生成 |
| Base URL | 站点根地址，如 `https://onebool.com`。**不要带 `/dashboard` 等页面路径**，后端会拼接 `/v1/usage` |
| 用户ID | 可留空/填 0。sub2api 只认 Bearer 头，此字段不参与请求 |
| 阈值 | **单位为美元**，余额低于此值触发告警 |
| RPA 登录页模式 | 留空。该字段只对 `rpa` 类型生效 |

### SK 用哪一个

sub2api 有两套互不通用的凭据，接监控要用前者：

- **网关 API Key**（`sk-xxx`）：调 `/v1/*` 网关接口用，也就是平时给客户端配的那个 key。**监控填这个。**
- **面板 JWT**：登录后台后签发，调 `/api/v1/*` 面板接口用，有效期短。用它调 `/v1/usage` 会返回 401 `INVALID_TOKEN`。

## 余额单位

**sub2api 站点的余额与阈值都是美元（USD），按接口原值存储，不做汇率换算。**

与 `new-api` 类型（按 `quota / 500000` 折算）和 `kimi` 类型（人民币原值）都不同。同一套监控里多种货币并存，填阈值时按该站点自己的货币口径填。

## 接口契约

- 端点：`GET {BaseURL}/v1/usage`
- 认证：`Authorization: Bearer {SK}`
- 成功响应（节选自 onebool.com 实测）：

```json
{
  "mode": "unrestricted",
  "isValid": true,
  "planName": "钱包余额",
  "balance": 411.18284165,
  "remaining": 411.18284165,
  "unit": "USD",
  "daily_usage": [],
  "usage": {
    "today": { "actual_cost": 0, "requests": 0 },
    "total": { "actual_cost": 0.06, "requests": 1 },
    "rpm": 0, "tpm": 0
  }
}
```

取值规则：

- 优先取 `balance`，缺失时回退 `remaining`。钱包模式（`mode=unrestricted` 且非订阅组）两者同值；订阅模式只有 `remaining`，表示订阅剩余额度。
- `isValid=false` 表示 Key 已失效或被禁用，此时余额不可信，直接记失败。
- 余额为 `0` 是合法业务态（用完了），不当作「字段缺失」回退 —— 代码里用 `*float64` 而非零值判断来区分这两种情况。
- 负余额（欠费）照常入库，只做对称限幅。

- 采集频率：与其他站点一致，5 分钟一轮。新增站点后会立即触发一次采集，不用等一个周期。

## 消耗数据口径（重要）

**`sub2api` 类型只采集余额，消耗字段（今日/近7天/本月/累计）一律留空，由余额差值推算。**

原因：响应里的 `usage.*` 是**当前这个 API Key** 维度的统计（上游 `GatewayHandler.Usage` 按 `apiKey.ID` 过滤），不是账户级。只有 `balance`/`remaining` 是账户钱包余额。

实测对比可见量级差异 —— onebool 用一个新建的 key 接入时：

| 字段 | 账户级真实值（RPA 抓取） | `/v1/usage` 返回（本 Key 维度） |
|------|------|------|
| balance | 411.182842 | 411.18284165 ✅ 一致 |
| 累计消耗 | 3466.99 | 0.06 ❌ 差 5 万倍 |
| 近7天 / 本月 | 241.83 | 无此字段 |

若把 `usage.total` 直接填进历史，账户累计消耗曲线会断崖式归零。所以 `queryBalance` 的 sub2api 分支只返回 `RPASnapshot{Balance: bal}`，其余字段保持 `nil` —— 这正是 `RPASnapshot` 消耗字段 `nil` 的既定语义：「未抓到，展示层回退推算」。

代价是失去页面直抓的精确周/月消耗，换来的是余额采集不再依赖浏览器。**从 RPA 迁过来的站点，历史消耗数据保留不变，迁移后的新数据点转为推算值。**

### 查询参数不可用

上游 handler 源码支持 `days` / `start_date` / `end_date` / `timezone`，但 onebool 实例实测**完全忽略这些参数**（5 组不同参数返回字节级相同，`daily_usage` 恒为 `[]`）。接入新站点时不要指望日粒度数据，除非实测确认该实例支持。

## 错误行为

| 场景 | 行为 |
|------|------|
| SK 无效（401/403） | 记失败历史（`err_msg` 含 `auth failed`），按告警收敛规则发「查询失败」告警 |
| `isValid=false` | 记失败历史，`err_msg` 含 `key invalid` |
| 两个余额字段都缺失 | 记失败历史，`err_msg` 含 `no balance in response` |
| 余额绝对值 > 10 亿美元 | 拒绝入库（防异常数据），记失败历史 |
| 响应非 JSON（如被 WAF 拦成 HTML） | 记失败历史，`err_msg` 含 `parse response` |
| 5xx / 网络失败 | 记失败历史。sub2api 类型不重试（重试仅对 `rpa` 类型启用） |

失败不影响同轮其他站点采集（故障隔离）。首次采集就失败的新站点不发通用失败告警，与既有行为一致。

## 从 RPA 迁移已有站点

以 OneBool 为例（已于 2026-08-08 完成迁移）：

1. 备份 `data/datasource.db`
2. 在站点编辑弹窗改三项：
   - 站点类型 `rpa` → `sub2api`
   - Base URL 去掉页面路径（`https://onebool.com/dashboard` → `https://onebool.com`）
   - 查余额 SK 换成网关 API Key（原先存的是 RPA 适配器名 `onebool`）
3. 保存后等一轮采集，核对余额与迁移前最后一个成功点是否连续

SK 经 `OPS_SECRET_KEY` 派生的 AES-256-GCM 加密落库，不要用 sqlite3 直接改 `sk_cipher`。弹窗里 SK 留空表示保留原值，填新值才覆盖。

`rpa_currency` 字段迁移后可以留着不清 —— sub2api 分支不读它。

### 迁移动因

OneBool 迁移前的 RPA 链路近 7 天 883 个采集点仅成功 181 个（成功率 20.5%），且连续采集点数值逐位相同，疑似读到页面缓存而非实时值。RPA 依赖前端 `localStorage` token 与 DOM/接口结构，站点改版即失效；官方接口没有这些脆弱点。

## 相关代码

- 查询实现：`internal/feature/datasource/balance_job.go` 的 `QueryBalanceSub2API`
- 类型路由：同文件 `PollJob.queryBalance`
- 类型白名单：`internal/shell/datasourcestore/upstream_store.go` 的 `normalizeSiteType`
- 测试：`internal/feature/datasource/balance_job_test.go` 的 `TestQueryBalanceSub2API`、`TestPollJob_QueryBalanceRoutesSub2API`
- 前端类型下拉：`internal/feature/datasource/ui/upstream.html`
