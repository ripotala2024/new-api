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

	// FindEnabled — c 应被过滤（review #2 修复后 enabled=false 会被正确写入）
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
	got, err = FindPortalLinkByID(ctx, db, a.Id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "A2" {
		t.Fatalf("update failed: %s", got.Name)
	}

	// SetEnabled false (软删)
	if err := SetPortalLinkEnabled(ctx, db, a.Id, false); err != nil {
		t.Fatal(err)
	}
	enabled, err = FindEnabledPortalLinks(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 {
		t.Fatalf("after disable, want 1 enabled, got %d", len(enabled))
	}

	// CountPortalLinks — 软删不影响统计（统计全部）
	n, err := CountPortalLinks(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("count: want 3, got %d", n)
	}
}
