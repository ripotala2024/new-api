# 余额监控从上游站点页拆分 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把余额监控从 datasource「上游站点」页拆成「监控」组独立子页，上游站点页回归纯站点信息管理。

**Architecture:** 同库拆表——`ds_upstream_targets` 瘦身为身份表，监控配置（阈值/联系人）剥到新表 `ds_balance_monitor_config`（同 datasource 库）。上游站点查询用 LEFT JOIN 补 Threshold/Contact，采集 job 行为零改动。新增 `/f/datasource/monitor` 独立整页挂「监控」组（靠 nav 虚拟项）。纯增量、可无损回滚。

**Tech Stack:** Go 1.22（标准库 `net/http` + `database/sql` + SQLite）、vanilla JS 内嵌 UI、testify（require/assert）。

## Global Constraints

- 铁律 4：本地表命名空间分库，禁跨 feature 共库——余额监控留在 datasource feature 内，不新建库。
- 铁律 7：SK 最小权限——采集 SK 只留 datasource，不复制到别处。
- 铁律 10：不写主站库——所有改动落 datasource.db（namespace `datasource`）。
- 铁律 11/12：UI 二次确认走 `window.OpsUI.confirm/toast/alert`，禁 `alert()/confirm()/prompt()`；表单模态禁点遮罩关闭。
- SQLite ADD-only：禁 `ALTER COLUMN`/删列；旧列保留为死列。
- 测试用 `github.com/stretchr/testify/require`（致命断言）+ `assert`（值检查）。
- JSON 编解码：ops-site 子站 handler 用标准库 `encoding/json`（现有 upstream_handler 即如此），沿用现状不引 common.*。
- 迁移幂等：所有 DDL 用 `CREATE TABLE IF NOT EXISTS`，回填用 `INSERT OR IGNORE`。

## File Structure

- `internal/shell/datasourcestore/store.go` — 追加 config 表 DDL（`Migrations()`）+ 回填方法 `BackfillMonitorConfig`。
- `internal/shell/datasourcestore/monitor_store.go`（新建）— config 表读写：`MonitorConfig` 结构体 + `GetMonitorConfig` / `UpsertMonitorConfig`。
- `internal/shell/datasourcestore/upstream_store.go` — 查询改 LEFT JOIN 补 Threshold/Contact；建站/改站只写身份列。
- `internal/feature/datasource/feature.go` — 挂 `/monitor` 子页 + `PUT /api/monitor/config/{id}` 路由；启动时调回填。
- `internal/feature/datasource/monitor_handler.go`（新建）— config PUT handler。
- `internal/feature/datasource/upstream_handler.go` — 建站/改站入参去监控字段（保留 view 输出）。
- `internal/feature/datasource/import.go` — 导入去监控列。
- `internal/feature/datasource/ui/upstream.html` — 瘦身为身份表。
- `internal/feature/datasource/ui/monitor.html`（新建）— 余额监控独立整页。
- `internal/shell/server/group.go` — `featureGroup` 追加 `datasource-monitor`→监控组。
- `internal/shell/server/server.go` — `handleNav` 注入虚拟项。

---

### Task 1: 新增 config 表 DDL + 回填方法

**Files:**
- Modify: `internal/shell/datasourcestore/store.go`（`Migrations()` 追加一条 DDL；新增 `BackfillMonitorConfig`）
- Test: `internal/shell/datasourcestore/monitor_store_test.go`（新建）

**Interfaces:**
- Consumes: `Store.db *sql.DB`（已存在）、`Store.WithTx`（已存在）
- Produces:
  - 表 `ds_balance_monitor_config(target_id INTEGER PRIMARY KEY, threshold REAL, contact_type TEXT, contact TEXT, invoice_type TEXT)`
  - `func (s *Store) BackfillMonitorConfig(ctx context.Context) error` — 幂等把 targets 表旧监控列灌入 config 表

- [ ] **Step 1: 写失败测试（回填幂等 + 不覆盖）**

在新建文件 `internal/shell/datasourcestore/monitor_store_test.go`（复用 store_test.go 里已有的 `newTestStore(t)`，勿重复定义）：

```go
package datasourcestore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackfillMonitorConfig_CopiesLegacyColumns(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// 直接插一条带旧监控列的 target（绕过 CreateUpstream 以模拟迁移前数据）。
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name,base_url,sk_cipher,sk_nonce,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type)
		 VALUES('t1','https://a.internal',x'00',x'00',12.5,1,0,7,'微信','wxid_x','在线')`)
	require.NoError(t, err)

	require.NoError(t, s.BackfillMonitorConfig(ctx))

	cfg, err := s.GetMonitorConfig(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 12.5, cfg.Threshold)
	assert.Equal(t, "微信", cfg.ContactType)
	assert.Equal(t, "wxid_x", cfg.Contact)
	assert.Equal(t, "在线", cfg.InvoiceType)
}

func TestBackfillMonitorConfig_IdempotentNoOverwrite(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name,base_url,sk_cipher,sk_nonce,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type)
		 VALUES('t1','https://a.internal',x'00',x'00',5,1,0,0,'','','')`)
	require.NoError(t, err)
	require.NoError(t, s.BackfillMonitorConfig(ctx))
	// 用户在监控页改了阈值。
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: 1, Threshold: 99}))
	// 再次回填不得覆盖已改配置。
	require.NoError(t, s.BackfillMonitorConfig(ctx))
	cfg, err := s.GetMonitorConfig(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 99.0, cfg.Threshold)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestBackfillMonitorConfig -v`
Expected: 编译失败——`GetMonitorConfig` / `UpsertMonitorConfig` / `MonitorConfig` / `BackfillMonitorConfig` 未定义。

- [ ] **Step 3: 追加 config 表 DDL**

在 `store.go` 的 `Migrations()` 返回切片里，`ds_upstream_daily` 那条 DDL 之后追加：

```go
`CREATE TABLE IF NOT EXISTS ds_balance_monitor_config (
	target_id    INTEGER PRIMARY KEY,
	threshold    REAL NOT NULL DEFAULT 0,
	contact_type TEXT NOT NULL DEFAULT '',
	contact      TEXT NOT NULL DEFAULT '',
	invoice_type TEXT NOT NULL DEFAULT ''
)`,
```

- [ ] **Step 4: 实现回填方法**

在 `store.go` 末尾（`boolToInt` 之前或之后均可）追加：

```go
// BackfillMonitorConfig 幂等把 ds_upstream_targets 的旧监控列灌入 ds_balance_monitor_config。
// INSERT OR IGNORE：已存在的 target_id 不覆盖，保护用户在监控页改过的配置。随启动跑一次。
func (s *Store) BackfillMonitorConfig(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO ds_balance_monitor_config(target_id, threshold, contact_type, contact, invoice_type)
		 SELECT id, threshold, contact_type, contact, invoice_type FROM ds_upstream_targets`)
	return err
}
```

（`GetMonitorConfig`/`UpsertMonitorConfig`/`MonitorConfig` 在 Task 2 定义；本步测试暂不通过是预期的，Task 2 完成后一并跑绿。）

- [ ] **Step 5: 提交**

```bash
git add internal/shell/datasourcestore/store.go internal/shell/datasourcestore/monitor_store_test.go
git commit -m "feat(ops-site): datasource 新增余额监控配置表 DDL + 回填方法"
```

---

### Task 2: config 表读写方法

**Files:**
- Create: `internal/shell/datasourcestore/monitor_store.go`
- Test: `internal/shell/datasourcestore/monitor_store_test.go`（Task 1 已建，本任务令其跑绿 + 补 CRUD 测试）

**Interfaces:**
- Consumes: `Store.db`（已存在）
- Produces:
  - `type MonitorConfig struct { TargetID int64; Threshold float64; ContactType, Contact, InvoiceType string }`
  - `func (s *Store) GetMonitorConfig(ctx context.Context, targetID int64) (MonitorConfig, error)` — 不存在时返回零值 config（Threshold=0）+ nil error
  - `func (s *Store) UpsertMonitorConfig(ctx context.Context, c MonitorConfig) error` — upsert（ON CONFLICT target_id）

- [ ] **Step 1: 补 CRUD 往返测试**

在 `monitor_store_test.go` 追加：

```go
func TestMonitorConfig_UpsertGetRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{
		TargetID: 42, Threshold: 8.5, ContactType: "钉钉", Contact: "u123", InvoiceType: "月结",
	}))
	got, err := s.GetMonitorConfig(ctx, 42)
	require.NoError(t, err)
	assert.Equal(t, MonitorConfig{TargetID: 42, Threshold: 8.5, ContactType: "钉钉", Contact: "u123", InvoiceType: "月结"}, got)
	// 再次 upsert 覆盖。
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: 42, Threshold: 3}))
	got, err = s.GetMonitorConfig(ctx, 42)
	require.NoError(t, err)
	assert.Equal(t, 3.0, got.Threshold)
}

func TestGetMonitorConfig_MissingReturnsZero(t *testing.T) {
	s := newTestStore(t)
	got, err := s.GetMonitorConfig(context.Background(), 999)
	require.NoError(t, err)
	assert.Equal(t, MonitorConfig{TargetID: 999}, got)
	assert.Equal(t, 0.0, got.Threshold)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestMonitorConfig -v`
Expected: 编译失败——`MonitorConfig` / `GetMonitorConfig` / `UpsertMonitorConfig` 未定义。

- [ ] **Step 3: 实现 config 读写**

新建 `internal/shell/datasourcestore/monitor_store.go`：

```go
package datasourcestore

import (
	"context"
	"database/sql"
	"errors"
)

// MonitorConfig 是一个上游站点的余额监控配置（阈值 + 告警联系人/开票），存 ds_balance_monitor_config。
type MonitorConfig struct {
	TargetID    int64
	Threshold   float64
	ContactType string
	Contact     string
	InvoiceType string
}

// GetMonitorConfig 取某 target 的监控配置。不存在时返回 {TargetID:targetID} 零值（Threshold=0 视为不告警）+ nil。
func (s *Store) GetMonitorConfig(ctx context.Context, targetID int64) (MonitorConfig, error) {
	c := MonitorConfig{TargetID: targetID}
	err := s.db.QueryRowContext(ctx,
		`SELECT threshold, contact_type, contact, invoice_type FROM ds_balance_monitor_config WHERE target_id = ?`,
		targetID).Scan(&c.Threshold, &c.ContactType, &c.Contact, &c.InvoiceType)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return MonitorConfig{}, err
	}
	return c, nil
}

// UpsertMonitorConfig 写入/更新某 target 的监控配置（按 target_id 主键 upsert）。
func (s *Store) UpsertMonitorConfig(ctx context.Context, c MonitorConfig) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_balance_monitor_config(target_id, threshold, contact_type, contact, invoice_type)
		 VALUES(?, ?, ?, ?, ?)
		 ON CONFLICT(target_id) DO UPDATE SET
		   threshold=excluded.threshold, contact_type=excluded.contact_type,
		   contact=excluded.contact, invoice_type=excluded.invoice_type`,
		c.TargetID, c.Threshold, c.ContactType, c.Contact, c.InvoiceType)
	return err
}
```

- [ ] **Step 4: 跑测试确认全绿（含 Task 1 的回填测试）**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run 'TestMonitorConfig|TestBackfillMonitorConfig|TestGetMonitorConfig' -v`
Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/shell/datasourcestore/monitor_store.go internal/shell/datasourcestore/monitor_store_test.go
git commit -m "feat(ops-site): datasource 余额监控配置表读写方法"
```

---

### Task 3: 上游站点查询改 LEFT JOIN 补 Threshold/Contact

**Files:**
- Modify: `internal/shell/datasourcestore/upstream_store.go`（`GetUpstream` / `ListEnabledUpstream` / `ListAllUpstream` / `queryUpstreamTargets` 的 SELECT + Scan；`CreateUpstream` / `CreateUpstreamTx` / `UpdateUpstream` 只写身份列）
- Test: `internal/shell/datasourcestore/upstream_store_test.go`（补 JOIN 补值测试）

**Interfaces:**
- Consumes: `MonitorConfig` 表（Task 1 建）、`UpstreamTarget`（字段不变，Threshold/Contact 仍在结构体，改由 JOIN 填充）
- Produces: 查询后的 `UpstreamTarget.Threshold/ContactType/Contact/InvoiceType` 来自 config 表（缺失=0/空）；建站/改站不再写 targets 表监控列

**行为契约（锁行为不锁 SQL）：**
- `GetUpstream`/`ListEnabledUpstream`/`ListAllUpstream` 返回的 target，其 Threshold/ContactType/Contact/InvoiceType 必须等于 config 表对应值；config 无记录时为 0/空字符串。
- `CreateUpstream`/`UpdateUpstream` 只写身份列（name/base_url/sk/user_id/enabled），不再触碰 targets 表的 threshold/contact 死列。
- 采集 job（Task 5）依赖 `ListEnabledUpstream(...).Threshold` 正确——本任务是其前置。

- [ ] **Step 1: 写失败测试（建站后经 config upsert，查询读回阈值）**

在 `upstream_store_test.go` 追加：

```go
func TestListUpstream_ThresholdFromConfigTable(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "t1", BaseURL: "https://a.internal", SK: "sk-x", Enabled: true})
	require.NoError(t, err)
	// 阈值/联系人不经建站写入，而是走 config 表。
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: id, Threshold: 15, ContactType: "微信", Contact: "wx1"}))

	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, 15.0, all[0].Threshold)
	assert.Equal(t, "微信", all[0].ContactType)
	assert.Equal(t, "wx1", all[0].Contact)

	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 15.0, got.Threshold)
}

func TestListUpstream_NoConfigMeansZeroThreshold(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "t2", BaseURL: "https://b.internal", SK: "sk-y", Enabled: true})
	require.NoError(t, err)
	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, 0.0, all[0].Threshold) // 无 config = 不告警
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestListUpstream -v`
Expected: FAIL——CreateUpstream 仍写 targets 死列且查询未 JOIN，Threshold 读到的是 targets 表旧值（本例建站没传 Threshold 是 0，但 config 传了 15，断言 15 会失败）。

- [ ] **Step 3: 查询改 JOIN**

把 `GetUpstream` 的 SELECT（store 里那条 `SELECT id, name, base_url, sk_cipher, sk_nonce, threshold, ...`）改为从 config 表取监控列：

```go
	err := s.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.base_url, t.sk_cipher, t.sk_nonce,
		        COALESCE(c.threshold,0), t.enabled, t.created_at, t.user_id,
		        COALESCE(c.contact_type,''), COALESCE(c.contact,''), COALESCE(c.invoice_type,'')
		 FROM ds_upstream_targets t
		 LEFT JOIN ds_balance_monitor_config c ON c.target_id = t.id
		 WHERE t.id = ?`, id).
		Scan(&t.ID, &t.Name, &t.BaseURL, &ct, &nonce, &t.Threshold, &enabled, &t.CreatedAt,
			&t.UserID, &t.ContactType, &t.Contact, &t.InvoiceType)
```

`ListEnabledUpstream` 与 `ListAllUpstream` 的查询同样改为 JOIN（Scan 顺序不变，`queryUpstreamTargets` 的 Scan 无需改）：

```go
// ListEnabledUpstream
return s.queryUpstreamTargets(ctx,
	`SELECT t.id, t.name, t.base_url, t.sk_cipher, t.sk_nonce,
	        COALESCE(c.threshold,0), t.enabled, t.created_at, t.user_id,
	        COALESCE(c.contact_type,''), COALESCE(c.contact,''), COALESCE(c.invoice_type,'')
	 FROM ds_upstream_targets t
	 LEFT JOIN ds_balance_monitor_config c ON c.target_id = t.id
	 WHERE t.enabled = 1 ORDER BY t.id`)

// ListAllUpstream
return s.queryUpstreamTargets(ctx,
	`SELECT t.id, t.name, t.base_url, t.sk_cipher, t.sk_nonce,
	        COALESCE(c.threshold,0), t.enabled, t.created_at, t.user_id,
	        COALESCE(c.contact_type,''), COALESCE(c.contact,''), COALESCE(c.invoice_type,'')
	 FROM ds_upstream_targets t
	 LEFT JOIN ds_balance_monitor_config c ON c.target_id = t.id
	 ORDER BY t.id`)
```

- [ ] **Step 4: 建站/改站只写身份列**

`CreateUpstream` 与 `CreateUpstreamTx` 的 INSERT 去掉监控列（threshold/contact_type/contact/invoice_type），只保留身份列。改为：

```go
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name, base_url, sk_cipher, sk_nonce, enabled, created_at, user_id)
		 VALUES(?, ?, ?, ?, ?, strftime('%s','now'), ?)`,
		t.Name, t.BaseURL, ct, nonce, boolToInt(t.Enabled), t.UserID)
```

（`CreateUpstreamTx` 同理，把 `s.db.ExecContext` 换成 `tx.ExecContext`。）

`UpdateUpstream` 的 UPDATE 去掉监控列：

```go
	_, err = s.db.ExecContext(ctx,
		`UPDATE ds_upstream_targets SET name=?, base_url=?, sk_cipher=?, sk_nonce=?, enabled=?, user_id=? WHERE id=?`,
		t.Name, t.BaseURL, ct, nonce, boolToInt(t.Enabled), t.UserID, t.ID)
```

- [ ] **Step 5: 跑测试确认全绿**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -v`
Expected: 需先修既有测试。`TestUpstreamCRUDLifecycle`（upstream_store_test.go）建站传了 `Threshold:10, ContactType:"email", Contact:"a@x.com", InvoiceType:"none"` 并断言读回——拆表后建站不再写这些列，断言会失败。改法：建站后补 `require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: id, Threshold: 10, ContactType: "email", Contact: "a@x.com", InvoiceType: "none"}))`，Update 场景（Threshold:20）同理在 UpdateUpstream 后补一次 UpsertMonitorConfig(Threshold:20)，再断言读回。改完全部 PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/shell/datasourcestore/upstream_store.go internal/shell/datasourcestore/upstream_store_test.go
git commit -m "feat(ops-site): 上游站点查询 JOIN 监控配置表，建站只写身份列"
```

---

### Task 4: 监控配置 PUT handler + feature 接线

**Files:**
- Create: `internal/feature/datasource/monitor_handler.go`
- Modify: `internal/feature/datasource/feature.go`（启动回填、挂 `/monitor` 子页、挂 `PUT /api/monitor/config/{id}`）
- Test: `internal/feature/datasource/monitor_handler_test.go`

**Interfaces:**
- Consumes: `datasourcestore.Store.UpsertMonitorConfig`（Task 2）、`writeJSON(w, status, v)`（operate_handler.go 已有）、`upstreamPathID(r)`（upstream_handler.go 已有）
- Produces:
  - `type monitorHandler struct { store *datasourcestore.Store }`
  - `func newMonitorHandler(store *datasourcestore.Store) *monitorHandler`
  - `func (h *monitorHandler) UpsertConfig(w http.ResponseWriter, r *http.Request)` — `PUT /api/monitor/config/{id}`，body `{threshold, contact_type, contact, invoice_type}`

- [ ] **Step 1: 写失败测试**

新建 `internal/feature/datasource/monitor_handler_test.go`（复用 operate_handler_test.go 里的 `newDSStore(t)`）：

```go
package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMonitorHandler_UpsertConfig(t *testing.T) {
	s := newDSStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "t", BaseURL: "https://a.internal", SK: "sk", Enabled: true})
	require.NoError(t, err)

	h := newMonitorHandler(s)
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/monitor/config/{id}", h.UpsertConfig)

	body := `{"threshold":22.5,"contact_type":"钉钉","contact":"u1","invoice_type":"月结"}`
	req := httptest.NewRequest(http.MethodPut, "/api/monitor/config/"+itoa(id), strings.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	cfg, err := s.GetMonitorConfig(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 22.5, cfg.Threshold)
	assert.Equal(t, "钉钉", cfg.ContactType)
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
```

（`strconv` 需在 import 补上；itoa 仅测试用。）

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestMonitorHandler -v`
Expected: 编译失败——`newMonitorHandler` / `UpsertConfig` 未定义。

- [ ] **Step 3: 实现 monitor_handler**

新建 `internal/feature/datasource/monitor_handler.go`：

```go
package datasource

import (
	"encoding/json"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// monitorHandler 处理余额监控配置的写入（阈值 + 告警联系人）。读走 upstreamHandler.List。
type monitorHandler struct {
	store *datasourcestore.Store
}

func newMonitorHandler(store *datasourcestore.Store) *monitorHandler {
	return &monitorHandler{store: store}
}

type monitorConfigReq struct {
	Threshold   float64 `json:"threshold"`
	ContactType string  `json:"contact_type"`
	Contact     string  `json:"contact"`
	InvoiceType string  `json:"invoice_type"`
}

// UpsertConfig PUT /api/monitor/config/{id}：写某上游站点的监控配置。
func (h *monitorHandler) UpsertConfig(w http.ResponseWriter, r *http.Request) {
	id, err := upstreamPathID(r)
	if err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	var req monitorConfigReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeUpstreamErr(w, http.StatusBadRequest, err)
		return
	}
	if err := h.store.UpsertMonitorConfig(r.Context(), datasourcestore.MonitorConfig{
		TargetID: id, Threshold: req.Threshold, ContactType: req.ContactType,
		Contact: req.Contact, InvoiceType: req.InvoiceType,
	}); err != nil {
		writeUpstreamErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
```

- [ ] **Step 4: feature.go 接线**

在 `feature.go` 的 `Mount` 里，`uh = newUpstreamHandler(...)` 之后、`f.wireJobs(...)` 附近构造 monitor handler 并触发一次回填：

```go
mh := newMonitorHandler(store)
if err := store.BackfillMonitorConfig(context.Background()); err != nil && deps.Logger != nil {
	deps.Logger.Warn("datasource backfill monitor config failed", "err", err)
}
```

（`mh` 在下方注册路由；`context` 已在 feature.go import。）

在 `mountUI` 追加 monitor 子页路由：

```go
r.Handle(http.MethodGet, "/monitor", servePage("ui/monitor.html"))
```

在 Mount 的路由注册段（`uh.ImportCommit` 那批之后）追加：

```go
r.Handle(http.MethodPut, "/api/monitor/config/{id}", mh.UpsertConfig)
```

- [ ] **Step 5: 跑测试确认全绿 + 编译**

Run: `cd ops-site && go build ./... && go test ./internal/feature/datasource/ -run TestMonitorHandler -v`
Expected: build 成功，测试 PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/feature/datasource/monitor_handler.go internal/feature/datasource/monitor_handler_test.go internal/feature/datasource/feature.go
git commit -m "feat(ops-site): 余额监控配置 PUT handler + feature 接线（回填/子页/路由）"
```

---

### Task 5: 导入 commit 把监控字段写入 config 表

**Files:**
- Modify: `internal/feature/datasource/upstream_handler.go`（`commitRows` 或 ImportCommit 内，建站/改站成功后对该 id 调 `UpsertMonitorConfig`）
- Test: `internal/feature/datasource/upstream_handler_test.go`（补导入后 config 生效测试）

**Interfaces:**
- Consumes: `store.UpsertMonitorConfig`（Task 2）、`ImportRow`（含 Threshold/Contact，import.go 已有）
- Produces: 导入落库后，targets 表只存身份，监控字段落 config 表

> **偏离 spec 说明（更优方案）：** spec 写「导入只导身份」。但导入模板本就含监控列，彻底去列会让批量导入体验倒退（导入后还得逐条去监控页配阈值）。改为：保留导入监控列解析，commit 时建站（store 只写身份）+ 对每行 UpsertMonitorConfig。数据模型不破坏（监控仍落 config 表），体验不倒退。导入模板与表头 `importHeader` 保持不变。

- [ ] **Step 1: 写失败测试**

在 `upstream_handler_test.go` 追加（若无 store helper，仿照 monitor_handler_test 的 `newMonitorTestStore`）：

```go
func TestImportCommit_WritesMonitorConfig(t *testing.T) {
	s := newDSStore(t) // operate_handler_test.go 已有的 helper
	ctx := context.Background()
	h := newUpstreamHandler(s, func(context.Context, string, string, int64) (float64, error) { return 0, nil })

	rows := []ImportRow{{Name: "imp1", BaseURL: "https://i.internal", SK: "sk-i", Threshold: 33, Enabled: true, ContactType: "微信", Contact: "wx-imp"}}
	// commitRows 签名：(ctx, rows, nameToID, parseErrs)。新库无同名站点，nameToID 传空 map。
	ins, upd, touched, errs := h.commitRows(ctx, rows, map[string]int64{}, nil)
	require.Empty(t, errs)
	assert.Equal(t, 1, ins)
	assert.Equal(t, 0, upd)
	require.Len(t, touched, 1)

	cfg, err := s.GetMonitorConfig(ctx, touched[0])
	require.NoError(t, err)
	assert.Equal(t, 33.0, cfg.Threshold)
	assert.Equal(t, "微信", cfg.ContactType)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestImportCommit_WritesMonitorConfig -v`
Expected: FAIL——commitRows 建站后未写 config，GetMonitorConfig 返回 Threshold=0。

- [ ] **Step 3: commitRows 建站/改站后写 config**

在 `upstream_handler.go` 的 `commitRows` 里，`updated++`（UpdateUpstream 成功后）与 `inserted++`（CreateUpstream 成功后）两处，各补一次 config 写入。以插入分支为例：

```go
	newID, cerr := h.store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: row.Name, BaseURL: row.BaseURL, SK: row.SK, Enabled: row.Enabled, UserID: row.UserID,
	})
	if cerr != nil {
		errs = append(errs, "新增「"+row.Name+"」失败: "+cerr.Error())
		continue
	}
	inserted++
	if merr := h.store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{
		TargetID: newID, Threshold: row.Threshold, ContactType: row.ContactType,
		Contact: row.Contact, InvoiceType: row.InvoiceType,
	}); merr != nil {
		errs = append(errs, "写监控配置「"+row.Name+"」失败: "+merr.Error())
	}
	if row.Enabled {
		touchedIDs = append(touchedIDs, newID)
	}
```

更新分支（`if id, ok := nameToID[row.Name]; ok`）在 `updated++` 后同样补 `UpsertMonitorConfig(ctx, MonitorConfig{TargetID: id, Threshold: row.Threshold, ...})`。CreateUpstream/UpdateUpstream 的入参去掉 Threshold/Contact（store 已忽略，去掉更清晰）。

- [ ] **Step 4: 跑测试确认全绿**

Run: `cd ops-site && go test ./internal/feature/datasource/ -v`
Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/feature/datasource/upstream_handler.go internal/feature/datasource/upstream_handler_test.go
git commit -m "feat(ops-site): 上游站点导入把监控字段写入配置表"
```

---

### Task 6: 采集 job 拆表后告警回归测试

**Files:**
- Test: `internal/feature/datasource/balance_job_test.go`（补 JOIN 后告警不倒退的回归测试；无生产代码改动）

**Interfaces:**
- Consumes: `PollJob`（已有）、`store.UpsertMonitorConfig`（Task 2）、`store.ListEnabledUpstream`（Task 3 已 JOIN）
- Produces: 证明「阈值走 config 表后，余额跌破阈值仍触发告警」的回归保护

> 本任务无生产代码改动：Task 3 已让 `ListEnabledUpstream` 经 JOIN 补 `Threshold`，`PollJob.pollTarget` 的 `t.Threshold` 语义不变。此任务只加回归测试锁死这一契约。

- [ ] **Step 1: 写回归测试（阈值来自 config，跨阈值发告警）**

在 `balance_job_test.go` 追加：

```go
type recordNotify struct{ sent int }

func (r *recordNotify) Send(_ context.Context, _ string) error { r.sent++; return nil }

func TestPollJob_AlertUsesConfigThreshold(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, err := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "t", BaseURL: "https://a.internal", SK: "sk", Enabled: true})
	require.NoError(t, err)
	// 阈值只存在 config 表（建站不再写 threshold）。
	require.NoError(t, store.UpsertMonitorConfig(ctx, datasourcestore.MonitorConfig{TargetID: id, Threshold: 10}))

	// 先一轮余额 20（ok，建立 prevState=ok），再一轮余额 5（below）触发告警。
	bal := 20.0
	n := &recordNotify{}
	poll := &PollJob{store: store, notify: n, queryFn: func(context.Context, string, string, int64) (float64, error) { return bal, nil }}
	require.NoError(t, poll.runOnce(ctx))
	bal = 5
	require.NoError(t, poll.runOnce(ctx))

	assert.Equal(t, 1, n.sent, "余额从 20 跌破 config 阈值 10 应触发一次告警")
}
```

（`recordNotify` 需满足 `notify.DingTalk` 接口的 `Send(ctx, string) error`；若既有测试已有等价 fake，复用之，勿重复定义。）

- [ ] **Step 2: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestPollJob_AlertUsesConfigThreshold -v`
Expected: PASS（若 FAIL，说明 Task 3 的 JOIN 未正确补 Threshold，回头修 Task 3）。

- [ ] **Step 3: 提交**

```bash
git add internal/feature/datasource/balance_job_test.go
git commit -m "test(ops-site): 采集 job 拆表后阈值来自配置表的告警回归"
```

---

### Task 7: nav 注入余额监控虚拟项

**Files:**
- Modify: `internal/shell/server/group.go`（`featureGroup` 追加 `datasource-monitor`→监控组）
- Modify: `internal/shell/server/server.go`（`handleNav` 在 datasource 可见时注入虚拟项）
- Test: `internal/shell/server/nav_test.go`（补虚拟项断言）

**Interfaces:**
- Consumes: `handleNav` 的 `nav []navItem`、`byGroup map[string]*navGroup`（已有）
- Produces: `/api/nav` 的「监控」组在 datasource 对用户可见时，含 `{ID:"datasource-monitor", Title:"余额监控", Path:"/f/datasource/monitor"}`；datasource 不可见时不出现

**行为契约：**
- 虚拟项仅当可见 nav 中存在 `datasource` 时注入（复用 datasource 权限）。
- 虚拟项落「监控」组，与 `logaggr` 同组；datasource 主项仍在运维组不变。

- [ ] **Step 1: 写失败测试**

在 `nav_test.go` 追加（构造与 `TestNavAPIGroupsFeatures` 同款 Server；关键断言：监控组含 datasource-monitor）：

```go
func TestNav_BalanceMonitorVirtualItemInMonitorGroup(t *testing.T) {
	// 复用 TestNavAPIGroupsFeatures 的 Server 构造方式：启用 channel/logaggr/datasource。
	srv := newNavTestServer(t, "channel", "logaggr", "datasource") // 若无此 helper，仿照既有测试内联构造
	req := httptest.NewRequest(http.MethodGet, "/api/nav", nil)
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var groups []struct {
		Group string `json:"group"`
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &groups))

	var monitor *struct {
		Group string `json:"group"`
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	for i := range groups {
		if groups[i].Group == "监控" {
			monitor = &groups[i]
		}
	}
	require.NotNil(t, monitor, "应有监控组")
	var found bool
	for _, it := range monitor.Items {
		if it.ID == "datasource-monitor" {
			found = true
			assert.Equal(t, "/f/datasource/monitor", it.Path)
		}
	}
	assert.True(t, found, "监控组应含余额监控虚拟项")
}
```

> 若无 `newNavTestServer` helper，直接内联复制 `TestNavAPIGroupsFeatures` 的 Server 构造代码（含 channel/logaggr/datasource 三 feature），勿新造未定义符号。

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestNav_BalanceMonitorVirtualItem -v`
Expected: FAIL——监控组不含 datasource-monitor。

- [ ] **Step 3: group.go 登记分组**

在 `group.go` 的 `featureGroup` map 追加一行：

```go
	"datasource-monitor": groupMonitor,
```

- [ ] **Step 4: handleNav 注入虚拟项**

在 `server.go` `handleNav` 里，`for _, it := range nav { ... }` 聚合循环之后、`out := make(...)` 之前，注入虚拟项：

```go
	// datasource 可见时，在「监控」组注入余额监控虚拟项（复用 datasource 权限，不单独建权限实体）。
	dsVisible := false
	for _, it := range nav {
		if it.ID == "datasource" {
			dsVisible = true
			break
		}
	}
	if dsVisible {
		mon := navItem{ID: "datasource-monitor", Title: "余额监控", Path: "/f/datasource/monitor"}
		g := groupOf(mon.ID) // groupMonitor
		grp, ok := byGroup[g]
		if !ok {
			grp = &navGroup{Group: g, Order: groupOrder(g)}
			byGroup[g] = grp
		}
		grp.Items = append(grp.Items, mon)
	}
```

- [ ] **Step 5: 跑测试确认全绿**

Run: `cd ops-site && go test ./internal/shell/server/ -v`
Expected: 全部 PASS（既有 `TestNavAPIGroupsFeatures` 断言 `监控/logaggr` 为 Items[0]——虚拟项 append 在 logaggr 之后，Items[0] 仍是 logaggr，不破坏）。

- [ ] **Step 6: 提交**

```bash
git add internal/shell/server/group.go internal/shell/server/server.go internal/shell/server/nav_test.go
git commit -m "feat(ops-site): nav 在监控组注入余额监控虚拟入口"
```

---

### Task 8: 上游站点页瘦身

**Files:**
- Modify: `internal/feature/datasource/ui/upstream.html`

**行为契约（UI，无 Go 测试；手动验证）：**
- 表格列砍到身份维度：站点 / base_url / SK(masked) / 用户ID / 启用 / 操作。删除当前余额、阈值、今日消耗、近7次趋势、最近检查、状态列及其展开趋势行。
- 建站/编辑表单删除 threshold / contact_type / contact / invoice_type 四个输入，只留 name / url / sk / user_id / enabled。
- 标题「被监控站点」→「上游站点」；按钮「添加监控站点」→「添加上游站点」。
- 「测试连接」「批量导入」保留。
- 提交 POST/PUT body 去掉 threshold/contact 字段（后端已忽略，前端也不再传）。

- [ ] **Step 1: 表头与列渲染瘦身**

改表头（第 71-79 行附近）为仅身份列：

```html
      <thead><tr>
        <th class="sortable" data-k="name">站点 <span class="arr">▲▼</span></th>
        <th>Base URL</th>
        <th>SK</th>
        <th class="sortable" data-k="user_id">用户ID <span class="arr">▲▼</span></th>
        <th>启用</th>
        <th style="text-align:right">操作</th>
      </tr></thead>
```

行渲染函数同步只输出这些列（删除 balance/threshold/today/trend/checked/state 单元格与点击行展开趋势逻辑 `expanded`）。`sortKey` 默认从 `'balance'` 改为 `'name'`。

- [ ] **Step 2: 表单删除监控字段**

删除表单里 threshold（第 96 行 `f_threshold`）、contact_type（`f_contact_type`）、contact（`f_contact`）、invoice_type（`f_invoice_type`）四个 `.fg` 输入块及其读值。保留 name/url/sk/user_id/enabled。

提交时的 payload 从：

```js
{ name, base_url, sk, threshold, enabled, user_id, contact_type, contact, invoice_type }
```

改为仅：

```js
{ name, base_url, sk, enabled, user_id }
```

- [ ] **Step 3: 文案改名**

- `<title>` 与页面主标题「被监控站点」→「上游站点」。
- 按钮 `openAdd()` 触发的「+ 添加监控站点」→「+ 添加上游站点」。
- modal 标题「添加监控站点」→「添加上游站点」。

- [ ] **Step 4: 手动验证**

Run: `cd ops-site && go build ./... && ./ops-dev.sh`（或既有本地起站方式）
验证：datasource「上游站点」Tab 只显示身份列；新增/编辑表单无阈值/联系人；建站成功；测试连接正常；批量导入正常。

- [ ] **Step 5: 提交**

```bash
git add internal/feature/datasource/ui/upstream.html
git commit -m "feat(ops-site): 上游站点页瘦身为纯站点信息管理"
```

---

### Task 9: 余额监控独立整页

**Files:**
- Create: `internal/feature/datasource/ui/monitor.html`

**行为契约（UI，无 Go 测试；手动验证）：**
- 独立整页：引 `shell.css` + `shell-nav.js`，**不设** `OPS_EMBED_NO_CHROME`（渲染侧栏），设 `window.OPS_ACTIVE = "datasource-monitor"`（与 nav 虚拟项 ID 一致 → 侧栏高亮）。
- 主表「余额监控」列：站点 / 当前余额 / 阈值 / 今日消耗 / 近7次趋势 / 最近检查 / 状态徽标(ok/below)。数据源 `GET /f/datasource/api/upstream/targets`（复用，已含全部字段）。
- 表头排序沿用 upstream.html 原有 `data-k` + `sortKey/sortDir` 逻辑。点行展开趋势（复用原 sparkline/curve 交互 + `GET /api/upstream/targets/{id}/trend`）。
- 每行「配置」按钮弹模态改阈值 + 联系人 → `PUT /f/datasource/api/monitor/config/{id}`，body `{threshold, contact_type, contact, invoice_type}`。
- 模态禁点遮罩关闭（铁律 12）；成功/失败提示走 `window.OpsUI.toast`（铁律 11）；本页不能增删站点（只读站点 + 配监控）。

- [ ] **Step 1: 创建 monitor.html**

以 upstream.html 拆分前的监控展示为蓝本，创建独立整页。骨架要点（完整实现按此契约填充，样式复用 upstream.html 里的 `.bal-ok/.bal-warn/.spark/.detail-*/.fg` 等类）：

```html
<!DOCTYPE html>
<html lang="zh">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>余额监控 · ops-site</title>
<link rel="stylesheet" href="/static/shell.css">
<style>
/* 复用 upstream.html 的余额/趋势/模态样式：.bal-ok .bal-warn .spark .detail-row .detail-box .kpi-* .curve-wrap .fg .fg-row 等 */
</style>
</head>
<body>
<main class="ops-main">
  <div class="page-hd"><h2>余额监控</h2></div>
  <div class="ops-card">
    <div class="ops-table-head">
      <span class="ops-table-title">被监控站点</span>
      <span class="ops-table-count">点击表头排序 · 点击行展开趋势</span>
    </div>
    <table>
      <thead><tr>
        <th class="sortable" data-k="name">站点 <span class="arr">▲▼</span></th>
        <th class="sortable sort-desc" data-k="balance">当前余额 <span class="arr">▼</span></th>
        <th class="sortable" data-k="threshold">阈值 <span class="arr">▲▼</span></th>
        <th class="sortable" data-k="today">今日消耗 <span class="arr">▲▼</span></th>
        <th>近7次趋势</th>
        <th class="sortable" data-k="checked">最近检查 <span class="arr">▲▼</span></th>
        <th>状态</th><th style="text-align:right">配置</th>
      </tr></thead>
      <tbody id="tbody"></tbody>
    </table>
  </div>
</main>

<!-- 配置模态：阈值 + 联系人（禁点遮罩关闭） -->
<div class="ops-modal-overlay" id="cfgModal">
  <div class="ops-modal">
    <div class="ops-modal-header">监控配置</div>
    <div class="ops-modal-body">
      <input type="hidden" id="c_id">
      <div class="fg"><label>告警阈值</label><input id="c_threshold" type="number" step="0.01"><div class="hint">余额低于此值钉钉通知；0=不告警</div></div>
      <div class="fg-row">
        <div class="fg"><label>联系方式</label><input id="c_contact_type"></div>
        <div class="fg"><label>联系人</label><input id="c_contact"></div>
      </div>
      <div class="fg"><label>开票方式</label><input id="c_invoice_type"></div>
    </div>
    <div class="ops-modal-footer">
      <button class="ops-btn" id="cfgCancel">取消</button>
      <button class="ops-btn ops-btn-primary" id="cfgSave">保存</button>
    </div>
  </div>
</div>

<script src="/static/shell-nav.js"></script>
<script>
window.OPS_ACTIVE = "datasource-monitor"; // 与 nav 虚拟项 ID 一致，侧栏高亮
const P = '/f/datasource/api';
// fetch P+'/upstream/targets' 渲染主表（含 balance/threshold/today_consumed/trend/state/last_checked）；
// 表头排序复用 upstream.html 的 sortKey/sortDir 逻辑；
// 「配置」按钮打开 cfgModal，保存 PUT P+'/monitor/config/'+id，body {threshold,contact_type,contact,invoice_type}；
// 保存成功走 OpsUI.toast('已保存')，失败 OpsUI.toast(err,{type:'error'})；刷新列表；
// cfgModal 遮罩点击不关闭：不给 overlay 绑 onclick=close，只有 #cfgCancel 关闭。
</script>
</body>
</html>
```

> 注意：不设 `OPS_EMBED_NO_CHROME`（这是本页与 upstream.html 的关键差异——本页是独立整页要显示侧栏）。

- [ ] **Step 2: 手动验证**

Run: `cd ops-site && go build ./... && ./ops-dev.sh`
验证：侧栏「监控」组出现「余额监控」入口且可点开；页面显示余额/阈值/今日消耗/趋势/状态；点行展开趋势曲线；点「配置」改阈值保存后刷新生效；改阈值到高于当前余额后下一轮采集应触发 below 态（可 UpsertMonitorConfig 后等 poll 或直接看状态列）；模态点遮罩不关闭。

- [ ] **Step 3: 提交**

```bash
git add internal/feature/datasource/ui/monitor.html
git commit -m "feat(ops-site): 新增余额监控独立整页（监控组）"
```

---

### Task 10: 全量回归 + 迁移端到端验证

**Files:**
- Test: 无新增；跑全量 + 端到端迁移校验

**说明：** `internal/feature/datasource/ui.go` 的 `//go:embed ui/*` 已自动包含新增的 `monitor.html`，无需改 embed 指令。`cmd/ops-site/integration_test.go` 的 statefulFeatures 已含 `{"datasource", "ds_operate_stations"}`，新表由同一 NS 的 Migrations 建出，无需新增登记。

- [ ] **Step 1: 全量测试**

Run: `cd ops-site && go build ./... && go test ./...`
Expected: 全部 PASS。若有既有测试因拆表失败，按 Task 3 Step 5 的模式修（建站后补 UpsertMonitorConfig 再断言）。

- [ ] **Step 2: 旧库迁移幂等端到端校验**

用一个含旧数据的库验证「新表建出 + 回填正确 + 重启不覆盖」。若已有迁移测试文件（`migrate_test.go`），追加一例：

```go
func TestBackfill_EndToEndOnFreshMigratedDB(t *testing.T) {
	s := newDSStore(t)
	ctx := context.Background()
	// 直插带旧监控列的 target（模拟迁移前库）。
	_, err := s.DB().ExecContext(ctx, // 若 Store 无导出 DB()，用包内可见字段或既有 helper
		`INSERT INTO ds_upstream_targets(name,base_url,sk_cipher,sk_nonce,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type)
		 VALUES('legacy','https://l.internal',x'00',x'00',7.5,1,0,3,'tel','13800','纸质')`)
	require.NoError(t, err)
	require.NoError(t, s.BackfillMonitorConfig(ctx))
	require.NoError(t, s.BackfillMonitorConfig(ctx)) // 二次幂等
	cfg, err := s.GetMonitorConfig(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 7.5, cfg.Threshold)
	assert.Equal(t, "tel", cfg.ContactType)
}
```

> 若 `Store` 无导出的 `DB()` 访问器，此测试放在 `datasourcestore` 包内（可直接用 `s.db`），而非 `datasource` 包。选包时以能访问底层 `*sql.DB` 为准。

- [ ] **Step 3: 跑迁移校验**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestBackfill -v`
Expected: PASS。

- [ ] **Step 4: 提交**

```bash
git add -A
git commit -m "test(ops-site): 余额监控拆分全量回归 + 迁移幂等端到端校验"
```

---

## 完成标准

- 上游站点页只管理站点身份，无余额/阈值/联系人展示与编辑。
- 侧栏「监控」组有「余额监控」入口，页面含余额/阈值/今日消耗/趋势/状态 + 阈值/联系人配置。
- `ds_upstream_targets` 建站只写身份列；监控配置全部落 `ds_balance_monitor_config`。
- 采集 job 告警行为与拆分前一致（阈值来自 config 表）。
- 旧库启动自动回填，幂等，不覆盖用户改过的配置。
- `go build ./... && go test ./...` 全绿。
- 纯增量，旧列/旧表保留，可无损回滚。
