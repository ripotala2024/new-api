# ops-site 数据源设置统一 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 ops-site 三类数据源（运营站点 station / 上游站点 balance / 关联系统 portal）合并为统一「数据源设置」入口，单库多表存储 + 启动自动迁移 + 单入口三 Tab，旧三入口与代码包物理删除。

**Architecture:** 新建 `datasourcestore`（单库 `data/datasource.db` 三表，复用 AES crypto）与 `datasource` feature（吸收三套 CRUD handler + balance job + 单页三 Tab UI）。启动时 `buildDeps` 打开新库、跑一次性迁移（旧库存量搬入，上游 SK 明文改 AES 加密，旧库改名 `.migrated.bak`）、再从 `ds_operate_stations` 热加载 `station.Registry`。

**Tech Stack:** Go 1.22, database/sql + SQLite（modernc 驱动，经 localstore），AES-256-GCM（sha256 派生密钥），testify（require/assert），原生 HTML/JS（无框架）。

## Global Constraints

- JSON marshal/unmarshal 必须走 `common/*` 包装（本模块 ops-site 沿用其现有 `writeJSON`/`encoding/json` 局部用法，与既有 station/balance/portal handler 保持一致，不新增 encoding/json 依赖面）。
- 数据库代码须兼容 SQLite（ops-site 本地库固定 SQLite，DDL 用 `CREATE TABLE IF NOT EXISTS`，主键 `INTEGER PRIMARY KEY AUTOINCREMENT` / `TEXT PRIMARY KEY`）。
- 受保护标识 new-api / QuantumNous 一律不得改动（import 路径 `github.com/QuantumNous/new-api/ops-site/...` 原样保留）。
- 上游 relay 请求 DTO 的可选标量用指针 + omitempty（本计划不涉及 relay DTO，仅登记约束）。
- 函数 ≤ 50 行，文件 ≤ 500 行，嵌套 ≤ 3，圈复杂度 ≤ 10。
- OPS_SECRET_KEY 缺失或 < 32 字节 → fail fast（沿用现有语义）。
- testify：setup/致命断言用 `require`，非致命值检查用 `assert`；确定性表驱动，不写覆盖率/随机 fuzz 测试。
- 提交信息用中文，遵循 `type(scope): 描述` 约定。

## File Structure

新增：
- `internal/shell/datasourcestore/crypto.go` — AES-256-GCM 加解密器（从 stationstore 抽取，`skCipher`/`newCipher`/`seal`/`open`）。
- `internal/shell/datasourcestore/store.go` — NS=`datasource`，`Migrations()` 三表 DDL；运营站点 CRUD（`OperateRecord` + List/Get/Upsert/Delete）。
- `internal/shell/datasourcestore/upstream_store.go` — 上游站点 CRUD（`UpstreamTarget` + history/daily 方法，SK 加密）。
- `internal/shell/datasourcestore/linked_store.go` — 关联系统 CRUD（`LinkedSite` + List/Create/Update/Delete）。
- `internal/feature/datasource/feature.go` — 实现 shell.Feature，挂 API + UI + jobs。
- `internal/feature/datasource/operate_handler.go` — 运营站点 HTTP handler（原 station handler 迁入，路由 `/api/operate/*`）。
- `internal/feature/datasource/upstream_handler.go` — 上游站点 HTTP handler（原 balance handler 迁入，路由 `/api/upstream/*`）。
- `internal/feature/datasource/linked_handler.go` — 关联系统 HTTP handler（原 portal handler 迁入，路由 `/api/linked/*`）。
- `internal/feature/datasource/balance_job.go` — poll/daily job + provider（原 balance poll_job/daily_job/provider/consume 迁入）。
- `internal/feature/datasource/import.go` — 上游导入（原 balance import.go 迁入）。
- `internal/feature/datasource/migrate.go` — 启动一次性迁移（旧三库 → 新库，幂等，旧库改名）。
- `internal/feature/datasource/ui/index.html` — 单页三 Tab 壳，内联三片段（保持 <500 行需按 panel 拆分资源，见 Task 9）。
- 各文件对应 `_test.go`。

修改：
- `cmd/ops-site/serve.go` — features 列表、featureMigrations、buildDeps 加载路径。
- `internal/shell/server/group.go` — featureGroup 增删。

删除：
- `internal/feature/station/`、`internal/feature/balance/`、`internal/feature/portal/`、`internal/shell/stationstore/`。

## Task 1: datasourcestore — crypto + 运营站点 store

**Files:**
- Create: `internal/shell/datasourcestore/crypto.go`
- Create: `internal/shell/datasourcestore/store.go`
- Test: `internal/shell/datasourcestore/store_test.go`

**Interfaces:**
- Produces:
  - `const NS = "datasource"`
  - `func Migrations() []string` — 返回三表 + 索引的建表 DDL（本任务先只放 ds_operate_stations，后续任务追加）
  - `type skCipher`；`func newCipher(secret []byte) (*skCipher, error)`；`(*skCipher).seal(pt string) (ct, nonce []byte, err error)`；`(*skCipher).open(ct, nonce []byte) (string, error)`
  - `type OperateRecord struct { ID, Name, BaseURL, SK string; UID int; IsDefault bool; Sort int }`
  - `type Store struct{...}`；`func New(db *sql.DB, secret []byte) (*Store, error)`
  - `(*Store).ListOperate() ([]OperateRecord, error)`；`(*Store).GetOperate(id string) (OperateRecord, bool, error)`；`(*Store).UpsertOperate(rec OperateRecord) error`；`(*Store).DeleteOperate(id string) (bool, error)`

- [ ] **Step 1: 写 crypto.go（从 stationstore/crypto.go 原样迁入，改包名）**

```go
// Package datasourcestore 统一管理 ops-site 三类数据源的本地 SQLite 存储 + SK 加解密。
package datasourcestore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
)

// skCipher 用 AES-256-GCM 加解密令牌。密钥由 OPS_SECRET_KEY 经 SHA-256 派生成 32 字节。
type skCipher struct{ aead cipher.AEAD }

func newCipher(secret []byte) (*skCipher, error) {
	if len(secret) < 32 {
		return nil, errors.New("OPS_SECRET_KEY must be >= 32 bytes")
	}
	sum := sha256.Sum256(secret)
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &skCipher{aead: aead}, nil
}

func (c *skCipher) seal(plaintext string) (ciphertext, nonce []byte, err error) {
	nonce = make([]byte, c.aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	ciphertext = c.aead.Seal(nil, nonce, []byte(plaintext), nil)
	return ciphertext, nonce, nil
}

func (c *skCipher) open(ciphertext, nonce []byte) (string, error) {
	pt, err := c.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}
```

- [ ] **Step 2: 写 store.go（NS + Migrations 仅 operate 表 + Store 构造 + 运营站点 CRUD）**

DDL 与原 stations 表一致，表名改 `ds_operate_stations`。CRUD 逻辑从 stationstore/store.go 迁入，方法名加 `Operate` 后缀（`ListOperate`/`GetOperate`/`UpsertOperate`/`DeleteOperate`），语义完全一致：List/Get 解密 SK；Upsert 中 SK 为空复用原密文、IsDefault=true 清其他默认位、用事务；Delete 返回是否命中行。`Migrations()` 本步返回单元素切片（只含 ds_operate_stations 的 DDL，见 spec 第 5 节），后续 Task 3/5 追加其余表 DDL 到同一函数。

- [ ] **Step 3: 写失败测试**

```go
package datasourcestore

import (
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestOperateCRUDRoundTrip(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{
		ID: "main", Name: "主站", BaseURL: "https://a.com", UID: 1, SK: "sk-secret", IsDefault: true, Sort: 0,
	}))
	got, ok, err := s.GetOperate("main")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sk-secret", got.SK) // 解密后等于原值
	assert.True(t, got.IsDefault)
}

func TestUpsertOperateEmptySKKeepsOriginal(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "m", Name: "n", BaseURL: "u", UID: 1, SK: "keep"}))
	require.NoError(t, s.UpsertOperate(OperateRecord{ID: "m", Name: "n2", BaseURL: "u", UID: 1, SK: ""}))
	got, _, err := s.GetOperate("m")
	require.NoError(t, err)
	assert.Equal(t, "keep", got.SK)
	assert.Equal(t, "n2", got.Name)
}
```

- [ ] **Step 4: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestOperate -v`
Expected: 编译通过后 PASS（若 New/方法未实现则 FAIL）。

- [ ] **Step 5: 跑测试确认通过 + 提交**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -v`
Expected: PASS

```bash
git add ops-site/internal/shell/datasourcestore/
git commit -m "feat(ops-site): datasourcestore 运营站点 store + AES crypto"
```

## Task 2: datasourcestore — 关联系统 store

**Files:**
- Create: `internal/shell/datasourcestore/linked_store.go`
- Modify: `internal/shell/datasourcestore/store.go`（`Migrations()` 追加 ds_linked_sites DDL）
- Test: `internal/shell/datasourcestore/linked_store_test.go`

**Interfaces:**
- Consumes: `Store`（Task 1），`db *sql.DB` 字段
- Produces:
  - `type LinkedSite struct { ID int64; Name, URL, Icon string; Sort int }`
  - `(*Store).ListLinked() ([]LinkedSite, error)`；`(*Store).CreateLinked(s LinkedSite) (int64, error)`；`(*Store).UpdateLinked(s LinkedSite) (bool, error)`；`(*Store).DeleteLinked(id int64) error`

- [ ] **Step 1: `Migrations()` 追加 ds_linked_sites DDL**

在 store.go 的 `Migrations()` 返回切片追加（照搬 portal_sites，表名改 `ds_linked_sites`，字段 id/name/url/icon/sort/updated_at，见 spec 第 5 节）。

- [ ] **Step 2: 写 linked_store.go**

从 portal/store.go 迁入 List/Create/Update/Delete，方法名加 `Linked` 后缀，`SiteRow` 改名 `LinkedSite`。逻辑不变：List 按 sort,id 升序；Update 返回是否命中；updated_at 用 `time.Now().Unix()`。

- [ ] **Step 3: 写失败测试**

```go
func TestLinkedCRUD(t *testing.T) {
	s := newTestStore(t)
	id, err := s.CreateLinked(LinkedSite{Name: "grafana", URL: "https://g.com", Sort: 1})
	require.NoError(t, err)
	require.Positive(t, id)
	list, err := s.ListLinked()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "grafana", list[0].Name)

	ok, err := s.UpdateLinked(LinkedSite{ID: id, Name: "graf2", URL: "https://g2.com"})
	require.NoError(t, err)
	assert.True(t, ok)
	require.NoError(t, s.DeleteLinked(id))
	list, err = s.ListLinked()
	require.NoError(t, err)
	assert.Empty(t, list)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestLinked -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/
git commit -m "feat(ops-site): datasourcestore 关联系统 store"
```

## Task 3: datasourcestore — 上游站点 store（SK 加密）

**Files:**
- Create: `internal/shell/datasourcestore/upstream_store.go`
- Modify: `internal/shell/datasourcestore/store.go`（`Migrations()` 追加 ds_upstream_* DDL）
- Test: `internal/shell/datasourcestore/upstream_store_test.go`

**Interfaces:**
- Consumes: `Store` + `cipher`（Task 1）
- Produces（沿用 balance 类型语义，SK 落库改加密）：
  - `type UpstreamTarget struct { ID int64; Name, BaseURL, SK string; Threshold float64; Enabled bool; CreatedAt, UserID int64; ContactType, Contact, InvoiceType string }`
  - `type UpstreamHistory struct { ID, TargetID int64; Balance float64; OK bool; ErrMsg string; CheckedAt int64 }`
  - `(*Store).CreateUpstream(ctx context.Context, t UpstreamTarget) (int64, error)`（SK 加密后存 sk_cipher/sk_nonce）
  - `(*Store).GetUpstream(ctx, id int64) (UpstreamTarget, error)`（SK 解密）
  - `(*Store).UpdateUpstream(ctx, t UpstreamTarget) error`（SK 为空保留原密文）
  - `(*Store).DeleteUpstream(ctx, id int64) error`
  - `(*Store).ListEnabledUpstream(ctx) ([]UpstreamTarget, error)`；`(*Store).ListAllUpstream(ctx) ([]UpstreamTarget, error)`
  - `(*Store).InsertUpstreamHistory(ctx, p UpstreamHistory) error`
  - `(*Store).UpstreamHistorySince(ctx, targetID, sinceSec int64) ([]UpstreamHistory, error)`
  - `(*Store).UpstreamLastSuccess(ctx, targetID int64) (UpstreamHistory, bool, error)`
  - `(*Store).PurgeUpstreamHistoryBefore(ctx, beforeSec int64) (int64, error)`
  - `(*Store).UpsertUpstreamDaily(ctx, targetID int64, date string, open, close, consumed, recharged, min float64) error`
  - `(*Store).UpstreamDailySince(ctx, targetID int64, fromDate string) (...)`（返回结构沿用 balance daily 行类型，如 balance 原样）

- [ ] **Step 1: `Migrations()` 追加三表 DDL**

追加 ds_upstream_targets（sk_cipher/sk_nonce BLOB 替代明文 sk）、ds_upstream_history、ds_upstream_daily 及索引（见 spec 第 5 节）。

- [ ] **Step 2: 写 upstream_store.go**

从 balance/store.go 迁入全部方法，方法名加 `Upstream` 后缀。关键差异：`CreateUpstream`/`UpdateUpstream` 写库前 `cipher.seal(t.SK)`；`GetUpstream`/`ListAllUpstream`/`ListEnabledUpstream` 读库后 `cipher.open` 解密到 `SK` 字段。`UpdateUpstream` 中 SK 为空则复用原 sk_cipher/sk_nonce（对照 Task 1 UpsertOperate 的保留逻辑）。history/daily 方法无 SK，逻辑原样迁入。`ensureColumns` 不需要（新表 DDL 已含全部列）。

- [ ] **Step 3: 写失败测试**

```go
func TestUpstreamSKEncryptedRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "up1", BaseURL: "https://u.com", SK: "sk-up", Threshold: 5, Enabled: true})
	require.NoError(t, err)
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "sk-up", got.SK) // 解密回原值

	// 库内不应存明文
	var raw []byte
	require.NoError(t, s.db.QueryRow(`SELECT sk_cipher FROM ds_upstream_targets WHERE id=?`, id).Scan(&raw))
	assert.NotContains(t, string(raw), "sk-up")
}

func TestUpdateUpstreamEmptySKKeepsOriginal(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, _ := s.CreateUpstream(ctx, UpstreamTarget{Name: "u", BaseURL: "b", SK: "orig", Enabled: true})
	require.NoError(t, s.UpdateUpstream(ctx, UpstreamTarget{ID: id, Name: "u2", BaseURL: "b", SK: "", Enabled: true}))
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "orig", got.SK)
	assert.Equal(t, "u2", got.Name)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestUpstream -v && go test ./internal/shell/datasourcestore/ -run TestUpdateUpstream -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/
git commit -m "feat(ops-site): datasourcestore 上游站点 store（SK 改 AES 加密）"
```

## Task 4: datasource feature 骨架 + 运营站点 handler

**Files:**
- Create: `internal/feature/datasource/feature.go`
- Create: `internal/feature/datasource/operate_handler.go`
- Test: `internal/feature/datasource/operate_handler_test.go`

**Interfaces:**
- Consumes: `datasourcestore.Store`（Task 1-3），`shell.Router`/`shell.Deps`，`station.Registry`，`upstream.NewClient`
- Produces:
  - `func NewFeature() *Feature`；`(*Feature) ID() string { return "datasource" }`；`(*Feature) Title() string { return "数据源设置" }`
  - `(*Feature) Mount(r shell.Router, deps shell.Deps)`；`(*Feature) Migrations() []string { return datasourcestore.Migrations() }`；`(*Feature) Jobs() []jobs.Job`
  - `const NS = datasourcestore.NS`
  - `type operateHandler struct{ store *datasourcestore.Store; reg *station.Registry; http *http.Client }`；导出方法 List/Upsert/Delete/Test/SqlExecStatus/SqlExecToggle/SqlExecWhitelist

- [ ] **Step 1: 写 feature.go（骨架，仅挂 operate 路由 + UI；job/upstream/linked 后续 Task 追加）**

Mount 逻辑参照 station/feature.go：取 `deps.LocalDB(NS)`，`os.Getenv("OPS_SECRET_KEY")`，`datasourcestore.New(db, secret)`；失败降级只读。运营站点路由前缀改为 `/api/operate*`：

```go
r.Handle(http.MethodGet, "/api/operate/stations", oh.List)
r.Handle(http.MethodPost, "/api/operate/stations", oh.Upsert)
r.Handle(http.MethodDelete, "/api/operate/stations", oh.Delete)
r.Handle(http.MethodPost, "/api/operate/test", oh.Test)
r.Handle(http.MethodGet, "/api/operate/sql-exec", oh.SqlExecStatus)
r.Handle(http.MethodPost, "/api/operate/sql-exec", oh.SqlExecToggle)
r.Handle(http.MethodPost, "/api/operate/sql-exec/whitelist", oh.SqlExecWhitelist)
r.Handle(http.MethodGet, "/", f.serveUI)
```

`Jobs()` 本步返回 `nil`（Task 7 填充）。`reg` 从 `deps.Stations` 取。

- [ ] **Step 2: 写 operate_handler.go（从 station/handler.go 迁入）**

迁入 upsertRequest/stationView/testRequest/List/Upsert/Delete/Test/clientForStation/SqlExec* 全部逻辑，store 调用改 `store.ListOperate/GetOperate/UpsertOperate/DeleteOperate`，`maskSK`/`normalizeCSVList`/`writeJSON`/`reload`（reload 调用 `h.reg.Reload`，数据源用 `store.ListOperate()`）随迁。行为完全一致。

- [ ] **Step 3: 写失败测试（运营站点 List 契约）**

先在本包测试内建 helper `newDSStore(t) *datasourcestore.Store`（内存库 `sql.Open("sqlite", ":memory:")` + 跑 `datasourcestore.Migrations()` + `datasourcestore.New(db, 32字节secret)`），供本包 Task 4-8 各测试复用：

```go
func newDSStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	require.NoError(t, err)
	for _, ddl := range datasourcestore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestOperateListMasksSK(t *testing.T) {
	store := newDSStore(t)
	require.NoError(t, store.UpsertOperate(datasourcestore.OperateRecord{ID: "m", Name: "n", BaseURL: "u", UID: 1, SK: "sk-abcdef"}))
	oh := &operateHandler{store: store}
	req := httptest.NewRequest(http.MethodGet, "/api/operate/stations", nil)
	rec := httptest.NewRecorder()
	oh.List(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "sk-abcdef") // 明文 SK 不外泄
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestOperate -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site): datasource feature 骨架 + 运营站点 handler"
```

## Task 5: 关联系统 handler

**Files:**
- Create: `internal/feature/datasource/linked_handler.go`
- Modify: `internal/feature/datasource/feature.go`（挂 `/api/linked*` 路由）
- Test: `internal/feature/datasource/linked_handler_test.go`

**Interfaces:**
- Consumes: `datasourcestore.Store`（Task 2）
- Produces: `type linkedHandler struct{ store *datasourcestore.Store }`；List/Create/Update/Delete

- [ ] **Step 1: 写 linked_handler.go（从 portal/handler.go 迁入）**

store 调用改 `store.ListLinked/CreateLinked/UpdateLinked/DeleteLinked`，`SiteRow` 改 `LinkedSite`。行为不变。

- [ ] **Step 2: feature.go 挂路由**

```go
r.Handle(http.MethodGet, "/api/linked/sites", lh.List)
r.Handle(http.MethodPost, "/api/linked/sites", lh.Create)
r.Handle(http.MethodPut, "/api/linked/sites", lh.Update)
r.Handle(http.MethodDelete, "/api/linked/sites", lh.Delete)
```

- [ ] **Step 3: 写失败测试**

```go
func TestLinkedCreateThenList(t *testing.T) {
	store := newDSStore(t)
	lh := &linkedHandler{store: store}
	body := strings.NewReader(`{"name":"g","url":"https://g.com"}`)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", body))
	require.Equal(t, http.StatusOK, rec.Code)
	rec2 := httptest.NewRecorder()
	lh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/linked/sites", nil))
	assert.Contains(t, rec2.Body.String(), "g.com")
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestLinked -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site): datasource 关联系统 handler"
```

## Task 6: 上游站点 handler + import

**Files:**
- Create: `internal/feature/datasource/upstream_handler.go`
- Create: `internal/feature/datasource/import.go`
- Modify: `internal/feature/datasource/feature.go`（挂 `/api/upstream*` 路由）
- Test: `internal/feature/datasource/upstream_handler_test.go`

**Interfaces:**
- Consumes: `datasourcestore.Store`（Task 3），`queryFunc`（Task 7 provider，先定义类型别名 `type queryFunc func(ctx context.Context, baseURL, sk string, userID int64) (float64, error)`）
- Produces: `type upstreamHandler struct{...}`；`func newUpstreamHandler(store *datasourcestore.Store, queryFn queryFunc) *upstreamHandler`；导出方法 List/Create/Update/Delete/Trend/TestConn/ImportTemplate/ImportPreview/ImportCommit

- [ ] **Step 1: 写 import.go（从 balance/import.go 原样迁入）**

`parseImportCSV/parseImportXLSX/parseTable/headerMatches/parseRecords/diffPreview/maskSK/importTemplateCSV/importTemplateXLSX` 全部迁入，仅改包名。类型 `ImportRow`/`Preview` 随迁。

- [ ] **Step 2: 写 upstream_handler.go（从 balance/handler.go 迁入）**

迁入 NewHandler→`newUpstreamHandler`、withPoll、List/Create/Update/Delete/Trend/TestConn/ImportTemplate/parseUpload/existingNames/ImportPreview/ImportCommit，`TargetView`/`maskBaseURL`/`writeBalErr`/`dayString`/`nowSec` 随迁。store 调用改 `store.*Upstream*`。`Target` 类型引用改 `datasourcestore.UpstreamTarget`。

- [ ] **Step 3: feature.go 挂路由**

```go
r.Handle(http.MethodGet, "/api/upstream/targets", uh.List)
r.Handle(http.MethodPost, "/api/upstream/targets", uh.Create)
r.Handle(http.MethodPut, "/api/upstream/targets/{id}", uh.Update)
r.Handle(http.MethodDelete, "/api/upstream/targets/{id}", uh.Delete)
r.Handle(http.MethodGet, "/api/upstream/targets/{id}/trend", uh.Trend)
r.Handle(http.MethodPost, "/api/upstream/test-connection", uh.TestConn)
r.Handle(http.MethodGet, "/api/upstream/import/template", uh.ImportTemplate)
r.Handle(http.MethodPost, "/api/upstream/import/preview", uh.ImportPreview)
r.Handle(http.MethodPost, "/api/upstream/import/commit", uh.ImportCommit)
```

- [ ] **Step 4: 写失败测试（Create → List 契约，SK 不外泄）**

```go
func TestUpstreamCreateThenListMasked(t *testing.T) {
	store := newDSStore(t)
	uh := newUpstreamHandler(store, func(context.Context, string, string, int64) (float64, error) { return 0, nil })
	body := strings.NewReader(`{"name":"up","base_url":"https://u.com","sk":"sk-xyz","threshold":5}`)
	rec := httptest.NewRecorder()
	uh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/upstream/targets", body))
	require.Equal(t, http.StatusOK, rec.Code)
	rec2 := httptest.NewRecorder()
	uh.List(rec2, httptest.NewRequest(http.MethodGet, "/api/upstream/targets", nil))
	assert.NotContains(t, rec2.Body.String(), "sk-xyz") // SK 脱敏
	assert.Contains(t, rec2.Body.String(), "up")
}
```

- [ ] **Step 5: 跑测试确认通过 + 提交**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestUpstream -v`
Expected: PASS

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site): datasource 上游站点 handler + import"
```

## Task 7: balance poll/daily job + provider

**Files:**
- Create: `internal/feature/datasource/balance_job.go`
- Modify: `internal/feature/datasource/feature.go`（`Jobs()` 返回 poll/daily）
- Test: `internal/feature/datasource/balance_job_test.go`

**Interfaces:**
- Consumes: `datasourcestore.Store`（Task 3），`jobs.Job`，`deps.Notify`/`deps.Logger`
- Produces:
  - `func QueryBalance(ctx context.Context, baseURL, sk string, userID int64) (float64, error)`（与 queryFunc 兼容）
  - `type PollJob struct{...}`；`(*PollJob).runOnce(ctx) error`；`(*PollJob).PollByID(ctx, id int64)`
  - `type DailyJob struct{...}`；`(*DailyJob).runOnce(ctx) error`
  - `type ConsumeResult`；`func ComputeConsume([]float64) ConsumeResult`

- [ ] **Step 1: 写 balance_job.go（从 balance/provider.go + poll_job.go + daily_job.go + consume.go 合并迁入）**

四文件合入一个 balance_job.go（合并后仍 <500 行，balance 四文件合计约 300 行）。store 调用改 `store.ListEnabledUpstream/InsertUpstreamHistory/UpstreamLastSuccess/UpsertUpstreamDaily/UpstreamDailySince/UpstreamHistorySince/PurgeUpstreamHistoryBefore`。job 内部读 `datasourcestore.UpstreamTarget`（SK 已由 store 解密）。`QueryBalance` 逻辑不变。

- [ ] **Step 2: feature.go 填充 Jobs() + withPoll 接线**

```go
poll := &PollJob{store: store, notify: deps.Notify, queryFn: QueryBalance, logger: deps.Logger}
uh.withPoll(poll) // uh 为 Task 6 的 upstreamHandler
daily := &DailyJob{store: store, logger: deps.Logger}
f.jobList = []jobs.Job{
	{Name: "balance.poll", Interval: pollInterval, Run: func(ctx context.Context) error { return poll.runOnce(ctx) }},
	{Name: "balance.daily", Interval: dailyInterval, Run: func(ctx context.Context) error { return daily.runOnce(ctx) }},
}
```

`pollInterval = 5 * time.Minute`、`dailyInterval = 1 * time.Hour` 常量随迁。job 名保留 `balance.poll`/`balance.daily` 不变。

- [ ] **Step 3: 写失败测试（poll 读新库、写 history）**

```go
func TestPollJobWritesHistory(t *testing.T) {
	store := newDSStore(t)
	ctx := context.Background()
	id, _ := store.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "u", BaseURL: "https://u.com", SK: "sk", Enabled: true})
	poll := &PollJob{store: store, queryFn: func(context.Context, string, string, int64) (float64, error) { return 42, nil }}
	require.NoError(t, poll.runOnce(ctx))
	last, ok, err := store.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	require.True(t, ok)
	assert.InDelta(t, 42, last.Balance, 0.001)
}
```

- [ ] **Step 4: 跑测试确认通过 + 提交**

Run: `cd ops-site && go test ./internal/feature/datasource/ -v`
Expected: PASS（全 feature 包测试通过）

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site): datasource balance 采集/日聚合 job 读新库"
```

## Task 8: 启动一次性迁移 migrate.go

**Files:**
- Create: `internal/feature/datasource/migrate.go`
- Test: `internal/feature/datasource/migrate_test.go`

**Interfaces:**
- Consumes: `datasourcestore.Store`（Task 1-3），旧库文件路径（`data/station.db`/`data/balance.db`/`data/portal.db`）
- Produces:
  - `func Migrate(dataDir string, dst *datasourcestore.Store, secret []byte, logger *slog.Logger) error`
  - 行为：对每类数据源，若新表为空且旧库文件存在且无 `.migrated.bak`，则搬运存量；成功后旧库改名 `<name>.db.migrated.bak`。运营站点迁移失败返回 error（调用方 fail fast）；上游/关联迁移失败仅 logger.Error 记录，不返回 error，旧库不改名。

- [ ] **Step 1: 写失败测试（迁移正确性 + 幂等）**

```go
func TestMigrateUpstreamEncryptsPlaintextSK(t *testing.T) {
	dir := t.TempDir()
	// 造旧 balance.db：明文 sk
	seedLegacyBalance(t, filepath.Join(dir, "balance.db"), "up1", "https://u.com", "plain-sk")
	dst := newDSStoreAtDir(t, dir) // helper：在 dir 打开 datasource.db + New
	secret := []byte("0123456789abcdef0123456789abcdef")
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "plain-sk", list[0].SK) // 迁移后能解密回原明文
	assert.FileExists(t, filepath.Join(dir, "balance.db.migrated.bak"))
	assert.NoFileExists(t, filepath.Join(dir, "balance.db"))
}

func TestMigrateIdempotent(t *testing.T) {
	dir := t.TempDir()
	seedLegacyBalance(t, filepath.Join(dir, "balance.db"), "up1", "https://u.com", "sk")
	dst := newDSStoreAtDir(t, dir)
	secret := []byte("0123456789abcdef0123456789abcdef")
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))
	require.NoError(t, Migrate(dir, dst, secret, slog.Default())) // 第二次跳过
	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	assert.Len(t, list, 1) // 不重复插入
}

func TestMigrateOperatePreservesCiphertext(t *testing.T) {
	dir := t.TempDir()
	// 造旧 station.db：已加密 BLOB（用同一 secret seal）
	seedLegacyStation(t, filepath.Join(dir, "station.db"), "main", "https://a.com", 1, "sk-op", []byte("0123456789abcdef0123456789abcdef"))
	dst := newDSStoreAtDir(t, dir)
	require.NoError(t, Migrate(dir, dst, []byte("0123456789abcdef0123456789abcdef"), slog.Default()))
	got, ok, err := dst.GetOperate("main")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sk-op", got.SK)
}
```

（`seedLegacyBalance`/`seedLegacyStation`/`newDSStoreAtDir` 为测试内 helper：用 `sql.Open("sqlite", path)` 建旧表结构并插入行；station 表需用与 datasourcestore 相同的 AES seal 写密文 BLOB。）

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestMigrate -v`
Expected: FAIL（Migrate 未实现）

- [ ] **Step 3: 写 migrate.go**

三段迁移，每段独立处理跳过判据与错误级别：

- 跳过判据（每类独立）：目标表非空 或 旧库不存在 或 存在 `.migrated.bak` → 跳过该类。
- 运营站点：`sql.Open` 旧 `station.db`，`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort FROM stations`，密文 BLOB 原样 `INSERT INTO ds_operate_stations`（不解密不重加密）。失败 → return error。
- 上游站点：`SELECT id,name,base_url,sk,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type FROM balance_target`，对每行 `dst.CreateUpstream`（内部会 seal 明文 sk）得新 id，建 `oldID→newID` 映射；再搬 `balance_history`/`balance_daily` 按映射改写 target_id。失败 → logger.Error，不 return error，不改名。
- 关联系统：`SELECT id,name,url,icon,sort FROM portal_sites` → `dst.CreateLinked`。失败 → logger.Error，不 return，不改名。
- 每类成功后 `os.Rename(oldPath, oldPath+".migrated.bak")`。
- 关闭旧库句柄后再改名（避免 Windows 文件占用；本项目 macOS/Linux 亦规范化）。

**行为契约（不锁实现）：** 迁移必须幂等；运营站点失败即致命；上游明文 SK 迁移后在新库为密文且能解密回原值；history/daily 的 target_id 必须映射到新主键。

- [ ] **Step 4: 跑测试确认通过 + 提交**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestMigrate -v`
Expected: PASS

```bash
git add ops-site/internal/feature/datasource/
git commit -m "feat(ops-site): datasource 启动一次性迁移（旧三库→新库，SK 加密，幂等）"
```

## Task 9: 单页三 Tab UI

**Files:**
- Create: `internal/feature/datasource/ui/index.html`（壳页 + Tab 栏，内嵌三 iframe，约 80 行）
- Create: `internal/feature/datasource/ui/operate.html`（原 station/ui/index.html 迁入，改 API 前缀）
- Create: `internal/feature/datasource/ui/upstream.html`（原 balance/ui/index.html 迁入，改 API 前缀）
- Create: `internal/feature/datasource/ui/linked.html`（原 portal/ui/index.html 迁入，改 API 前缀）
- Create: `internal/feature/datasource/ui/view.html`（原 portal/ui/view.html 迁入，iframe 承载页不变）
- Create: `internal/feature/datasource/ui.go`（`//go:embed ui/*` → `uiFS embed.FS`）
- Modify: `internal/feature/datasource/feature.go`（serveUI 从 uiFS 读，挂子页路由）

**决策依据（不锁实现）：** 三片段合计 991 行，合入单文件违反 500 行/文件约束。故采用壳页 + 三片段 + iframe：壳页顶部三 Tab 按钮切换内嵌 iframe 的 src（`?tab=operate|upstream|linked`），刷新经 URL hash（`#operate/#upstream/#linked`）记忆，默认 operate。用户可见效果仍是「单入口三 Tab」。

- [ ] **Step 1: 写 index.html 壳页**

顶部三 Tab 按钮 + 单个 `<iframe id="panel">`；JS 读 `location.hash`（缺省 `#operate`）设 iframe.src 为 `./operate`（或 upstream/linked）；Tab 点击改 hash 并切 src。复用现有站点壳样式（弹窗背景滚动锁样式由各片段自带，iframe 隔离无需壳处理）。

- [ ] **Step 2: 迁入三片段并改 API 前缀**

- operate.html：原 station 页所有 `fetch('/f/station/api/...')` 改 `fetch('/f/datasource/api/operate/...')`（stations/test/sql-exec/sql-exec/whitelist 对应 Task 4 路由）。
- upstream.html：原 balance 页 `fetch('/f/balance/api/...')` 改 `fetch('/f/datasource/api/upstream/...')`（targets/trend/test-connection/import/* 对应 Task 6 路由）。
- linked.html：原 portal 页 `fetch('/f/portal/api/...')` 改 `fetch('/f/datasource/api/linked/...')`。
- view.html：原样迁入，其内部 `fetch('/api/sites')` 改 `fetch('/f/datasource/api/linked/sites')`（若原为相对路径需核对并对齐）。

- [ ] **Step 3: ui.go + feature.go serveUI/子页路由**

```go
// ui.go
//go:embed ui/*
var uiFS embed.FS
```

feature.go 挂：
```go
r.Handle(http.MethodGet, "/", f.serveUI)          // index.html 壳
r.Handle(http.MethodGet, "/operate", f.servePage("ui/operate.html"))
r.Handle(http.MethodGet, "/upstream", f.servePage("ui/upstream.html"))
r.Handle(http.MethodGet, "/linked", f.servePage("ui/linked.html"))
r.Handle(http.MethodGet, "/view", f.servePage("ui/view.html"))
```
`servePage` 读 uiFS 对应文件、设 `Content-Type: text/html`。

- [ ] **Step 4: 编译 + 人工冒烟**

Run: `cd ops-site && go build ./...`
Expected: 编译通过。人工：起服务后访问 `/f/datasource/`，三 Tab 可切换，各页 CRUD 正常（此步人工验证放 Task 12）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/ui/ ops-site/internal/feature/datasource/ui.go ops-site/internal/feature/datasource/feature.go
git commit -m "feat(ops-site): datasource 单页三 Tab UI（壳+三片段 iframe）"
```

## Task 10: serve.go 装配 + buildDeps 加载路径切换 + 迁移接线

**Files:**
- Modify: `cmd/ops-site/serve.go`

**Interfaces:**
- Consumes: `datasource.NewFeature()`、`datasource.NS`、`datasource.Migrate`、`datasourcestore.New`/`Migrations`/`ListOperate`

- [ ] **Step 1: allFeatures() 换新 feature**

移除 `balance.NewFeature()`、`stationfeat.NewFeature()`、`portal.NewFeature()` 三行；在「运维」组加 `datasource.NewFeature()`。更新对应 import（删 balance/stationfeat/portal，加 datasource）。

- [ ] **Step 2: featureMigrations() 换 NS**

移除 `balance.NS`、`stationfeat.NS`（stationstore.Migrations）、`portal.NS` 三条；加 `datasource.NS: datasource.Migrations()`（= datasourcestore.Migrations()）。删 stationstore import。

- [ ] **Step 3: buildDeps 加载路径切到 datasourcestore + 先跑迁移**

将现有 station.db 加载段替换为（保持 reg.Reload 在迁移之后）：

```go
store := localstore.New("data")

// 打开统一数据源库
dsDB, err := store.DB(datasource.NS, datasource.Migrations())
if err != nil {
	return shell.Deps{}, nil, fmt.Errorf("open datasource db: %w", err)
}
ds, err := datasourcestore.New(dsDB, []byte(secret))
if err != nil {
	return shell.Deps{}, nil, fmt.Errorf("init datasource store: %w", err)
}
// 一次性迁移旧三库存量（运营站点失败即致命；上游/关联失败仅记录）
if err := datasource.Migrate("data", ds, []byte(secret), slog.Default()); err != nil {
	return shell.Deps{}, nil, fmt.Errorf("datasource migrate: %w", err)
}
// 从 ds_operate_stations 热加载 registry
recs, err := ds.ListOperate()
if err != nil {
	return shell.Deps{}, nil, fmt.Errorf("load operate stations: %w", err)
}
sts := make([]station.Station, 0, len(recs))
defaultID := ""
for _, r := range recs {
	sts = append(sts, station.Station{ID: r.ID, Name: r.Name, BaseURL: r.BaseURL, SK: r.SK, UID: r.UID})
	if r.IsDefault {
		defaultID = r.ID
	}
}
reg.Reload(sts, defaultID)
```

**时序契约（不锁实现）：** Migrate 必须在 ListOperate + reg.Reload 之前完成，否则新库运营站点为空、registry 加载不到已有站点。

- [ ] **Step 4: 编译验证**

Run: `cd ops-site && go build ./...`
Expected: 编译通过（此时旧包尚未删，仅不再被 serve.go 引用；若有 import 未清会报 unused，需在本步清干净）。

- [ ] **Step 5: 提交**

```bash
git add ops-site/cmd/ops-site/serve.go
git commit -m "feat(ops-site): serve.go 切到 datasource + 启动迁移接线"
```

## Task 11: group.go 菜单分组

**Files:**
- Modify: `internal/shell/server/group.go`

- [ ] **Step 1: featureGroup 增删**

删除 `"station": groupOps`、`"balance": groupMonitor`、`"portal": groupEntry` 三条；新增 `"datasource": groupOps`。更新文件顶部注释中对应描述。

- [ ] **Step 2: 编译 + 全量测试**

Run: `cd ops-site && go build ./... && go test ./internal/shell/... ./internal/feature/datasource/... -v`
Expected: 编译通过，测试 PASS。

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/shell/server/group.go
git commit -m "feat(ops-site): 数据源设置入口归入运维组，移除旧三入口"
```

## Task 12: 删除旧包 + serve_test.go 改接 + 全量验证

**Files:**
- Modify: `cmd/ops-site/serve_test.go`（`seedStation` 改用 datasourcestore）
- Delete: `internal/feature/station/`、`internal/feature/balance/`、`internal/feature/portal/`、`internal/shell/stationstore/`

**依赖检查结果：** 除各自包内部与 serve.go 外，仅 `cmd/ops-site/serve_test.go` 引用了 stationstore（`seedStation` helper + `stationstore.NS/New/Record`）。删除前必须先改接。

- [ ] **Step 1: serve_test.go 的 seedStation 改用 datasourcestore**

将 `stationstore.NS/Migrations/New/Record` 改为 `datasource.NS`/`datasourcestore.Migrations/New/OperateRecord`，`ss.Upsert` 改 `UpsertOperate`。import 换 stationstore → datasourcestore。

```go
func seedStation(t *testing.T, rec datasourcestore.OperateRecord) {
	t.Helper()
	db, err := store.DB(datasource.NS, datasourcestore.Migrations())
	require.NoError(t, err)
	ds, err := datasourcestore.New(db, []byte(testSecretKey))
	require.NoError(t, err)
	require.NoError(t, ds.UpsertOperate(rec))
}
```

调用处 `stationstore.Record{...}` 改 `datasourcestore.OperateRecord{...}`。

- [ ] **Step 2: 删除四个旧包目录**

```bash
cd ops-site
rm -rf internal/feature/station internal/feature/balance internal/feature/portal internal/shell/stationstore
```

- [ ] **Step 3: 全量编译 + 测试**

Run: `cd ops-site && go build ./... && go vet ./... && go test ./...`
Expected: 编译通过，无 vet 告警，全部测试 PASS。若报 unused import 或残留引用，逐一清理。

- [ ] **Step 4: 提交**

```bash
git add -A ops-site/
git commit -m "refactor(ops-site): 删除 station/balance/portal/stationstore 旧包"
```

## Task 13: 端到端人工验证

**Files:** 无（验证任务）

- [ ] **Step 1: 准备旧库存量数据**

在 `ops-site/data/` 放置含数据的旧 `station.db`/`balance.db`/`portal.db`（或用现网备份）。记录上游站点数量与余额趋势点数，供迁移后比对。

- [ ] **Step 2: 启动服务，观察迁移日志**

Run: `cd ops-site && OPS_SECRET_KEY=<32+字节> go run ./cmd/ops-site serve`
Expected 日志：无 "datasource migrate" error；`data/` 下出现 `datasource.db`，旧三库变为 `*.db.migrated.bak`。

- [ ] **Step 2b: 校验迁移数据**

```bash
cd ops-site
echo "运营站点:"; sqlite3 data/datasource.db "SELECT count(*) FROM ds_operate_stations;"
echo "上游站点:"; sqlite3 data/datasource.db "SELECT count(*) FROM ds_upstream_targets;"
echo "余额历史:"; sqlite3 data/datasource.db "SELECT count(*) FROM ds_upstream_history;"
```
Expected: 数量与 Step 1 记录一致。

- [ ] **Step 3: 页面验证三 Tab**

访问 `/f/datasource/`：三 Tab 可切换；运营站点列表/新增/测试正常；上游站点列表/趋势图/导入正常；关联系统列表/新增正常。侧栏「运维」组只有「数据源设置」一个新入口，旧三入口消失。

- [ ] **Step 4: 验证依赖 station 的功能未受影响**

访问依赖主站 API 的功能（如渠道管理、SQL 模板执行），确认 registry 加载正确、上游调用正常。

- [ ] **Step 5: 幂等重启验证**

重启服务，确认不重复迁移（日志无迁移动作，数据量不变）。

- [ ] **Step 6: 收尾提交（如验证中有微调）**

```bash
git add -A ops-site/ && git commit -m "chore(ops-site): 数据源统一端到端验证收尾"
```

## 回滚指引

- 上游 SK 迁移后新库为密文，旧 `balance.db.migrated.bak` 是唯一明文回滚源，验证通过前不得删除 `.migrated.bak`。
- 回滚：停服 → 删 `data/datasource.db` → 将 `*.db.migrated.bak` 改回 `*.db` → 切回上一个 git 版本重启。
