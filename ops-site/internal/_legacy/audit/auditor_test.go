package audit_test

import (
	"context"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func setupDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// TC-1: happy path 落库 + insertedID > 0
func TestWrite_HappyPath(t *testing.T) {
	audit.Init(setupDB(t))
	id, err := audit.Write(context.Background(), audit.Entry{
		Actor: audit.UserActor(42), Action: "channel.disable",
		ObjectType: "channel", ObjectID: "7",
		Before: map[string]int{"status": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Errorf("want insertedID > 0, got %d", id)
	}
}

// TC-2: Action 格式非法 → ErrActionFormatInvalid
func TestWrite_InvalidAction(t *testing.T) {
	audit.Init(setupDB(t))
	_, err := audit.Write(context.Background(), audit.Entry{
		Actor: audit.SystemActor(), Action: "channel-disable",
	})
	if err != audit.ErrActionFormatInvalid {
		t.Errorf("want ErrActionFormatInvalid, got %v", err)
	}
}

// TC-3: Actor 三工厂 String() 格式正确
func TestActorStrings(t *testing.T) {
	cases := []struct {
		actor audit.Actor
		want  string
	}{
		{audit.UserActor(42), "ops-site:user:42"},
		{audit.AutoActor("R3"), "ops-site:auto:R3"},
		{audit.AutoActor(""), "ops-site:auto"},
		{audit.SystemActor(), "ops-site:system"},
	}
	for _, c := range cases {
		if got := c.actor.String(); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

// TC-4: Before=nil 落空字符串非 NULL
func TestWrite_NilBeforeAfter(t *testing.T) {
	db := setupDB(t)
	audit.Init(db)
	id, err := audit.Write(context.Background(), audit.Entry{
		Actor: audit.SystemActor(), Action: "system_config.update",
		ObjectType: "config", ObjectID: "default",
	})
	if err != nil {
		t.Fatal(err)
	}
	var row struct{ BeforeJson, AfterJson string }
	db.Raw("SELECT before_json, after_json FROM audit_log WHERE id = ?", id).Scan(&row)
	if row.BeforeJson != "" {
		t.Errorf("before_json want empty string, got %q", row.BeforeJson)
	}
	if row.AfterJson != "" {
		t.Errorf("after_json want empty string, got %q", row.AfterJson)
	}
}

// TC-5: 并发 1000 次 Write 全部成功（每个测试用独立 named DB）
func TestWrite_Concurrent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:concurrent_test?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&opsdb.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	audit.Init(db)
	var wg sync.WaitGroup
	errs := make(chan error, 1000)
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := audit.Write(context.Background(), audit.Entry{
				Actor: audit.SystemActor(), Action: "channel.disable",
				ObjectType: "channel", ObjectID: "1",
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent Write error: %v", err)
	}
	var count int64
	db.Model(&opsdb.AuditLog{}).Count(&count)
	if count != 1000 {
		t.Errorf("want 1000 rows, got %d", count)
	}
}
