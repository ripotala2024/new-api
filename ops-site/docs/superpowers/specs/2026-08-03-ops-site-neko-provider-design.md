# ops-site Neko Provider 设计文档

**日期**: 2026-08-03  
**作者**: AI Assistant  
**状态**: 已批准

## 概述

为 ops-site 的余额查询系统新增 Neko provider（RPA 类型），通过 CDP 浏览器容器访问 https://nekocode.ai/dashboard，调用其后端 API 获取余额和消耗统计数据。

## 背景

### 需求来源
用户需要监控 Neko（https://nekocode.ai）站点的账户余额和消耗情况，与其他 RPA 类型站点（如 DeepSeek、BigModel、Kimi）统一管理。

### Neko 站点特征
- **类型**: API 型（非 DOM 抓取）
- **鉴权方式**: Cookie (`session`)，不使用 Authorization header
- **币种**: 美元（USD）
- **主要端点**: `/api/usage/summary` - 一次返回余额 + 今日/本月消耗
- **响应结构**:
  ```json
  {
    "data": {
      "balance": "4157.842282",           // 字符串形式的余额
      "today": {
        "stats": [{
          "total_quota": "222.372667"     // 今日消耗
        }]
      },
      "month": {
        "total_quota": "686.941954"       // 本月消耗
      }
    }
  }
  ```

## 架构设计

### 实现方式

在现有 RPA adapter 注册表（`internal/feature/datasource/rpa_adapter.go`）中新增 `"neko"` 条目，复用现有的 CDP 抽取框架。

**设计决策**：
1. **不使用 `ReloadBeforeExtract`**：API 调用不依赖 DOM，无需刷新页面
2. **单次 API 调用**：`/api/usage/summary` 一次返回所需全部数据（余额 + 今日 + 本月）
3. **Cookie 鉴权**：利用浏览器上下文自动携带同源 cookie，无需手动管理 token

### 数据流

```
用户配置 Neko 站点
  ↓
site_type = "rpa"
base_url = "https://nekocode.ai/dashboard"
sk = "neko"  ← adapter 名称
  ↓
PollJob 调用 queryBalance
  ↓
rpaFn (CDP) 连接浏览器
  ↓
导航到 https://nekocode.ai/dashboard
  ↓
eval(neko adapter 的 Extract JS)
  ↓
fetch /api/usage/summary (携带 cookie)
  ↓
解析响应：balance, today, month
  ↓
返回 RPASnapshot{Balance, Today, Month}
  ↓
写入 ds_balance_snapshots 表
```

## 实现细节

### 1. Adapter 注册

在 `rpaAdapters` map 中新增：

```go
"neko": {
    Name: "neko",
    Extract: `<压缩的 JS 表达式>`
}
```

### 2. 抽取 JS 逻辑

**功能**：
- 调用 `/api/usage/summary` API
- 解析 `data.balance`（字符串转浮点数）
- 提取 `data.today.stats[0].total_quota`（今日消耗）
- 提取 `data.month.total_quota`（本月消耗）
- 处理 401/403 返回 `auth-expired` 错误

**压缩后的单行表达式**：
```javascript
(async()=>{try{const r=await fetch('/api/usage/summary',{credentials:'include'});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();const d=j.data||j;const num=x=>x==null?null:parseFloat(x);const value=num(d.balance);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const todayStats=d.today&&d.today.stats&&d.today.stats[0];const today=todayStats?num(todayStats.total_quota):null;const month=d.month?num(d.month.total_quota):null;return JSON.stringify({ok:true,value,today,month,raw:'neko-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()
```

**返回格式**：
```json
{
  "ok": true,
  "value": 4157.842282,      // 余额（美元）
  "today": 222.372667,       // 今日消耗
  "month": 686.941954,       // 本月消耗
  "raw": "neko-api"
}
```

### 3. 错误处理

| 场景 | JS 返回 | 系统行为 |
|------|---------|----------|
| session cookie 失效 | `{ok: false, err: 'auth-expired'}` | 触发 `RPAAuthExpiredError`，暂停采集，发送钉钉告警 |
| API 无余额字段 | `{ok: false, err: 'no-balance'}` | 记录错误日志，跳过本次采集 |
| 网络超时/异常 | `{ok: false, err: <异常信息>}` | 触发重试机制（`queryBalanceWithRetry`） |

### 4. 登录态保护

- **检测方式**: API 返回 401/403 状态码
- **保护机制**: 
  - `balance_job.go` 捕获 `auth-expired` 并包装为 `RPAAuthExpiredError`
  - 暂停该站点的余额采集
  - 通过钉钉 webhook 发送告警（如已配置）
- **恢复方式**: 手动在 CDP 容器浏览器中重新登录 Neko

## 配置要求

### 环境变量
无需新增，复用现有配置：
- `OPS_RPA_CDP_URL=http://localhost:9222`

### CDP 容器
复用现有 `deploy/browser-rpa/docker-compose.yml`：
```yaml
services:
  browser-rpa:
    image: chromedp/headless-shell:latest
    ports:
      - "9222:9222"   # CDP 调试端口
      - "6080:80"     # noVNC 手动登录入口
    command:
      - --remote-debugging-address=0.0.0.0
      - --remote-debugging-port=9222
      - --no-sandbox
      - --disable-gpu
```

### 用户配置步骤
1. 启动 CDP 容器：`cd deploy/browser-rpa && docker-compose up -d`
2. 访问 http://127.0.0.1:6080，在容器浏览器中登录 https://nekocode.ai/dashboard
3. 在 ops-site 数据源设置页面添加 Neko 站点：
   - Name: "Neko"
   - Type: `rpa`
   - Balance URL: `https://nekocode.ai/dashboard`
   - Adapter: `neko`
4. 保存后，余额查询任务会自动运行

## 测试策略

### 单元测试
在 `internal/feature/datasource/rpa_adapter_test.go` 中：
- ✅ 验证 `lookupRPAAdapter("neko")` 返回正确的 adapter
- ✅ 验证 `rpaAdapterNames()` 包含 `"neko"`

### 集成测试（手动）
1. 启动 CDP 容器并登录 Neko 账号
2. 配置 Neko 站点（参考上方配置步骤）
3. 触发余额查询任务（手动或等待定时任务）
4. 检查日志输出：
   ```
   INFO rpa query succeeded target=Neko
   ```
5. 验证数据库 `ds_balance_snapshots` 表：
   - `balance` 字段有正确的余额值
   - `today_consumed` 有今日消耗
   - `month_consumed` 有本月消耗

### 登录态失效测试
1. 在 CDP 容器中清除 Neko 的 session cookie
2. 触发余额查询
3. 验证：
   - 日志输出 `WARN rpa auth expired, pausing polling`
   - 钉钉收到告警（如已配置）
   - 该站点采集暂停

## 限制与已知问题

### 1. 累计消耗数据缺失
**问题**: `/api/usage/summary` 不提供累计消耗字段  
**影响**: `ds_balance_snapshots.total_consumed` 为 NULL  
**可选方案**: 额外调用 `/api/usage/daily?start_date=2020-01-01&end_date=<today>` 并聚合所有 `total_quota`  
**当前决策**: 暂不实现，保持简单（一次 API 调用）

### 2. 近7天消耗数据缺失
**问题**: `/api/usage/summary` 不提供近7天字段  
**影响**: `ds_balance_snapshots.week_consumed` 为 NULL  
**可选方案**: 调用 `/api/usage/daily` 按日期范围查询并聚合  
**当前决策**: 暂不实现

### 3. Session 手动维护
**问题**: Neko 的 session cookie 需要用户手动在 CDP 容器中登录维护  
**影响**: Session 过期后需人工干预  
**缓解**: 
- ops-site 自动检测 `auth-expired` 并发送告警
- 钉钉通知提醒运维人员重新登录

## 安全考虑

1. **Session 加密**: Cookie 在浏览器上下文中，不经过 ops-site 代码，无需加密存储
2. **CDP 端点保护**: 
   - 仅监听 localhost（不对外暴露）
   - prod 模式下需配置网段白名单（已有机制）
3. **API 调用审计**: 所有余额查询操作记录在 `ds_balance_snapshots` 表，带时间戳和站点信息

## 文件变更清单

| 文件 | 变更类型 | 说明 |
|------|---------|------|
| `internal/feature/datasource/rpa_adapter.go` | 修改 | 在 `rpaAdapters` map 中新增 `"neko"` 条目 |
| `internal/feature/datasource/rpa_adapter_test.go` | 新增 | 添加 `TestLookupRPAAdapter_Neko` 和 `TestRPAAdapterNames_ContainsNeko` |

**预估工作量**: 约 15-20 分钟（代码改动 < 30 行，测试 < 20 行）

## 验证标准

实现完成的验证清单：
- [ ] 代码编译通过（`go build ./cmd/ops-site`）
- [ ] 单元测试通过（`go test ./internal/feature/datasource/...`）
- [ ] 手动集成测试：成功查询到 Neko 余额和消耗数据
- [ ] 登录态失效测试：触发 `auth-expired` 保护机制
- [ ] 文档更新：在 ops-site README 或用户手册中补充 Neko 配置说明（可选）

## 后续优化方向

1. **累计消耗聚合**: 如需累计数据，可在后续迭代中实现 `/api/usage/daily` 聚合逻辑
2. **自动 Session 刷新**: 探索通过 CDP 自动化登录（需处理验证码、2FA 等问题）
3. **多账户支持**: 同一 CDP 容器支持多个 Neko 账号的 session 隔离（通过 Chromium profiles）

## 参考资料

- [ops-site CLAUDE.md](../../../ops-site/CLAUDE.md) - ops-site 架构与规范
- [balance_job.go](../../../ops-site/internal/feature/datasource/balance_job.go) - 余额查询任务实现
- [rpa_adapter.go](../../../ops-site/internal/feature/datasource/rpa_adapter.go) - RPA adapter 注册表
- [rpa_cdp.go](../../../ops-site/internal/feature/datasource/rpa_cdp.go) - CDP 抽取引擎
