package balance

import (
	"context"
	"testing"
	"time"
)

func TestDailyJob_AggregateAndPurge(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	tid, _ := s.CreateTarget(ctx, Target{Name: "A", BaseURL: "u", SK: "k", Threshold: 50, Enabled: true})

	// 固定 now 为某日中午，构造当日 history（含一次充值跳变）。
	now := time.Date(2026, 6, 14, 12, 0, 0, 0, time.Local).Unix()
	dayStart := dayStartSec(now)
	for i, bal := range []float64{100, 70, 200, 150} { // 降30 升130 降50 => consumed80 recharged130
		_ = s.InsertHistory(ctx, HistoryPoint{TargetID: tid, Balance: bal, OK: true, CheckedAt: dayStart + int64(i*60)})
	}
	// 8 天前的旧点，应被清理。
	_ = s.InsertHistory(ctx, HistoryPoint{TargetID: tid, Balance: 99, OK: true, CheckedAt: now - 8*86400})

	job := &DailyJob{store: s, now: func() int64 { return now }, retentionDays: 7}
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}

	rows, _ := s.DailySince(ctx, tid, "2026-06-01")
	if len(rows) != 1 {
		t.Fatalf("want 1 daily row, got %d", len(rows))
	}
	r := rows[0]
	if r.Consumed != 80 || r.Recharged != 130 || r.OpenBalance != 100 || r.CloseBalance != 150 || r.MinBalance != 70 {
		t.Fatalf("daily aggregate mismatch: %+v", r)
	}

	// 旧点被清理：8天前的点 checked_at < now-7*86400
	old, _ := s.HistorySince(ctx, tid, now-9*86400)
	for _, p := range old {
		if p.CheckedAt < now-7*86400 {
			t.Fatalf("old point not purged: %d", p.CheckedAt)
		}
	}
}
