package datasource

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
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

func TestConsumeJob_FaultIsolation(t *testing.T) {
	s := newConsumeJobStore(t)
	ctx := context.Background()
	id1, _ := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "站1", BaseURL: "https://a", SK: "sk", Enabled: true, SiteType: "new-api"})
	id2, _ := s.CreateUpstream(ctx, datasourcestore.UpstreamTarget{Name: "站2", BaseURL: "https://b", SK: "sk", Enabled: true, SiteType: "new-api"})
	j := &ConsumeJob{
		store: s,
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
