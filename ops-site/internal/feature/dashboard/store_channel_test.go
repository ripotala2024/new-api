package dashboard

import (
	"context"
	"testing"
)

func TestChannelSnapshotRoundtrip(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()

	day := int64(1718668800) // 2024-06-18 00:00:00 UTC
	// 同一天两个 5min 点，同渠道，增量写入。
	if err := s.InsertChannel5min(ctx, day+300, []ChannelCount{{ChannelID: 42, Calls: 100, Errors: 5}}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertChannel5min(ctx, day+600, []ChannelCount{{ChannelID: 42, Calls: 50, Errors: 3}}); err != nil {
		t.Fatal(err)
	}

	// 汇总当天 → 天表 calls=150 errors=8。
	if err := s.RollupDaily(ctx, day, day+86400); err != nil {
		t.Fatal(err)
	}
	rows, err := s.QueryDailyRange(ctx, day, day+86400)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Calls != 150 || rows[0].Errors != 8 {
		t.Fatalf("天表汇总错误: %+v", rows)
	}

	// 再次 Rollup 应幂等（先删后插，不翻倍）。
	if err := s.RollupDaily(ctx, day, day+86400); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.QueryDailyRange(ctx, day, day+86400)
	if len(rows) != 1 || rows[0].Calls != 150 {
		t.Fatalf("Rollup 非幂等: %+v", rows)
	}

	// 5min 区间查询应见两行。
	r5, err := s.Query5minRange(ctx, day, day+86400)
	if err != nil {
		t.Fatal(err)
	}
	if len(r5) != 2 {
		t.Fatalf("5min 区间查询应得 2 行, 得 %d", len(r5))
	}

	// 清理：cutoff 在两点之后应删光 5min 行。
	n, err := s.PruneChannel5minBefore(ctx, day+10000)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("应删 2 行 5min, 删了 %d", n)
	}
	// 天表清理。
	if _, err := s.PruneChannelDailyBefore(ctx, day+86400); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.QueryDailyRange(ctx, day, day+86400)
	if len(rows) != 0 {
		t.Fatalf("天表应被清空, 剩 %+v", rows)
	}
}
