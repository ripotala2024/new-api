package secret

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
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
