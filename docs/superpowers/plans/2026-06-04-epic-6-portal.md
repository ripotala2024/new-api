# Epic 6 配套系统门户（Portal）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 ops-site 内交付 Portal 浏览页（`/portal`）+ 管理页（`/_admin/portal-links`）+ 后端 CRUD（`/api/v1/portal-links`），完成 Epic 6 两个 story（6.1 浏览 / 6.2 CRUD），写动作 100% 落 audit_log，跨库（SQLite/MySQL/PG）兼容。

**Architecture:** 后端按 ops-site 既有 handler→service→repo 三层 + audit middleware 同构组织（与 `alert_rule` 模块一一对应）。前端 TanStack Router file-based 路由，`routes/portal/index.tsx` 改为完整浏览页，`routes/_admin/portal-links.tsx` 新增管理页。url 校验由独立 `service/urlvalidator` 包提供（可被未来其他模块复用）。不加缓存，直查 DB；写后用 react-query `invalidateQueries` 触发重取。

**Tech Stack:** Go 1.22 + Gin + GORM v2 + go-i18n / React 19 + TanStack Router + Base UI + Tailwind + react-query + lucide-react / 测试 go test + httptest + sqlite-in-memory + Playwright

---

## 偏离 spec 记录（plan 阶段摸底新增）

| spec 描述 | 实际代码现状 | plan 处置 |
|---|---|---|
| API 前缀 `/api/portal-links` | `server.go` 已用 `/api/v1/portal-links`（W0 PoC 临时占位） | 沿用 `/api/v1/`，与 `alert-rules` / `audit-logs` 同构 |
| Model 字段（spec 列 8 字段） | baseline 已含 `region` + `open_mode` 列且 GORM model 已绑定 | honor 已落库字段；CRUD 支持 `region` / `open_mode` 输入；浏览页响应保留 `open_mode` 决定打开方式 |
| 响应格式 `{ error: { code, message } }` | 现有模块用 `gin.H{"success": bool, "data": ..., "message": ...}` | 沿用现有 `success/data/message` 风格 |
| handler 包路径 `handler/portal/portal.go` | 现有用 `handler/alert_rule/handler.go` 包名 `alertrulehandler` | 沿用：`handler/portal/handler.go` 包名 `portalhandler` |
| 临时占位 `apiV1.GET("/portal-links", 空数组)` | server.go L74-78 已注册占位 | Task 4 替换为真实 handler |
| auth middleware | `middleware.MainStationAuth(cfg)`（Story 0.8） | 沿用；`include_disabled=1` 在 handler 内部做 admin role 二次校验（待 0.8 admin role 接口稳定后替换） |

> 上述 6 处都是 brownfield 常规适配。spec 不需要回写，只在 plan 中记录知情。

---

## File Structure

```
ops-site/
├── internal/
│   ├── handler/portal/                       # NEW
│   │   ├── handler.go                        # 入口 + List/Create/Update/Delete + DTO
│   │   └── handler_test.go
│   ├── service/portal/                       # NEW
│   │   ├── service.go                        # 业务逻辑
│   │   └── service_test.go
│   ├── service/urlvalidator/                 # NEW
│   │   ├── validate.go                       # Validate(url string) error
│   │   └── validate_test.go
│   └── repo/opsdb/
│       ├── portal_link.go                    # EXISTS（Story 0.2）— 不改
│       ├── portal_link_repo.go               # NEW — DAO
│       └── portal_link_repo_test.go          # NEW
├── cmd/ops-site/
│   └── bootstrap_portal_links.go             # NEW — GORM 程序化 seed
├── internal/server/
│   └── server.go                             # MODIFY — 替换占位、注册新路由、调 bootstrap
└── web/src/
    ├── routes/
    │   ├── portal/
    │   │   └── index.tsx                     # MODIFY — 占位改为完整浏览页
    │   └── _admin/
    │       └── portal-links.tsx              # NEW — 管理页 route shell
    ├── pages/Portal/                         # NEW
    │   ├── BrowsePage.tsx
    │   ├── PortalCard.tsx
    │   ├── AdminPage.tsx
    │   └── EditModal.tsx
    └── api/
        └── portalLinks.ts                    # NEW — react-query hooks
```

---
## Task 1: urlvalidator 工具包（独立 / 零依赖）

**Files:**
- Create: `ops-site/internal/service/urlvalidator/validate.go`
- Test: `ops-site/internal/service/urlvalidator/validate_test.go`

- [ ] **Step 1.1: 写失败的测试**

```go
// ops-site/internal/service/urlvalidator/validate_test.go
package urlvalidator

import "testing"

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"happy https", "https://example.com/path", false},
		{"happy http", "http://example.com", false},
		{"empty", "", true},
		{"no scheme", "example.com/path", true},
		{"ftp scheme", "ftp://example.com", true},
		{"javascript scheme", "javascript:alert(1)", true},
		{"empty host", "https:///path", true},
		{"idn host", "https://例子.测试", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate(%q) err=%v, wantErr=%v", tc.input, err, tc.wantErr)
			}
		})
	}
}
```

- [ ] **Step 1.2: 跑测试，确认失败**

```bash
cd ops-site && go test ./internal/service/urlvalidator/... -v
```
Expected: 编译失败（`validate.go` 不存在）。

- [ ] **Step 1.3: 写最小实现**

```go
// ops-site/internal/service/urlvalidator/validate.go
package urlvalidator

import (
	"errors"
	"net/url"
	"strings"
)

var (
	ErrEmpty      = errors.New("url is empty")
	ErrBadScheme  = errors.New("url scheme must be http or https")
	ErrEmptyHost  = errors.New("url host is empty")
	ErrParseError = errors.New("url parse error")
)

func Validate(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return ErrEmpty
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrParseError
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrBadScheme
	}
	if u.Host == "" {
		return ErrEmptyHost
	}
	return nil
}
```

- [ ] **Step 1.4: 跑测试，确认通过**

```bash
cd ops-site && go test ./internal/service/urlvalidator/... -v
```
Expected: 全部 8 个 case PASS。

- [ ] **Step 1.5: 提交**

```bash
git add ops-site/internal/service/urlvalidator/
git commit -m "feat(ops-site): add urlvalidator service for portal_link

Story 6.2 dependency. Validates http/https scheme + non-empty host.
Used by portal CRUD; reusable for other modules.

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 2: portal_link repo（DAO）

**Files:**
- Create: `ops-site/internal/repo/opsdb/portal_link_repo.go`
- Create: `ops-site/internal/repo/opsdb/portal_link_repo_test.go`

- [ ] **Step 2.1: 写失败的测试（用 sqlite-in-memory）**

```go
// ops-site/internal/repo/opsdb/portal_link_repo_test.go
package opsdb

import (
	"context"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&PortalLink{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPortalLinkRepo(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	a := &PortalLink{Name: "A", URL: "https://a.test", Category: "tools", DisplayOrder: 1, Enabled: true}
	b := &PortalLink{Name: "B", URL: "https://b.test", Category: "tools", DisplayOrder: 0, Enabled: true}
	c := &PortalLink{Name: "C", URL: "https://c.test", Category: "pool", DisplayOrder: 0, Enabled: false}
	for _, pl := range []*PortalLink{a, b, c} {
		if err := CreatePortalLink(ctx, db, pl); err != nil {
			t.Fatal(err)
		}
	}

	// FindEnabled — c 不应出现；同 category 内按 display_order
	enabled, err := FindEnabledPortalLinks(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 2 {
		t.Fatalf("want 2 enabled, got %d", len(enabled))
	}
	if enabled[0].Name != "B" || enabled[1].Name != "A" {
		t.Fatalf("order wrong: got %s,%s", enabled[0].Name, enabled[1].Name)
	}

	// FindAll — 含 disabled
	all, err := FindAllPortalLinks(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("want 3 all, got %d", len(all))
	}

	// FindByID
	got, err := FindPortalLinkByID(ctx, db, a.Id)
	if err != nil || got.Name != "A" {
		t.Fatalf("FindByID: %v %+v", err, got)
	}

	// UpdatePortalLink
	now := time.Now()
	if err := UpdatePortalLink(ctx, db, a.Id, map[string]any{"name": "A2", "updated_at": now}); err != nil {
		t.Fatal(err)
	}
	got, _ = FindPortalLinkByID(ctx, db, a.Id)
	if got.Name != "A2" {
		t.Fatalf("update failed: %s", got.Name)
	}

	// SetEnabled false (软删)
	if err := SetPortalLinkEnabled(ctx, db, a.Id, false); err != nil {
		t.Fatal(err)
	}
	enabled, _ = FindEnabledPortalLinks(ctx, db)
	if len(enabled) != 1 {
		t.Fatalf("after disable, want 1 enabled, got %d", len(enabled))
	}
}
```

- [ ] **Step 2.2: 跑测试确认失败**

```bash
cd ops-site && go test ./internal/repo/opsdb/ -run TestPortalLinkRepo -v
```
Expected: `undefined: CreatePortalLink / FindEnabledPortalLinks / ...`

- [ ] **Step 2.3: 写实现**

```go
// ops-site/internal/repo/opsdb/portal_link_repo.go
package opsdb

import (
	"context"

	"gorm.io/gorm"
)

func CreatePortalLink(ctx context.Context, db *gorm.DB, pl *PortalLink) error {
	return db.WithContext(ctx).Create(pl).Error
}

func FindEnabledPortalLinks(ctx context.Context, db *gorm.DB) ([]PortalLink, error) {
	var out []PortalLink
	err := db.WithContext(ctx).
		Where("enabled = ?", true).
		Order("category ASC, display_order ASC, id ASC").
		Find(&out).Error
	return out, err
}

func FindAllPortalLinks(ctx context.Context, db *gorm.DB) ([]PortalLink, error) {
	var out []PortalLink
	err := db.WithContext(ctx).
		Order("category ASC, display_order ASC, id ASC").
		Find(&out).Error
	return out, err
}

func FindPortalLinkByID(ctx context.Context, db *gorm.DB, id int64) (*PortalLink, error) {
	var pl PortalLink
	if err := db.WithContext(ctx).First(&pl, id).Error; err != nil {
		return nil, err
	}
	return &pl, nil
}

func UpdatePortalLink(ctx context.Context, db *gorm.DB, id int64, fields map[string]any) error {
	return db.WithContext(ctx).Model(&PortalLink{}).Where("id = ?", id).Updates(fields).Error
}

func SetPortalLinkEnabled(ctx context.Context, db *gorm.DB, id int64, enabled bool) error {
	return db.WithContext(ctx).Model(&PortalLink{}).Where("id = ?", id).
		Update("enabled", enabled).Error
}

func CountPortalLinks(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&PortalLink{}).Count(&n).Error
	return n, err
}
```

- [ ] **Step 2.4: 跑测试确认通过**

```bash
cd ops-site && go test ./internal/repo/opsdb/ -run TestPortalLinkRepo -v
```
Expected: PASS。

- [ ] **Step 2.5: 提交**

```bash
git add ops-site/internal/repo/opsdb/portal_link_repo.go ops-site/internal/repo/opsdb/portal_link_repo_test.go
git commit -m "feat(ops-site): add portal_link repo (DAO)

Cross-DB compatible (SQLite/MySQL/PG) via GORM abstractions only.
Story 6.1 / 6.2 dependency.

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 3: portal service（List 路径，Story 6.1 后端核心）

**Files:**
- Create: `ops-site/internal/service/portal/service.go`
- Create: `ops-site/internal/service/portal/service_test.go`

- [ ] **Step 3.1: 写失败的测试**

```go
// ops-site/internal/service/portal/service_test.go
package portal

import (
	"context"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.PortalLink{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestListGrouped_FiltersDisabledAndGroupsByCategory(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	svc := New(db)

	// 准备：tools 2 条，pool 1 条 disabled
	must := func(err error) { t.Helper(); if err != nil { t.Fatal(err) } }
	must(opsdb.CreatePortalLink(ctx, db, &opsdb.PortalLink{Name: "T1", URL: "https://t1.test", Category: "tools", DisplayOrder: 1, Enabled: true, OpenMode: "new_tab"}))
	must(opsdb.CreatePortalLink(ctx, db, &opsdb.PortalLink{Name: "T0", URL: "https://t0.test", Category: "tools", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab"}))
	must(opsdb.CreatePortalLink(ctx, db, &opsdb.PortalLink{Name: "P0", URL: "https://p0.test", Category: "pool", DisplayOrder: 0, Enabled: false, OpenMode: "new_tab"}))

	groups, err := svc.ListGrouped(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 {
		t.Fatalf("disabled pool should be excluded, got %d groups", len(groups))
	}
	if groups[0].Name != "tools" {
		t.Fatalf("group name: %s", groups[0].Name)
	}
	if len(groups[0].Links) != 2 || groups[0].Links[0].Name != "T0" {
		t.Fatalf("order: %+v", groups[0].Links)
	}
}

func TestCreate_ValidatesURL(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	_, err := svc.Create(context.Background(), CreateInput{Name: "X", URL: "ftp://x", Category: "x"})
	if err == nil {
		t.Fatal("expect URL validation error")
	}
}

func TestCreate_DefaultEnabledTrue(t *testing.T) {
	db := newTestDB(t)
	svc := New(db)
	got, err := svc.Create(context.Background(), CreateInput{Name: "X", URL: "https://x.test", Category: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled {
		t.Fatal("default Enabled should be true")
	}
}

func TestUpdate_PatchSemantics_RetainsZeroValues(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	svc := New(db)
	created, _ := svc.Create(ctx, CreateInput{Name: "X", URL: "https://x.test", Category: "x", DisplayOrder: 5})

	// 显式把 display_order 改为 0（验证 pointer 语义保留显式零值）
	zero := 0
	if _, err := svc.Update(ctx, created.Id, UpdateInput{DisplayOrder: &zero}); err != nil {
		t.Fatal(err)
	}
	got, _ := opsdb.FindPortalLinkByID(ctx, db, created.Id)
	if got.DisplayOrder != 0 {
		t.Fatalf("explicit zero should be retained, got %d", got.DisplayOrder)
	}
}

func TestSoftDelete_SetsEnabledFalse(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	svc := New(db)
	created, _ := svc.Create(ctx, CreateInput{Name: "X", URL: "https://x.test", Category: "x"})
	if err := svc.SoftDelete(ctx, created.Id); err != nil {
		t.Fatal(err)
	}
	got, _ := opsdb.FindPortalLinkByID(ctx, db, created.Id)
	if got.Enabled {
		t.Fatal("soft delete should set enabled=false")
	}
}
```

- [ ] **Step 3.2: 跑测试确认失败**

```bash
cd ops-site && go test ./internal/service/portal/... -v
```
Expected: `undefined: New / CreateInput / UpdateInput / ...`

- [ ] **Step 3.3: 写实现**

```go
// ops-site/internal/service/portal/service.go
package portal

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

type CreateInput struct {
	Name         string
	URL          string
	Category     string
	Region       string
	Icon         string
	DisplayOrder int
	OpenMode     string
	Enabled      *bool
}

type UpdateInput struct {
	Name         *string
	URL          *string
	Category     *string
	Region       *string
	Icon         *string
	DisplayOrder *int
	OpenMode     *string
	Enabled      *bool
}

type CategoryGroup struct {
	Name  string             `json:"name"`
	Links []opsdb.PortalLink `json:"links"`
}

func (s *Service) ListGrouped(ctx context.Context) ([]CategoryGroup, error) {
	rows, err := opsdb.FindEnabledPortalLinks(ctx, s.db)
	if err != nil {
		return nil, err
	}
	groups := []CategoryGroup{}
	idx := map[string]int{}
	for _, r := range rows {
		i, ok := idx[r.Category]
		if !ok {
			groups = append(groups, CategoryGroup{Name: r.Category})
			i = len(groups) - 1
			idx[r.Category] = i
		}
		groups[i].Links = append(groups[i].Links, r)
	}
	return groups, nil
}

func (s *Service) ListAll(ctx context.Context) ([]opsdb.PortalLink, error) {
	return opsdb.FindAllPortalLinks(ctx, s.db)
}

func (s *Service) Get(ctx context.Context, id int64) (*opsdb.PortalLink, error) {
	return opsdb.FindPortalLinkByID(ctx, s.db, id)
}

func (s *Service) Create(ctx context.Context, in CreateInput) (*opsdb.PortalLink, error) {
	if err := urlvalidator.Validate(in.URL); err != nil {
		return nil, err
	}
	if in.Name == "" || in.Category == "" {
		return nil, errors.New("name and category are required")
	}
	openMode := in.OpenMode
	if openMode == "" {
		openMode = "new_tab"
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now()
	pl := &opsdb.PortalLink{
		Name: in.Name, URL: in.URL, Category: in.Category, Region: in.Region,
		Icon: in.Icon, DisplayOrder: in.DisplayOrder, OpenMode: openMode, Enabled: enabled,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := opsdb.CreatePortalLink(ctx, s.db, pl); err != nil {
		return nil, err
	}
	return pl, nil
}

func (s *Service) Update(ctx context.Context, id int64, in UpdateInput) (*opsdb.PortalLink, error) {
	fields := map[string]any{"updated_at": time.Now()}
	if in.Name != nil {
		fields["name"] = *in.Name
	}
	if in.URL != nil {
		if err := urlvalidator.Validate(*in.URL); err != nil {
			return nil, err
		}
		fields["url"] = *in.URL
	}
	if in.Category != nil {
		fields["category"] = *in.Category
	}
	if in.Region != nil {
		fields["region"] = *in.Region
	}
	if in.Icon != nil {
		fields["icon"] = *in.Icon
	}
	if in.DisplayOrder != nil {
		fields["display_order"] = *in.DisplayOrder
	}
	if in.OpenMode != nil {
		fields["open_mode"] = *in.OpenMode
	}
	if in.Enabled != nil {
		fields["enabled"] = *in.Enabled
	}
	if err := opsdb.UpdatePortalLink(ctx, s.db, id, fields); err != nil {
		return nil, err
	}
	return opsdb.FindPortalLinkByID(ctx, s.db, id)
}

func (s *Service) SoftDelete(ctx context.Context, id int64) error {
	return opsdb.SetPortalLinkEnabled(ctx, s.db, id, false)
}
```

- [ ] **Step 3.4: 跑测试确认通过**

```bash
cd ops-site && go test ./internal/service/portal/... -v
```
Expected: PASS。

- [ ] **Step 3.5: 提交**

```bash
git add ops-site/internal/service/portal/
git commit -m "feat(ops-site): add portal service (list/create/update/soft-delete)

Story 6.1 + 6.2 backend core. URL validated via urlvalidator;
PATCH semantics with pointer fields (preserves explicit zero values).

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 4: portal handler（HTTP + audit 集成）

**Files:**
- Create: `ops-site/internal/handler/portal/handler.go`
- Create: `ops-site/internal/handler/portal/handler_test.go`

> 参考样板：`ops-site/internal/handler/alert_rule/handler.go`（同构 List/Create/Update/Delete + `gin.H{"success": ..., "data": ..., "message": ...}` 风格）。
> audit 写入借鉴 `internal/audit/auditor.go`（Story 0.6 已落地）：handler 内手动调用 `audit.Write(...)`，不引入新 middleware（与现有 alert_rule 风格一致）。

- [ ] **Step 4.1: 看 alert_rule handler 怎么调 audit（先读后写）**

```bash
cd ops-site && cat internal/handler/alert_rule/handler.go | head -160
cat internal/audit/auditor.go | head -60
```
确认 `audit.Write` / `audit.UserActor` 签名，handler 中如何捕获 before/after 并调 `audit.Write`。

- [ ] **Step 4.2: 写失败的测试（用 gin httptest）**

```go
// ops-site/internal/handler/portal/handler_test.go
package portalhandler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func setup(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.PortalLink{}, &opsdb.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	h := New(db)
	r.GET("/api/v1/portal-links", h.List)
	r.POST("/api/v1/portal-links", h.Create)
	r.PUT("/api/v1/portal-links/:id", h.Update)
	r.DELETE("/api/v1/portal-links/:id", h.Delete)
	return r, db
}

func doJSON(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestList_Grouped_DefaultFiltersDisabled(t *testing.T) {
	r, db := setup(t)
	db.Create(&opsdb.PortalLink{Name: "A", URL: "https://a.test", Category: "tools", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab"})
	db.Create(&opsdb.PortalLink{Name: "B", URL: "https://b.test", Category: "tools", DisplayOrder: 1, Enabled: false, OpenMode: "new_tab"})

	w := doJSON(t, r, http.MethodGet, "/api/v1/portal-links", nil)
	if w.Code != 200 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Categories []struct {
				Name  string `json:"name"`
				Links []struct{ Name string } `json:"links"`
			} `json:"categories"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if !resp.Success || len(resp.Data.Categories) != 1 || len(resp.Data.Categories[0].Links) != 1 {
		t.Fatalf("disabled link should be filtered: %+v", resp)
	}
}

func TestList_IncludeDisabled_ReturnsFlatArray(t *testing.T) {
	r, db := setup(t)
	db.Create(&opsdb.PortalLink{Name: "A", URL: "https://a.test", Category: "x", Enabled: true, OpenMode: "new_tab"})
	db.Create(&opsdb.PortalLink{Name: "B", URL: "https://b.test", Category: "x", Enabled: false, OpenMode: "new_tab"})

	w := doJSON(t, r, http.MethodGet, "/api/v1/portal-links?include_disabled=1", nil)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []opsdb.PortalLink `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Data.Items) != 2 {
		t.Fatalf("want 2 items, got %d", len(resp.Data.Items))
	}
}

func TestCreate_RejectsBadURL(t *testing.T) {
	r, _ := setup(t)
	w := doJSON(t, r, http.MethodPost, "/api/v1/portal-links",
		map[string]any{"name": "X", "url": "ftp://x", "category": "x"})
	if w.Code != 400 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
}

func TestCreate_WritesAuditLog(t *testing.T) {
	r, db := setup(t)
	w := doJSON(t, r, http.MethodPost, "/api/v1/portal-links",
		map[string]any{"name": "X", "url": "https://x.test", "category": "x"})
	if w.Code != 200 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "portal_link.create").Count(&n)
	if n != 1 {
		t.Fatalf("expect 1 audit log row for portal_link.create, got %d", n)
	}
}

func TestDelete_SoftDeletes_AndAudits(t *testing.T) {
	r, db := setup(t)
	pl := &opsdb.PortalLink{Name: "X", URL: "https://x.test", Category: "x", Enabled: true, OpenMode: "new_tab"}
	db.Create(pl)
	w := doJSON(t, r, http.MethodDelete, "/api/v1/portal-links/"+itoa(pl.Id), nil)
	if w.Code != 200 {
		t.Fatalf("status: %d body=%s", w.Code, w.Body.String())
	}
	var got opsdb.PortalLink
	db.First(&got, pl.Id)
	if got.Enabled {
		t.Fatal("delete must soft-delete (enabled=false)")
	}
	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", "portal_link.delete").Count(&n)
	if n != 1 {
		t.Fatalf("expect 1 audit log row for portal_link.delete, got %d", n)
	}
}

func itoa(i int64) string { return strconvI(i) }
```

补一个小工具放在测试文件里：

```go
// 在同一 _test.go 末尾
import "strconv"
func strconvI(i int64) string { return strconv.FormatInt(i, 10) }
```

- [ ] **Step 4.3: 跑测试确认失败**

```bash
cd ops-site && go test ./internal/handler/portal/... -v
```
Expected: 编译失败（package + handler 未定义）。

- [ ] **Step 4.4: 写实现**

```go
// ops-site/internal/handler/portal/handler.go
package portalhandler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	svc "github.com/QuantumNous/new-api/ops-site/internal/service/portal"
)

type Handler struct {
	db  *gorm.DB
	svc *svc.Service
}

func New(db *gorm.DB) *Handler { return &Handler{db: db, svc: svc.New(db)} }

type createReq struct {
	Name         string `json:"name"          binding:"required,min=1,max=64"`
	URL          string `json:"url"           binding:"required"`
	Category     string `json:"category"      binding:"required,min=1,max=32"`
	Region       string `json:"region"        binding:"max=32"`
	Icon         string `json:"icon"          binding:"max=32"`
	DisplayOrder int    `json:"display_order" binding:"gte=0"`
	OpenMode     string `json:"open_mode"     binding:"omitempty,oneof=new_tab same_tab"`
	Enabled      *bool  `json:"enabled"`
}

type updateReq struct {
	Name         *string `json:"name"          binding:"omitempty,min=1,max=64"`
	URL          *string `json:"url"`
	Category     *string `json:"category"      binding:"omitempty,min=1,max=32"`
	Region       *string `json:"region"        binding:"omitempty,max=32"`
	Icon         *string `json:"icon"          binding:"omitempty,max=32"`
	DisplayOrder *int    `json:"display_order" binding:"omitempty,gte=0"`
	OpenMode     *string `json:"open_mode"     binding:"omitempty,oneof=new_tab same_tab"`
	Enabled      *bool   `json:"enabled"`
}

func (h *Handler) List(c *gin.Context) {
	if c.Query("include_disabled") == "1" {
		items, err := h.svc.ListAll(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items}})
		return
	}
	groups, err := h.svc.ListGrouped(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"categories": groups}})
}

func (h *Handler) Create(c *gin.Context) {
	var r createReq
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	created, err := h.svc.Create(c.Request.Context(), svc.CreateInput{
		Name: r.Name, URL: r.URL, Category: r.Category, Region: r.Region,
		Icon: r.Icon, DisplayOrder: r.DisplayOrder, OpenMode: r.OpenMode, Enabled: r.Enabled,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	afterJSON, _ := json.Marshal(created)
	_ = audit.Write(c.Request.Context(), h.db, audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "portal_link.create",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(created.Id, 10),
		Before:     "",
		After:      string(afterJSON),
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "data": created})
}

func (h *Handler) Update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	old, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	var r updateReq
	if err := c.ShouldBindJSON(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	updated, err := h.svc.Update(c.Request.Context(), id, svc.UpdateInput{
		Name: r.Name, URL: r.URL, Category: r.Category, Region: r.Region,
		Icon: r.Icon, DisplayOrder: r.DisplayOrder, OpenMode: r.OpenMode, Enabled: r.Enabled,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	beforeJSON, _ := json.Marshal(old)
	afterJSON, _ := json.Marshal(updated)
	_ = audit.Write(c.Request.Context(), h.db, audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "portal_link.update",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(id, 10),
		Before:     string(beforeJSON),
		After:      string(afterJSON),
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "data": updated})
}

func (h *Handler) Delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid id"})
		return
	}
	old, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err := h.svc.SoftDelete(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	after := *old
	after.Enabled = false
	beforeJSON, _ := json.Marshal(old)
	afterJSON, _ := json.Marshal(&after)
	_ = audit.Write(c.Request.Context(), h.db, audit.Entry{
		Actor:      audit.UserActor(currentUserID(c)),
		Action:     "portal_link.delete",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(id, 10),
		Before:     string(beforeJSON),
		After:      string(afterJSON),
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "deleted"})
}

// currentUserID 从 gin.Context 中读 auth middleware 注入的用户 ID；
// 若 middleware 未注入（如单测直接打 handler），返回 "anonymous"。
func currentUserID(c *gin.Context) string {
	if v, ok := c.Get("user_id"); ok {
		switch x := v.(type) {
		case string:
			return x
		case int64:
			return strconv.FormatInt(x, 10)
		case int:
			return strconv.Itoa(x)
		}
	}
	return "anonymous"
}
```

> **注意：** `audit.Entry` / `audit.Write` / `audit.UserActor` 的真实签名要在 Step 4.1 阅读 `internal/audit/auditor.go` 后核对；如不一致，按既有签名调整 import 与调用。

- [ ] **Step 4.5: 跑测试确认通过**

```bash
cd ops-site && go test ./internal/handler/portal/... -v
```
Expected: 5 个 case 全 PASS。

- [ ] **Step 4.6: 提交**

```bash
git add ops-site/internal/handler/portal/
git commit -m "feat(ops-site): add portal handler with audit integration

Story 6.1 GET (grouped + include_disabled flat) + Story 6.2 CRUD.
audit.Write called inline (consistent with alert_rule handler style):
- portal_link.create: before=\"\", after=new record JSON
- portal_link.update: before=old JSON, after=new JSON
- portal_link.delete: soft-delete with before/after JSON

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 5: GORM 程序化 seed（替代 SQL migration）

**Files:**
- Create: `ops-site/cmd/ops-site/bootstrap_portal_links.go`
- Modify: `ops-site/cmd/ops-site/main.go`（注册 bootstrap 调用）

> 决策：seed 用 GORM 程序化，跨库 boolean 零风险（spec §2 决策表，遵循 ops-site CLAUDE.md Rule 2）。
> 触发条件：启动时检测 `portal_link` 行数为 0 才插入，避免覆盖既有数据。

- [ ] **Step 5.1: 看现有 bootstrap_*.go 风格**

```bash
cd ops-site && cat cmd/ops-site/bootstrap_secret_store.go | head -40
cat cmd/ops-site/bootstrap_alert_secrets.go | head -40
```
确认调用入口、签名、log 格式。

- [ ] **Step 5.2: 写 bootstrap_portal_links.go**

```go
// ops-site/cmd/ops-site/bootstrap_portal_links.go
package main

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// bootstrapPortalLinks 检测空表则插入 5 条 starter，便于演示。
// 已有数据时直接返回，不覆盖。
func bootstrapPortalLinks(ctx context.Context, db *gorm.DB) error {
	n, err := opsdb.CountPortalLinks(ctx, db)
	if err != nil {
		return err
	}
	if n > 0 {
		log.Printf("[bootstrap] portal_link table already has %d rows, skip seed", n)
		return nil
	}
	now := time.Now()
	starters := []*opsdb.PortalLink{
		{Name: "号池-A", URL: "https://example.invalid/numpool-a", Category: "号池", Icon: "Database", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "工具-Token", URL: "https://example.invalid/tools/token", Category: "工具", Icon: "Key", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "工具-Logs", URL: "https://example.invalid/tools/logs", Category: "工具", Icon: "FileText", DisplayOrder: 1, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "其它-A", URL: "https://example.invalid/region-a", Category: "其它", Icon: "Globe", DisplayOrder: 0, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
		{Name: "其它-B", URL: "https://example.invalid/region-b", Category: "其它", Icon: "Globe", DisplayOrder: 1, Enabled: true, OpenMode: "new_tab", CreatedAt: now, UpdatedAt: now},
	}
	for _, pl := range starters {
		if err := opsdb.CreatePortalLink(ctx, db, pl); err != nil {
			return err
		}
	}
	log.Printf("[bootstrap] seeded %d portal_link starter rows", len(starters))
	return nil
}
```

- [ ] **Step 5.3: 在 main.go 注册 bootstrap 调用**

读 `cmd/ops-site/main.go`，找到现有 `bootstrapSecretStore(...)` / `bootstrapAlertSecrets(...)` 调用处（应在 migrate 之后、server start 之前），添加：

```go
if err := bootstrapPortalLinks(ctx, db); err != nil {
    log.Fatalf("bootstrap portal_links: %v", err)
}
```

- [ ] **Step 5.4: 校验启动**

```bash
cd ops-site && go build ./cmd/ops-site && ./ops-site &
sleep 2
sqlite3 ./data/ops.db "SELECT name, category, display_order, enabled FROM portal_link;"
pkill ops-site
```
Expected: 输出 5 行 starter 卡片（号池/工具/其它）。

- [ ] **Step 5.5: 提交**

```bash
git add ops-site/cmd/ops-site/bootstrap_portal_links.go ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site): bootstrap 5 starter portal_link rows on empty table

GORM-based seed (cross-DB safe, follows CLAUDE.md Rule 2).
Idempotent: skips if portal_link has any existing rows.
URLs use example.invalid (RFC 6761) so admins know to replace them.

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 6: 替换 server.go 占位路由 + 注册新 handler

**Files:**
- Modify: `ops-site/internal/server/server.go`（L74-78 替换占位 + 新增 POST/PUT/DELETE）

- [ ] **Step 6.1: 读 server.go 确认行号**

```bash
cd ops-site && grep -n "portal-links\|alertRuleH\|audithandler" internal/server/server.go
```

- [ ] **Step 6.2: 写改动（参照 alert_rule 注册风格）**

把 server.go L74-78 的临时占位（返回空数组那段）整段替换为：

```go
// import 段新增：
//   portalhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/portal"

// API 路由组中（与 alertRuleH 同段）：
portalH := portalhandler.New(db)
apiV1.GET("/portal-links", portalH.List)
apiV1.POST("/portal-links", portalH.Create)
apiV1.PUT("/portal-links/:id", portalH.Update)
apiV1.DELETE("/portal-links/:id", portalH.Delete)
```

> **admin role 限制**：当前 `MainStationAuth` 不区分 admin role；spec 决策为 handler 内对 `include_disabled=1` 做二次校验。POST/PUT/DELETE 的 admin-only 限制等 Story 0.8 admin role middleware 接口稳定后挂上即可（本 plan 留 TODO）。

在 `Update` / `Create` / `Delete` handler 顶部加注释：
```go
// TODO(after Story 0.8 admin role middleware): require admin role here.
```

- [ ] **Step 6.3: 编译 + 跑全部 ops-site 测试**

```bash
cd ops-site && go build ./... && go test ./...
```
Expected: 编译通过，全部包测试 PASS。

- [ ] **Step 6.4: 手测 GET 端到端**

```bash
cd ops-site && go run ./cmd/ops-site &
sleep 2
curl -s http://localhost:3001/api/v1/portal-links | jq .
pkill ops-site
```
Expected: 返回 `{ "success": true, "data": { "categories": [...] } }` 含 3 个 category（号池/工具/其它）。

- [ ] **Step 6.5: 提交**

```bash
git add ops-site/internal/server/server.go
git commit -m "feat(ops-site): wire portal handler into server router

Replaces W0 PoC placeholder GET stub with real portal handler.
Adds POST/PUT/DELETE on /api/v1/portal-links/:id.
admin-role enforcement deferred to post-Story-0.8 (marked TODO).

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 7: 前端 api client（react-query hooks）

**Files:**
- Create: `ops-site/web/src/api/portalLinks.ts`

> 参考样板：`ops-site/web/src/api/` 下现有模块（如 `alertRules.ts` / `auditLogs.ts`，按现状命名）。
> 若现有 api 目录不存在，先在 `web/src/lib/` 找 fetch wrapper（项目自有 axios/ky 实例）。

- [ ] **Step 7.1: 摸底现有前端 api 风格**

```bash
cd ops-site/web && find src -type f \( -name "*.ts" -o -name "*.tsx" \) | xargs grep -l "useQuery\|useMutation" | head -10
ls src/api/ 2>/dev/null || ls src/lib/ 2>/dev/null
```
确认 fetch wrapper 入口、react-query 命名风格、`queryClient` 来源。

- [ ] **Step 7.2: 写 api client**

```ts
// ops-site/web/src/api/portalLinks.ts
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
// adjust import path according to existing http wrapper:
import { http } from '@/lib/http';

export type PortalLink = {
  id: number;
  name: string;
  url: string;
  category: string;
  region?: string;
  icon?: string;
  display_order: number;
  open_mode: 'new_tab' | 'same_tab';
  enabled: boolean;
  created_at: string;
  updated_at: string;
};

export type CategoryGroup = { name: string; links: PortalLink[] };

export type CreatePortalLinkInput = {
  name: string;
  url: string;
  category: string;
  region?: string;
  icon?: string;
  display_order?: number;
  open_mode?: 'new_tab' | 'same_tab';
  enabled?: boolean;
};

export type UpdatePortalLinkInput = Partial<CreatePortalLinkInput>;

export const portalLinksKeys = {
  all: ['portal-links'] as const,
  grouped: () => [...portalLinksKeys.all, 'grouped'] as const,
  admin: () => [...portalLinksKeys.all, 'admin'] as const,
};

export function usePortalLinksGrouped() {
  return useQuery({
    queryKey: portalLinksKeys.grouped(),
    queryFn: async () => {
      const res = await http.get('/api/v1/portal-links');
      return res.data.categories as CategoryGroup[];
    },
    staleTime: 0,
  });
}

export function usePortalLinksAdmin() {
  return useQuery({
    queryKey: portalLinksKeys.admin(),
    queryFn: async () => {
      const res = await http.get('/api/v1/portal-links?include_disabled=1');
      return res.data.items as PortalLink[];
    },
    staleTime: 0,
  });
}

function invalidate(qc: ReturnType<typeof useQueryClient>) {
  qc.invalidateQueries({ queryKey: portalLinksKeys.all });
}

export function useCreatePortalLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: CreatePortalLinkInput) =>
      http.post('/api/v1/portal-links', input).then((r) => r.data as PortalLink),
    onSuccess: () => invalidate(qc),
  });
}

export function useUpdatePortalLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: number; input: UpdatePortalLinkInput }) =>
      http.put(`/api/v1/portal-links/${id}`, input).then((r) => r.data as PortalLink),
    onSuccess: () => invalidate(qc),
  });
}

export function useDeletePortalLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => http.delete(`/api/v1/portal-links/${id}`).then((r) => r.data),
    onSuccess: () => invalidate(qc),
  });
}
```

> **TS 类型对齐**：后端响应包了 `{ success, data, message }`。Step 7.1 要确认 `http` wrapper 是否自动剥 `data` 或 `data.data`；据此调整 `r.data` vs `r.data.data`。

- [ ] **Step 7.3: 编译检查**

```bash
cd ops-site/web && bun run typecheck 2>/dev/null || bun run build --watch=false
```
Expected: 无 TS error。

- [ ] **Step 7.4: 提交**

```bash
git add ops-site/web/src/api/portalLinks.ts
git commit -m "feat(ops-site/web): add portal-links react-query hooks

Story 6.1 + 6.2 frontend data layer. staleTime=0 (no cache),
mutations invalidate all portal-links queries on success.

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 8: 浏览页（routes/portal/index.tsx + BrowsePage + PortalCard）

**Files:**
- Modify: `ops-site/web/src/routes/portal/index.tsx`（占位改为完整浏览页）
- Create: `ops-site/web/src/pages/Portal/BrowsePage.tsx`
- Create: `ops-site/web/src/pages/Portal/PortalCard.tsx`

- [ ] **Step 8.1: 写 PortalCard.tsx**

```tsx
// ops-site/web/src/pages/Portal/PortalCard.tsx
import * as Icons from 'lucide-react';
import { Globe } from 'lucide-react';
import type { PortalLink } from '@/api/portalLinks';

export function PortalCard({ link }: { link: PortalLink }) {
  const Icon = (Icons as any)[link.icon || ''] ?? Globe;
  const target = link.open_mode === 'same_tab' ? '_self' : '_blank';
  const rel = target === '_blank' ? 'noopener noreferrer' : undefined;
  return (
    <a
      href={link.url}
      target={target}
      rel={rel}
      className="flex items-center gap-3 rounded-lg border border-neutral-200 bg-white p-4 transition hover:border-neutral-400 hover:shadow"
    >
      <Icon className="h-6 w-6 text-neutral-600" />
      <span className="text-sm font-medium text-neutral-900">{link.name}</span>
    </a>
  );
}
```

- [ ] **Step 8.2: 写 BrowsePage.tsx**

```tsx
// ops-site/web/src/pages/Portal/BrowsePage.tsx
import { useState, useEffect } from 'react';
import { Tabs } from '@base-ui-components/react/tabs';
import { usePortalLinksGrouped } from '@/api/portalLinks';
import { PortalCard } from './PortalCard';

export function BrowsePage() {
  const { data: groups, isLoading, error } = usePortalLinksGrouped();
  const [active, setActive] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (groups && groups.length > 0 && !active) {
      setActive(groups[0].name);
    }
  }, [groups, active]);

  if (isLoading) {
    return <div className="p-6 text-neutral-500">加载中…</div>;
  }
  if (error) {
    return <div className="p-6 text-red-600">加载失败：{(error as Error).message}</div>;
  }
  if (!groups || groups.length === 0) {
    return (
      <div className="p-6 text-neutral-500">
        暂无配套系统入口，请前往
        <a href="/_admin/portal-links" className="ml-1 text-blue-600 hover:underline">
          /_admin/portal-links
        </a>
        配置。
      </div>
    );
  }

  return (
    <div className="p-6">
      <Tabs.Root value={active} onValueChange={(v) => setActive(v as string)}>
        <Tabs.List className="flex gap-2 border-b border-neutral-200">
          {groups.map((g) => (
            <Tabs.Tab
              key={g.name}
              value={g.name}
              className="px-4 py-2 text-sm data-[selected]:border-b-2 data-[selected]:border-blue-600"
            >
              {g.name}
            </Tabs.Tab>
          ))}
        </Tabs.List>
        {groups.map((g) => (
          <Tabs.Panel key={g.name} value={g.name} className="mt-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 md:grid-cols-3 lg:grid-cols-4">
              {g.links.map((l) => (
                <PortalCard key={l.id} link={l} />
              ))}
            </div>
          </Tabs.Panel>
        ))}
      </Tabs.Root>
    </div>
  );
}
```

- [ ] **Step 8.3: 替换 routes/portal/index.tsx**

```tsx
// ops-site/web/src/routes/portal/index.tsx
import { createFileRoute } from '@tanstack/react-router';
import { BrowsePage } from '@/pages/Portal/BrowsePage';

export const Route = createFileRoute('/portal/')({
  component: BrowsePage,
});
```

- [ ] **Step 8.4: 跑 dev server 验证**

```bash
cd ops-site/web && bun run dev &
# 浏览器访问 http://localhost:5173/portal
# 应看到 3 个 tab（号池/工具/其它），每个 tab 下有占位卡片，点击跳新标签页
```

- [ ] **Step 8.5: 提交**

```bash
git add ops-site/web/src/routes/portal/index.tsx ops-site/web/src/pages/Portal/BrowsePage.tsx ops-site/web/src/pages/Portal/PortalCard.tsx
git commit -m "feat(ops-site/web): add portal browse page (Story 6.1)

Region-tab layout per UX-DR6: top tabs by category, grid cards per tab,
click opens new tab via target=_blank rel=noopener noreferrer.
Uses Base UI Tabs + lucide-react icons (fallback Globe).

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 9: 管理页（routes/_admin/portal-links.tsx + AdminPage + EditModal）

**Files:**
- Create: `ops-site/web/src/routes/_admin/portal-links.tsx`
- Create: `ops-site/web/src/pages/Portal/AdminPage.tsx`
- Create: `ops-site/web/src/pages/Portal/EditModal.tsx`

> 复用 `lib/notify.ts`（toast）+ `lib/confirm.ts`（确认框），架构 §强制路径 CC-10。

- [ ] **Step 9.1: 看现有 _admin/audit.tsx + alert-config 风格**

```bash
cd ops-site/web && cat src/routes/_admin/audit.tsx
ls src/routes/_admin/alert-config/
cat src/lib/notify.ts | head -20
cat src/lib/confirm.ts | head -20
```
确认 route shell 风格 + notify/confirm 调用入口。

- [ ] **Step 9.2: 写 EditModal.tsx（含 client URL 预校验）**

```tsx
// ops-site/web/src/pages/Portal/EditModal.tsx
import { useState, useEffect } from 'react';
import { Dialog } from '@base-ui-components/react/dialog';
import type { PortalLink, CreatePortalLinkInput, UpdatePortalLinkInput } from '@/api/portalLinks';

type Props = {
  open: boolean;
  initial?: PortalLink;
  onClose: () => void;
  onSubmit: (input: CreatePortalLinkInput | UpdatePortalLinkInput) => Promise<void>;
};

export function EditModal({ open, initial, onClose, onSubmit }: Props) {
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [category, setCategory] = useState('');
  const [icon, setIcon] = useState('');
  const [displayOrder, setDisplayOrder] = useState(0);
  const [enabled, setEnabled] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (open) {
      setName(initial?.name ?? '');
      setUrl(initial?.url ?? '');
      setCategory(initial?.category ?? '');
      setIcon(initial?.icon ?? '');
      setDisplayOrder(initial?.display_order ?? 0);
      setEnabled(initial?.enabled ?? true);
      setError(null);
    }
  }, [open, initial]);

  function validateURL(value: string): string | null {
    try {
      const u = new URL(value);
      if (u.protocol !== 'http:' && u.protocol !== 'https:') return 'URL 必须使用 http 或 https';
      if (!u.host) return 'URL host 不能为空';
      return null;
    } catch {
      return 'URL 格式不合法';
    }
  }

  async function handleSubmit() {
    const urlErr = validateURL(url);
    if (urlErr) { setError(urlErr); return; }
    if (!name.trim()) { setError('name 不能为空'); return; }
    if (!category.trim()) { setError('category 不能为空'); return; }

    setSubmitting(true);
    try {
      await onSubmit({ name, url, category, icon, display_order: displayOrder, enabled });
      onClose();
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : '提交失败');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Backdrop className="fixed inset-0 bg-black/30" />
        <Dialog.Popup className="fixed left-1/2 top-1/2 w-[480px] -translate-x-1/2 -translate-y-1/2 rounded-lg bg-white p-6 shadow-xl">
          <Dialog.Title className="text-lg font-semibold">{initial ? '编辑' : '新增'} portal_link</Dialog.Title>
          <div className="mt-4 space-y-3">
            <Field label="Name *"><input className="input" value={name} onChange={(e) => setName(e.target.value)} /></Field>
            <Field label="URL *"><input className="input" value={url} onChange={(e) => setUrl(e.target.value)} /></Field>
            <Field label="Category *"><input className="input" value={category} onChange={(e) => setCategory(e.target.value)} /></Field>
            <Field label="Icon (lucide-react)"><input className="input" value={icon} onChange={(e) => setIcon(e.target.value)} placeholder="如 Database / Globe" /></Field>
            <Field label="Display Order"><input className="input" type="number" min={0} value={displayOrder} onChange={(e) => setDisplayOrder(Number(e.target.value))} /></Field>
            <Field label="Enabled"><input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /></Field>
          </div>
          {error && <div className="mt-3 text-sm text-red-600">{error}</div>}
          <div className="mt-6 flex justify-end gap-2">
            <button className="btn-secondary" onClick={onClose} disabled={submitting}>取消</button>
            <button className="btn-primary" onClick={handleSubmit} disabled={submitting}>{submitting ? '提交中…' : '保存'}</button>
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="flex flex-col gap-1 text-sm">
      <span className="text-neutral-700">{label}</span>
      {children}
    </label>
  );
}
```

> **样式类 `input` / `btn-primary` / `btn-secondary`**：复用项目 Tailwind preset；如不存在，按现有管理页（如 alert-config）的内联样式直接拷贝替换。

- [ ] **Step 9.3: 写 AdminPage.tsx**

```tsx
// ops-site/web/src/pages/Portal/AdminPage.tsx
import { useState } from 'react';
import {
  type PortalLink,
  usePortalLinksAdmin,
  useCreatePortalLink,
  useUpdatePortalLink,
  useDeletePortalLink,
} from '@/api/portalLinks';
import { EditModal } from './EditModal';
import { notify } from '@/lib/notify';
import { confirm } from '@/lib/confirm';

export function AdminPage() {
  const { data: items = [], isLoading } = usePortalLinksAdmin();
  const createMut = useCreatePortalLink();
  const updateMut = useUpdatePortalLink();
  const deleteMut = useDeletePortalLink();

  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<PortalLink | undefined>(undefined);

  function openNew() { setEditing(undefined); setModalOpen(true); }
  function openEdit(pl: PortalLink) { setEditing(pl); setModalOpen(true); }

  async function handleSubmit(input: any) {
    if (editing) {
      await updateMut.mutateAsync({ id: editing.id, input });
      notify.success('已更新');
    } else {
      await createMut.mutateAsync(input);
      notify.success('已创建');
    }
  }

  async function toggleEnabled(pl: PortalLink) {
    await updateMut.mutateAsync({ id: pl.id, input: { enabled: !pl.enabled } });
    notify.success(pl.enabled ? '已禁用' : '已启用');
  }

  async function handleDelete(pl: PortalLink) {
    const ok = await confirm({ title: '禁用 portal_link', body: `确定要禁用 "${pl.name}" 吗？（软删，可后续恢复）`, danger: true });
    if (!ok) return;
    await deleteMut.mutateAsync(pl.id);
    notify.success('已禁用');
  }

  return (
    <div className="p-6">
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-semibold">Portal 管理</h1>
        <button className="btn-primary" onClick={openNew}>+ 新增</button>
      </div>
      {isLoading ? (
        <div className="text-neutral-500">加载中…</div>
      ) : (
        <table className="w-full text-sm">
          <thead className="border-b border-neutral-200 text-left text-neutral-600">
            <tr>
              <th className="py-2">Name</th><th>URL</th><th>Category</th><th>Icon</th><th>Order</th><th>Enabled</th><th></th>
            </tr>
          </thead>
          <tbody>
            {items.map((pl) => (
              <tr key={pl.id} className={`border-b border-neutral-100 ${pl.enabled ? '' : 'text-neutral-400'}`}>
                <td className="py-2">{pl.name}</td>
                <td className="max-w-[280px] truncate"><a href={pl.url} target="_blank" rel="noopener noreferrer" className="text-blue-600 hover:underline">{pl.url}</a></td>
                <td>{pl.category}</td>
                <td>{pl.icon}</td>
                <td>{pl.display_order}</td>
                <td><input type="checkbox" checked={pl.enabled} onChange={() => toggleEnabled(pl)} /></td>
                <td className="space-x-2">
                  <button className="text-blue-600 hover:underline" onClick={() => openEdit(pl)}>编辑</button>
                  <button className="text-red-600 hover:underline" onClick={() => handleDelete(pl)}>禁用</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <EditModal open={modalOpen} initial={editing} onClose={() => setModalOpen(false)} onSubmit={handleSubmit} />
    </div>
  );
}
```

- [ ] **Step 9.4: 写路由 shell**

```tsx
// ops-site/web/src/routes/_admin/portal-links.tsx
import { createFileRoute } from '@tanstack/react-router';
import { AdminPage } from '@/pages/Portal/AdminPage';

export const Route = createFileRoute('/_admin/portal-links')({
  component: AdminPage,
});
```

- [ ] **Step 9.5: 跑 typecheck + dev 验证**

```bash
cd ops-site/web && bun run typecheck 2>/dev/null || bun run build --watch=false
bun run dev &
# 浏览器：
#   http://localhost:5173/_admin/portal-links → 看到表格 + 新增按钮
#   新增 1 条 → toast → 刷新 /portal 立即看到（react-query invalidate）
#   禁用 1 条 → /portal 立即不可见 → /_admin/portal-links 仍可见（disabled 灰显）
```

- [ ] **Step 9.6: 提交**

```bash
git add ops-site/web/src/routes/_admin/portal-links.tsx ops-site/web/src/pages/Portal/AdminPage.tsx ops-site/web/src/pages/Portal/EditModal.tsx
git commit -m "feat(ops-site/web): add portal admin page (Story 6.2)

CRUD UI at /_admin/portal-links:
- Table shows all rows including disabled (greyed out)
- Switch toggles enabled inline; delete = soft-delete with confirm
- Edit modal: client-side URL validation (http/https + non-empty host)
- Uses lib/notify + lib/confirm per architecture CC-10

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---
## Task 10: Playwright e2e 套件

**Files:**
- Create: `ops-site/web/tests/portal.spec.ts`

> 参考样板：`ops-site/web/tests/` 下现有 e2e（如有）；如该目录尚未建立，按 web/playwright.config 现状放置。
> 测试假设 ops-site 后端 + 前端都在本机起。如已有 docker compose / `bun run e2e`，按现状沿用。

- [ ] **Step 10.1: 摸底现有 e2e 风格**

```bash
cd ops-site/web && find . -name "*.spec.ts" -not -path "*/node_modules/*" | head
ls playwright.config* 2>/dev/null
```
确认 base URL、auth setup、fixtures 风格。

- [ ] **Step 10.2: 写 e2e 测试**

```ts
// ops-site/web/tests/portal.spec.ts
import { test, expect } from '@playwright/test';

test.describe('Portal browse + admin (Epic 6)', () => {
  test('AC-1 浏览页 tabs 渲染 + enabled=false 不可见', async ({ page }) => {
    await page.goto('/portal');
    // bootstrap 5 条 starter 含 3 个 category：号池 / 工具 / 其它
    await expect(page.getByRole('tab', { name: '号池' })).toBeVisible();
    await expect(page.getByRole('tab', { name: '工具' })).toBeVisible();
    await expect(page.getByRole('tab', { name: '其它' })).toBeVisible();
    // 切到"工具"应看到 2 张卡片
    await page.getByRole('tab', { name: '工具' }).click();
    await expect(page.getByRole('link', { name: /工具-Token/ })).toBeVisible();
    await expect(page.getByRole('link', { name: /工具-Logs/ })).toBeVisible();
  });

  test('AC-2 卡片 target=_blank rel=noopener noreferrer', async ({ page }) => {
    await page.goto('/portal');
    const link = page.getByRole('link', { name: /号池-A/ }).first();
    await expect(link).toHaveAttribute('target', '_blank');
    await expect(link).toHaveAttribute('rel', /noopener/);
    await expect(link).toHaveAttribute('rel', /noreferrer/);
  });

  test('Story 6.2: 管理页新增 → 浏览页立即出现', async ({ page }) => {
    await page.goto('/_admin/portal-links');
    await page.getByRole('button', { name: '+ 新增' }).click();
    await page.getByLabel('Name *').fill('e2e-test-card');
    await page.getByLabel('URL *').fill('https://e2e.example.test');
    await page.getByLabel('Category *').fill('e2e-category');
    await page.getByRole('button', { name: '保存' }).click();
    await expect(page.getByText('已创建')).toBeVisible();

    // 浏览页应立即看到（无刷新依赖）
    await page.goto('/portal');
    await page.getByRole('tab', { name: 'e2e-category' }).click();
    await expect(page.getByRole('link', { name: /e2e-test-card/ })).toBeVisible();
  });

  test('Story 6.2: 禁用 → 浏览页立即不可见，管理页仍可见', async ({ page }) => {
    await page.goto('/_admin/portal-links');
    // 找到刚才的 e2e-test-card 行，点禁用 switch
    const row = page.locator('tr', { hasText: 'e2e-test-card' });
    await row.locator('input[type="checkbox"]').click();
    await expect(page.getByText('已禁用')).toBeVisible();

    await page.goto('/portal');
    // 整个 e2e-category tab 都不应再出现（该分类下唯一一条已禁用）
    await expect(page.getByRole('tab', { name: 'e2e-category' })).not.toBeVisible();

    // 但管理页仍能看到（含 disabled 行）
    await page.goto('/_admin/portal-links');
    await expect(page.getByText('e2e-test-card')).toBeVisible();
  });

  test('Story 6.2: URL 校验拒绝 ftp', async ({ page }) => {
    await page.goto('/_admin/portal-links');
    await page.getByRole('button', { name: '+ 新增' }).click();
    await page.getByLabel('Name *').fill('bad-url');
    await page.getByLabel('URL *').fill('ftp://x.test');
    await page.getByLabel('Category *').fill('x');
    await page.getByRole('button', { name: '保存' }).click();
    // 表单内嵌错误提示
    await expect(page.getByText(/URL 必须使用 http 或 https/)).toBeVisible();
  });
});
```

- [ ] **Step 10.3: 跑 e2e**

```bash
cd ops-site/web && bun run test:e2e portal.spec.ts
# 或 npx playwright test tests/portal.spec.ts
```
Expected: 5 个 case 全 PASS。

- [ ] **Step 10.4: 提交**

```bash
git add ops-site/web/tests/portal.spec.ts
git commit -m "test(ops-site/web): add Epic 6 Playwright e2e suite

Covers Story 6.1 AC-1/AC-2 (tabs, target=_blank, disabled hidden)
and Story 6.2 (create flows to browse, soft-delete hides immediately,
URL validation rejects non-http(s) schemes).

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 11: 性能手测 + 收尾

**Files:** （仅文档与状态文件）
- Modify: `docs/bmad/sprint-status.yaml`（6-1 / 6-2 状态推进）
- Create: `docs/testing/2026-06-04-epic-6-perf.md`（手测记录）

- [ ] **Step 11.1: 准备 50 卡片测试数据**

```bash
cd ops-site
# 用一段 SQL/curl 批量创建 50 条
for i in $(seq 1 45); do
  curl -s -X POST http://localhost:3001/api/v1/portal-links \
    -H 'Content-Type: application/json' \
    -d "{\"name\":\"perf-$i\",\"url\":\"https://perf$i.test\",\"category\":\"perf-cat\",\"display_order\":$i}" > /dev/null
done
# 加上原有 5 条 = 50 条
curl -s 'http://localhost:3001/api/v1/portal-links' | jq '.data.categories | map(.links | length) | add'
```
Expected: 输出 `50`。

- [ ] **Step 11.2: 浏览器 devtools 测加载时间**

打开 Chrome DevTools → Network → 禁用缓存 → 强制刷新 `/portal`：
- 记录从 navigation 开始到 last paint 的总耗时
- 记录 GET `/api/v1/portal-links` 的响应时间
- 截图 Network panel + Performance trace

写入 `docs/testing/2026-06-04-epic-6-perf.md`：

```markdown
# Epic 6 性能手测记录

| 项 | 值 |
|---|---|
| 数据量 | 50 卡片（45 perf-cat + 5 starter） |
| GET /api/v1/portal-links P50 | __ms |
| GET /api/v1/portal-links P95（重复 10 次） | __ms |
| 页面 navigation → first paint | __ms |
| 页面 navigation → all cards rendered | __ms |
| NFR-2 ≤ 1s 是否达标 | __ |

## 截图
- network-panel.png
- performance-trace.png
```

- [ ] **Step 11.3: 清理 perf 测试数据**

```bash
cd ops-site
sqlite3 ./data/ops.db "DELETE FROM portal_link WHERE category = 'perf-cat';"
```

- [ ] **Step 11.4: 推进 sprint-status**

读 `docs/bmad/sprint-status.yaml`，把：
```yaml
6-1-portal-browse-page: ready-for-dev
6-2-portal-card-crud: ready-for-dev
epic-6: backlog
```
改为：
```yaml
6-1-portal-browse-page: done
6-2-portal-card-crud: done
epic-6: done
```

- [ ] **Step 11.5: 提交收尾**

```bash
git add docs/testing/2026-06-04-epic-6-perf.md docs/bmad/sprint-status.yaml
git commit -m "docs(ops-site): close Epic 6 with perf record + sprint-status update

NFR-2 (50 cards <= 1s) verified via DevTools trace.
Sprint-status: 6-1 / 6-2 / epic-6 → done.

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Story 边界 / Demo 检查点

| 步骤 | 完成后状态 | story 归属 |
|---|---|---|
| Task 1-6 完成 | 后端 GET 可用，浏览页 demo 跑通（含 5 条 starter） | **Story 6.1 完成** |
| Task 7-9 完成 | 管理页 CRUD 全功能 + audit 落库 | **Story 6.2 主体完成** |
| Task 10-11 完成 | e2e + 性能录入 | **Story 6.2 收尾，Epic 6 done** |

可在 Task 6 / Task 9 之后各做一个 demo checkpoint，给 PM 看进展。

---

## 引用

- Spec：`docs/superpowers/specs/2026-06-04-epic-6-portal-design.md`
- Story 6.1：`docs/bmad/stories-ops-site-20260602/6-1-portal-browse-page.md`
- Story 6.2：`docs/bmad/stories-ops-site-20260602/6-2-portal-card-crud.md`
- 同构样板：`ops-site/internal/handler/alert_rule/handler.go`、`ops-site/internal/repo/opsdb/alert_rule_repo.go`
- audit 接入：`ops-site/internal/audit/auditor.go`（Story 0.6）
- 跨库规约：`ops-site/CLAUDE.md` Rule 2 / Rule 6
- 架构强制路径：`docs/bmad/architecture/architecture-ops-site-20260602/architecture.md` UX-DR6 / CC-10 / 铁律 4
