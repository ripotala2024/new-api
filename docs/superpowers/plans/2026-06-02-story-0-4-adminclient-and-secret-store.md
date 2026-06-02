# Story 0.4 — 主站 admin API 客户端 + secret store Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地 `internal/secret/`（AES-256-GCM 加密 secret 存储）+ `internal/audit/` stub + `internal/upstream/adminclient/`（DisableChannel / RestoreChannel / DisableToken 三个写动作，5s 超时 + 指数退避 ×3 + 401 不重试 + audit 三联强制串接）+ `bootstrap-secret-store` cobra 子命令，让所有写主站动作走唯一通道、不绕开。

**Architecture:** secret 包用 `crypto/cipher.NewGCM(NewCipher(key))` 做加解密，密文 `base64(nonce || ciphertext)` 落 `secret_store` 表。adminclient 用主站 `model.Channel` / `model.Token` 直接序列化（**不**自定义 DTO），通过 `Authorization: Bearer <token>` + `New-Api-User: <user_id>` 双 header 通过主站 authHelper 校验；客户端在 `writeWithAudit` 内部按不可拆顺序串 `auditor.Write(pending) → httpDo → auditor.Write(success/failure)` 三联（铁律 4 fail-safe）。`cmd/ops-site/main.go` 拆为 cobra 多子命令（`serve` / `bootstrap-sql-templates` / `bootstrap-secret-store`），早于 `opsdb.Open` 校验 `OPS_SITE_SECRET_KEY` 长度 + dev 前缀禁用 fail-fast。

**Tech Stack:** Go 1.22+, GORM v2, `crypto/aes` + `crypto/cipher`（标准库 AES-256-GCM）, `encoding/base64`, `net/http`, `net/http/httptest`, `github.com/spf13/cobra`, 主站 `model.Channel` / `model.Token` + `common/constants.go` 状态常量。

**Spec:** `docs/BMAD/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md`

---

## File Structure

新增（10 + 7 + 2 + 2 = 21 个新文件 / 修改 4 个老文件）：

```
ops-site/
├── internal/
│   ├── secret/                              # 新增
│   │   ├── types.go                         # Manager interface + Entry struct
│   │   ├── aesgcm.go                        # encrypt / decrypt 原语
│   │   ├── manager.go                       # Manager 默认实现
│   │   ├── errors.go                        # sentinel errors
│   │   ├── bootstrap.go                     # ValidateMasterKey
│   │   ├── aesgcm_test.go                   # encrypt/decrypt 往返
│   │   ├── manager_test.go                  # Set/Get/Delete/List
│   │   └── bootstrap_test.go                # 主密钥校验 4 场景
│   ├── audit/                               # 新增（Story 0.6 占位 stub）
│   │   ├── types.go                         # Auditor interface
│   │   └── stub.go                          # 直 INSERT audit_log（含 TODO 标记）
│   └── upstream/adminclient/                # 新增
│       ├── types.go                         # Config struct
│       ├── client.go                        # Client struct + New + writeWithAudit
│       ├── retry.go                         # doWithRetry 指数退避
│       ├── channel.go                       # DisableChannel + RestoreChannel
│       ├── token.go                         # DisableToken
│       ├── errors.go                        # ErrNoAdminToken / ErrAdminTokenInvalid 等
│       └── adminclient_test.go              # mock 主站 9 用例（httptest）
├── cmd/ops-site/
│   └── bootstrap_secret.go                  # 新增 cobra 子命令
├── scripts/
│   ├── smoke_w0_k2.sh                       # 新增 W0 K2 冒烟入口
│   ├── smoke_w0_k2.go                       # 新增（+build ignore）
│   └── check_no_main_station_write.sh       # 新增静态扫描脚本
└── .env.example                             # 修改：追加 4 个 admin/secret env

修改：
- ops-site/cmd/ops-site/main.go              # 把 main 拆 cobra serve；新增 ValidateMasterKey 调用
- ops-site/internal/config/config.go         # 追加 AdminAPITimeoutMs / AdminAPIBackoffMs / AdminUserId 字段
- ops-site/CLAUDE.md                         # 追加 4 个 env 说明
- ops-site/go.mod                            # 引入 cobra（如未引入）
```

---

## Tasks

### Task 1: secret 包骨架 + AES-256-GCM 加解密原语

**Files:**
- Create: `ops-site/internal/secret/types.go`
- Create: `ops-site/internal/secret/errors.go`
- Create: `ops-site/internal/secret/aesgcm.go`
- Create: `ops-site/internal/secret/aesgcm_test.go`

**Covers AC:** AC-1

- [ ] **Step 1.1: 写失败的 aesgcm 测试**

Create `ops-site/internal/secret/aesgcm_test.go`:

```go
package secret

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
	key := mustKey(t)
	plain := "hello-secret-世界"
	cipherB64, hint, err := encrypt(key, plain)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if cipherB64 == "" || hint == "" {
		t.Fatalf("empty cipher or hint: %q %q", cipherB64, hint)
	}
	got, err := decrypt(key, cipherB64)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if got != plain {
		t.Fatalf("plaintext mismatch: got=%q want=%q", got, plain)
	}
}

func TestEncrypt_DifferentNoncePerCall(t *testing.T) {
	key := mustKey(t)
	c1, _, _ := encrypt(key, "same-input")
	c2, _, _ := encrypt(key, "same-input")
	if c1 == c2 {
		t.Fatalf("nonce reuse detected: ciphertext identical")
	}
}

func TestDecrypt_WrongKeyReturnsErrSecretDecryptFailed(t *testing.T) {
	k1 := mustKey(t)
	k2 := mustKey(t)
	cipherB64, _, _ := encrypt(k1, "secret")
	_, err := decrypt(k2, cipherB64)
	if !errors.Is(err, ErrSecretDecryptFailed) {
		t.Fatalf("want ErrSecretDecryptFailed, got: %v", err)
	}
}

func TestDecrypt_CorruptedCiphertextReturnsErrSecretDecryptFailed(t *testing.T) {
	key := mustKey(t)
	cipherB64, _, _ := encrypt(key, "secret")
	_, err := decrypt(key, strings.ReplaceAll(cipherB64, "A", "B"))
	if !errors.Is(err, ErrSecretDecryptFailed) {
		t.Fatalf("want ErrSecretDecryptFailed, got: %v", err)
	}
}
```

- [ ] **Step 1.2: 运行测试确认失败**

Run: `cd ops-site && go test -run TestEncryptDecrypt ./internal/secret/...`
Expected: FAIL — `secret` 包文件不存在

- [ ] **Step 1.3: 写 errors.go**

Create `ops-site/internal/secret/errors.go`:

```go
package secret

import "errors"

var (
	ErrSecretDecryptFailed = errors.New("secret: decrypt failed")
	ErrSecretNotFound      = errors.New("secret: not found")
	ErrSecretKeyMissing    = errors.New("secret: master key missing (OPS_SITE_SECRET_KEY)")
	ErrSecretKeyTooShort   = errors.New("secret: master key < 32 bytes")
	ErrSecretDevKeyInProd  = errors.New("secret: dev-prefixed key forbidden in prod mode")
)
```

- [ ] **Step 1.4: 写 types.go**

Create `ops-site/internal/secret/types.go`:

```go
package secret

import (
	"context"
	"time"
)

// Manager 是 secret store 对外接口（铁律 5：admin token / 告警 secret / SMTP 凭据全部经此通道）
type Manager interface {
	Set(ctx context.Context, name, plaintext string) error
	Get(ctx context.Context, name string) (string, error)
	Delete(ctx context.Context, name string) error
	List(ctx context.Context) ([]string, error)
}

// Entry 与 internal/repo/opsdb.SecretStore 在 DB 层是同一张表；本类型仅用作内部读写中介
type Entry struct {
	Id        int64     `gorm:"primaryKey;autoIncrement"`
	Name      string    `gorm:"not null;uniqueIndex:uniq_secret_store_name"`
	Value     string    `gorm:"not null"`
	NonceHint string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (Entry) TableName() string { return "secret_store" }
```

- [ ] **Step 1.5: 写 aesgcm.go**

Create `ops-site/internal/secret/aesgcm.go`:

```go
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// encrypt: cipherB64 = base64(nonce(12B) || ciphertext); nonceHint = base64(nonce[:4]) 仅用于审计
func encrypt(key []byte, plaintext string) (cipherB64 string, nonceHint string, err error) {
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return "", "", fmt.Errorf("new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", fmt.Errorf("new gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", "", fmt.Errorf("rand nonce: %w", err)
	}
	sealed := gcm.Seal(nil, nonce, []byte(plaintext), nil)
	combined := append(append([]byte{}, nonce...), sealed...)
	return base64.StdEncoding.EncodeToString(combined),
		base64.StdEncoding.EncodeToString(nonce[:4]), nil
}

func decrypt(key []byte, cipherB64 string) (string, error) {
	combined, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return "", fmt.Errorf("%w: base64 decode: %v", ErrSecretDecryptFailed, err)
	}
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return "", fmt.Errorf("%w: new cipher: %v", ErrSecretDecryptFailed, err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("%w: new gcm: %v", ErrSecretDecryptFailed, err)
	}
	if len(combined) < gcm.NonceSize() {
		return "", fmt.Errorf("%w: ciphertext too short", ErrSecretDecryptFailed)
	}
	nonce, ct := combined[:gcm.NonceSize()], combined[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", fmt.Errorf("%w: gcm open: %v", ErrSecretDecryptFailed, err)
	}
	return string(plain), nil
}
```

- [ ] **Step 1.6: 运行测试确认通过**

Run: `cd ops-site && go test -run "TestEncrypt|TestDecrypt" ./internal/secret/... -v`
Expected: PASS — 4 个用例全绿

- [ ] **Step 1.7: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/secret/aesgcm.go ops-site/internal/secret/aesgcm_test.go \
        ops-site/internal/secret/types.go ops-site/internal/secret/errors.go
git commit -m "feat(ops-site/0.4): secret 包骨架 + AES-256-GCM 加解密原语"
```

### Task 2: secret Manager + bootstrap 主密钥校验

**Files:**
- Create: `ops-site/internal/secret/manager.go`
- Create: `ops-site/internal/secret/manager_test.go`
- Create: `ops-site/internal/secret/bootstrap.go`
- Create: `ops-site/internal/secret/bootstrap_test.go`

**Covers AC:** AC-1, AC-2

- [ ] **Step 2.1: 写失败的 manager 测试**

Create `ops-site/internal/secret/manager_test.go`:

```go
package secret

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"one-api/ops-site/internal/repo/opsdb"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ops.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestManager_SetGet_RoundTrip(t *testing.T) {
	db := newTestDB(t)
	m := New(db, mustKey(t))
	ctx := context.Background()
	if err := m.Set(ctx, "admin_token", "tok-abc"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := m.Get(ctx, "admin_token")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != "tok-abc" {
		t.Fatalf("plaintext mismatch: %q", got)
	}
}

func TestManager_Set_UpsertOverwrites(t *testing.T) {
	db := newTestDB(t)
	m := New(db, mustKey(t))
	ctx := context.Background()
	_ = m.Set(ctx, "k", "v1")
	_ = m.Set(ctx, "k", "v2")
	got, _ := m.Get(ctx, "k")
	if got != "v2" {
		t.Fatalf("upsert failed: %q", got)
	}
}

func TestManager_DeleteThenGet_ReturnsErrSecretNotFound(t *testing.T) {
	db := newTestDB(t)
	m := New(db, mustKey(t))
	ctx := context.Background()
	_ = m.Set(ctx, "k", "v")
	if err := m.Delete(ctx, "k"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, err := m.Get(ctx, "k")
	if !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("want ErrSecretNotFound, got: %v", err)
	}
}

func TestManager_List_OnlyReturnsNames(t *testing.T) {
	db := newTestDB(t)
	m := New(db, mustKey(t))
	ctx := context.Background()
	_ = m.Set(ctx, "a", "v1")
	_ = m.Set(ctx, "b", "v2")
	names, err := m.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(names) != 2 {
		t.Fatalf("want 2 names, got %d: %v", len(names), names)
	}
}
```

- [ ] **Step 2.2: 运行测试确认失败**

Run: `cd ops-site && go test -run TestManager ./internal/secret/...`
Expected: FAIL — `New` 未定义

- [ ] **Step 2.3: 实现 manager.go**

Create `ops-site/internal/secret/manager.go`:

```go
package secret

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type managerImpl struct {
	db  *gorm.DB
	key []byte
}

func New(db *gorm.DB, key []byte) Manager {
	return &managerImpl{db: db, key: key}
}

func (m *managerImpl) Set(ctx context.Context, name, plaintext string) error {
	cipherB64, hint, err := encrypt(m.key, plaintext)
	if err != nil {
		return fmt.Errorf("secret.Set encrypt: %w", err)
	}
	e := Entry{Name: name, Value: cipherB64, NonceHint: hint}
	return m.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "nonce_hint", "updated_at"}),
	}).Create(&e).Error
}

func (m *managerImpl) Get(ctx context.Context, name string) (string, error) {
	var e Entry
	err := m.db.WithContext(ctx).Where("name = ?", name).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrSecretNotFound
	}
	if err != nil {
		return "", fmt.Errorf("secret.Get query: %w", err)
	}
	return decrypt(m.key, e.Value)
}

func (m *managerImpl) Delete(ctx context.Context, name string) error {
	return m.db.WithContext(ctx).Where("name = ?", name).Delete(&Entry{}).Error
}

func (m *managerImpl) List(ctx context.Context) ([]string, error) {
	var names []string
	err := m.db.WithContext(ctx).Model(&Entry{}).Pluck("name", &names).Error
	return names, err
}
```

- [ ] **Step 2.4: 运行测试确认通过**

Run: `cd ops-site && go test -run TestManager ./internal/secret/... -v`
Expected: PASS — 4 个用例全绿

- [ ] **Step 2.5: 写失败的 bootstrap 测试**

Create `ops-site/internal/secret/bootstrap_test.go`:

```go
package secret

import (
	"errors"
	"strings"
	"testing"
)

type modeCfg struct{ Mode, Key string }

func TestValidateMasterKey_Missing(t *testing.T) {
	err := ValidateMasterKey("dev", "")
	if !errors.Is(err, ErrSecretKeyMissing) {
		t.Fatalf("want ErrSecretKeyMissing, got: %v", err)
	}
}

func TestValidateMasterKey_TooShort(t *testing.T) {
	err := ValidateMasterKey("dev", strings.Repeat("a", 16))
	if !errors.Is(err, ErrSecretKeyTooShort) {
		t.Fatalf("want ErrSecretKeyTooShort, got: %v", err)
	}
}

func TestValidateMasterKey_DevPrefixInProd(t *testing.T) {
	err := ValidateMasterKey("prod", "dev-"+strings.Repeat("a", 30))
	if !errors.Is(err, ErrSecretDevKeyInProd) {
		t.Fatalf("want ErrSecretDevKeyInProd, got: %v", err)
	}
}

func TestValidateMasterKey_OK(t *testing.T) {
	if err := ValidateMasterKey("prod", strings.Repeat("a", 32)); err != nil {
		t.Fatalf("want nil, got: %v", err)
	}
	if err := ValidateMasterKey("dev", "dev-"+strings.Repeat("a", 30)); err != nil {
		t.Fatalf("dev mode dev- prefix should pass: %v", err)
	}
}
```

- [ ] **Step 2.6: 运行 bootstrap 测试确认失败**

Run: `cd ops-site && go test -run TestValidateMasterKey ./internal/secret/...`
Expected: FAIL — `ValidateMasterKey` 未定义

- [ ] **Step 2.7: 实现 bootstrap.go**

Create `ops-site/internal/secret/bootstrap.go`:

```go
package secret

import "strings"

// ValidateMasterKey 应在 main.go 早于 opsdb.Open 调用；失败则 fail-fast 退出
func ValidateMasterKey(mode, key string) error {
	if key == "" {
		return ErrSecretKeyMissing
	}
	if len(key) < 32 {
		return ErrSecretKeyTooShort
	}
	if mode == "prod" && strings.HasPrefix(key, "dev-") {
		return ErrSecretDevKeyInProd
	}
	return nil
}
```

- [ ] **Step 2.8: 运行 bootstrap 测试确认通过**

Run: `cd ops-site && go test -run TestValidateMasterKey ./internal/secret/... -v`
Expected: PASS — 4 个用例全绿

- [ ] **Step 2.9: 静扫确认 secret 包不会 log plaintext**

Run: `cd ops-site && grep -rE "fmt\.Print.*plaintext|log\..*plaintext|Printf.*Set\(" internal/secret/`
Expected: 0 行命中（命中即 fail，必须修代码）

- [ ] **Step 2.10: 整包测试 + 提交**

Run: `cd ops-site && go test -race ./internal/secret/... -v`
Expected: PASS — ≥ 8 用例全绿

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/secret/manager.go ops-site/internal/secret/manager_test.go \
        ops-site/internal/secret/bootstrap.go ops-site/internal/secret/bootstrap_test.go
git commit -m "feat(ops-site/0.4): secret Manager + ValidateMasterKey + 8 用例全绿"
```

---

### Task 3: audit 包 stub（Story 0.6 占位）

**Files:**
- Create: `ops-site/internal/audit/types.go`
- Create: `ops-site/internal/audit/stub.go`

**Covers AC:** AC-2, AC-4

- [ ] **Step 3.1: 写 types.go**

Create `ops-site/internal/audit/types.go`:

```go
package audit

import "context"

// Auditor 是 ops-site 审计写入接口；所有写主站 / 写 secret_store / 写 alert_history
// 的动作都必须经此通道（铁律 4：audit 失败 = 整体失败）
type Auditor interface {
	Write(ctx context.Context, actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON string) error
}
```

- [ ] **Step 3.2: 写 stub.go**

Create `ops-site/internal/audit/stub.go`:

```go
// TODO(Story 0.6): replaced by full auditor with batching + dedup
package audit

import (
	"context"
	"time"

	"gorm.io/gorm"

	"one-api/ops-site/internal/repo/opsdb"
)

type stub struct{ db *gorm.DB }

func NewStub(db *gorm.DB) Auditor { return &stub{db: db} }

func (s *stub) Write(ctx context.Context, actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON string) error {
	row := opsdb.AuditLog{
		Ts:         time.Now(),
		Actor:      actor,
		ObjectType: objectType,
		ObjectId:   objectId,
		Action:     action,
		BeforeJson: beforeJSON,
		AfterJson:  afterJSON,
		Context:    contextJSON,
	}
	return s.db.WithContext(ctx).Create(&row).Error
}
```

- [ ] **Step 3.3: 编译 + 静扫 + 提交**

Run: `cd ops-site && go build ./internal/audit/...`
Expected: 0 输出（编译通过）

Run: `grep -rE "TODO\(Story 0\.6\)" ops-site/internal/audit/`
Expected: 至少 1 行命中

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/audit/types.go ops-site/internal/audit/stub.go
git commit -m "feat(ops-site/0.4): audit Auditor interface + stub 实现（Story 0.6 占位）"
```

### Task 4: config 增量 + .env.example 更新

**Files:**
- Modify: `ops-site/internal/config/config.go`
- Modify: `ops-site/.env.example`
- Modify: `ops-site/CLAUDE.md`

**Covers AC:** AC-5, AC-7

- [ ] **Step 4.1: 修改 Config struct**

在 `ops-site/internal/config/config.go` 的 `type Config struct` 末尾追加 4 个字段：

```go
	// adminclient (Story 0.4)
	AdminAPITimeoutMs   int    // OPS_SITE_ADMIN_API_TIMEOUT_MS, 默认 5000，硬上限 5000
	AdminAPIBackoffMs   string // OPS_SITE_ADMIN_API_BACKOFF_MS, 逗号分隔，默认 "100,500,2000"
	AdminUserIdBootstrap string // OPS_SITE_ADMIN_USER_ID, 仅 bootstrap-secret-store 子命令使用
```

并在 `Load()` 函数中追加：

```go
cfg.AdminAPITimeoutMs = getEnvInt("OPS_SITE_ADMIN_API_TIMEOUT_MS", 5000)
cfg.AdminAPIBackoffMs = os.Getenv("OPS_SITE_ADMIN_API_BACKOFF_MS")
if cfg.AdminAPIBackoffMs == "" {
    cfg.AdminAPIBackoffMs = "100,500,2000"
}
cfg.AdminUserIdBootstrap = os.Getenv("OPS_SITE_ADMIN_USER_ID")
```

- [ ] **Step 4.2: 在 validate() 追加校验**

在 `ops-site/internal/config/config.go` 的 `validate()`（如不存在则在 `Load()` 末尾追加内联校验）中追加：

```go
// AdminAPITimeoutMs 硬上限 5000ms（架构 NFR-1）
if cfg.AdminAPITimeoutMs <= 0 || cfg.AdminAPITimeoutMs > 5000 {
    return nil, fmt.Errorf("OPS_SITE_ADMIN_API_TIMEOUT_MS must be in (0,5000], got %d", cfg.AdminAPITimeoutMs)
}
// 解析 backoff，确保总和 <= timeout（避免重试本身超时）
parts := strings.Split(cfg.AdminAPIBackoffMs, ",")
sum := 0
for _, p := range parts {
    v, err := strconv.Atoi(strings.TrimSpace(p))
    if err != nil || v < 0 {
        return nil, fmt.Errorf("OPS_SITE_ADMIN_API_BACKOFF_MS invalid: %q", cfg.AdminAPIBackoffMs)
    }
    sum += v
}
if sum > cfg.AdminAPITimeoutMs {
    return nil, fmt.Errorf("OPS_SITE_ADMIN_API_BACKOFF_MS total (%d) exceeds timeout (%d)", sum, cfg.AdminAPITimeoutMs)
}
```

import 增补 `"fmt"` `"strconv"` `"strings"` 如缺失。

- [ ] **Step 4.3: 修改 .env.example**

在 `ops-site/.env.example` 末尾追加：

```bash

# === Story 0.4: adminclient + secret store ===
# 单次写主站请求超时上限（硬上限 5000ms，架构 NFR-1）
OPS_SITE_ADMIN_API_TIMEOUT_MS=5000

# 写动作重试退避（毫秒，逗号分隔，总和必须 <= timeout）
OPS_SITE_ADMIN_API_BACKOFF_MS=100,500,2000

# 仅首次启动 bootstrap 用，bootstrap 后从 .env 删除
# 运行时通过 secret.Get('mainstation_admin_token') 取值
OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=
OPS_SITE_ADMIN_USER_ID=
```

- [ ] **Step 4.4: 修改 ops-site/CLAUDE.md「关键 env 变量」段**

在「关键 env 变量」段追加 4 行：

```
- OPS_SITE_ADMIN_API_TIMEOUT_MS=5000           # 单次写主站超时（硬上限 5s）
- OPS_SITE_ADMIN_API_BACKOFF_MS=100,500,2000   # 写动作指数退避数组
- OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=<token>       # 仅首次 bootstrap-secret-store 用
- OPS_SITE_ADMIN_USER_ID=<id>                  # 同上；运行时由 secret.Get 提供
```

并补一句话说明：`OPS_SITE_ADMIN_TOKEN_BOOTSTRAP` 仅首次启动 bootstrap 用，bootstrap 后从 .env 删除；运行时通过 `secret.Get('mainstation_admin_token')` 取值。

- [ ] **Step 4.5: 编译 + 提交**

Run: `cd ops-site && go build ./...`
Expected: 0 错误

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/config/config.go ops-site/.env.example ops-site/CLAUDE.md
git commit -m "feat(ops-site/0.4): config 增量 4 字段 + .env.example + CLAUDE.md 同步"
```

### Task 5: adminclient 包骨架 + Client struct + retry

**Files:**
- Create: `ops-site/internal/upstream/adminclient/types.go`
- Create: `ops-site/internal/upstream/adminclient/errors.go`
- Create: `ops-site/internal/upstream/adminclient/client.go`
- Create: `ops-site/internal/upstream/adminclient/retry.go`

**Covers AC:** AC-3, AC-5

- [ ] **Step 5.1: 写 errors.go**

Create `ops-site/internal/upstream/adminclient/errors.go`:

```go
package adminclient

import "errors"

var (
	ErrNoAdminToken         = errors.New("adminclient: admin token not in secret_store (run bootstrap-secret-store)")
	ErrAdminTokenInvalid    = errors.New("adminclient: admin token invalid (HTTP 401)")
	ErrAdminAPIFailed       = errors.New("adminclient: main station returned success=false")
	ErrAdminAPIServerError  = errors.New("adminclient: main station HTTP 5xx")
	ErrAdminAPIBadResponse  = errors.New("adminclient: main station bad response")
)

// APIError 携带主站 message 字段；外层 errors.Is(err, ErrAdminAPIFailed) 可断言
type APIError struct {
	Message string
}

func (e *APIError) Error() string { return "adminclient: main station: " + e.Message }
func (e *APIError) Unwrap() error  { return ErrAdminAPIFailed }
```

- [ ] **Step 5.2: 写 types.go**

Create `ops-site/internal/upstream/adminclient/types.go`:

```go
package adminclient

import (
	"context"
	"net/http"
	"time"

	"one-api/ops-site/internal/audit"
	"one-api/ops-site/internal/secret"
)

// Config 由 cmd/ops-site/main.go 从 *config.Config 构造
type Config struct {
	MainStationURL    string
	AdminAPITimeoutMs int   // 默认 5000；硬上限 5000
	BackoffMs         []int // 默认 [100,500,2000]
}

// Client 是写主站的唯一通道（铁律 2）
type Client struct {
	cfg     Config
	httpc   *http.Client
	secret  secret.Manager
	auditor audit.Auditor
}

// 上层调用前从 ctx 取 actor；缺失时 fallback "ops-site:unknown"
type ctxKey string

const ActorCtxKey ctxKey = "ops_site_actor"

func actorFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(ActorCtxKey).(string); ok && v != "" {
		return v
	}
	return "ops-site:unknown"
}

// Auditor / Secret 适配器在测试中可注入 mock
var nowFn = time.Now
```

- [ ] **Step 5.3: 写 client.go**

Create `ops-site/internal/upstream/adminclient/client.go`:

```go
package adminclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"one-api/ops-site/internal/audit"
	"one-api/ops-site/internal/secret"
)

// New 构造 Client；构造期不预加载 token（应对 token 滚动）
func New(cfg Config, sec secret.Manager, auditor audit.Auditor) (*Client, error) {
	if cfg.MainStationURL == "" {
		return nil, errors.New("adminclient: MainStationURL empty")
	}
	if cfg.AdminAPITimeoutMs <= 0 {
		cfg.AdminAPITimeoutMs = 5000
	}
	if len(cfg.BackoffMs) == 0 {
		cfg.BackoffMs = []int{100, 500, 2000}
	}
	return &Client{
		cfg:     cfg,
		httpc:   &http.Client{Timeout: time.Duration(cfg.AdminAPITimeoutMs) * time.Millisecond},
		secret:  sec,
		auditor: auditor,
	}, nil
}

// authHeaders 每次写动作调用前都重新 secret.Get（应对 token 滚动）
func (c *Client) authHeaders(ctx context.Context) (token, userId string, err error) {
	token, err = c.secret.Get(ctx, "mainstation_admin_token")
	if err != nil {
		if errors.Is(err, secret.ErrSecretNotFound) {
			return "", "", ErrNoAdminToken
		}
		return "", "", err
	}
	userId, err = c.secret.Get(ctx, "mainstation_admin_user_id")
	if err != nil {
		if errors.Is(err, secret.ErrSecretNotFound) {
			return "", "", ErrNoAdminToken
		}
		return "", "", err
	}
	return token, userId, nil
}

// writeWithAudit 把 audit-before / call-main / audit-after 三联锁死在 client 内部（铁律 4）
// 任一环节失败 → 整体失败；任一环节 panic → defer recover 兜住但仍返回 error
func (c *Client) writeWithAudit(
	ctx context.Context,
	objectType, objectId, action, reason string,
	beforeJSON, afterJSON string,
	doFn func() error,
) (returnErr error) {
	actor := actorFromCtx(ctx)
	if actor == "ops-site:unknown" {
		log.Printf("[adminclient] WARNING: actor not in ctx (objectType=%s objectId=%s)", objectType, objectId)
	}
	defer func() {
		if r := recover(); r != nil {
			returnErr = fmt.Errorf("adminclient: panic recovered: %v", r)
		}
	}()
	pendingCtx, _ := json.Marshal(map[string]string{"reason": reason})
	if err := c.auditor.Write(ctx, actor, "main_station_call_pending", objectType, objectId, beforeJSON, "", string(pendingCtx)); err != nil {
		return fmt.Errorf("audit pending: %w", err)
	}
	start := nowFn()
	doErr := doFn()
	dur := nowFn().Sub(start).Milliseconds()
	endCtx := map[string]any{"reason": reason, "duration_ms": dur}
	if doErr != nil {
		endCtx["err_msg"] = doErr.Error()
		endJSON, _ := json.Marshal(endCtx)
		if err := c.auditor.Write(ctx, actor, "main_station_call_failure", objectType, objectId, beforeJSON, "", string(endJSON)); err != nil {
			return fmt.Errorf("audit failure: %w (orig: %v)", err, doErr)
		}
		return doErr
	}
	endJSON, _ := json.Marshal(endCtx)
	if err := c.auditor.Write(ctx, actor, "main_station_call_success", objectType, objectId, beforeJSON, afterJSON, string(endJSON)); err != nil {
		return fmt.Errorf("audit success: %w", err)
	}
	return nil
}

// putJSON 是 channel.go / token.go 的共享 PUT 助手；reason 用于 audit context
func (c *Client) putJSON(ctx context.Context, path string, body any) (respBody []byte, statusCode int, err error) {
	token, userId, err := c.authHeaders(ctx)
	if err != nil {
		return nil, 0, err
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.cfg.MainStationURL+path, bytes.NewReader(buf))
	if err != nil {
		return nil, 0, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userId)
	resp, err := c.doWithRetry(ctx, req, buf)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBody, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read body: %w", err)
	}
	return respBody, resp.StatusCode, nil
}

// parseStdResp 解析主站标准 {"success":bool,"message":string} 响应
func parseStdResp(body []byte, status int) error {
	if status == http.StatusUnauthorized {
		return ErrAdminTokenInvalid
	}
	if status >= 500 {
		return fmt.Errorf("%w: HTTP %d", ErrAdminAPIServerError, status)
	}
	var env struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("%w: %v body=%q", ErrAdminAPIBadResponse, err, string(body))
	}
	if !env.Success {
		return &APIError{Message: env.Message}
	}
	return nil
}
```

- [ ] **Step 5.4: 写 retry.go**

Create `ops-site/internal/upstream/adminclient/retry.go`:

```go
package adminclient

import (
	"bytes"
	"context"
	"net/http"
	"time"
)

// doWithRetry 实现指数退避；HTTP 401 直接 break 不重试；ctx.Done() 直接返回
func (c *Client) doWithRetry(ctx context.Context, req *http.Request, body []byte) (*http.Response, error) {
	var lastResp *http.Response
	var lastErr error
	attempts := len(c.cfg.BackoffMs) + 1 // 首次 + 重试次数
	for i := 0; i < attempts; i++ {
		if i > 0 {
			backoff := time.Duration(c.cfg.BackoffMs[i-1]) * time.Millisecond
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
			// 重置 body（每次重试都需要新 reader）
			req.Body = http.NoBody
			if body != nil {
				req.Body = readCloser(body)
				req.ContentLength = int64(len(body))
			}
		}
		resp, err := c.httpc.Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		// 401 不重试（admin token 无效）
		if resp.StatusCode == http.StatusUnauthorized {
			return resp, nil
		}
		// 5xx 重试
		if resp.StatusCode >= 500 {
			lastResp = resp
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	if lastResp != nil {
		// 重新构造一个空 body 的 resp 让上层读到状态码
		return &http.Response{StatusCode: lastResp.StatusCode, Body: http.NoBody}, nil
	}
	return nil, lastErr
}

// readCloser 将 []byte 包成可重复读的 ReadCloser（重试时复用 body）
func readCloser(b []byte) interface {
	Read(p []byte) (int, error)
	Close() error
} {
	return &bytesReadCloser{r: bytes.NewReader(b)}
}

type bytesReadCloser struct{ r *bytes.Reader }

func (b *bytesReadCloser) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *bytesReadCloser) Close() error               { return nil }
```

- [ ] **Step 5.5: 编译 + 静扫**

Run: `cd ops-site && go build ./internal/upstream/adminclient/...`
Expected: 0 错误

Run: `grep -rE 'gorm\.io/gorm|database/sql' ops-site/internal/upstream/adminclient/`
Expected: 0 命中（adminclient 只调主站 HTTP，不许触自有 DB）

- [ ] **Step 5.6: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/upstream/adminclient/types.go \
        ops-site/internal/upstream/adminclient/errors.go \
        ops-site/internal/upstream/adminclient/client.go \
        ops-site/internal/upstream/adminclient/retry.go
git commit -m "feat(ops-site/0.4): adminclient 包骨架 + Client + writeWithAudit + retry"
```

### Task 6: adminclient.DisableChannel / RestoreChannel / DisableToken

**Files:**
- Create: `ops-site/internal/upstream/adminclient/channel.go`
- Create: `ops-site/internal/upstream/adminclient/token.go`

**Covers AC:** AC-3, AC-4

> **重要**：body 直接 import 主站 `model.Channel{}` / `model.Token{}` 序列化，**不**自定义 DTO（NFR-4 复用 model 类型）；status 用 `common.ChannelStatusEnabled` / `ChannelStatusManuallyDisabled` / `TokenStatusDisabled` 常量（[Source: common/constants.go L245, L258, L259]）。

- [ ] **Step 6.1: 写 channel.go**

Create `ops-site/internal/upstream/adminclient/channel.go`:

```go
package adminclient

import (
	"context"
	"encoding/json"
	"fmt"

	"one-api/common"
	"one-api/model"
)

// DisableChannel 调主站 PUT /api/channel/，body = model.Channel{Id, Status: ChannelStatusManuallyDisabled}
func (c *Client) DisableChannel(ctx context.Context, id int, reason string) error {
	beforeJSON, _ := json.Marshal(map[string]any{"id": id, "status": "?"})
	afterJSON, _ := json.Marshal(map[string]any{"id": id, "status": common.ChannelStatusManuallyDisabled})
	return c.writeWithAudit(ctx, "channel", fmt.Sprintf("%d", id), "disable_channel", reason,
		string(beforeJSON), string(afterJSON), func() error {
			body := model.Channel{Id: id, Status: common.ChannelStatusManuallyDisabled}
			respBody, status, err := c.putJSON(ctx, "/api/channel/", body)
			if err != nil {
				return err
			}
			return parseAdminResponse(status, respBody)
		})
}

// RestoreChannel 调主站 PUT /api/channel/，body = model.Channel{Id, Status: ChannelStatusEnabled}
func (c *Client) RestoreChannel(ctx context.Context, id int, reason string) error {
	beforeJSON, _ := json.Marshal(map[string]any{"id": id, "status": "?"})
	afterJSON, _ := json.Marshal(map[string]any{"id": id, "status": common.ChannelStatusEnabled})
	return c.writeWithAudit(ctx, "channel", fmt.Sprintf("%d", id), "restore_channel", reason,
		string(beforeJSON), string(afterJSON), func() error {
			body := model.Channel{Id: id, Status: common.ChannelStatusEnabled}
			respBody, status, err := c.putJSON(ctx, "/api/channel/", body)
			if err != nil {
				return err
			}
			return parseAdminResponse(status, respBody)
		})
}
```

- [ ] **Step 6.2: 写 token.go**

Create `ops-site/internal/upstream/adminclient/token.go`:

```go
package adminclient

import (
	"context"
	"encoding/json"
	"fmt"

	"one-api/common"
	"one-api/model"
)

// DisableToken 调主站 PUT /api/token/（注意是 /api/token，不是 /api/admin/token）
// 路由是 UserAuth，但 admin user_id + admin access_token 双 header 通过 authHelper 校验后可跨用户操作
func (c *Client) DisableToken(ctx context.Context, id int, reason string) error {
	beforeJSON, _ := json.Marshal(map[string]any{"id": id, "status": "?"})
	afterJSON, _ := json.Marshal(map[string]any{"id": id, "status": common.TokenStatusDisabled})
	return c.writeWithAudit(ctx, "token", fmt.Sprintf("%d", id), "disable_token", reason,
		string(beforeJSON), string(afterJSON), func() error {
			body := model.Token{Id: id, Status: common.TokenStatusDisabled}
			respBody, status, err := c.putJSON(ctx, "/api/token/", body)
			if err != nil {
				return err
			}
			return parseAdminResponse(status, respBody)
		})
}
```

- [ ] **Step 6.3: 编译**

Run: `cd ops-site && go build ./internal/upstream/adminclient/...`
Expected: 0 错误

- [ ] **Step 6.4: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/upstream/adminclient/channel.go ops-site/internal/upstream/adminclient/token.go
git commit -m "feat(ops-site/0.4): adminclient DisableChannel/RestoreChannel/DisableToken"
```

### Task 7: adminclient 单测（mock 主站全覆盖）

**Files:**
- Create: `ops-site/internal/upstream/adminclient/adminclient_test.go`

**Covers AC:** AC-4, AC-5, AC-8

- [ ] **Step 7.1: 写测试骨架 + Mock 接入**

Create `ops-site/internal/upstream/adminclient/adminclient_test.go`:

```go
package adminclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"one-api/ops-site/internal/audit"
	"one-api/ops-site/internal/secret"
)

type mockSecret struct{ vals map[string]string }

func (m *mockSecret) Set(_ context.Context, n, v string) error { m.vals[n] = v; return nil }
func (m *mockSecret) Get(_ context.Context, n string) (string, error) {
	v, ok := m.vals[n]
	if !ok {
		return "", secret.ErrSecretNotFound
	}
	return v, nil
}
func (m *mockSecret) Delete(_ context.Context, n string) error { delete(m.vals, n); return nil }
func (m *mockSecret) List(_ context.Context) ([]string, error) {
	keys := make([]string, 0, len(m.vals))
	for k := range m.vals {
		keys = append(keys, k)
	}
	return keys, nil
}

type mockAuditor struct {
	calls    int32
	failOnce bool
	actions  []string
}

func (m *mockAuditor) Write(_ context.Context, actor, action, _, _, _, _, _ string) error {
	atomic.AddInt32(&m.calls, 1)
	m.actions = append(m.actions, action)
	if m.failOnce {
		m.failOnce = false
		return errors.New("simulated audit failure")
	}
	return nil
}

func newTestClient(t *testing.T, mockURL string, backoffMs []int) (*Client, *mockSecret, *mockAuditor) {
	t.Helper()
	sec := &mockSecret{vals: map[string]string{
		"mainstation_admin_token":   "tok-test",
		"mainstation_admin_user_id": "1",
	}}
	aud := &mockAuditor{}
	c, err := New(Config{
		MainStationURL:    mockURL,
		AdminAPITimeoutMs: 5000,
		BackoffMs:         backoffMs,
	}, sec, aud)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_ = audit.Auditor(aud) // 编译期断言 mock 实现接口
	return c, sec, aud
}

func ctxWithActor(actor string) context.Context {
	return context.WithValue(context.Background(), ActorCtxKey, actor)
}
```

- [ ] **Step 7.2: 用例 1 — DisableChannel happy path**

追加到 `adminclient_test.go`:

```go
func TestDisableChannel_Happy(t *testing.T) {
	var got struct {
		path, auth, user string
		body             []byte
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.auth = r.Header.Get("Authorization")
		got.user = r.Header.Get("New-Api-User")
		got.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":true,"message":""}`))
	}))
	defer srv.Close()
	c, _, aud := newTestClient(t, srv.URL, []int{100, 500, 2000})
	if err := c.DisableChannel(ctxWithActor("ops-site:operator:chb"), 42, "test"); err != nil {
		t.Fatalf("DisableChannel: %v", err)
	}
	if got.path != "/api/channel/" {
		t.Errorf("path: %q", got.path)
	}
	if got.auth != "Bearer tok-test" || got.user != "1" {
		t.Errorf("headers wrong: auth=%q user=%q", got.auth, got.user)
	}
	var b map[string]any
	_ = json.Unmarshal(got.body, &b)
	if int(b["id"].(float64)) != 42 || int(b["status"].(float64)) != 2 {
		t.Errorf("body wrong: %v", b)
	}
	if aud.calls != 2 {
		t.Errorf("want 2 audit calls (pending+success), got %d: %v", aud.calls, aud.actions)
	}
}
```

- [ ] **Step 7.3: 用例 2-4 — 401 不重试 / 5xx 重试 / 总超时**

追加到 `adminclient_test.go`:

```go
func TestDisableChannel_401_NoRetry(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(401)
	}))
	defer srv.Close()
	c, _, aud := newTestClient(t, srv.URL, []int{100, 500, 2000})
	err := c.DisableChannel(ctxWithActor("ops-site:cron:probe"), 42, "test")
	if !errors.Is(err, ErrAdminTokenInvalid) {
		t.Fatalf("want ErrAdminTokenInvalid, got: %v", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Errorf("401 must not retry, hits=%d", hits)
	}
	if aud.calls != 2 {
		t.Errorf("want 2 audit calls (pending+failure), got %d", aud.calls)
	}
}

func TestDisableChannel_5xx_RetryThenSuccess(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := atomic.AddInt32(&hits, 1)
		if n < 3 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	c, _, _ := newTestClient(t, srv.URL, []int{50, 50, 50})
	if err := c.DisableChannel(ctxWithActor("ops-site:cron:probe"), 42, "test"); err != nil {
		t.Fatalf("want success after retry, got: %v", err)
	}
	if atomic.LoadInt32(&hits) != 3 {
		t.Errorf("want 3 hits, got %d", hits)
	}
}

func TestDisableChannel_TotalTimeoutExceeded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			w.WriteHeader(200)
		case <-r.Context().Done():
			return
		}
	}))
	defer srv.Close()
	sec := &mockSecret{vals: map[string]string{
		"mainstation_admin_token":   "tok-test",
		"mainstation_admin_user_id": "1",
	}}
	aud := &mockAuditor{}
	c, _ := New(Config{MainStationURL: srv.URL, AdminAPITimeoutMs: 800, BackoffMs: []int{100, 100, 100}}, sec, aud)
	ctx, cancel := context.WithTimeout(ctxWithActor("ops-site:cron:probe"), 800*time.Millisecond)
	defer cancel()
	err := c.DisableChannel(ctx, 42, "test")
	if err == nil {
		t.Fatal("want timeout error")
	}
	// 必须以 deadline 形式失败（不能因为 audit 失败漏走）
	if !errors.Is(err, context.DeadlineExceeded) && !isTimeoutErr(err) {
		t.Fatalf("want timeout/deadline, got: %v", err)
	}
}

func isTimeoutErr(err error) bool {
	type timeoutErr interface{ Timeout() bool }
	var t timeoutErr
	if errors.As(err, &t) {
		return t.Timeout()
	}
	return false
}
```

- [ ] **Step 7.4: 用例 5-6 — audit 失败回滚 / DisableToken 路径**

追加到 `adminclient_test.go`:

```go
func TestDisableChannel_AuditPendingFailure_NoHttpCall(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	c, _, aud := newTestClient(t, srv.URL, []int{100})
	aud.failOnce = true
	err := c.DisableChannel(ctxWithActor("ops-site:cron:probe"), 42, "test")
	if err == nil {
		t.Fatal("want audit error propagated")
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Errorf("audit pending failed → must NOT call main station, hits=%d", hits)
	}
}

func TestDisableToken_Path(t *testing.T) {
	var got struct {
		path string
		body []byte
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	c, _, _ := newTestClient(t, srv.URL, []int{100})
	if err := c.DisableToken(ctxWithActor("ops-site:operator:chb"), 7, "test"); err != nil {
		t.Fatalf("DisableToken: %v", err)
	}
	if got.path != "/api/token/" {
		t.Errorf("path: %q", got.path)
	}
	var b map[string]any
	_ = json.Unmarshal(got.body, &b)
	if int(b["id"].(float64)) != 7 || int(b["status"].(float64)) != 2 {
		t.Errorf("body: %v", b)
	}
}
```

- [ ] **Step 7.5: 用例 7-9 — RestoreChannel / actor 缺失 / API failure**

追加到 `adminclient_test.go`:

```go
func TestRestoreChannel_StatusOne(t *testing.T) {
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	c, _, _ := newTestClient(t, srv.URL, []int{100})
	if err := c.RestoreChannel(ctxWithActor("ops-site:operator:chb"), 42, "ok"); err != nil {
		t.Fatalf("RestoreChannel: %v", err)
	}
	var b map[string]any
	_ = json.Unmarshal(got, &b)
	if int(b["status"].(float64)) != 1 {
		t.Errorf("body status must be 1, got: %v", b)
	}
}

func TestDisableChannel_ActorMissing_FallsBackToUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()
	c, _, _ := newTestClient(t, srv.URL, []int{100})
	// 不带 actor 的纯 ctx
	if err := c.DisableChannel(context.Background(), 42, "test"); err != nil {
		t.Fatalf("DisableChannel: %v", err)
	}
	// 期望日志里出现 WARNING（本步骤验证不 panic + 调用成功；日志断言由人工 grep）
}

func TestDisableChannel_ApiSuccessFalse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"success":false,"message":"channel locked"}`))
	}))
	defer srv.Close()
	c, _, _ := newTestClient(t, srv.URL, []int{100})
	err := c.DisableChannel(ctxWithActor("ops-site:cron:probe"), 42, "test")
	if !errors.Is(err, ErrAdminAPIFailed) {
		t.Fatalf("want ErrAdminAPIFailed, got: %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Message != "channel locked" {
		t.Errorf("APIError.Message wrong: %v", err)
	}
}
```

- [ ] **Step 7.6: 跑全部用例**

Run: `cd ops-site && go test -race ./internal/upstream/adminclient/... -v`
Expected: PASS — ≥ 9 用例全绿

- [ ] **Step 7.7: 重复 10 次防 race**

Run: `cd ops-site && go test -race -count=10 ./internal/upstream/adminclient/...`
Expected: PASS — 10 次都全绿

- [ ] **Step 7.8: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/internal/upstream/adminclient/adminclient_test.go
git commit -m "test(ops-site/0.4): adminclient 9 个 httptest 用例（401/5xx/超时/audit回滚/路径/契约）"
```

---

### Task 8: bootstrap-secret-store cobra 子命令

**Files:**
- Create: `ops-site/cmd/ops-site/bootstrap_secret.go`
- Modify: `ops-site/cmd/ops-site/main.go`（如尚未挂 cobra 多子命令）

**Covers AC:** AC-7

> **前置说明**：经 Task 5 的现状扫描，`cmd/ops-site/main.go` 已是 cobra `serveCmd` 形式（Story 0.3 引入）。本 task 在同包新增 `bootstrap-secret-store` 子命令并挂到 root cmd。

- [ ] **Step 8.1: 写 bootstrap_secret.go**

Create `ops-site/cmd/ops-site/bootstrap_secret.go`:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/spf13/cobra"

	"one-api/ops-site/internal/config"
	"one-api/ops-site/internal/repo/opsdb"
	"one-api/ops-site/internal/secret"
)

var bootstrapSecretCmd = &cobra.Command{
	Use:   "bootstrap-secret-store",
	Short: "Inject admin token + user_id from env into encrypted secret_store (one-shot)",
	RunE: func(cmd *cobra.Command, args []string) error {
		token := os.Getenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP")
		userId := os.Getenv("OPS_SITE_ADMIN_USER_ID")
		if token == "" || userId == "" {
			return fmt.Errorf("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP and OPS_SITE_ADMIN_USER_ID required (got token_len=%d user_id=%q)", len(token), userId)
		}
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		if err := secret.ValidateMasterKey(cfg.Mode, cfg.SecretKey); err != nil {
			return fmt.Errorf("validate master key: %w", err)
		}
		db, err := opsdb.Open(cfg.DBPath)
		if err != nil {
			return fmt.Errorf("open opsdb: %w", err)
		}
		if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		mgr := secret.New(db, []byte(cfg.SecretKey))
		ctx := context.Background()
		if err := mgr.Set(ctx, "mainstation_admin_token", token); err != nil {
			return fmt.Errorf("set token: %w", err)
		}
		if err := mgr.Set(ctx, "mainstation_admin_user_id", userId); err != nil {
			return fmt.Errorf("set user_id: %w", err)
		}
		log.Printf("[bootstrap-secret-store] OK: 2 entries written (mainstation_admin_token, mainstation_admin_user_id)")
		log.Printf("[bootstrap-secret-store] WARNING: now remove OPS_SITE_ADMIN_TOKEN_BOOTSTRAP and OPS_SITE_ADMIN_USER_ID from .env")
		return nil
	},
}

func init() {
	rootCmd.AddCommand(bootstrapSecretCmd)
}
```

- [ ] **Step 8.2: 修改 main.go 串接 ValidateMasterKey 到 serveCmd**

修改 `ops-site/cmd/ops-site/main.go`，在 `serveCmd` 的 `RunE` 内、`config.Load` 后、`opsdb.Open` 前追加：

```go
if err := secret.ValidateMasterKey(cfg.Mode, cfg.SecretKey); err != nil {
    log.Fatalf("[secret] %v", err) // fail-fast：与 schema 漂移使用同一类 fail-fast 规范
}
log.Printf("[secret] master key validated (mode=%s, key_len=%d)", cfg.Mode, len(cfg.SecretKey))
```

import 追加 `"one-api/ops-site/internal/secret"`。

- [ ] **Step 8.3: 编译 + 命令列表确认**

Run: `cd ops-site && go build ./cmd/ops-site/...`
Expected: 0 错误

Run: `cd ops-site && go run ./cmd/ops-site --help`
Expected: 输出列出 `serve` / `bootstrap-sql-templates` / `bootstrap-secret-store` 三个子命令

- [ ] **Step 8.4: 端到端验证 bootstrap-secret-store**

Run（确保 `.env` 含 `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=test-tok` + `OPS_SITE_ADMIN_USER_ID=1`）：

```bash
cd ops-site
go run ./cmd/ops-site bootstrap-secret-store
```

Expected:
```
[bootstrap-secret-store] OK: 2 entries written ...
[bootstrap-secret-store] WARNING: now remove OPS_SITE_ADMIN_TOKEN_BOOTSTRAP ...
```

Run: `sqlite3 ./data/ops.db "SELECT name, length(value), nonce_hint FROM secret_store"`
Expected: 看到 2 行，name 分别为 `mainstation_admin_token` / `mainstation_admin_user_id`，value 长度 > 0

幂等验证：再跑一次 → 仍输出 OK；DB 仍是 2 行（upsert）

- [ ] **Step 8.5: 默认 serve 行为不变**

Run: `cd ops-site && go run ./cmd/ops-site` (不带子命令参数)
Expected: 默认走 serve；启动日志含 `[secret] master key validated`

- [ ] **Step 8.6: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/cmd/ops-site/bootstrap_secret.go ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site/0.4): bootstrap-secret-store cobra 子命令 + main.go ValidateMasterKey 早于 opsdb.Open"
```

---

### Task 9: 静态扫描脚本（守门铁律 2）

**Files:**
- Create: `ops-site/scripts/check_no_main_station_write.sh`

**Covers AC:** 守门（与 AC-3 + 铁律 2 配套）

> 业务上游的 cron / handler / service 包**只能** import `internal/upstream/adminclient/`，**不**许裸用 `net/http` 调主站。本 task 落 grep 静扫脚本，CI 可挂。

- [ ] **Step 9.1: 写脚本**

Create `ops-site/scripts/check_no_main_station_write.sh`:

```bash
#!/usr/bin/env bash
# check_no_main_station_write.sh
# 守门铁律 2：除 internal/upstream/adminclient/ 外，任何 ops-site 代码都不许直接调主站 PUT/POST/DELETE
set -euo pipefail

cd "$(dirname "$0")/.."

# 排除路径：adminclient 自己 + 测试文件 + scripts/
EXCLUDE='(internal/upstream/adminclient/|_test\.go$|scripts/)'

# 命中模式：http.NewRequest 配 PUT/POST/DELETE，或 .Do(req) 紧邻 PUT 字面量
HITS=$(grep -rEn 'http\.MethodPut|http\.MethodPost|http\.MethodDelete' \
  --include='*.go' \
  internal/ cmd/ 2>/dev/null \
  | grep -vE "$EXCLUDE" \
  || true)

if [ -n "$HITS" ]; then
  echo "[check_no_main_station_write] FAIL: detected non-adminclient HTTP write outside adminclient/"
  echo "$HITS"
  exit 1
fi

echo "[check_no_main_station_write] OK: only adminclient/ writes to main station"
```

`chmod +x ops-site/scripts/check_no_main_station_write.sh`

- [ ] **Step 9.2: 校验**

Run: `bash ops-site/scripts/check_no_main_station_write.sh`
Expected: `[check_no_main_station_write] OK: ...` + 退出码 0

故意误植测试：
```bash
echo 'package opsdb
import "net/http"
func _bad() { _, _ = http.NewRequest(http.MethodPut, "x", nil) }' > ops-site/internal/repo/opsdb/_bad_test_file.go
bash ops-site/scripts/check_no_main_station_write.sh; echo "exit=$?"
```
Expected: 退出码非 0；恢复后再跑应回到 OK

清理：`rm ops-site/internal/repo/opsdb/_bad_test_file.go`

- [ ] **Step 9.3: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/scripts/check_no_main_station_write.sh
git commit -m "chore(ops-site/0.4): 静态扫描守门 — 除 adminclient/ 外禁止 PUT/POST/DELETE"
```

### Task 10: W0 PoC K2 端到端冒烟脚本

**Files:**
- Create: `ops-site/scripts/smoke_w0_k2.sh`
- Create: `ops-site/scripts/smoke_w0_k2.go`

**Covers AC:** AC-8

> **W0 PoC K2 验收**：disable + restore channel 各一次端到端 < 3s。本 task 不强制 CI 通过（依赖真实主站），dev-story 执行人在 Completion Notes 记录实测耗时。

- [ ] **Step 10.1: 写 smoke_w0_k2.sh**

Create `ops-site/scripts/smoke_w0_k2.sh`:

```bash
#!/usr/bin/env bash
# smoke_w0_k2.sh — W0 PoC K2: disable + restore channel < 3s
# 假设：
#   1) 主站 dev server 已在 OPS_SITE_MAIN_STATION_URL 起好
#   2) ops-site/.env 已填好（含 OPS_SITE_ADMIN_TOKEN_BOOTSTRAP / OPS_SITE_ADMIN_USER_ID）
#   3) Story 0.3 sqlexec 模板已 bootstrap
set -euo pipefail
cd "$(dirname "$0")/.."

echo "[smoke-k2] step 1: bootstrap-sql-templates"
go run ./cmd/ops-site bootstrap-sql-templates

echo "[smoke-k2] step 2: bootstrap-secret-store"
go run ./cmd/ops-site bootstrap-secret-store

echo "[smoke-k2] step 3: run smoke_w0_k2.go (disable + restore + assert < 3s)"
go run -tags=smoke ./scripts/smoke_w0_k2.go
```

`chmod +x ops-site/scripts/smoke_w0_k2.sh`

- [ ] **Step 10.2: 写 smoke_w0_k2.go**

Create `ops-site/scripts/smoke_w0_k2.go`:

```go
//go:build smoke
// +build smoke

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"one-api/ops-site/internal/audit"
	"one-api/ops-site/internal/config"
	"one-api/ops-site/internal/repo/opsdb"
	"one-api/ops-site/internal/secret"
	"one-api/ops-site/internal/upstream/adminclient"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := secret.ValidateMasterKey(cfg.Mode, cfg.SecretKey); err != nil {
		log.Fatalf("master key: %v", err)
	}
	db, err := opsdb.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("opsdb: %v", err)
	}
	if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	sec := secret.New(db, []byte(cfg.SecretKey))
	aud := audit.NewStub(db)

	backoff := []int{}
	for _, p := range strings.Split(cfg.AdminAPIBackoffMs, ",") {
		v, _ := strconv.Atoi(strings.TrimSpace(p))
		backoff = append(backoff, v)
	}
	c, err := adminclient.New(adminclient.Config{
		MainStationURL:    cfg.MainStationURL,
		AdminAPITimeoutMs: cfg.AdminAPITimeoutMs,
		BackoffMs:         backoff,
	}, sec, aud)
	if err != nil {
		log.Fatalf("adminclient: %v", err)
	}

	channelId, _ := strconv.Atoi(os.Getenv("SMOKE_CHANNEL_ID"))
	if channelId == 0 {
		log.Fatalf("SMOKE_CHANNEL_ID required")
	}

	ctx := context.WithValue(context.Background(), adminclient.ActorCtxKey, "ops-site:smoke:k2")

	t0 := time.Now()
	if err := c.DisableChannel(ctx, channelId, "smoke-k2"); err != nil {
		log.Fatalf("disable: %v", err)
	}
	if err := c.RestoreChannel(ctx, channelId, "smoke-k2"); err != nil {
		log.Fatalf("restore: %v", err)
	}
	dur := time.Since(t0)

	if dur >= 3*time.Second {
		log.Fatalf("K2 FAIL: disable+restore took %v (>= 3s)", dur)
	}
	fmt.Printf("K2 PASS: disable+restore = %v (< 3s)\n", dur)
}
```

> **注意 build tag**：`//go:build smoke` 让 `go build ./...` 默认不编译此文件（依赖真实主站）；只有 `go run -tags=smoke` 才参与构建。

- [ ] **Step 10.3: 验证 default build 不受影响**

Run: `cd ops-site && go build ./...`
Expected: 0 错误（smoke_w0_k2.go 被 build tag 排除）

- [ ] **Step 10.4: 提交（不要求 dev 跑通端到端）**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add ops-site/scripts/smoke_w0_k2.sh ops-site/scripts/smoke_w0_k2.go
git commit -m "chore(ops-site/0.4): W0 PoC K2 端到端冒烟脚本（smoke build tag）"
```

> **Dev-story 执行人备注**：在故事 Completion Notes 写实测耗时，例：`K2 PASS: 实测 disable+restore = 850ms（要求 < 3000ms）`

### Task 11: 端到端验收 + sprint-status 标注

**Files:**
- Modify: `docs/BMAD/sprint-status.yaml`（如存在 Story 0.4 状态字段）

**Covers AC:** AC-1, AC-2, AC-3, AC-4, AC-5, AC-6, AC-7, AC-8

- [ ] **Step 11.1: 干净环境跑全部测试**

Run:
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go vet ./...
go test -race -count=1 ./internal/secret/... ./internal/audit/... ./internal/upstream/adminclient/...
```
Expected:
- `go vet` 全绿无输出
- 测试用例 PASS，至少：
  - secret：`TestEncryptDecrypt_RoundTrip` / `TestEncrypt_DifferentNoncePerCall` / `TestDecrypt_WrongKeyReturnsErrSecretDecryptFailed` / `TestDecrypt_CorruptedCiphertextReturnsErrSecretDecryptFailed` / `TestManager_*` (4) / `TestValidateMasterKey_*` (4) — 共 12 个
  - adminclient：`TestDisableChannel_Happy` / `_401_NoRetry` / `_5xx_RetryThenSuccess` / `_TotalTimeoutExceeded` / `_AuditPendingFailure_NoHttpCall` / `_ApiSuccessFalse` / `_ActorMissing_*` / `TestDisableToken_Path` / `TestRestoreChannel_StatusOne` — 共 9 个
- 总用例数 ≥ 21

- [ ] **Step 11.2: 静扫脚本全绿**

Run:
```bash
bash ops-site/scripts/check_no_main_station_write.sh
grep -rE "TODO\(Story 0\.6\)" ops-site/internal/audit/
grep -rE 'gorm\.io/gorm|database/sql' ops-site/internal/upstream/adminclient/
```
Expected:
- 第 1 行：退出码 0，输出 OK
- 第 2 行：≥ 1 行命中（audit stub 标记）
- 第 3 行：0 命中（adminclient 不触 DB）

- [ ] **Step 11.3: 命令矩阵确认**

Run: `cd ops-site && go run ./cmd/ops-site --help`
Expected: 输出列出 `serve` / `bootstrap-sql-templates` / `bootstrap-secret-store` 三个子命令；默认行为是 `serve`

- [ ] **Step 11.4: bootstrap 幂等 + 默认 serve 联调**

Run（确保 `.env` 配齐）：
```bash
cd ops-site
go run ./cmd/ops-site bootstrap-secret-store    # 第一次：created
go run ./cmd/ops-site bootstrap-secret-store    # 第二次：upsert
sqlite3 ./data/ops.db "SELECT count(*) FROM secret_store"  # 应输出 2
sqlite3 ./data/ops.db "SELECT count(*) FROM audit_log WHERE actor='ops-site:bootstrap'"  # 应 ≥ 4（每次 2 个 secret_set）
```

> **注意**：当前 `bootstrap_secret.go` 实现中 `secret.Set` 不调 `auditor.Write`（因 Story 0.6 audit 是后续 story；当前 stub 只支持基础 INSERT，不嵌进 secret 包以避免 secret → audit → secret 循环依赖）。审计 actor=`ops-site:bootstrap` 的 audit 记录由后续 Story 0.6 在 secret 包内嵌入；本 task 不强求该字段已存在。

- [ ] **Step 11.5: 标注 sprint-status.yaml**

如 `docs/BMAD/sprint-status.yaml` 存在 `story-0-4` 字段：将其改为 `done`；记录今天日期（2026-06-02）。

- [ ] **Step 11.6: 最终提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
git add docs/BMAD/sprint-status.yaml
git commit -m "docs(ops-site/0.4): 端到端验收通过 + sprint-status 标注 done"
```

---

## AC 覆盖矩阵

| AC | 描述 | 主要 Task |
|----|------|----------|
| AC-1 | secret AES-256-GCM 加解密 + 主密钥 fail-fast + dev 前缀禁 prod | Task 1 (aesgcm) / Task 2 (manager + bootstrap) / Task 8 (main.go ValidateMasterKey) |
| AC-2 | secret_store CRUD + audit 不写明文 | Task 2 (manager) / Task 3 (audit stub) |
| AC-3 | adminclient 主站 PUT 契约（model.Channel/Token + 双 header + 路径） | Task 5 (client + putJSON) / Task 6 (channel + token) / Task 7 (用例 1/6/7) |
| AC-4 | 写动作三联 audit-pending → call → audit-success/failure | Task 5 (writeWithAudit) / Task 7 (用例 5 audit 失败回滚) |
| AC-5 | 5s 超时 + 退避×3 + 401 不重试 | Task 4 (config 校验) / Task 5 (retry.go) / Task 7 (用例 2/3/4) |
| AC-6 | 守门铁律 2 — adminclient 是写主站唯一通道 | Task 9 (静扫脚本) |
| AC-7 | bootstrap-secret-store 子命令 + .env.example 增量 | Task 4 (.env.example) / Task 8 (bootstrap_secret.go) |
| AC-8 | W0 PoC K2 < 3s + 单测 ≥ 9 用例 | Task 7 (9 用例) / Task 10 (smoke 脚本) / Task 11 (端到端) |

---

## Self-Review

> 写完跑一次自审清单。

**1. 主站文档接力链**：spec 已存在；plan 引用 `docs/BMAD/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md` 作为唯一权威源 ✓

**2. AC 覆盖**：8 个 AC 全部映射到至少 1 个 Task（见 AC 覆盖矩阵），其中守门类 AC-6 由 Task 9 静扫脚本兜底 ✓

**3. 占位符扫描**：plan 内无 "TBD" / "implement later" / "如适当处理错误"；audit 包内 `// TODO(Story 0.6): replaced by full auditor` 是按 spec AC-2 要求保留的占位标记，是受控的、有明确替换路径的 TODO ✓

**4. 类型一致性**：
- `secret.Manager` interface（Set/Get/Delete/List）在 Task 1.4 / Task 2 / Task 5 / Task 7 / Task 8 / Task 10 一致 ✓
- `audit.Auditor.Write(ctx, actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON)` 8 参在 Task 3 / Task 5 / Task 7 / Task 11 一致 ✓
- `adminclient.Client` 三个公共方法签名 `DisableChannel/RestoreChannel/DisableToken(ctx, id int, reason string) error` 在 Task 6 / Task 7 / Task 10 一致 ✓
- `adminclient.Config{MainStationURL, AdminAPITimeoutMs int, BackoffMs []int}` 在 Task 5 / Task 7 / Task 10 一致 ✓
- `secret.ValidateMasterKey(mode, key string)` 签名在 Task 2 / Task 8 一致 ✓
- `ActorCtxKey` 常量名在 Task 5 / Task 7 / Task 10 一致 ✓

**5. 业务铁律覆盖**：
- 铁律 2 「写主站唯一通道」→ Task 9 静扫 ✓
- 铁律 4 「写主站前必先 audit」→ Task 5 `writeWithAudit` 三联 + Task 7 用例 5（audit pending 失败 → 不调主站）✓
- 铁律 5 「secret 必经 secret.Get」→ Task 5 `authHeaders` 每次都 `secret.Get` ✓
- 铁律 10 「不写主站库」→ Task 5 静扫 `gorm.io/gorm|database/sql` 在 adminclient/ 下 0 命中 ✓
- NFR-1 「5s 硬上限」→ Task 4 校验 timeout ≤ 5000 + retry 总和 ≤ timeout ✓
- NFR-4 「复用 model 类型不复用 DB」→ Task 6 直接 import `one-api/model` + `one-api/common` ✓
- NFR-S 「audit 无明文」→ Task 5 `writeWithAudit` 的 beforeJSON/afterJSON 由 Task 6 的 channel/token 包构造，仅含 id + status，**不**含 token 明文；Task 11.4 备注同样强调 ✓

**6. W0 PoC K2**：Task 10 smoke 脚本 + Task 11.4 联调 + dev-story 备注 ✓

**7. Story 0.6 占位**：Task 3 audit stub `// TODO(Story 0.6): replaced by full auditor` + 接口 `Auditor.Write` 与未来完整实现签名一致 ✓

---

## Execution Handoff

Plan complete and saved to `docs/superpowers/plans/2026-06-02-story-0-4-adminclient-and-secret-store.md`. 推荐使用 **Subagent-Driven** 模式（每个 Task 起一个 fresh subagent + 二阶段 review）。

可选项：
1. **Subagent-Driven (recommended)** — `/aib:superpowers-subagent-driven-development`：fresh subagent per task + two-stage review
2. **Inline Execution** — `/aib:superpowers-executing-plans`：当前 session 内顺序执行，带 checkpoint

