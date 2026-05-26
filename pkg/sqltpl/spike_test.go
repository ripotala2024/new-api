package sqltpl

import (
	"database/sql"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// TestSpike_GormNamedPlaceholderSQLite 验证 SQLite driver 接受 @name
// MySQL/PostgreSQL 由集成测试在 Task 14 覆盖（CI matrix）
func TestSpike_GormNamedPlaceholderSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	var got int
	if err := db.Raw("SELECT @x", sql.Named("x", 42)).Scan(&got).Error; err != nil {
		t.Fatalf("named placeholder query failed: %v", err)
	}
	if got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}
