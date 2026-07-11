# 数据源站点入库 + portal 迁 DB + ops-dev 缺省启动 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把「数据源站点」(带管理员令牌、抓上游数据)与「关联系统」(portal 书签)的配置从 yaml/env 迁入 ops-site 本地 SQLite，令牌 AES 加密、热重载生效；ops-dev 缺省只启 ops-site。

**Architecture:** 新增 `stationstore` 包(SQLite CRUD + AES-GCM 加解密，独立 `OPS_SECRET_KEY`)；`station.Registry` 加 `Reload` 支持热重载；新增 `station` feature 提供 admin CRUD + 连通测试 API + UI，挂在 `/f/station/` 前缀下自动受 session gate 保护；`serve.go` 从空 registry 起步、启动时若 DB 有站点则 Reload；portal 存储层从 `portal.yaml` 改为 SQLite(明文)；`ops-dev.py` 缺省 target 从 `all` 改 `ops`。

**Tech Stack:** Go 1.22+、`database/sql` + `glebarez/go-sqlite`(纯 Go driver)、`crypto/aes`+`crypto/cipher`(AES-GCM)、`net/http` ServeMux(Go 1.22 `METHOD /path`)、testify、Python 3(ops-dev.py)。

## Global Constraints

- 所有 JSON marshal/unmarshal 在 ops-site 内沿用其现有约定(标准库 `encoding/json`，ops-site 不受主站 `common/json.go` 约束——它是独立 module)。
- 本地存储只用 SQLite(`glebarez/go-sqlite`，driver 名 `"sqlite"`)；DDL 用 `CREATE TABLE IF NOT EXISTS`，增量列用 `ALTER TABLE ADD COLUMN`(localstore 幂等容忍 "duplicate column")。
- 新增/重写的 Go 测试必须用 `github.com/stretchr/testify/require`(致命断言)+ `assert`(非致命)。
- 令牌(SK)绝不出现在任何 GET 响应里；列表/详情只回脱敏值 `sk-••••••XXXX`(尾 4 位)。
- 保护标识 `nеw-аρi` / `QuаntumΝоuѕ` 不得改动。
- station feature id 固定为 `station`；导航分组归「运维」(`groupOps`)。
- AES 密钥来源固定为环境变量 `OPS_SECRET_KEY`，长度须 ≥ 32 字节，不足则启动 fail fast。

## File Structure

- `internal/shell/stationstore/crypto.go` — AES-GCM seal/open，密钥派生自 `OPS_SECRET_KEY`。
- `internal/shell/stationstore/store.go` — SQLite CRUD(List/Get/Upsert/Delete)，SK 加密落库、读时解密。
- `internal/shell/station/registry.go` — 加 `Reload` + 读写锁(改现有文件)。
- `internal/feature/station/feature.go` — Feature 实现(Mount CRUD + test + UI)。
- `internal/feature/station/handler.go` — HTTP handler(List/Upsert/Delete/Test)。
- `internal/feature/station/ui/index.html` — 前端页(列表 + 弹窗 + 连通测试)。
- `internal/feature/portal/config.go` + `handler.go` + `feature.go` — 存储层改 SQLite(改现有文件)。
- `cmd/ops-site/serve.go` — buildDeps 改注入 stationstore + 启动 Reload(改现有文件)。
- `internal/shell/config/config.go` — 放宽 stations.yaml 缺失(改现有文件)。
- `ops-dev.py` — `_resolve_targets` 缺省 `ops`(改现有文件)。

---

### Task 1: AES-GCM 加解密（stationstore/crypto.go）

**Files:**
- Create: `internal/shell/stationstore/crypto.go`
- Test: `internal/shell/stationstore/crypto_test.go`

**Interfaces:**
- Produces:
  - `func newCipher(secret []byte) (*skCipher, error)` — secret 长度 < 32 返回 error。
  - `func (c *skCipher) seal(plaintext string) (cipher, nonce []byte, err error)`
  - `func (c *skCipher) open(cipher, nonce []byte) (string, error)` — 篡改/错误 nonce 返回 error。

- [ ] **Step 1: 写失败测试**

```go
package stationstore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCipher_RoundTrip(t *testing.T) {
	c, err := newCipher([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	ct, nonce, err := c.seal("sk-secret-token")
	require.NoError(t, err)
	require.NotEmpty(t, ct)
	require.Len(t, nonce, 12)
	got, err := c.open(ct, nonce)
	require.NoError(t, err)
	assert.Equal(t, "sk-secret-token", got)
}

func TestCipher_ShortKeyRejected(t *testing.T) {
	_, err := newCipher([]byte("tooshort"))
	require.Error(t, err)
}

func TestCipher_TamperedFails(t *testing.T) {
	c, err := newCipher([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	ct, nonce, err := c.seal("sk-x")
	require.NoError(t, err)
	ct[0] ^= 0xff // 篡改密文
	_, err = c.open(ct, nonce)
	require.Error(t, err)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/stationstore/ -run TestCipher -v`
Expected: FAIL（`newCipher` undefined）

- [ ] **Step 3: 实现 crypto.go**

```go
// Package stationstore 管理数据源站点配置的 SQLite 存储与令牌 AES-GCM 加解密。
package stationstore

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

// newCipher 用 secret 构造加解密器。secret 长度须 >= 32 字节。
func newCipher(secret []byte) (*skCipher, error) {
	if len(secret) < 32 {
		return nil, errors.New("OPS_SECRET_KEY must be >= 32 bytes")
	}
	sum := sha256.Sum256(secret) // 归一到 32 字节 AES-256 密钥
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

// seal 加密明文，返回密文与随机 nonce（各自独立存储）。
func (c *skCipher) seal(plaintext string) (ciphertext, nonce []byte, err error) {
	nonce = make([]byte, c.aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	ciphertext = c.aead.Seal(nil, nonce, []byte(plaintext), nil)
	return ciphertext, nonce, nil
}

// open 解密。密文被篡改或 nonce 错误时 GCM 认证失败，返回 error。
func (c *skCipher) open(ciphertext, nonce []byte) (string, error) {
	pt, err := c.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}
```

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/stationstore/ -run TestCipher -v`
Expected: PASS（3 个用例）

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/stationstore/crypto.go ops-site/internal/shell/stationstore/crypto_test.go
git commit -m "feat(ops-site): station 令牌 AES-GCM 加解密"
```

---

### Task 2: stationstore SQLite CRUD（store.go）

**Files:**
- Create: `internal/shell/stationstore/store.go`
- Test: `internal/shell/stationstore/store_test.go`

**Interfaces:**
- Consumes: `newCipher`/`seal`/`open`（Task 1）。
- Produces:
  - `type Record struct { ID, Name, BaseURL, SK string; UID int; IsDefault bool; Sort int }`
  - `const NS = "station"`（localstore 命名空间）
  - `func Migrations() []string`（建表 DDL）
  - `func New(db *sql.DB, secret []byte) (*Store, error)`
  - `func (s *Store) List() ([]Record, error)`（SK 已解密，按 sort,id 升序）
  - `func (s *Store) Get(id string) (Record, bool, error)`
  - `func (s *Store) Upsert(rec Record) error`（IsDefault=true 时清其他站默认位；SK 为空时保留原 SK，不覆盖）
  - `func (s *Store) Delete(id string) error`

- [ ] **Step 1: 写失败测试**

```go
package stationstore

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
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestStore_UpsertGetRoundTrip(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "国内主站", BaseURL: "https://cn.x", SK: "sk-cn", UID: 1, IsDefault: true}))
	got, ok, err := s.Get("cn")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sk-cn", got.SK) // 解密还原
	assert.True(t, got.IsDefault)
}

func TestStore_DefaultIsExclusive(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A", BaseURL: "u", SK: "sk-a", UID: 1, IsDefault: true}))
	require.NoError(t, s.Upsert(Record{ID: "us", Name: "B", BaseURL: "u", SK: "sk-b", UID: 1, IsDefault: true}))
	list, err := s.List()
	require.NoError(t, err)
	defaults := 0
	for _, r := range list {
		if r.IsDefault {
			defaults++
		}
	}
	assert.Equal(t, 1, defaults) // 只剩最后设置的默认站
}

func TestStore_UpsertEmptySKKeepsOld(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A", BaseURL: "u", SK: "sk-old", UID: 1}))
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A2", BaseURL: "u2", SK: "", UID: 2}))
	got, _, err := s.Get("cn")
	require.NoError(t, err)
	assert.Equal(t, "sk-old", got.SK) // SK 留空 => 保留原令牌
	assert.Equal(t, "A2", got.Name)   // 其他字段更新
}

func TestStore_Delete(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.Upsert(Record{ID: "cn", Name: "A", BaseURL: "u", SK: "sk", UID: 1}))
	require.NoError(t, s.Delete("cn"))
	_, ok, err := s.Get("cn")
	require.NoError(t, err)
	assert.False(t, ok)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/stationstore/ -run TestStore -v`
Expected: FAIL（`New`/`Migrations`/`Record` undefined）

- [ ] **Step 3: 实现 store.go**

```go
package stationstore

import (
	"database/sql"
	"fmt"
	"time"
)

// NS 是 station 配置在 localstore 中的命名空间（对应 station.db）。
const NS = "station"

// Record 是一条数据源站点配置（SK 为解密后的明文，仅内存态持有）。
type Record struct {
	ID        string
	Name      string
	BaseURL   string
	SK        string
	UID       int
	IsDefault bool
	Sort      int
}

// Migrations 返回建表 DDL（幂等）。sk_cipher/sk_nonce 分列存放密文与 nonce。
func Migrations() []string {
	return []string{`CREATE TABLE IF NOT EXISTS stations (
		id          TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		base_url    TEXT NOT NULL,
		uid         INTEGER NOT NULL,
		sk_cipher   BLOB NOT NULL,
		sk_nonce    BLOB NOT NULL,
		is_default  INTEGER NOT NULL DEFAULT 0,
		sort        INTEGER NOT NULL DEFAULT 0,
		updated_at  INTEGER NOT NULL
	)`}
}

// Store 用单个 SQLite 库 + AES 加解密器管理站点配置。
type Store struct {
	db     *sql.DB
	cipher *skCipher
}

// New 构造 Store，secret 为 OPS_SECRET_KEY 原始字节。
func New(db *sql.DB, secret []byte) (*Store, error) {
	c, err := newCipher(secret)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, cipher: c}, nil
}

// List 返回全部站点（SK 解密），按 sort,id 升序。
func (s *Store) List() ([]Record, error) {
	rows, err := s.db.Query(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort
		FROM stations ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var r Record
		var ct, nonce []byte
		var isDef int
		if err := rows.Scan(&r.ID, &r.Name, &r.BaseURL, &r.UID, &ct, &nonce, &isDef, &r.Sort); err != nil {
			return nil, err
		}
		sk, err := s.cipher.open(ct, nonce)
		if err != nil {
			return nil, fmt.Errorf("decrypt sk for %q: %w", r.ID, err)
		}
		r.SK, r.IsDefault = sk, isDef == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

```go
// Get 按 id 取单站（SK 解密）。第二返回值表示是否存在。
func (s *Store) Get(id string) (Record, bool, error) {
	var r Record
	var ct, nonce []byte
	var isDef int
	err := s.db.QueryRow(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort
		FROM stations WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.BaseURL, &r.UID, &ct, &nonce, &isDef, &r.Sort)
	if err == sql.ErrNoRows {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	sk, err := s.cipher.open(ct, nonce)
	if err != nil {
		return Record{}, false, fmt.Errorf("decrypt sk for %q: %w", id, err)
	}
	r.SK, r.IsDefault = sk, isDef == 1
	return r, true, nil
}

// Upsert 新增或更新站点。rec.SK 为空时保留原令牌（不覆盖）；IsDefault=true 时清其他站默认位。
func (s *Store) Upsert(rec Record) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// SK 落库：非空则重新加密；为空则复用原密文/nonce（更新场景保留原令牌）。
	var ct, nonce []byte
	if rec.SK != "" {
		ct, nonce, err = s.cipher.seal(rec.SK)
		if err != nil {
			return err
		}
	} else {
		err = tx.QueryRow(`SELECT sk_cipher,sk_nonce FROM stations WHERE id=?`, rec.ID).Scan(&ct, &nonce)
		if err != nil {
			return fmt.Errorf("station %q 无原令牌且未提供新令牌: %w", rec.ID, err)
		}
	}

	isDef := 0
	if rec.IsDefault {
		isDef = 1
		if _, err = tx.Exec(`UPDATE stations SET is_default=0`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, base_url=excluded.base_url, uid=excluded.uid,
			sk_cipher=excluded.sk_cipher, sk_nonce=excluded.sk_nonce,
			is_default=excluded.is_default, sort=excluded.sort, updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.BaseURL, rec.UID, ct, nonce, isDef, rec.Sort, time.Now().Unix())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Delete 按 id 删除站点。
func (s *Store) Delete(id string) error {
	_, err := s.db.Exec(`DELETE FROM stations WHERE id=?`, id)
	return err
}
```

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/stationstore/ -v`
Expected: PASS（crypto + store 全部用例）

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/stationstore/store.go ops-site/internal/shell/stationstore/store_test.go
git commit -m "feat(ops-site): station 配置 SQLite CRUD(加密落库/默认互斥/留空保留令牌)"
```

---

### Task 3: Registry 热重载 + 读写锁（station/registry.go）

**Files:**
- Modify: `internal/shell/station/registry.go`
- Test: `internal/shell/station/registry_reload_test.go`

**Interfaces:**
- Produces: `func (r *Registry) Reload(stations []Station, defaultID string)`（加写锁替换内存快照）。
- 现有 `New`/`Get`/`Default`/`All` 签名不变，内部加读锁。

- [ ] **Step 1: 写失败测试（含 -race 并发）**

```go
package station

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistry_ReloadReplacesSnapshot(t *testing.T) {
	r := New([]Station{{ID: "old", Name: "旧"}}, "old")
	r.Reload([]Station{{ID: "cn", Name: "国内"}, {ID: "us", Name: "国际"}}, "us")
	_, ok := r.Get("old")
	assert.False(t, ok)
	got, ok := r.Get("cn")
	require.True(t, ok)
	assert.Equal(t, "国内", got.Name)
	assert.Equal(t, "us", r.Default().ID)
}

func TestRegistry_ReloadConcurrentSafe(t *testing.T) {
	r := New(nil, "")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); r.Reload([]Station{{ID: "cn"}}, "cn") }()
		go func() { defer wg.Done(); _ = r.All(); _, _ = r.Get("cn"); _ = r.Default() }()
	}
	wg.Wait()
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/station/ -run TestRegistry_Reload -race -v`
Expected: FAIL（`Reload` undefined）

- [ ] **Step 3: 改 registry.go（加锁 + Reload）**

完整替换文件内容为：

```go
// Package station 维护主站注册表，按 id 取 {base_url, sk, uid}。支持运行期热重载。
package station

import "sync"

// Station 是单个主站条目（SK 已解出真值）。
type Station struct {
	ID, Name, BaseURL, SK string
	UID                   int
}

// Registry 保存有序 station 列表与默认站 id，支持并发读 + 热重载。
type Registry struct {
	mu        sync.RWMutex
	stations  []Station
	byID      map[string]Station
	defaultID string
}

// New 用有序 station 列表与默认站 id 构建注册表。
func New(stations []Station, defaultID string) *Registry {
	r := &Registry{}
	r.Reload(stations, defaultID)
	return r
}

// Reload 加写锁整体替换内存快照（增删改站点后调用，热重载生效）。
func (r *Registry) Reload(stations []Station, defaultID string) {
	byID := make(map[string]Station, len(stations))
	for _, s := range stations {
		byID[s.ID] = s
	}
	if defaultID == "" && len(stations) > 0 {
		defaultID = stations[0].ID
	}
	r.mu.Lock()
	r.stations, r.byID, r.defaultID = stations, byID, defaultID
	r.mu.Unlock()
}

// Get 按 id 取 station，第二返回值表示是否存在。
func (r *Registry) Get(id string) (Station, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.byID[id]
	return s, ok
}

// Default 返回默认 station（缺省取列表首个）。
func (r *Registry) Default() Station {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if s, ok := r.byID[r.defaultID]; ok {
		return s
	}
	if len(r.stations) > 0 {
		return r.stations[0]
	}
	return Station{}
}

// All 返回有序 station 列表副本。
func (r *Registry) All() []Station {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Station, len(r.stations))
	copy(out, r.stations)
	return out
}
```

- [ ] **Step 4: 运行确认通过（含既有测试）**

Run: `cd ops-site && go test ./internal/shell/station/ -race -v`
Expected: PASS（新增 reload 测试 + 既有 registry_test）

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/station/registry.go ops-site/internal/shell/station/registry_reload_test.go
git commit -m "feat(ops-site): station Registry 加读写锁 + Reload 热重载"
```

---

### Task 4: station feature — handler（CRUD + 脱敏 + 连通测试）

**Files:**
- Create: `internal/feature/station/handler.go`
- Test: `internal/feature/station/handler_test.go`

**Interfaces:**
- Consumes: `stationstore.Store`（Task 2）、`station.Registry`（Task 3）、`upstream.NewClient`（既有）。
- Produces:
  - `func newHandler(store *stationstore.Store, reg *station.Registry, http *http.Client) *handler`
  - `func (h *handler) List(w, r)` — GET，回 `{stations:[{id,name,base_url,uid,sk_masked,is_default,sort}]}`，**不含明文 SK**。
  - `func (h *handler) Upsert(w, r)` — POST，body `{id,name,base_url,uid,sk,is_default,sort}`，成功后 `reload()`。
  - `func (h *handler) Delete(w, r)` — DELETE `?id=`，成功后 `reload()`。
  - `func (h *handler) Test(w, r)` — POST，body `{base_url,uid,sk,id?}`（sk 空且给 id 时用库中原 SK），回 `{ok,latency_ms,message}`。
  - `func maskSK(sk string) string` — 回 `sk-••••••` + 尾 4 位（长度 < 4 时全部打码）。

- [ ] **Step 1: 写失败测试**

```go
package station

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMaskSK(t *testing.T) {
	assert.Equal(t, "sk-••••••9e01", maskSK("sk-abcdef9e01"))
	assert.Equal(t, "••••", maskSK("xy"))
}

func TestHandler_ListMasksSK(t *testing.T) {
	st := newMemStore(t) // helper 见下
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: "u", SK: "sk-abcdef9e01", UID: 1}))
	h := newHandler(st, station.New(nil, ""), http.DefaultClient)

	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/stations", nil))
	body := rec.Body.String()
	assert.Contains(t, body, "sk-••••••9e01")
	assert.NotContains(t, body, "sk-abcdef9e01") // 明文绝不出现
}

func TestHandler_UpsertReloadsRegistry(t *testing.T) {
	st := newMemStore(t)
	reg := station.New(nil, "")
	h := newHandler(st, reg, http.DefaultClient)

	req := httptest.NewRequest(http.MethodPost, "/api/stations",
		strings.NewReader(`{"id":"cn","name":"国内","base_url":"https://cn.x","uid":1,"sk":"sk-cn","is_default":true}`))
	rec := httptest.NewRecorder()
	h.Upsert(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	got, ok := reg.Get("cn") // registry 已热重载
	require.True(t, ok)
	assert.Equal(t, "https://cn.x", got.BaseURL)
	assert.Equal(t, "sk-cn", got.SK)
}

func newMemStore(t *testing.T) *stationstore.Store {
	t.Helper()
	db := openMemDB(t) // 见 helper：sql.Open sqlite :memory: + Migrations
	s, err := stationstore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}
```

（`openMemDB` helper：`sql.Open("sqlite", ":memory:")` 后逐条执行 `stationstore.Migrations()`，与 Task 2 的 `newTestStore` 同款，放在 handler_test.go 内。`_ "github.com/glebarez/go-sqlite"` 需匿名 import。用到 `json` import 供后续断言解析。）

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/station/ -run TestHandler -v`
Expected: FAIL（`newHandler`/`maskSK` undefined）

- [ ] **Step 3: 补连通测试与删除测试**

在 `handler_test.go` 追加（上游 stub 会断言鉴权头）：

```go
func TestHandler_TestConnection(t *testing.T) {
	var authz, uid string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authz, uid = r.Header.Get("Authorization"), r.Header.Get("New-Api-User")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id","name","status"],"rows":[]}}`))
	}))
	defer up.Close()

	st := newMemStore(t)
	h := newHandler(st, station.New(nil, ""), up.Client())
	body := `{"base_url":"` + up.URL + `","uid":9,"sk":"sk-probe"}`
	rec := httptest.NewRecorder()
	h.Test(rec, httptest.NewRequest(http.MethodPost, "/api/test", strings.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "Bearer sk-probe", authz)
	assert.Equal(t, "9", uid)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, true, got["ok"])
	assert.NotNil(t, got["latency_ms"])
}

func TestHandler_DeleteReloadsRegistry(t *testing.T) {
	st := newMemStore(t)
	require.NoError(t, st.Upsert(stationstore.Record{ID: "cn", Name: "国内", BaseURL: "u", SK: "sk", UID: 1}))
	reg := station.New([]station.Station{{ID: "cn"}}, "cn")
	h := newHandler(st, reg, http.DefaultClient)
	rec := httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, "/api/stations?id=cn", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	_, ok := reg.Get("cn")
	assert.False(t, ok)
}
```

- [ ] **Step 4: 实现 handler.go（行为契约）**

实现以下请求/响应与校验；函数必须保持 ≤50 行，重复的 `List→Record 转 Registry Station→Reload` 封装为 `reload()`（稳定业务概念：刷新数据源快照）：

```go
// upsertRequest 是 POST /api/stations 请求体。
type upsertRequest struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	UID       int    `json:"uid"`
	SK        string `json:"sk"`
	IsDefault bool   `json:"is_default"`
	Sort      int    `json:"sort"`
}

// stationView 是列表响应；永远不含明文 SK。
type stationView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	UID       int    `json:"uid"`
	SKMasked  string `json:"sk_masked"`
	IsDefault bool   `json:"is_default"`
	Sort      int    `json:"sort"`
}

// testRequest 支持未保存表单即席测试；SK 为空且 ID 非空时取库中原令牌。
type testRequest struct {
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	UID     int    `json:"uid"`
	SK      string `json:"sk"`
}
```

行为要求：
- Upsert：trim id/name/base_url/sk；id/name/base_url 非空、uid>0；新增站 SK 必填；更新站 SK 空则由 store 保留；成功 reload。
- Delete：query `id` 必填；删除成功 reload。
- Test：有效参数下构造 `upstream.NewClient("probe", baseURL, sk, uid, h.http)`，调用 `ChannelList(ctx)`；用 `time.Since` 计算毫秒；失败仍回 HTTP 200 + `{ok:false,latency_ms,message}`（便于 UI 直接展示上游错误分类），参数错回 400。
- List：store.List 后映射 view；SK 只调 `maskSK`，绝不写原值。

`maskSK` 与 `reload` 有精确契约，按下列代码实现（其余 handler 方法按上述行为要求写）：

```go
// maskSK 脱敏令牌：保留尾 4 位，其余打码；长度不足 4 全部打码。
func maskSK(sk string) string {
	if len(sk) <= 4 {
		return "••••"
	}
	return "sk-••••••" + sk[len(sk)-4:]
}

// reload 从 store 读全量站点，转成 registry 快照并热重载（写操作成功后调用）。
func (h *handler) reload() error {
	recs, err := h.store.List()
	if err != nil {
		return err
	}
	sts := make([]station.Station, 0, len(recs))
	defaultID := ""
	for _, r := range recs {
		sts = append(sts, station.Station{ID: r.ID, Name: r.Name, BaseURL: r.BaseURL, SK: r.SK, UID: r.UID})
		if r.IsDefault {
			defaultID = r.ID
		}
	}
	h.reg.Reload(sts, defaultID)
	return nil
}
```

- [ ] **Step 5: 运行确认通过**

Run: `cd ops-site && go test ./internal/feature/station/ -v`
Expected: PASS（mask/list/upsert/delete/test 全部用例）

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/feature/station/handler.go ops-site/internal/feature/station/handler_test.go
git commit -m "feat(ops-site): 数据源站点 CRUD handler(脱敏/热重载/连通测试)"
```

---

### Task 5: station feature 装配（feature.go + UI 挂载）

**Files:**
- Create: `internal/feature/station/feature.go`
- Test: `internal/feature/station/feature_test.go`

**Interfaces:**
- Consumes: `shell.Feature` 接口、`deps.LocalDB("station")`、`deps.Stations`（Registry）、`stationstore`（Task 2）、`newHandler`（Task 4）。
- Produces:
  - `func NewFeature() *Feature`
  - `func (f *Feature) ID() string` → `"station"`；`Title()` → `"数据源站点"`
  - `func (f *Feature) Mount(r shell.Router, deps shell.Deps)`
  - `func (f *Feature) Migrations() []string` → `stationstore.Migrations()`
  - `func (f *Feature) Jobs() []jobs.Job` → `nil`
  - `const NS = "station"`（= stationstore.NS，供 serve.go featureMigrations 登记）

**说明：** feature 通过 `deps.LocalDB(stationstore.NS)` 拿库句柄，`os.Getenv("OPS_SECRET_KEY")` 拿密钥构造 `stationstore.New`；密钥缺失或库为 nil 时降级为只读空列表（`Mount` 记 warn，不 panic）。UI 用 `//go:embed ui/*` 内嵌（与其他 feature 一致）。

- [ ] **Step 1: 写失败测试**

```go
package station

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFeature_Identity(t *testing.T) {
	f := NewFeature()
	assert.Equal(t, "station", f.ID())
	assert.Equal(t, "数据源站点", f.Title())
	assert.NotEmpty(t, f.Migrations()) // 复用 stationstore.Migrations
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/station/ -run TestFeature_Identity -v`
Expected: FAIL（`NewFeature` undefined）

- [ ] **Step 3: 实现 feature.go**

```go
// Package station 是「数据源站点」功能模块：管理带管理员令牌的上游主站配置。
package station

import (
	"embed"
	"net/http"
	"os"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"
)

//go:embed ui/*
var uiFS embed.FS

// NS 是本地存储命名空间（与 stationstore.NS 对齐，供 serve.go 登记迁移）。
const NS = stationstore.NS

// Feature 实现 shell.Feature，提供数据源站点 CRUD + 连通测试 + UI。
type Feature struct{}

// NewFeature 构造 station feature。
func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "station" }
func (f *Feature) Title() string { return "数据源站点" }

// Mount 装配 CRUD/test API 与内嵌 UI。库或密钥缺失时降级为只读空态。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	var h *handler
	db := deps.LocalDB(NS)
	secret := []byte(os.Getenv("OPS_SECRET_KEY"))
	if db != nil {
		store, err := stationstore.New(db, secret)
		if err != nil {
			if deps.Logger != nil {
				deps.Logger.Warn("station store init failed", "err", err)
			}
		} else {
			h = newHandler(store, deps.Stations, &http.Client{Timeout: 15 * time.Second})
		}
	}
	if h == nil {
		r.Handle(http.MethodGet, "/api/stations", unavailable)
		r.Handle(http.MethodGet, "/", f.serveUI)
		return
	}
	r.Handle(http.MethodGet, "/api/stations", h.List)
	r.Handle(http.MethodPost, "/api/stations", h.Upsert)
	r.Handle(http.MethodDelete, "/api/stations", h.Delete)
	r.Handle(http.MethodPost, "/api/test", h.Test)
	r.Handle(http.MethodGet, "/", f.serveUI)
}

func (f *Feature) serveUI(w http.ResponseWriter, _ *http.Request) {
	b, _ := uiFS.ReadFile("ui/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

// unavailable 在存储不可用（无 OPS_SECRET_KEY 等）时回 503。
func unavailable(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "station store unavailable (check OPS_SECRET_KEY)", http.StatusServiceUnavailable)
}

func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return stationstore.Migrations() }
```

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/feature/station/ -v`
Expected: PASS（全部 station feature 测试）

- [ ] **Step 5: 建占位 UI 让 embed 通过编译**

先建最小 `internal/feature/station/ui/index.html`（Task 8 再补全内容）：

```html
<!DOCTYPE html><html lang="zh"><head><meta charset="utf-8"><title>数据源站点</title></head><body>placeholder</body></html>
```

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/feature/station/feature.go ops-site/internal/feature/station/feature_test.go ops-site/internal/feature/station/ui/index.html
git commit -m "feat(ops-site): 数据源站点 feature 装配 + 占位 UI"
```

---

### Task 6: 装配串联（serve.go + config 放宽 + 导航分组 + 注册 feature）

**Files:**
- Modify: `cmd/ops-site/serve.go`
- Modify: `internal/shell/config/config.go:63-86`
- Modify: `internal/shell/server/group.go`
- Test: `cmd/ops-site/serve_test.go`（既有，需调整）

**Interfaces:**
- Consumes: `stationfeat.NewFeature`（Task 5，import 别名 `stationfeat "…/internal/feature/station"`）、`stationstore.NS`、`stationstore.New`。
- Produces: 空表启动不报错；DB 有站点时启动即 Reload；`allFeatures()` 含 station。

- [ ] **Step 1: 放宽 config.Load（stations.yaml 可缺失/为空）**

`config.go` 中把「yaml 必须存在且非空」改为「缺失/空 => 站点列表为空，不报错」。替换 `Load` 里读 yaml 段（约 63-86 行）为：

```go
	cfg.Stations = nil
	if raw, err := os.ReadFile(stationsPath); err == nil {
		var yf yamlFile
		if err := yaml.Unmarshal(raw, &yf); err != nil {
			return nil, fmt.Errorf("parse stations yaml: %w", err)
		}
		cfg.DefaultStation = yf.DefaultStation
		for _, s := range yf.Stations {
			sk := os.Getenv(s.SKEnv)
			if sk == "" {
				continue // 缺 SK 的种子条目跳过（DB 为唯一真源，yaml 仅可选种子）
			}
			cfg.Stations = append(cfg.Stations, StationConfig{
				ID: s.ID, Name: s.Name, BaseURL: s.BaseURL, SK: sk, UID: s.UID,
			})
		}
	} // 文件不存在：静默忽略，站点全部来自 DB
	if cfg.DefaultStation == "" && len(cfg.Stations) > 0 {
		cfg.DefaultStation = cfg.Stations[0].ID
	}
	return cfg, nil
```

- [ ] **Step 2: 调整 buildDeps —— 空 registry + 启动 Reload**

`serve.go` 的 `buildDeps` 改为：registry 先用 `cfg.Stations`（可能空）构造；`store` 建好后，用 `OPS_SECRET_KEY` 构造 `stationstore.New`，`List()` 成功且非空则 `reg.Reload(...)`（DB 覆盖 yaml 种子）。在 `store := localstore.New("data")` 之后、`deps := ...` 之前插入：

```go
	// 数据源站点：DB 为唯一真源。启动时若 station 表有配置，则热加载覆盖 yaml 种子。
	if secret := os.Getenv("OPS_SECRET_KEY"); secret != "" {
		if db, err := store.DB(stationstore.NS, stationstore.Migrations()); err == nil {
			if ss, err := stationstore.New(db, []byte(secret)); err == nil {
				if recs, err := ss.List(); err == nil && len(recs) > 0 {
					sts := make([]station.Station, 0, len(recs))
					defaultID := ""
					for _, r := range recs {
						sts = append(sts, station.Station{ID: r.ID, Name: r.Name, BaseURL: r.BaseURL, SK: r.SK, UID: r.UID})
						if r.IsDefault {
							defaultID = r.ID
						}
					}
					reg.Reload(sts, defaultID)
				}
			}
		}
	}
```

（新增 import：`"os"` 已在；加 `"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"`。）

- [ ] **Step 3: 注册 feature + 登记迁移 + 导航分组**

`serve.go` 的 `allFeatures()` 在「运维」组加入 station（import 别名避免与 `shell/station` 冲突：`stationfeat "github.com/QuantumNous/new-api/ops-site/internal/feature/station"`）：

```go
		// 运维
		stationfeat.NewFeature(),
		sqltpl.NewFeature(),
		maintenance.NewFeature(),
```

`featureMigrations()` 加一行：

```go
		stationfeat.NS: stationfeat.Migrations(),
```

`internal/shell/server/group.go` 的 `featureGroup` map 加：

```go
	"station":     groupOps,
```

- [ ] **Step 4: 调整既有 serve_test.go**

既有 `TestBuildDeps_WiresStationsAndUpstream` 依赖 `cfg.Stations` 直连。确认它仍通过（buildDeps 仍消费 `cfg.Stations` 构造初始 registry）。若该测试断言 yaml 必填相关行为，改为不再要求。运行验证：

Run: `cd ops-site && go test ./cmd/ops-site/ -v`
Expected: PASS

- [ ] **Step 5: 全量编译 + 全量测试**

Run: `cd ops-site && go build ./... && go test ./... -race`
Expected: 编译通过；全部包测试 PASS

- [ ] **Step 6: 提交**

```bash
git add ops-site/cmd/ops-site/serve.go ops-site/internal/shell/config/config.go ops-site/internal/shell/server/group.go ops-site/cmd/ops-site/serve_test.go
git commit -m "feat(ops-site): 装配数据源站点 feature，DB 为站点唯一真源，空表可启动"
```

---

### Task 7: portal 迁 SQLite（明文、无凭据）

**Files:**
- Create: `internal/feature/portal/store.go`
- Modify: `internal/feature/portal/handler.go`（改数据源为 store）
- Modify: `internal/feature/portal/feature.go`（Mount 改用 LocalDB + Migrations）
- Test: `internal/feature/portal/store_test.go`
- Modify/Delete: `internal/feature/portal/config.go`（yaml 读写不再使用；保留 `SiteRow` 类型定义或迁入 store.go）

**Interfaces:**
- Produces:
  - `const NS = "portal"`
  - `func Migrations() []string`（表 `portal_sites(id INTEGER PK AUTOINCREMENT, name, url, icon, sort, updated_at)`）
  - `type portalStore struct{ db *sql.DB }`
  - `func (s *portalStore) List() ([]SiteRow, error)`（按 sort,id 升序）
  - `func (s *portalStore) Create(row SiteRow) (int64, error)`
  - `func (s *portalStore) Update(row SiteRow) (bool, error)`
  - `func (s *portalStore) Delete(id int64) error`
- `SiteRow` 字段保持 `{ID int64, Name, URL, Icon string, Sort int}`（去掉 yaml tag，保留 json tag）。

- [ ] **Step 1: 写失败测试**

```go
package portal

import (
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestPortalStore(t *testing.T) *portalStore {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	return &portalStore{db: db}
}

func TestPortalStore_CRUDRoundTrip(t *testing.T) {
	s := newTestPortalStore(t)
	id, err := s.Create(SiteRow{Name: "A站", URL: "https://a.x", Icon: "🔗", Sort: 1})
	require.NoError(t, err)
	require.NotZero(t, id)

	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "A站", list[0].Name)

	ok, err := s.Update(SiteRow{ID: id, Name: "A2", URL: "https://a2.x", Sort: 2})
	require.NoError(t, err)
	assert.True(t, ok)

	require.NoError(t, s.Delete(id))
	list, err = s.List()
	require.NoError(t, err)
	assert.Empty(t, list)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/portal/ -run TestPortalStore -v`
Expected: FAIL（`portalStore`/`Migrations` undefined）

- [ ] **Step 3: 实现 store.go**

```go
package portal

import (
	"database/sql"
	"time"
)

// NS 是 portal 站点在 localstore 中的命名空间。
const NS = "portal"

// SiteRow 是一个关联系统书签（无凭据，明文存储）。
type SiteRow struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Icon string `json:"icon"`
	Sort int    `json:"sort"`
}

// Migrations 返回建表 DDL（幂等）。
func Migrations() []string {
	return []string{`CREATE TABLE IF NOT EXISTS portal_sites (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL,
		url        TEXT NOT NULL,
		icon       TEXT NOT NULL DEFAULT '',
		sort       INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL
	)`}
}

type portalStore struct{ db *sql.DB }

// List 返回全部书签，按 sort,id 升序。
func (s *portalStore) List() ([]SiteRow, error) {
	rows, err := s.db.Query(`SELECT id,name,url,icon,sort FROM portal_sites ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteRow{}
	for rows.Next() {
		var r SiteRow
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Sort); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Create 插入新书签，返回自增 id。
func (s *portalStore) Create(row SiteRow) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO portal_sites (name,url,icon,sort,updated_at) VALUES (?,?,?,?,?)`,
		row.Name, row.URL, row.Icon, row.Sort, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Update 按 id 更新；第二返回值表示是否命中行。
func (s *portalStore) Update(row SiteRow) (bool, error) {
	res, err := s.db.Exec(`UPDATE portal_sites SET name=?,url=?,icon=?,sort=?,updated_at=? WHERE id=?`,
		row.Name, row.URL, row.Icon, row.Sort, time.Now().Unix(), row.ID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Delete 按 id 删除。
func (s *portalStore) Delete(id int64) error {
	_, err := s.db.Exec(`DELETE FROM portal_sites WHERE id=?`, id)
	return err
}
```

- [ ] **Step 4: 改 handler.go 用 store（保持 API 契约不变）**

`handler` 结构改为持有 `store *portalStore`（删掉 `configPath`/`sites`/`mu`/`sorted`/`nextID`）。四个方法改为直接调 store：
- `List`：`store.List()` → `{sites:[...]}`（错误回 500）。
- `Create`：解析 + trim + 校验 name/url 非空 → `store.Create(row)` → `{id}`。
- `Update`：解析 + 校验 → `store.Update(row)`；未命中回 404 `站点不存在`。
- `Delete`：query `id` → `store.Delete(id)` → `{ok:true}`。
- `newHandler(store *portalStore) *handler`。删除 `config.go` 里 yaml 读写（`loadPortalConfig`/`savePortalConfig`/`portalConfig`/`saveMu`）及其测试 `config_test.go`；`SiteRow` 定义迁到 store.go（Step 3 已含）。

保留响应字段与 HTTP 方法完全不变，前端 `ui/index.html` 无需改动。

- [ ] **Step 5: 改 feature.go 用 LocalDB**

```go
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	db := deps.LocalDB(NS)
	if db == nil {
		if deps.Logger != nil {
			deps.Logger.Warn("portal local db unavailable")
		}
		r.Handle(http.MethodGet, "/", f.serveUI)
		return
	}
	f.h = newHandler(&portalStore{db: db})
	r.Handle(http.MethodGet, "/api/sites", f.h.List)
	r.Handle(http.MethodPost, "/api/sites", f.h.Create)
	r.Handle(http.MethodPut, "/api/sites", f.h.Update)
	r.Handle(http.MethodDelete, "/api/sites", f.h.Delete)
	r.Handle(http.MethodGet, "/", f.serveUI)
}

func (f *Feature) Migrations() []string { return Migrations() }
```

（`serveUI` 从既有 `indexHTML` 内嵌逻辑抽出；删掉 `os`/`filepath`/`OPS_PORTAL_CONFIG`/`assignMissingIDs` 相关代码。）

同时在 `cmd/ops-site/serve.go` 的 `featureMigrations()` 加：`portal.NS: portal.Migrations(),`。

- [ ] **Step 6: 运行 + 提交**

Run: `cd ops-site && go build ./... && go test ./internal/feature/portal/ ./cmd/ops-site/ -race -v`
Expected: PASS

```bash
git add ops-site/internal/feature/portal/ ops-site/cmd/ops-site/serve.go
git commit -m "refactor(ops-site): portal 存储从 yaml 迁 SQLite(明文，API/UI 不变)"
```

---

### Task 8: 数据源站点前端页（ui/index.html）

**Files:**
- Modify: `internal/feature/station/ui/index.html`（替换 Task 5 的占位）

**参照：** `internal/feature/channel/ui/index.html`（同款 shell.css 类、模态、toast、`shell-nav.js`）。原型见 `.superpowers/brainstorm/`。

**页面契约（必须实现的元素与行为）：**
- `<link rel="stylesheet" href="/static/shell.css">` + `<script src="/static/shell-nav.js">`；`window.OPS_ACTIVE = "station"`。
- 统计卡（`.ops-stats-grid`）：已配置数、默认站点名、连通正常数、加密密钥状态。
- 列表表格：列 = 排序/标识/名称/base_url/uid/令牌(脱敏 `sk_masked`)/默认徽章/连通状态/操作(测试·编辑·删除)。数据来自 `GET api/stations`（相对路径，因挂在 `/f/station/` 下）。
- 「＋ 新增站点」按钮打开模态（`.ops-modal`）。
- 模态表单字段：id（新增可填、编辑禁用）、name、base_url、uid、is_default（下拉）、sort。
- **SK 输入分段**：编辑态默认「保持不变」，显示当前 `sk_masked`；点「更换令牌」显示 password 输入框。提交时：保持不变 => 不带 `sk` 字段（或空串），更换 => 带新值。新增态直接显示输入框且必填。
- **连通测试**：模态内「测试连接」按钮 POST `api/test`（body 取当前表单 base_url/uid/sk，sk 空时带 id 让后端用库中令牌），回显 `{ok,latency_ms,message}`（成功绿色、失败红色）。
- 保存 POST `api/stations`；删除 DELETE `api/stations?id=`（`confirm` 二次确认）；成功后 toast + 重新拉列表（后端已热重载）。
- 明确文案：令牌须为上游管理员「系统访问令牌」，非普通 API key。

- [ ] **Step 1: 写页面**（依上述契约，复用 channel 页样式与 fetch 模式）

- [ ] **Step 2: 手动冒烟验证**

```bash
cd ops-site && OPS_ADMIN_USER=ops OPS_ADMIN_PASSWORD=x \
  OPS_SESSION_KEY=0123456789abcdef0123456789abcdef \
  OPS_SECRET_KEY=0123456789abcdef0123456789abcdef \
  go run ./cmd/ops-site serve &
# 浏览器登录后访问 /f/station/：新增站点→列表出现脱敏令牌→测试连接→编辑保留令牌→删除
```

Expected: 新增/编辑/删除/测试均工作；页面无 console 报错；SK 明文不出现在任何响应。

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/feature/station/ui/index.html
git commit -m "feat(ops-site): 数据源站点前端页(列表/新增编辑/SK保持更换/连通测试)"
```

---

### Task 9: ops-dev 缺省启动改 ops + .env.example

**Files:**
- Modify: `ops-dev.py:223-227`（`_resolve_targets` 缺省）+ usage 文案
- Modify: `ops-site/.env.example`（新增 `OPS_SECRET_KEY`）

- [ ] **Step 1: 改 _resolve_targets 缺省**

把：

```python
    if not tokens:
        tokens = ["all"]
```

改为：

```python
    if not tokens:
        tokens = ["ops"]  # 缺省只启 ops-site；显式 `up main`/`up all` 才带起本地 new-api
```

- [ ] **Step 2: 更新 usage 文案**

在 `ops-dev.py` 顶部注释/argparse 帮助里，把「缺省 = all」相关描述改为「缺省 = ops（仅 ops-site）」。搜索 `all` 相关 help 字符串（如 argparse 的 `epilog`/`help`）并同步。若 argparse 未显式写缺省语义，则在 `up`/`down`/`restart` 子命令的 `targets` 参数 `help=` 补：`默认 ops（仅 ops-site）`。

- [ ] **Step 3: 验证缺省行为**

```bash
python3 ops-dev.py up   # 应只启 ops-site
```

Expected: 输出「启动目标：ops-site」，不含 main-backend/main-frontend。

- [ ] **Step 4: .env.example 加密钥**

在 `ops-site/.env.example` 的 `OPS_SESSION_KEY` 行下新增：

```
OPS_SECRET_KEY=0123456789abcdef0123456789abcdef
```

（并可加注释：数据源站点令牌 AES 加密密钥，须 >= 32 字节，与会话密钥独立。）

- [ ] **Step 5: 提交**

```bash
git add ops-dev.py ops-site/.env.example
git commit -m "feat(ops-dev): 缺省只启 ops-site；新增 OPS_SECRET_KEY 示例"
```

---

### Task 10: 全量验收

- [ ] **Step 1: 全量编译 + 竞态测试**

Run: `cd ops-site && go build ./... && go test ./... -race`
Expected: 全部 PASS

- [ ] **Step 2: 端到端手动验收清单**

以空 DB 启动（删除 `ops-site/data/station.db`、`portal.db` 后）：
- 数据源站点页空表可访问，无报错。
- 新增三站（bj/cn/us），列表显示脱敏令牌；抓数据页（渠道/报表）站点下拉出现新站。
- 编辑站点「保持不变」不改令牌；「更换令牌」生效。
- 连通测试：令牌错时回 `ok:false` + 上游错误信息；正确时 `ok:true` + 延迟。
- 关联系统页新增/编辑/删除书签正常（数据落 `portal.db`）。
- `python3 ops-dev.py up` 只启 ops-site。

- [ ] **Step 3: 确认 SK 明文不泄露**

Run: `cd ops-site && grep -rn "sk-" data/ 2>/dev/null | head` （应为二进制密文，无明文令牌）
并检查 `GET /f/station/api/stations` 响应只含 `sk_masked`。

## 前置运维清单（部署时执行，非本计划代码）

1. 每个上游主站：系统设置开 `SqlExecEnabled=true`，把 ops-site 出口 IP/网段加入 `SqlExecGlobalAllowedIPs`（`web/classic` SystemSetting 页或直接改 DB option）。
2. 每站用管理员账号生成「系统访问令牌」，在数据源站点页填入 SK 字段。
3. 生产环境为 `OPS_SECRET_KEY` 配置强随机 32+ 字节值（勿用示例值）；轮换该密钥会使已入库令牌无法解密，需重填。
4. 上游令牌轮换后，回数据源站点页更新对应 SK。

## Self-Review

- **Spec 覆盖**：DB 唯一源(Task 2,6)、AES 加密独立密钥(Task 1)、热重载(Task 3,4)、session 鉴权(feature 挂 `/f/station/` 自动受 gate，Task 5)、概念拆分(station feature vs portal，Task 5,7)、portal 迁 DB 明文(Task 7)、SK 保持/更换(Task 2,4,8)、连通测试(Task 4,8)、ops-dev 缺省(Task 9)、SqlIPWhitelist 前置(运维清单)。全覆盖。
- **无占位符**：代码步骤均含完整实现或明确行为契约 + 精确断言。
- **类型一致**：`stationstore.Record`/`station.Station`/`upsertRequest`/`stationView` 字段贯穿一致；`NS` 常量对齐；`Reload(stations, defaultID)` 签名在 Task 3/4/6 一致。
- **行为 vs 实现**：crypto/store/registry 是稳定契约(写死)；handler 各方法与 UI 给行为描述(锁行为不锁实现)。

