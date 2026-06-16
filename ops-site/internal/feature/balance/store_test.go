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
	id, err := s.CreateTarget(ctx, Target{Name: "站A", BaseURL: "https://a", SK: "sk-a", Threshold: 10, Enabled: true})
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

	got.Threshold = 20
	if err := s.UpdateTarget(ctx, got); err != nil {
		t.Fatal(err)
	}
	got2, _ := s.GetTarget(ctx, id)
	if got2.Threshold != 20 {
		t.Fatalf("update failed: %v", got2.Threshold)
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
