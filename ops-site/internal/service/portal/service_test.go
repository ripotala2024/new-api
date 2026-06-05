package portal

import (
	"context"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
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
	svc := New(db, urlvalidator.ModeDev)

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
	svc := New(db, urlvalidator.ModeDev)
	_, err := svc.Create(context.Background(), CreateInput{Name: "X", URL: "ftp://x", Category: "x"})
	if err == nil {
		t.Fatal("expect URL validation error")
	}
}

func TestCreate_DefaultEnabledTrue(t *testing.T) {
	db := newTestDB(t)
	svc := New(db, urlvalidator.ModeDev)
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
	svc := New(db, urlvalidator.ModeDev)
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
	svc := New(db, urlvalidator.ModeDev)
	created, _ := svc.Create(ctx, CreateInput{Name: "X", URL: "https://x.test", Category: "x"})
	if err := svc.SoftDelete(ctx, created.Id); err != nil {
		t.Fatal(err)
	}
	got, _ := opsdb.FindPortalLinkByID(ctx, db, created.Id)
	if got.Enabled {
		t.Fatal("soft delete should set enabled=false")
	}
}
