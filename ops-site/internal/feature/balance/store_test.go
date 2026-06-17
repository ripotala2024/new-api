package balance

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestStore_TargetCRUD(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	id, err := s.CreateTarget(ctx, Target{
		Name: "站A", BaseURL: "https://a", SK: "sk-a", Threshold: 10, Enabled: true,
		UserID: 9, ContactType: "微信", Contact: "张三", InvoiceType: "在线",
	})
	if err != nil {
		t.Fatal(err)
	}
	if id == 0 {
		t.Fatal("want id")
	}

	got, err := s.GetTarget(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "站A" || got.Threshold != 10 || !got.Enabled {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	if got.UserID != 9 || got.ContactType != "微信" || got.Contact != "张三" || got.InvoiceType != "在线" {
		t.Fatalf("新字段 roundtrip mismatch: %+v", got)
	}

	got.Threshold = 20
	got.Contact = "李四"
	if err := s.UpdateTarget(ctx, got); err != nil {
		t.Fatal(err)
	}
	got2, _ := s.GetTarget(ctx, id)
	if got2.Threshold != 20 || got2.Contact != "李四" {
		t.Fatalf("update failed: %+v", got2)
	}

	list, _ := s.ListEnabledTargets(ctx)
	if len(list) != 1 {
		t.Fatalf("want 1 enabled, got %d", len(list))
	}

	if err := s.DeleteTarget(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTarget(ctx, id); err != sql.ErrNoRows {
		t.Fatalf("want ErrNoRows after delete, got %v", err)
	}
}

func TestStore_HistoryAndPurge(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	tid := int64(1)
	for _, p := range []HistoryPoint{
		{TargetID: tid, Balance: 100, OK: true, CheckedAt: 1000},
		{TargetID: tid, Balance: 80, OK: true, CheckedAt: 2000},
		{TargetID: tid, Balance: 0, OK: false, ErrMsg: "boom", CheckedAt: 2500},
		{TargetID: tid, Balance: 60, OK: true, CheckedAt: 3000},
	} {
		if err := s.InsertHistory(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	// HistorySince 只返回成功点，升序
	pts, _ := s.HistorySince(ctx, tid, 1500)
	if len(pts) != 2 || pts[0].Balance != 80 || pts[1].Balance != 60 {
		t.Fatalf("HistorySince mismatch: %+v", pts)
	}
	// LastSuccess
	last, ok, _ := s.LastSuccess(ctx, tid)
	if !ok || last.Balance != 60 {
		t.Fatalf("LastSuccess mismatch: %+v ok=%v", last, ok)
	}
	// Purge 删除 <2500 的点（剩 3000 成功 + 2500 失败保留? purge by checked_at<2500 删 1000/2000）
	n, _ := s.PurgeHistoryBefore(ctx, 2500)
	if n != 2 {
		t.Fatalf("want purge 2, got %d", n)
	}
}

func TestStore_UpsertDaily(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	r := ConsumeResult{Consumed: 50, Recharged: 0, OpenBalance: 100, CloseBalance: 50, MinBalance: 50}
	if err := s.UpsertDaily(ctx, 1, "2026-06-14", r); err != nil {
		t.Fatal(err)
	}
	// 再 upsert 覆盖（幂等）
	r2 := ConsumeResult{Consumed: 70, Recharged: 20, OpenBalance: 100, CloseBalance: 50, MinBalance: 40}
	if err := s.UpsertDaily(ctx, 1, "2026-06-14", r2); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.DailySince(ctx, 1, "2026-06-01")
	if len(rows) != 1 || rows[0].Consumed != 70 || rows[0].Recharged != 20 {
		t.Fatalf("upsert not idempotent-overwrite: %+v", rows)
	}
}

// TestEnsureColumns_LegacyTable 验证旧表（无新列）能被 ensureColumns 幂等补列。
func TestEnsureColumns_LegacyTable(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// 建只有旧列的表（模拟存量库）
	_, err = db.Exec(`CREATE TABLE balance_target (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		base_url TEXT NOT NULL,
		sk TEXT NOT NULL,
		threshold REAL NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL DEFAULT 0
	)`)
	if err != nil {
		t.Fatal(err)
	}
	// 首次补列
	if err := ensureColumns(db); err != nil {
		t.Fatalf("ensureColumns first run: %v", err)
	}
	// 幂等：再跑一次不应报错
	if err := ensureColumns(db); err != nil {
		t.Fatalf("ensureColumns second run: %v", err)
	}
	// 补列后 store CRUD 能用新字段
	s := NewStore(db)
	ctx := context.Background()
	id, err := s.CreateTarget(ctx, Target{Name: "迁移站", BaseURL: "https://m", SK: "sk", UserID: 5, Contact: "王五"})
	if err != nil {
		t.Fatalf("create after migrate: %v", err)
	}
	got, _ := s.GetTarget(ctx, id)
	if got.UserID != 5 || got.Contact != "王五" {
		t.Fatalf("migrated columns not usable: %+v", got)
	}
}

// TestMaskBaseURL 验证主机打码：保留 scheme 与 TLD，其余替换为 ***（保密）。
func TestMaskBaseURL(t *testing.T) {
	cases := map[string]string{
		"https://api.foo.example.com":      "https://***.com",
		"https://www.remixcodes.com/":      "https://***.com",
		"https://example.com":              "https://***.com",
		"http://a.b.c.d.com:8080/x":        "http://***.com:8080",
		"https://internal-site.corp.local": "https://***.local",
	}
	for in, want := range cases {
		if got := maskBaseURL(in); got != want {
			t.Errorf("maskBaseURL(%q)=%q, want %q", in, got, want)
		}
	}
}
