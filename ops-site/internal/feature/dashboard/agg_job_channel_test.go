package dashboard

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

func TestAggJobWritesChannel5min(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	fake := &fakeChannelCounts{res: upstream.SQLResult{
		Columns: []string{"dim_id", "dim_name", "calls", "quota", "tokens", "errors"},
		Rows:    [][]any{{int64(42), "", int64(100), int64(0), int64(0), int64(5)}},
	}}
	job := &AggJob{store: s, up: fake, windowSec: 10800, now: func() int64 { return 1718668800 }}

	if err := job.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Query5minRange(context.Background(), 1718668000, 1718669000)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Calls != 100 || rows[0].Errors != 5 || rows[0].ChannelID != 42 {
		t.Fatalf("5min 未正确写入: %+v", rows)
	}
}

func TestRollupJobAggregatesAndPrunes(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	now := int64(1718755200) + 12*3600 // 某日正午，避免时区边界歧义
	todayStart := dayStartLocal(now)
	yStart := todayStart - 86400 // 昨天本地零点

	// 昨天写两点。
	_ = s.InsertChannel5min(ctx, yStart+300, []ChannelCount{{ChannelID: 7, Calls: 30, Errors: 1}})
	_ = s.InsertChannel5min(ctx, yStart+600, []ChannelCount{{ChannelID: 7, Calls: 20, Errors: 2}})

	job := &RollupJob{store: s, retain5minSec: 14 * 86400, retainDailySec: 180 * 86400, now: func() int64 { return now }}
	if err := job.runOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.QueryDailyRange(ctx, yStart, todayStart)
	if len(rows) != 1 || rows[0].Calls != 50 || rows[0].Errors != 3 {
		t.Fatalf("昨天应汇总为 calls=50 errors=3: %+v", rows)
	}
}
