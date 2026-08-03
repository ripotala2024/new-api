# Kimi 渠道余额查询支持实施计划

> **执行状态：已完成**（2026-08-03，分支 `feat/ops-site-kimi-balance`）
> 本文档已按实际落地结果修订：**Kimi 余额单位是人民币（RMB），原值入库，不做货币换算**。

**Goal:** 在 ops-site 渠道余额监控中新增 `kimi` 站点类型，走 Kimi 官方 API 查余额。

**Architecture:** `balance_job.go` 新增 `QueryBalanceKimi`，遵循既有 `QueryBalance` 的函数签名契约（`ctx, baseURL, sk, userID → (float64, error)`），直接返回 API 的人民币原值。`PollJob.queryBalance` 按 `site_type == "kimi"` 路由到该函数，与既有 `rpa` 分支并列。store 层 `normalizeSiteType` 白名单放行 `kimi`，前端站点类型下拉补 `kimi` 选项。

**Tech Stack:** Go 1.22+、net/http、encoding/json、testify、httptest

## Global Constraints

- 遵循 `ops-site/CLAUDE.md` 铁律与 `AGENTS.md` 后端测试规范
- **余额单位：人民币（RMB），原值存储，不换算美元**
- 响应体读取限幅走既有 `maxResponseBodySize`（1MB）
- 错误信息须可定位（区分认证失败 / 业务错误码 / 数据越界）

## Kimi API 契约

- 端点：`GET https://api.moonshot.cn/v1/users/me/balance`
- 认证：`Authorization: Bearer {sk}`（**带 `Bearer ` 前缀**，与 new-api 的裸 SK 不同）
- 成功响应：`{"code":0,"status":true,"data":{"available_balance":49.58,"voucher_balance":46.58,"cash_balance":3.00}}`
- 取值字段：`data.available_balance`（人民币元，含现金 + 代金券）
- 失败响应：401/500 返回 `{"error":{"message":...,"type":...,"code":...}}`

---

## Task 1: 新增 QueryBalanceKimi

**Files:**
- Modify: `internal/feature/datasource/balance_job.go`（`QueryBalance` 之后）

**Interfaces:**
- Produces: `func QueryBalanceKimi(ctx context.Context, baseURL, sk string, userID int64) (float64, error)`
  - `baseURL`、`userID` 保留仅为契约兼容，实际忽略（Kimi 固定官方域名，无需 user id）
  - 返回值单位：RMB

- [x] **Step 1: 声明端点与限幅常量**

`kimiBalanceEndpoint` 必须是 `var` 而非 `const` —— 测试要替换成 httptest 地址，常量不可赋值（本次实施踩过此坑）。

```go
var (
	kimiBalanceEndpoint = "https://api.moonshot.cn/v1/users/me/balance"
)

const (
	maxKimiBalance = 10000000.0 // 1000万元人民币上限，防异常数据
)
```

- [x] **Step 2: 实现查询函数**

```go
// QueryBalanceKimi 查询 Kimi 官方 API 余额（返回人民币原值）。
// API: GET https://api.moonshot.cn/v1/users/me/balance
// Auth: Authorization: Bearer {sk}
// Response: {"code":0,"data":{"available_balance":49.58},"status":true}
// baseURL 参数保留（兼容接口契约），实际忽略（Kimi 固定用官方域名）。
// 返回值单位：人民币（RMB），不转换为美元。
func QueryBalanceKimi(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kimiBalanceEndpoint, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sk)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return 0, fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodySize))
	if err != nil {
		return 0, fmt.Errorf("read body: %w", err)
	}

	var kimiResp struct {
		Code   int  `json:"code"`
		Status bool `json:"status"`
		Data   struct {
			AvailableBalance float64 `json:"available_balance"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &kimiResp); err != nil {
		return 0, fmt.Errorf("parse response: %w", err)
	}

	if kimiResp.Code != 0 || !kimiResp.Status {
		return 0, fmt.Errorf("upstream returned code=%d status=%v", kimiResp.Code, kimiResp.Status)
	}

	balance := kimiResp.Data.AvailableBalance
	// 防异常数据：按 1000万元人民币上限
	if math.Abs(balance) > maxKimiBalance {
		return 0, fmt.Errorf("invalid balance: %.2f RMB exceeds max", balance)
	}

	return balance, nil
}
```

- [x] **Step 3: 验证编译**

Run: `go build ./internal/feature/datasource`
Expected: Success

- [x] **Step 4: 提交**

```bash
git add internal/feature/datasource/balance_job.go
git commit -m "feat(ops-site): add Kimi balance query function"
```

---

## Task 2: QueryBalanceKimi 单元测试

**Files:**
- Modify: `internal/feature/datasource/balance_job_test.go`

**Interfaces:**
- Consumes: `QueryBalanceKimi`、包级变量 `kimiBalanceEndpoint`（测试内替换后 defer 还原）

- [x] **Step 1: 四个场景测试**

覆盖：成功取 RMB 原值、401 认证失败、`code != 0` 业务错误、余额越界。成功用例同时断言请求方法、路径与 `Bearer` 前缀。

```go
func TestQueryBalanceKimi_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/users/me/balance", r.URL.Path)
		require.Equal(t, "Bearer test-kimi-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"status":true,"data":{"available_balance":360.5}}`))
	}))
	defer srv.Close()

	oldEndpoint := kimiBalanceEndpoint
	kimiBalanceEndpoint = srv.URL + "/v1/users/me/balance"
	defer func() { kimiBalanceEndpoint = oldEndpoint }()

	balance, err := QueryBalanceKimi(context.Background(), "ignored-base-url", "test-kimi-key", 0)
	require.NoError(t, err)
	assert.InDelta(t, 360.5, balance, 0.01) // 返回 RMB 原值，不转换
}
```

其余三例同构：`401` 断言 `auth failed`；`{"code":1001,"status":false}` 断言 `code=1001`；`available_balance: 20000000` 断言 `exceeds max`。

- [x] **Step 2: 运行测试**

Run: `go test -v ./internal/feature/datasource -run TestQueryBalanceKimi`
Expected: 4 passed

- [x] **Step 3: 提交**

```bash
git add internal/feature/datasource/balance_job.go internal/feature/datasource/balance_job_test.go
git commit -m "test(ops-site): add Kimi balance query tests"
```

---

## Task 3: 接入 PollJob 路由与 store 白名单

**Files:**
- Modify: `internal/feature/datasource/balance_job.go`（`queryBalance` 加 kimi 分支）
- Modify: `internal/shell/datasourcestore/upstream_store.go`（`normalizeSiteType` 白名单）
- Modify: `internal/feature/datasource/ui/upstream.html`（站点类型下拉）
- Test: `internal/feature/datasource/balance_job_test.go`、`internal/shell/datasourcestore/consume_store_test.go`

**Interfaces:**
- Consumes: `QueryBalanceKimi`（Task 1）
- Produces: `site_type == "kimi"` 端到端生效（写库不被降级 → 采集走官方 API）

- [x] **Step 1: queryBalance 增加 kimi 分支**

插在 `rpa` 分支之后、默认 `queryFn` 分支之前：

```go
	// Kimi 官方 API 分支
	if t.SiteType == "kimi" {
		bal, err := QueryBalanceKimi(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}

	// 默认：new-api / sub2api 等其他类型
	bal, err := j.queryFn(ctx, t.BaseURL, t.SK, t.UserID)
```

- [x] **Step 2: 放行 store 白名单（本次实施发现的关键缺口）**

`normalizeSiteType` 是未知类型静默降级为 `new-api` 的收口点。不改这里，`kimi` 站点入库即变 `new-api`，采集会错误地打 `/api/user/self`，且不会报错——只会一直查失败。

```go
// normalizeSiteType 归一站点类型：仅 new-api/sub2api/rpa/kimi 有效，空/未知归为 new-api。
func normalizeSiteType(siteType string) string {
	switch siteType {
	case "new-api", "sub2api", "rpa", "kimi":
		return siteType
	default:
		return "new-api"
	}
}
```

同步把 `UpstreamTarget.SiteType` 字段注释补上 `kimi`。

- [x] **Step 3: 前端下拉补选项**

`ui/upstream.html` 的 `#f_site_type`：

```html
            <option value="rpa">rpa</option>
            <option value="kimi">kimi</option>
```

并把 hint 补一句：`kimi 走官方接口，只需填 SK（余额单位为人民币）。`

- [x] **Step 4: 路由测试（默认 queryFn 打桩为报错，被调即失败）**

```go
func TestPollJob_QueryBalanceRoutesKimi(t *testing.T) {
	// httptest 返回 available_balance: 520.88，断言 snap.Balance == 520.88
	job := &PollJob{
		queryFn: func(context.Context, string, string, int64) (float64, error) {
			return 0, fmt.Errorf("default queryFn must not be called for kimi")
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	target := datasourcestore.UpstreamTarget{ID: 1, SiteType: "kimi", SK: "test-kimi-key"}
	snap, err := job.queryBalance(context.Background(), target)
	require.NoError(t, err)
	assert.InDelta(t, 520.88, snap.Balance, 0.01)
}
```

- [x] **Step 5: 失败落库测试**

`TestPollJob_KimiFailureWritesFailedHistory`：401 上游 → `runOnce` 后 `UpstreamLastSuccess` 为 `false`，且 history 落一条 `ok=0`、`err_msg` 含 `auth failed`。

注意：`UpstreamHistorySince` 的 SQL 硬过滤 `ok = 1`，读不到失败点（本次踩坑），失败记录须直接查 `ds_upstream_history` 断言。该测试因此自建 `*sql.DB` 而非复用只返回 store 的 `newDSStore`。

- [x] **Step 6: store 持久化回归测试**

`consume_store_test.go` 新增 `TestUpstreamAttrs_KimiTypePersisted`：`CreateUpstream(SiteType:"kimi")` 后 `GetUpstream` 与 `ListEnabledUpstream` 均须读回 `kimi`。这条锁住 Step 2 的白名单，防止后续重构把 `kimi` 漏掉而静默回归。

- [x] **Step 7: 验证与提交**

Run: `go test ./...` → 655 passed；`go vet` 无问题

```bash
git commit -m "feat(ops-site): route kimi site type to Kimi official balance API"
```

---

## Task 4: 功能文档

**Files:**
- Create: `docs/kimi-balance-integration.md`

- [x] **Step 1: 写配置与限制说明**

内容要点：配置字段填法（只需 SK，Base URL 与用户ID 留空/忽略）、阈值单位为人民币、API 契约、错误行为表、限制（无消耗明细、单位与其他站点不同）。

- [x] **Step 2: 提交**

```bash
git add docs/kimi-balance-integration.md
git commit -m "docs(ops-site): add Kimi balance integration guide"
```

---

## 实施结果

| Task | 状态 | 产出 |
|------|------|------|
| 1 | 完成 | `QueryBalanceKimi`，返回 RMB 原值 |
| 2 | 完成 | 4 个单元测试（成功 / 401 / 业务错误 / 越界） |
| 3 | 完成 | PollJob 路由 + store 白名单 + 前端选项 + 3 个测试 |
| 4 | 完成 | `docs/kimi-balance-integration.md` |

验证：`go test ./...` 655 passed，`go vet` 无问题，`go build ./cmd/...` 成功。

## 本次实施的三处计划外修正

1. **`kimiBalanceEndpoint` 必须是 `var`** —— 原计划写成 `const`，测试无法替换端点，编译报 `cannot assign`。
2. **`normalizeSiteType` 白名单是必改项** —— 原计划漏了这一层，`kimi` 会被静默降级成 `new-api`，症状是 panic/查询打错端点，而非明确报错。已补回归测试锁住。
3. **失败历史读不到** —— `UpstreamHistorySince` 硬过滤 `ok = 1`，断言失败记录须直接查表。

## 已知限制与后续可做

1. **单位不统一**：`new-api` 类型存美元，`kimi` 类型存人民币。阈值填写需按各站点货币口径，展示层不做换算。若后续要统一，应引入按站点的货币字段（`rpa_currency` 已有类似先例）而非在查询函数里硬编码汇率。
2. **无消耗明细**：Kimi 该接口只给余额，不给今日/本月/累计消耗，日聚合只能按余额差值推算消耗（走既有 `ComputeConsume`）。
3. **无超时**：沿用既有 `http.DefaultClient`（与 `QueryBalance` 一致），依赖调用方 ctx。若要收紧应统一改造两个函数，不单独给 Kimi 加。
4. **不重试**：`queryBalanceWithRetry` 仅对 `rpa` 重试，Kimi 首次失败即记失败。

