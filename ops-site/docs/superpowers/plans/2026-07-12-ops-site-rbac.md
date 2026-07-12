# ops-site 用户体系与角色体系 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 ops-site 引入 env bootstrap 超管 + 本地表多用户 + 可配角色（feature 级读/写权限），外壳中间件统一拦截，写操作审计到人。

**Architecture:** 新增 `auth` 命名空间本地 SQLite（4 表）承载用户/角色/权限/审计；外壳 `gate()` 扩展权限中间件，按 HTTP method（GET=读、POST 等=写）拦截 `/f/<id>/`，按权限过滤 `/api/nav`；`/admin/` 内建页管用户/角色/审计，仅 bootstrap 超管可进；feature 与前端 feature UI 零改动。

**Tech Stack:** Go 1.22（`net/http.ServeMux`）、`golang.org/x/crypto/bcrypt`、本地 SQLite（`modernc.org/sqlite`，经 localstore）、vanilla 内嵌 UI。

**权威 spec:** `docs/superpowers/specs/2026-07-12-ops-site-rbac-design.md`

## Global Constraints

- Go module 根：`github.com/QuantumNous/new-api/ops-site`，品牌标识（new-api / QuantumNous）原样保留（根 CLAUDE.md Rule 5）。
- JSON 操作用外壳既有方式（本模块 `net/http`，`encoding/json` 在外壳内已被使用，沿用现状；不引入主站 `common.*`，ops-site 是独立 module）。
- 本地 DDL 走 localstore 幂等迁移：`CREATE TABLE IF NOT EXISTS`，增列用 `ALTER TABLE ADD COLUMN`（"duplicate column" 由 localstore 容忍）。
- 三库兼容不适用（本地库固定 SQLite），但仍禁 `ALTER COLUMN`。
- UI 铁律：禁 `alert/confirm/prompt`，统一 `window.OpsUI`；表单模态禁点遮罩关闭。
- 密码哈希绝不出现在任何 API 响应。
- bootstrap 超管（env `OPS_ADMIN_USER`/`OPS_ADMIN_PASSWORD`）不入表、硬编码全权、本地库损坏也能登（fail-closed 只对非超管用户生效）。
- 权限每请求查库，不进 cookie。

## File Structure

新增包 `internal/shell/authz/`（与既有 `internal/shell/auth/` 分工：`auth` 只管 cookie 签名/校验，`authz` 管用户/角色/权限/审计存储与判定）：

- `internal/shell/authz/migrations.go` — NS 常量 + 4 表 DDL。
- `internal/shell/authz/store.go` — Store：用户/角色/权限/审计 CRUD + bcrypt + 首次预置只读角色。
- `internal/shell/authz/store_test.go` — Store 单测。
- `internal/shell/authz/perm.go` — 权限判定纯函数（method→读写、level 比对）。
- `internal/shell/authz/perm_test.go` — 判定单测。
- `internal/shell/authz/audit.go` — 审计写入 + 90 天清理 job 构造。

修改：

- `internal/shell/server/server.go` — Options 加 Authz/AdminUser 已有；`gate()` 扩展权限中间件；`/api/nav`/`/api/features` 按权限过滤；挂 `/admin/` 路由。
- `internal/shell/server/admin.go`（新建）— `/admin/users`、`/admin/roles`、`/admin/audit` handler + 内嵌 UI。
- `internal/shell/server/static/shell-nav.js` — 无需改（admin 分组由后端 `/api/nav` 注入）。
- `cmd/ops-site/serve.go` — 装配 authz.Store、注入 server、注册清理 job。

## Task 1: authz 迁移与表结构

**Files:**
- Create: `internal/shell/authz/migrations.go`

**Interfaces:**
- Produces: `authz.NS = "authz"`；`authz.Migrations() []string`（供 serve.go 注册到 localstore）。

- [ ] **Step 1: 写 migrations.go**

```go
// Package authz 承载 ops-site 用户/角色/权限/审计的本地存储与判定。
// 与 internal/shell/auth 分工：auth 只签发/校验 cookie，authz 管账号与授权。
package authz

// NS 是本地 SQLite 命名空间（data/authz.db）。
const NS = "authz"

// Migrations 返回 4 表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS ops_role (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL UNIQUE,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ops_user (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			username      TEXT    NOT NULL UNIQUE,
			password_hash TEXT    NOT NULL,
			role_id       INTEGER NOT NULL,
			status        INTEGER NOT NULL DEFAULT 1,
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ops_role_perm (
			role_id    INTEGER NOT NULL,
			feature_id TEXT    NOT NULL,
			level      TEXT    NOT NULL,
			UNIQUE(role_id, feature_id)
		)`,
		`CREATE TABLE IF NOT EXISTS ops_audit (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			ts          INTEGER NOT NULL,
			username    TEXT    NOT NULL,
			feature_id  TEXT,
			method      TEXT    NOT NULL,
			path        TEXT    NOT NULL,
			station     TEXT,
			status_code INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ops_audit_ts ON ops_audit(ts)`,
		`CREATE INDEX IF NOT EXISTS idx_ops_audit_user ON ops_audit(username, ts)`,
	}
}
```

- [ ] **Step 2: 验证编译**

Run: `cd ops-site && go build ./internal/shell/authz/`
Expected: 编译通过（无其他文件时该包仅含 migrations.go 也应通过）。

- [ ] **Step 3: Commit**

```bash
git add ops-site/internal/shell/authz/migrations.go
git commit -m "feat(ops-site): authz 迁移与用户/角色/权限/审计表结构"
```

## Task 2: 权限判定纯函数

**Files:**
- Create: `internal/shell/authz/perm.go`
- Test: `internal/shell/authz/perm_test.go`

**Interfaces:**
- Produces:
  - `authz.LevelRead = "read"`、`authz.LevelWrite = "write"`（string 常量）。
  - `authz.IsWriteMethod(method string) bool` — POST/PUT/DELETE/PATCH 为写，其余为读。
  - `authz.Allow(level string, method string) bool` — level 为空（无权限）→ false；读方法且 level∈{read,write} → true；写方法且 level=write → true；否则 false。
  - `authz.FeatureIDFromPath(path string) (id string, ok bool)` — 从 `/f/<id>/...` 提取 feature id。

- [ ] **Step 1: 写失败测试 perm_test.go**

```go
package authz

import "testing"

func TestIsWriteMethod(t *testing.T) {
	cases := map[string]bool{
		"GET": false, "HEAD": false, "OPTIONS": false,
		"POST": true, "PUT": true, "DELETE": true, "PATCH": true,
	}
	for m, want := range cases {
		if got := IsWriteMethod(m); got != want {
			t.Fatalf("IsWriteMethod(%q)=%v want %v", m, got, want)
		}
	}
}

func TestAllow(t *testing.T) {
	type c struct {
		level, method string
		want          bool
	}
	for _, tc := range []c{
		{"", "GET", false},          // 无权限
		{"", "POST", false},         // 无权限
		{"read", "GET", true},       // 读权限读操作
		{"read", "POST", false},     // 读权限写操作被拒
		{"write", "GET", true},      // 写权限可读
		{"write", "POST", true},     // 写权限可写
		{"bogus", "GET", false},     // 非法 level
	} {
		if got := Allow(tc.level, tc.method); got != tc.want {
			t.Fatalf("Allow(%q,%q)=%v want %v", tc.level, tc.method, got, tc.want)
		}
	}
}

func TestFeatureIDFromPath(t *testing.T) {
	id, ok := FeatureIDFromPath("/f/channel/api/list")
	if !ok || id != "channel" {
		t.Fatalf("got (%q,%v) want (channel,true)", id, ok)
	}
	if _, ok := FeatureIDFromPath("/api/nav"); ok {
		t.Fatal("非 /f/ 路径应 ok=false")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/authz/ -run 'TestIsWriteMethod|TestAllow|TestFeatureIDFromPath' -v`
Expected: FAIL（undefined: IsWriteMethod / Allow / FeatureIDFromPath）。

- [ ] **Step 3: 写 perm.go**

```go
package authz

import "strings"

const (
	LevelRead  = "read"
	LevelWrite = "write"
)

// IsWriteMethod 判定 HTTP 方法是否为写操作。
func IsWriteMethod(method string) bool {
	switch strings.ToUpper(method) {
	case "POST", "PUT", "DELETE", "PATCH":
		return true
	default:
		return false
	}
}

// Allow 按角色对某 feature 的 level 与请求方法判定是否放行。
// level 为空表示无权限。
func Allow(level, method string) bool {
	switch level {
	case LevelWrite:
		return true // 写权限读写皆可
	case LevelRead:
		return !IsWriteMethod(method) // 读权限仅放行读方法
	default:
		return false
	}
}

// FeatureIDFromPath 从 "/f/<id>/..." 提取 feature id。
func FeatureIDFromPath(path string) (string, bool) {
	const p = "/f/"
	if !strings.HasPrefix(path, p) {
		return "", false
	}
	rest := path[len(p):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}
```

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/authz/ -run 'TestIsWriteMethod|TestAllow|TestFeatureIDFromPath' -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/shell/authz/perm.go ops-site/internal/shell/authz/perm_test.go
git commit -m "feat(ops-site): authz 权限判定纯函数（method→读写、level 比对）"
```

## Task 3: authz Store（CRUD + bcrypt + 预置只读角色）

**Files:**
- Create: `internal/shell/authz/store.go`
- Test: `internal/shell/authz/store_test.go`

**Interfaces:**
- Consumes: `*sql.DB`（来自 localstore），`authz.LevelRead/LevelWrite`。
- Produces（供中间件与 admin 页调用）：
  - 类型：
    - `type Role struct { ID int64; Name string; CreatedAt, UpdatedAt int64 }`
    - `type User struct { ID int64; Username string; RoleID int64; Status int; CreatedAt, UpdatedAt int64 }`（无 password_hash 字段，绝不外泄）
    - `type Perm struct { FeatureID, Level string }`
  - `func NewStore(db *sql.DB, allFeatureIDs []string) (*Store, error)` — 绑定 db；首次（ops_role 为空）预置「只读」角色，对 allFeatureIDs 全部授 read。
  - `func (s *Store) VerifyLogin(username, password string) (*User, bool)` — bcrypt 校验 + status=1，成功返回 User。
  - `func (s *Store) PermLevel(username, featureID string) (level string, userOK bool)` — 查用户→role→perm；userOK=false 表示用户不存在或被禁用。
  - `func (s *Store) RolePerms(roleID int64) ([]Perm, error)`
  - 角色 CRUD：`ListRoles`、`CreateRole(name string, perms []Perm) (int64, error)`、`UpdateRole(id int64, name string, perms []Perm) error`、`DeleteRole(id int64) error`（有关联用户时返回 `ErrRoleInUse`）。
  - 用户 CRUD：`ListUsers() ([]UserWithRole, error)`（UserWithRole 含 RoleName）、`CreateUser(username, password string, roleID int64) error`、`SetUserRole(id, roleID int64) error`、`SetUserStatus(id int64, status int) error`、`ResetPassword(id int64, password string) error`、`DeleteUser(id int64) error`。
  - 哨兵错误：`var ErrRoleInUse = errors.New("role in use")`、`var ErrDuplicate = errors.New("duplicate")`。

- [ ] **Step 1: 写失败测试 store_test.go（预置角色 + 登录 + 权限）**

```go
package authz

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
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
	s, err := NewStore(db, []string{"channel", "logaggr"})
	require.NoError(t, err)
	return s
}

func TestNewStoreSeedsReadonlyRole(t *testing.T) {
	s := newTestStore(t)
	roles, err := s.ListRoles()
	require.NoError(t, err)
	require.Len(t, roles, 1)
	assert.Equal(t, "只读", roles[0].Name)
	perms, err := s.RolePerms(roles[0].ID)
	require.NoError(t, err)
	assert.ElementsMatch(t,
		[]Perm{{"channel", LevelRead}, {"logaggr", LevelRead}}, perms)
}

func TestCreateUserAndLogin(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("alice", "secret123", roles[0].ID))

	u, ok := s.VerifyLogin("alice", "secret123")
	require.True(t, ok)
	assert.Equal(t, "alice", u.Username)

	_, ok = s.VerifyLogin("alice", "wrong")
	assert.False(t, ok)
}

func TestPermLevelAndDisable(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("bob", "secret123", roles[0].ID))

	lvl, ok := s.PermLevel("bob", "channel")
	require.True(t, ok)
	assert.Equal(t, LevelRead, lvl)

	// 无权限 feature 返回空 level。
	lvl, ok = s.PermLevel("bob", "benchmark")
	require.True(t, ok)
	assert.Equal(t, "", lvl)

	// 禁用后 userOK=false。
	users, _ := s.ListUsers()
	require.NoError(t, s.SetUserStatus(users[0].ID, 0))
	_, ok = s.PermLevel("bob", "channel")
	assert.False(t, ok)
}

func TestDeleteRoleInUse(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("carol", "secret123", roles[0].ID))
	err := s.DeleteRole(roles[0].ID)
	assert.ErrorIs(t, err, ErrRoleInUse)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/authz/ -run 'Store|Login|PermLevel|DeleteRole' -v`
Expected: FAIL（undefined: NewStore 等）。

- [ ] **Step 3: 写 store.go — 类型、NewStore、登录、权限查询**

```go
package authz

import (
	"database/sql"
	"errors"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrRoleInUse  = errors.New("role in use")
	ErrDuplicate  = errors.New("duplicate")
)

type Role struct {
	ID        int64
	Name      string
	CreatedAt int64
	UpdatedAt int64
}

type User struct {
	ID        int64
	Username  string
	RoleID    int64
	Status    int
	CreatedAt int64
	UpdatedAt int64
}

type UserWithRole struct {
	User
	RoleName string
}

type Perm struct {
	FeatureID string
	Level     string
}

// Store 绑定 authz 本地库。
type Store struct{ db *sql.DB }

// NewStore 绑定 db；若 ops_role 为空则预置「只读」角色（对 allFeatureIDs 全授 read）。
func NewStore(db *sql.DB, allFeatureIDs []string) (*Store, error) {
	s := &Store{db: db}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ops_role`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		perms := make([]Perm, 0, len(allFeatureIDs))
		for _, id := range allFeatureIDs {
			perms = append(perms, Perm{FeatureID: id, Level: LevelRead})
		}
		if _, err := s.CreateRole("只读", perms); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// VerifyLogin bcrypt 校验密码并要求 status=1。
func (s *Store) VerifyLogin(username, password string) (*User, bool) {
	var u User
	var hash string
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, role_id, status, created_at, updated_at
		 FROM ops_user WHERE username = ?`, username,
	).Scan(&u.ID, &u.Username, &hash, &u.RoleID, &u.Status, &u.CreatedAt, &u.UpdatedAt)
	if err != nil || u.Status != 1 {
		return nil, false
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, false
	}
	return &u, true
}

// PermLevel 查用户对某 feature 的 level；userOK=false 表示用户不存在或被禁用。
func (s *Store) PermLevel(username, featureID string) (string, bool) {
	var roleID int64
	var status int
	err := s.db.QueryRow(
		`SELECT role_id, status FROM ops_user WHERE username = ?`, username,
	).Scan(&roleID, &status)
	if err != nil || status != 1 {
		return "", false
	}
	var level string
	err = s.db.QueryRow(
		`SELECT level FROM ops_role_perm WHERE role_id = ? AND feature_id = ?`,
		roleID, featureID,
	).Scan(&level)
	if errors.Is(err, sql.ErrNoRows) {
		return "", true // 用户有效但对该 feature 无权限
	}
	if err != nil {
		return "", false
	}
	return level, true
}

// RolePerms 返回角色的全部 feature 权限。
func (s *Store) RolePerms(roleID int64) ([]Perm, error) {
	rows, err := s.db.Query(
		`SELECT feature_id, level FROM ops_role_perm WHERE role_id = ?`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Perm
	for rows.Next() {
		var p Perm
		if err := rows.Scan(&p.FeatureID, &p.Level); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
```

- [ ] **Step 4: 追加 store.go — 角色 CRUD**

在 store.go 末尾追加。角色的权限用「先删后插」全量替换，简单可靠（本地小表）。

```go
func (s *Store) ListRoles() ([]Role, error) {
	rows, err := s.db.Query(
		`SELECT id, name, created_at, updated_at FROM ops_role ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Name, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) CreateRole(name string, perms []Perm) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.Exec(
		`INSERT INTO ops_role(name, created_at, updated_at) VALUES(?,?,?)`,
		name, now, now)
	if err != nil {
		return 0, ErrDuplicate
	}
	id, _ := res.LastInsertId()
	if err := s.replacePerms(id, perms); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Store) UpdateRole(id int64, name string, perms []Perm) error {
	if _, err := s.db.Exec(
		`UPDATE ops_role SET name = ?, updated_at = ? WHERE id = ?`,
		name, time.Now().Unix(), id); err != nil {
		return ErrDuplicate
	}
	return s.replacePerms(id, perms)
}

func (s *Store) replacePerms(roleID int64, perms []Perm) error {
	if _, err := s.db.Exec(`DELETE FROM ops_role_perm WHERE role_id = ?`, roleID); err != nil {
		return err
	}
	for _, p := range perms {
		if p.Level != LevelRead && p.Level != LevelWrite {
			continue // 无权限的 feature 不落记录
		}
		if _, err := s.db.Exec(
			`INSERT INTO ops_role_perm(role_id, feature_id, level) VALUES(?,?,?)`,
			roleID, p.FeatureID, p.Level); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteRole(id int64) error {
	var n int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM ops_user WHERE role_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrRoleInUse
	}
	if _, err := s.db.Exec(`DELETE FROM ops_role_perm WHERE role_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM ops_role WHERE id = ?`, id)
	return err
}
```

- [ ] **Step 5: 追加 store.go — 用户 CRUD**

```go
func (s *Store) ListUsers() ([]UserWithRole, error) {
	rows, err := s.db.Query(
		`SELECT u.id, u.username, u.role_id, u.status, u.created_at, u.updated_at, r.name
		 FROM ops_user u LEFT JOIN ops_role r ON r.id = u.role_id ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserWithRole
	for rows.Next() {
		var u UserWithRole
		var rn sql.NullString
		if err := rows.Scan(&u.ID, &u.Username, &u.RoleID, &u.Status,
			&u.CreatedAt, &u.UpdatedAt, &rn); err != nil {
			return nil, err
		}
		u.RoleName = rn.String
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateUser(username, password string, roleID int64) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	_, err = s.db.Exec(
		`INSERT INTO ops_user(username, password_hash, role_id, status, created_at, updated_at)
		 VALUES(?,?,?,1,?,?)`, username, string(hash), roleID, now, now)
	if err != nil {
		return ErrDuplicate
	}
	return nil
}

func (s *Store) SetUserRole(id, roleID int64) error {
	_, err := s.db.Exec(`UPDATE ops_user SET role_id = ?, updated_at = ? WHERE id = ?`,
		roleID, time.Now().Unix(), id)
	return err
}

func (s *Store) SetUserStatus(id int64, status int) error {
	_, err := s.db.Exec(`UPDATE ops_user SET status = ?, updated_at = ? WHERE id = ?`,
		status, time.Now().Unix(), id)
	return err
}

func (s *Store) ResetPassword(id int64, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE ops_user SET password_hash = ?, updated_at = ? WHERE id = ?`,
		string(hash), time.Now().Unix(), id)
	return err
}

func (s *Store) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM ops_user WHERE id = ?`, id)
	return err
}
```

- [ ] **Step 6: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/authz/ -v`
Expected: PASS（全部 authz 测试）。

- [ ] **Step 7: Commit**

```bash
git add ops-site/internal/shell/authz/store.go ops-site/internal/shell/authz/store_test.go ops-site/go.mod ops-site/go.sum
git commit -m "feat(ops-site): authz Store CRUD + bcrypt + 预置只读角色"
```

## Task 4: 审计写入与 90 天清理 job

**Files:**
- Create: `internal/shell/authz/audit.go`
- Test: `internal/shell/authz/audit_test.go`

**Interfaces:**
- Consumes: `*sql.DB`（复用 `Store.db`），`jobs.Job`。
- Produces:
  - `type AuditEntry struct { TS int64; Username, FeatureID, Method, Path, Station string; StatusCode int }`
  - `func (s *Store) WriteAudit(e AuditEntry) error`
  - `func (s *Store) ListAudit(filter AuditFilter) ([]AuditEntry, error)`，`type AuditFilter struct { Username, FeatureID string; SinceTS int64; Limit, Offset int }`
  - `func (s *Store) PurgeAuditBefore(ts int64) (int64, error)` — 删除 ts < 给定值的记录，返回删除行数。
  - `func (s *Store) AuditCleanupJob(retention time.Duration) jobs.Job` — 返回 interval-only job（Interval=24h），每轮删除超过 retention 的记录；出错只返回 err（由调度器记 log）。

- [ ] **Step 1: 写失败测试 audit_test.go**

```go
package authz

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteAndListAudit(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().Unix()
	require.NoError(t, s.WriteAudit(AuditEntry{
		TS: now, Username: "alice", FeatureID: "channel",
		Method: "POST", Path: "/f/channel/api/disable", Station: "cn", StatusCode: 200,
	}))
	got, err := s.ListAudit(AuditFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "alice", got[0].Username)
	assert.Equal(t, 200, got[0].StatusCode)
}

func TestPurgeAuditBefore(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().Add(-100 * 24 * time.Hour).Unix()
	fresh := time.Now().Unix()
	require.NoError(t, s.WriteAudit(AuditEntry{TS: old, Username: "a", Method: "POST", Path: "/x"}))
	require.NoError(t, s.WriteAudit(AuditEntry{TS: fresh, Username: "b", Method: "POST", Path: "/y"}))
	n, err := s.PurgeAuditBefore(time.Now().Add(-90 * 24 * time.Hour).Unix())
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	got, _ := s.ListAudit(AuditFilter{Limit: 10})
	assert.Len(t, got, 1)
}

func TestAuditCleanupJobRuns(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().Add(-100 * 24 * time.Hour).Unix()
	require.NoError(t, s.WriteAudit(AuditEntry{TS: old, Username: "a", Method: "POST", Path: "/x"}))
	job := s.AuditCleanupJob(90 * 24 * time.Hour)
	require.NoError(t, job.Run(context.Background()))
	got, _ := s.ListAudit(AuditFilter{Limit: 10})
	assert.Empty(t, got)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/authz/ -run 'Audit|Purge' -v`
Expected: FAIL（undefined: WriteAudit 等）。

- [ ] **Step 3: 写 audit.go**

```go
package authz

import (
	"context"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type AuditEntry struct {
	TS         int64
	Username   string
	FeatureID  string
	Method     string
	Path       string
	Station    string
	StatusCode int
}

type AuditFilter struct {
	Username  string
	FeatureID string
	SinceTS   int64
	Limit     int
	Offset    int
}

func (s *Store) WriteAudit(e AuditEntry) error {
	_, err := s.db.Exec(
		`INSERT INTO ops_audit(ts, username, feature_id, method, path, station, status_code)
		 VALUES(?,?,?,?,?,?,?)`,
		e.TS, e.Username, e.FeatureID, e.Method, e.Path, e.Station, e.StatusCode)
	return err
}

func (s *Store) ListAudit(f AuditFilter) ([]AuditEntry, error) {
	q := `SELECT ts, username, feature_id, method, path, station, status_code FROM ops_audit`
	var conds []string
	var args []any
	if f.Username != "" {
		conds = append(conds, "username = ?")
		args = append(args, f.Username)
	}
	if f.FeatureID != "" {
		conds = append(conds, "feature_id = ?")
		args = append(args, f.FeatureID)
	}
	if f.SinceTS > 0 {
		conds = append(conds, "ts >= ?")
		args = append(args, f.SinceTS)
	}
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY ts DESC, id DESC"
	if f.Limit > 0 {
		q += " LIMIT ? OFFSET ?"
		args = append(args, f.Limit, f.Offset)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var fid, station string
		if err := rows.Scan(&e.TS, &e.Username, &fid, &e.Method, &e.Path, &station, &e.StatusCode); err != nil {
			return nil, err
		}
		e.FeatureID, e.Station = fid, station
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) PurgeAuditBefore(ts int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM ops_audit WHERE ts < ?`, ts)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AuditCleanupJob 返回每 24h 清理超过 retention 的审计记录的 job。
func (s *Store) AuditCleanupJob(retention time.Duration) jobs.Job {
	return jobs.Job{
		Name:     "authz-audit-cleanup",
		Interval: 24 * time.Hour,
		Run: func(_ context.Context) error {
			_, err := s.PurgeAuditBefore(time.Now().Add(-retention).Unix())
			return err
		},
	}
}
```

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/authz/ -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/shell/authz/audit.go ops-site/internal/shell/authz/audit_test.go
git commit -m "feat(ops-site): authz 审计写入/查询 + 90 天清理 job"
```

## Task 5: 登录双路径 + 权限中间件 + 菜单过滤

**Files:**
- Modify: `internal/shell/server/server.go`
- Modify: `internal/shell/auth/middleware.go`（LoginHandler 支持库用户回退）
- Test: `internal/shell/server/authz_gate_test.go`（新建）

**Interfaces:**
- Consumes: `authz.Store`（`VerifyLogin`、`PermLevel`、`WriteAudit`、`FeatureIDFromPath`、`Allow`、`IsWriteMethod`），`auth.Manager`。
- Produces（server.Options 扩展）：
  - `Options` 新增字段：`Authz *authz.Store`。
  - `Options` 新增字段：`AllFeatureIDs []string`（用于 admin 角色矩阵，Task 6 用；此处一并加）。
  - bootstrap 超管判定：`func (s *Server) isSuperAdmin(username string) bool { return username == s.opts.AdminUser }`。

**行为契约（锁行为）：**
1. 登录 POST：先比对 env 超管（现有 `Credentials`）；不中则查 `Authz.VerifyLogin`；两者皆不中返回 401。cookie 签发方式不变（签用户名）。
2. 权限中间件（在 `Auth.Require` 之后、feature handler 之前）：
   - 超管：全权放行，但写请求仍写审计。
   - 非超管：`PermLevel(user, featureID)` 的 `userOK=false` → 302 跳 /login（用户失效）。
   - 请求路径非 `/f/<id>/`（如共享 `/api/*`）：放行（不做 feature 权限，属通用端点）。
   - 请求 `/f/<id>/`：`Allow(level, method)==false` → 403。
   - 放行的写请求（含超管）：包装 ResponseWriter 捕获状态码，handler 执行后写一条 `ops_audit`（station 从 query `?station=` 取）。
3. `/api/nav`、`/api/features`：非超管按 `PermLevel>""` 过滤，只返回有权 feature；超管额外注入「系统管理」分组（Task 6）。
4. `Authz==nil` 时（未装配）：保持旧行为——仅超管可登录、所有 feature 放行、不写审计（向后兼容测试与最小部署）。

- [ ] **Step 1: 写失败测试 authz_gate_test.go**

覆盖：只读用户 GET 放行 / POST 得 403；写用户 POST 放行；无权 feature 得 403；超管全放行；被禁用用户 302。测试用真实 `authz.Store`（`:memory:`）+ 构造 Server，打桩一个假 feature 路由 `/f/fake/api/x`（GET+POST）。

```go
package server

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "modernc.org/sqlite"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
)

func newGateFixture(t *testing.T) (*authz.Store, *auth.Manager) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	for _, ddl := range authz.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	st, err := authz.NewStore(db, []string{"fake"})
	require.NoError(t, err)
	return st, auth.New([]byte("test-secret-test-secret-test-1234"))
}

// fakeFeature 打桩一个 GET+POST 路由用于权限验证。
type fakeFeature struct{}

func (fakeFeature) ID() string    { return "fake" }
func (fakeFeature) Title() string { return "假功能" }
func (fakeFeature) Jobs() []jobsJob { return nil }
func (fakeFeature) Migrations() []string { return nil }
func (fakeFeature) Mount(r shell.Router, _ shell.Deps) {
	r.Handle("GET", "/api/x", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	r.Handle("POST", "/api/x", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
}

func doReq(t *testing.T, h http.Handler, mgr *auth.Manager, method, path, user string) int {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(cookieFor(mgr, user))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}
```

（说明：`jobsJob` 与 `cookieFor` 为测试内联辅助——`cookieFor` 用 `mgr.Sign(user, time.Now().Add(time.Hour))` 造 cookie；`jobsJob` 是 `jobs.Job` 的别名 import。实现时按实际 import 调整，不要引入未使用符号。）

测试用例主体（同文件追加）：

```go
func TestGate_ReadonlyUser(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, _ := st.ListRoles()
	require.NoError(t, st.CreateUser("reader", "secret123", roles[0].ID))
	srv := New(Options{
		Auth: mgr, AdminUser: "root", AdminPass: "x",
		Authz: st, AllFeatures: []shell.Feature{fakeFeature{}},
		AllFeatureIDs: []string{"fake"},
	})
	h := srv.Handler()
	require.Equal(t, 200, doReq(t, h, mgr, "GET", "/f/fake/api/x", "reader"))
	require.Equal(t, 403, doReq(t, h, mgr, "POST", "/f/fake/api/x", "reader"))
}

func TestGate_SuperAdmin(t *testing.T) {
	st, mgr := newGateFixture(t)
	srv := New(Options{
		Auth: mgr, AdminUser: "root", AdminPass: "x",
		Authz: st, AllFeatures: []shell.Feature{fakeFeature{}},
		AllFeatureIDs: []string{"fake"},
	})
	h := srv.Handler()
	require.Equal(t, 200, doReq(t, h, mgr, "POST", "/f/fake/api/x", "root"))
}

func TestGate_DisabledUserRedirects(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, _ := st.ListRoles()
	require.NoError(t, st.CreateUser("ghost", "secret123", roles[0].ID))
	users, _ := st.ListUsers()
	require.NoError(t, st.SetUserStatus(users[0].ID, 0))
	srv := New(Options{
		Auth: mgr, AdminUser: "root", AdminPass: "x",
		Authz: st, AllFeatures: []shell.Feature{fakeFeature{}},
		AllFeatureIDs: []string{"fake"},
	})
	require.Equal(t, 302, doReq(t, srv.Handler(), mgr, "GET", "/f/fake/api/x", "ghost"))
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestGate -v`
Expected: FAIL（Options 无 Authz/AllFeatureIDs 字段，编译错误）。

- [ ] **Step 3: 扩展 Options + isSuperAdmin + 状态码包装**

在 server.go 的 `Options` 加字段：

```go
	Authz         *authz.Store    // 用户/角色/权限/审计；nil 时降级为仅超管
	AllFeatureIDs []string        // 供 admin 角色矩阵与菜单过滤
```

新增（server.go）：

```go
func (s *Server) isSuperAdmin(user string) bool {
	return user != "" && user == s.opts.AdminUser
}

// statusRecorder 捕获写入的状态码用于审计。
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }
```

- [ ] **Step 4: 权限中间件插入 gate()**

改 `gate()`：在 `Auth.Require` 内层再包一层 `authzGate`。`Auth.Require` 现只校验 cookie，需要拿到用户名——改为在 authzGate 里自行读 cookie 解析用户名（`Auth.Verify`），避免改 auth.Require 签名。

```go
func (s *Server) gate() http.Handler {
	protected := s.opts.Auth.Require(http.HandlerFunc(s.authzGate))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/static/") {
			s.mux.ServeHTTP(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

// authzGate 在 cookie 合法前提下做 feature 权限拦截 + 写审计，然后交给 mux。
func (s *Server) authzGate(w http.ResponseWriter, r *http.Request) {
	user := s.currentUser(r) // 从 cookie 解析用户名（Auth.Verify）
	// /admin 由专门 handler 自校验超管；此处直接放行给 mux。
	if strings.HasPrefix(r.URL.Path, "/admin") {
		s.mux.ServeHTTP(w, r)
		return
	}
	fid, isFeature := authz.FeatureIDFromPath(r.URL.Path)
	super := s.isSuperAdmin(user)
	if isFeature && !super && s.opts.Authz != nil {
		level, userOK := s.opts.Authz.PermLevel(user, fid)
		if !userOK {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if !authz.Allow(level, r.Method) {
			http.Error(w, "无权限", http.StatusForbidden)
			return
		}
	}
	// 写操作审计（超管也记；Authz 未装配则跳过）。
	if s.opts.Authz != nil && authz.IsWriteMethod(r.Method) && isFeature {
		rec := &statusRecorder{ResponseWriter: w, code: 200}
		s.mux.ServeHTTP(rec, r)
		_ = s.opts.Authz.WriteAudit(authz.AuditEntry{
			TS: time.Now().Unix(), Username: user, FeatureID: fid,
			Method: r.Method, Path: r.URL.Path,
			Station: r.URL.Query().Get("station"), StatusCode: rec.code,
		})
		return
	}
	s.mux.ServeHTTP(w, r)
}

// currentUser 从 cookie 解析已登录用户名（cookie 已由 Auth.Require 校验合法）。
func (s *Server) currentUser(r *http.Request) string {
	if ck, err := r.Cookie(auth.CookieName); err == nil {
		if u, ok := s.opts.Auth.Verify(ck.Value); ok {
			return u
		}
	}
	return ""
}
```

- [ ] **Step 5: 登录双路径（middleware.go）**

`LoginHandler` 增加库用户回退。因 `LoginHandler` 在 auth 包内、不认识 authz，改为接受一个校验回调：

```go
// LoginHandler 校验凭据后签发 cookie。verifyDB 为 nil 时仅校验 env 超管。
func (m *Manager) LoginHandler(wantUser, wantPass string, verifyDB func(u, p string) (string, bool)) http.HandlerFunc {
	// ...原逻辑：GET 返回表单；POST 解析 form。
	// 校验段改为：
	//   user, pass := r.PostForm.Get("user"), r.PostForm.Get("password")
	//   signUser := ""
	//   if Credentials(user, pass, wantUser, wantPass) { signUser = wantUser }
	//   else if verifyDB != nil { if u, ok := verifyDB(user, pass); ok { signUser = u } }
	//   if signUser == "" { 401 }
	//   然后 m.Sign(signUser, exp) 下发 cookie。
}
```

server.go 装配处传入回调：

```go
	verify := func(u, p string) (string, bool) {
		if opts.Authz == nil {
			return "", false
		}
		if usr, ok := opts.Authz.VerifyLogin(u, p); ok {
			return usr.Username, true
		}
		return "", false
	}
	s.mux.HandleFunc("/login", opts.Auth.LoginHandler(opts.AdminUser, opts.AdminPass, verify))
```

- [ ] **Step 6: 菜单过滤（handleNav / featuresHandler）**

`handleNav` 与 `featuresHandler` 按当前用户过滤 `s.nav`：超管全见 + 追加系统管理分组（Task 6 补分组内容，此处先留超管全见）；非超管仅保留 `PermLevel(user, id) != ""` 的项。抽一个 `s.visibleNav(r) []navItem` 复用。

- [ ] **Step 7: 运行全部 server 测试**

Run: `cd ops-site && go test ./internal/shell/server/ -v`
Expected: PASS（含旧测试；旧测试若未传 Authz，走降级分支保持原行为）。

- [ ] **Step 8: Commit**

```bash
git add ops-site/internal/shell/server/server.go ops-site/internal/shell/auth/middleware.go ops-site/internal/shell/server/authz_gate_test.go
git commit -m "feat(ops-site): 登录双路径 + 权限中间件 + 菜单过滤"
```

## Task 6: /admin 用户/角色/审计页

**Files:**
- Create: `internal/shell/server/admin.go`
- Test: `internal/shell/server/admin_test.go`

**Interfaces:**
- Consumes: `authz.Store` 全部 CRUD，`s.isSuperAdmin`，`s.opts.AllFeatures`（取 ID/Title 生成权限矩阵）。
- Produces: 在 `New()` 内挂载以下路由（均在 handler 首行校验 `isSuperAdmin(currentUser(r))`，非超管返回 403）：
  - `GET /admin/` → HTML 页（含用户/角色/审计三 tab，vanilla + shell-nav）。
  - 用户 API：`GET /admin/api/users`、`POST /admin/api/users`（body `{username,password,role_id}`）、`POST /admin/api/users/role`（`{id,role_id}`）、`POST /admin/api/users/status`（`{id,status}`）、`POST /admin/api/users/password`（`{id,password}`）、`POST /admin/api/users/delete`（`{id}`）。
  - 角色 API：`GET /admin/api/roles`（返回角色列表 + 每角色 perms + 关联用户数）、`GET /admin/api/features`（返回 `[{id,title}]` 供矩阵）、`POST /admin/api/roles`（`{name,perms:[{feature_id,level}]}`）、`POST /admin/api/roles/update`、`POST /admin/api/roles/delete`（`{id}`；ErrRoleInUse → 409 + 关联数）。
  - 审计 API：`GET /admin/api/audit?username=&feature=&since=&limit=&offset=`。

**行为契约（锁行为）：**
1. 所有 `/admin/*` 非超管一律 403（后端强制，非仅 UI 隐藏）。
2. 建用户：拒绝与 `AdminUser`（env 超管名）同名 → 400 + 明确 message；密码 <6 位 → 400；用户名重复（ErrDuplicate）→ 409。
3. 删角色有关联用户 → 409，body 含关联用户数，前端提示「请先移走 N 个用户」。
4. 任何响应不含 password_hash。
5. UI 遵循铁律 11/12：确认走 `OpsUI.confirm(danger:true)`，表单模态禁点遮罩关闭，删除操作危险色。

- [ ] **Step 1: 写失败测试 admin_test.go**

覆盖：非超管访问 `/admin/api/users` 得 403；超管建用户成功后 ListUsers 出现该用户；建与 env 超管同名用户得 400；删除有关联用户的角色得 409。

```go
package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdmin_NonSuperForbidden(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, _ := st.ListRoles()
	require.NoError(t, st.CreateUser("plain", "secret123", roles[0].ID))
	srv := New(Options{Auth: mgr, AdminUser: "root", AdminPass: "x", Authz: st,
		AllFeatures: []shell.Feature{fakeFeature{}}, AllFeatureIDs: []string{"fake"}})
	require.Equal(t, 403, doReq(t, srv.Handler(), mgr, "GET", "/admin/api/users", "plain"))
}

func TestAdmin_CreateUserRejectsEnvAdminName(t *testing.T) {
	st, mgr := newGateFixture(t)
	srv := New(Options{Auth: mgr, AdminUser: "root", AdminPass: "x", Authz: st,
		AllFeatures: []shell.Feature{fakeFeature{}}, AllFeatureIDs: []string{"fake"}})
	req := httptest.NewRequest("POST", "/admin/api/users",
		strings.NewReader(`{"username":"root","password":"secret123","role_id":1}`))
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestAdmin -v`
Expected: FAIL（/admin 路由未挂载 → 404 而非预期码）。

- [ ] **Step 3: 实现 admin.go**

实现上述端点。要求（锁行为）：
- 每个 handler 首行 `if !s.isSuperAdmin(s.currentUser(r)) { http.Error(w, "forbidden", 403); return }`。
- 建用户校验顺序：同名 env 超管 → 400；密码 <6 → 400；`CreateUser` 返回 ErrDuplicate → 409。
- 删角色 ErrRoleInUse → 写 409 + `{"in_use": N}`。
- `GET /admin/` 返回内嵌 HTML：三 tab（用户/角色/审计），引入 `/static/shell.css` + `/static/shell-nav.js`，`window.OPS_ACTIVE="admin"`。角色编辑弹窗的 feature 权限矩阵从 `GET /admin/api/features` 拉取，每行三选一单选（无/只读/读写）。所有确认走 OpsUI，表单模态禁遮罩关闭。
- HTML/JS 内容属实现细节，参照现有 feature 的内嵌 UI 风格（如 `internal/feature/logdegrade/ui.go`）编写，不在此逐字节固定。

- [ ] **Step 4: 挂载路由（在 New() 内，feature 挂载后）**

```go
	if opts.Authz != nil {
		s.mountAdmin() // 注册所有 /admin/* 路由
	}
```

- [ ] **Step 5: 运行确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run 'TestAdmin|TestGate' -v`
Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/shell/server/admin.go ops-site/internal/shell/server/admin_test.go
git commit -m "feat(ops-site): /admin 用户/角色/审计管理页（仅超管）"
```

## Task 7: 超管菜单入口注入 + serve.go 装配

**Files:**
- Modify: `internal/shell/server/server.go`（handleNav 为超管注入系统管理分组）
- Modify: `cmd/ops-site/serve.go`（装配 authz.Store、注入 server、注册清理 job）
- Test: `internal/shell/server/server_nav_test.go`（补超管分组用例）

**Interfaces:**
- Consumes: Task 5 的 `visibleNav`、Task 6 的 `/admin/`。

- [ ] **Step 1: handleNav 注入系统管理分组（超管）**

在 `handleNav` 聚合分组后，若 `isSuperAdmin(currentUser(r))`，追加一个分组：

```go
	if s.isSuperAdmin(s.currentUser(r)) {
		out = append(out, navGroup{
			Group: "系统管理", Order: 9999,
			Items: []navItem{{ID: "admin", Title: "用户与角色", Path: "/admin/"}},
		})
	}
```

非超管：`s.nav` 先经 `visibleNav(r)` 过滤（仅有权 feature）再聚合。

- [ ] **Step 2: 补 nav 测试**

```go
func TestNav_SuperAdminSeesAdminGroup(t *testing.T) {
	st, mgr := newGateFixture(t)
	srv := New(Options{Auth: mgr, AdminUser: "root", AdminPass: "x", Authz: st,
		AllFeatures: []shell.Feature{fakeFeature{}}, AllFeatureIDs: []string{"fake"}})
	req := httptest.NewRequest("GET", "/api/nav", nil)
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Contains(t, rec.Body.String(), "系统管理")
}

func TestNav_ReadonlyUserNoAdminGroup(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, _ := st.ListRoles()
	require.NoError(t, st.CreateUser("reader", "secret123", roles[0].ID))
	srv := New(Options{Auth: mgr, AdminUser: "root", AdminPass: "x", Authz: st,
		AllFeatures: []shell.Feature{fakeFeature{}}, AllFeatureIDs: []string{"fake"}})
	req := httptest.NewRequest("GET", "/api/nav", nil)
	req.AddCookie(cookieFor(mgr, "reader"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.NotContains(t, rec.Body.String(), "系统管理")
}
```

- [ ] **Step 3: 运行 nav 测试确认失败→实现→通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestNav -v`
Expected: 先 FAIL，实现后 PASS。

- [ ] **Step 4: serve.go 装配 authz.Store**

在 `featureMigrations()` map 加 `authz.NS: authz.Migrations()`；在 `buildDeps` 或 `runServe` 打开 authz 库并构造 Store。改 `runServe`：

```go
	// authz 库 + Store（放在 buildDeps 之后、New 之前）。
	authzDB, err := store.DB(authz.NS, authz.Migrations())
	if err != nil {
		return fmt.Errorf("open authz db: %w", err)
	}
	featIDs := make([]string, 0)
	for _, f := range allFeatures() {
		featIDs = append(featIDs, f.ID())
	}
	authzStore, err := authz.NewStore(authzDB, featIDs)
	if err != nil {
		return fmt.Errorf("init authz store: %w", err)
	}
```

`server.New` 的 Options 补：

```go
		Authz:         authzStore,
		AllFeatureIDs: featIDs,
```

清理 job 注册（`sched.Register` 处）：

```go
	sched.Register(srv.Jobs()...)
	sched.Register(authzStore.AuditCleanupJob(90 * 24 * time.Hour))
```

注意：`store` 变量当前在 `buildDeps` 内创建并返回；`allFeatures()` 在 runServe 可直接调用。`authz` 需在 serve.go import。

- [ ] **Step 5: 全量编译 + 测试**

Run: `cd ops-site && go build ./... && go test ./...`
Expected: 编译通过，全部测试 PASS。

- [ ] **Step 6: Commit**

```bash
git add ops-site/internal/shell/server/server.go ops-site/internal/shell/server/server_nav_test.go ops-site/cmd/ops-site/serve.go
git commit -m "feat(ops-site): 超管系统管理入口 + serve 装配 authz + 清理 job"
```

## Task 8: 端到端手动验证 + 文档

**Files:**
- Modify: `ops-site/.env.example`（补注释说明用户体系）
- Modify: `ops-site/CLAUDE.md`（如需，补一条鉴权说明——可选）

- [ ] **Step 1: 起本地服务手动验证**

Run:
```bash
cd ops-site && OPS_SITE_MODE=dev OPS_SITE_PORT=3001 \
  OPS_ADMIN_USER=root OPS_ADMIN_PASSWORD=rootpass \
  OPS_SECRET_KEY=0123456789abcdef0123456789abcdef \
  OPS_FEATURES=channel go run ./cmd/ops-site serve
```
浏览器验证（用 agent-browser，遵循 aib-guard-browser）：
1. root 登录 → 侧栏出现「系统管理」→ 建角色「客服」（channel=只读）→ 建用户 alice/客服。
2. 退出，alice 登录 → 只看到 channel 菜单、无系统管理；channel 页能看列表，点禁用渠道得「无权限」提示（403）。
3. root 把「客服」改成 channel=读写 → alice 刷新后可禁用渠道成功。
4. root 进审计页 → 看到 alice 的禁用操作记录（操作人=alice）。
5. root 禁用 alice → alice 刷新即被踢回登录页。

- [ ] **Step 2: 验证 bootstrap 兜底**

删除 `data/authz.db` 重启 → root 仍能登录，且自动重建「只读」角色。

- [ ] **Step 3: 更新 .env.example**

补注释：说明 `OPS_ADMIN_USER/PASSWORD` 现为 bootstrap 超管（全权 + 管用户/角色/审计），其余用户在 `/admin/` 内建。

- [ ] **Step 4: 最终校验 + Commit**

Run: `cd ops-site && go vet ./... && go build ./... && go test ./...`
Expected: 全绿。

```bash
git add ops-site/.env.example ops-site/CLAUDE.md
git commit -m "docs(ops-site): 用户体系 env 说明 + 手动验证收尾"
```

## Self-Review 结论

- **Spec 覆盖**：用户体系（Task 3）、角色可配（Task 3/6）、feature×读写权限（Task 2/5）、菜单过滤（Task 5/7）、审计到人（Task 4/5）、审计查看页（Task 6）、90 天清理（Task 4/7）、bootstrap 兜底（Task 3/5/8）、预置只读角色（Task 3）、fail-closed（Task 5 降级分支）、feature/前端零改动（全程未列 feature 文件修改）——逐条有对应 Task。
- **占位扫描**：无 TBD/TODO；测试与接口契约给出完整代码；UI 内嵌 HTML 明确标注为实现细节（参照现有 feature 风格），非占位。
- **类型一致性**：`Store`、`Perm{FeatureID,Level}`、`AuditEntry`、`Allow/IsWriteMethod/FeatureIDFromPath`、`Options{Authz,AllFeatureIDs}` 在各 Task 间命名统一。
- **锁行为不锁实现**：SQL 语句为存储契约（写死合理）；中间件流程给结构 + 行为契约；admin 页 UI 只锁行为契约（403/400/409、OpsUI、禁遮罩关闭），不锁 HTML 字节。











