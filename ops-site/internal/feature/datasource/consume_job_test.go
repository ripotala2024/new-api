package datasource

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newConsumeJobStore(t *testing.T) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range datasourcestore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestConsumeJob_SkipNonNewAPI(t *testing.T) {
	s := newConsumeJobStore(t)
	ctx := context.Background()
	_, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "rpa站", BaseURL: "https://x", SK: "sk", Enabled: true, SiteType: "rpa",
	})
	require.NoError(t, err)
	called := false
	j := &ConsumeJob{
		store: s,
		dailyFn: func(ctx context.Context, b, sk string, uid, st, en int64) ([]DayConsume, error) {
			called = true
			return nil, nil
		},
		totalFn: func(ctx context.Context, b, sk string, uid int64) (float64, error) { return 0, nil },
	}
	require.NoError(t, j.runOnce(ctx))
	assert.False(t, called, "非 new-api 类型不得发起上游调用")
}

// TestConsumeJob_WindowWithinUpstreamLimit 锁定契约：单次 daily 查询的时间跨度
// 不得超过上游 /api/data/self 的硬上限 2592000 秒（30天），否则整窗返回 success=false。
// 同时窗口必须包含 now，保证「今日消耗」能被采集到。
func TestConsumeJob_WindowWithinUpstreamLimit(t *testing.T) {
	s := newConsumeJobStore(t)
	ctx := context.Background()
	_, err := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{
		Name: "站", BaseURL: "https://a", SK: "sk", Enabled: true, SiteType: "new-api",
	})
	require.NoError(t, err)
	const fixedNow int64 = 1752598861 // 非午夜的任意时刻，暴露「当天偏移」越界 bug
	var gotStart, gotEnd int64
	j := &ConsumeJob{
		store: s,
		now:   func() int64 { return fixedNow },
		dailyFn: func(ctx context.Context, b, sk string, uid, st, en int64) ([]DayConsume, error) {
			gotStart, gotEnd = st, en
			return nil, nil
		},
		totalFn: func(ctx context.Context, b, sk string, uid int64) (float64, error) { return 0, nil },
	}
	require.NoError(t, j.runOnce(ctx))
	assert.LessOrEqual(t, gotEnd-gotStart, int64(2592000), "跨度须 ≤ 上游硬上限 2592000 秒")
	assert.GreaterOrEqual(t, gotEnd, fixedNow, "窗口须包含 now，否则漏采今日消耗")
}

func TestConsumeJob_FaultIsolation(t *testing.T) {
	s := newConsumeJobStore(t)
	ctx := context.Background()
	id1, _ := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "站1", BaseURL: "https://a", SK: "sk", Enabled: true, SiteType: "new-api"})
	id2, _ := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "站2", BaseURL: "https://b", SK: "sk", Enabled: true, SiteType: "new-api"})
	j := &ConsumeJob{
		store: s,
		now: func() int64 {
			return time.Date(2026, 7, 16, 12, 0, 0, 0, time.UTC).Unix()
		},
		dailyFn: func(ctx context.Context, b, sk string, uid, st, en int64) ([]DayConsume, error) {
			if b == "https://a" {
				return nil, errors.New("boom") // 站1 失败
			}
			return []DayConsume{{Date: "2026-07-15", QuotaUSD: 3.0}}, nil
		},
		totalFn: func(ctx context.Context, b, sk string, uid int64) (float64, error) { return 7.0, nil },
	}
	require.NoError(t, j.runOnce(ctx)) // 单站失败不返回致命错误
	rows, err := s.ConsumeWindowSince(ctx, id2, "2000-01-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 3.0, rows[0].QuotaUSD)
	total, ok, _ := s.GetConsumeTotal(ctx, id2)
	require.True(t, ok)
	assert.Equal(t, 7.0, total)
	_ = id1
}
