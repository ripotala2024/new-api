package datasourcestore

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newConsumeTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

func TestMigrations_ConsumeTablesAndColumns(t *testing.T) {
	s := newConsumeTestStore(t)
	// 新列可查询（存在即不报 no such column）
	_, err := s.db.Exec(`SELECT star_marked, site_type FROM ds_upstream_targets WHERE 1=0`)
	require.NoError(t, err)
	// 新表可写读
	_, err = s.db.Exec(`INSERT INTO ds_upstream_daily_consume(target_id,date,quota_usd,updated_at) VALUES(1,'2026-07-15',1.5,100)`)
	require.NoError(t, err)
	_, err = s.db.Exec(`INSERT INTO ds_upstream_consume_total(target_id,total_usd,checked_at) VALUES(1,9.9,100)`)
	require.NoError(t, err)
}

func TestMigrations_Idempotent(t *testing.T) {
	s := newConsumeTestStore(t)
	// 二次执行全部 DDL 不应致命报错（ADD COLUMN 靠 ApplyMigrations 容错）
	require.NoError(t, ApplyMigrations(s.db))
}

func TestUpsertDailyConsume_Idempotent(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 2.0))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 5.0)) // 覆盖
	rows, err := s.ConsumeWindowSince(ctx, 1, "2026-07-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-07-15", rows[0].Date)
	assert.Equal(t, 5.0, rows[0].QuotaUSD)
}

func TestConsumeWindowSince_FilterAndOrder(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-10", 1))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-14", 2))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 3))
	require.NoError(t, s.UpsertDailyConsume(ctx, 2, "2026-07-15", 99)) // 别的 target 不混入
	rows, err := s.ConsumeWindowSince(ctx, 1, "2026-07-14")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "2026-07-14", rows[0].Date) // 升序
	assert.Equal(t, "2026-07-15", rows[1].Date)
}

func TestConsumeTotal_RoundTrip(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	_, ok, err := s.GetConsumeTotal(ctx, 1)
	require.NoError(t, err)
	assert.False(t, ok) // 不存在
	require.NoError(t, s.UpsertConsumeTotal(ctx, 1, 12.5, 100))
	require.NoError(t, s.UpsertConsumeTotal(ctx, 1, 20.0, 200)) // 覆盖
	total, ok, err := s.GetConsumeTotal(ctx, 1)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 20.0, total)
}

func TestPurgeDailyConsumeBefore(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-06-01", 1))
	require.NoError(t, s.UpsertDailyConsume(ctx, 1, "2026-07-15", 2))
	n, err := s.PurgeDailyConsumeBefore(ctx, "2026-07-01")
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	rows, err := s.ConsumeWindowSince(ctx, 1, "2000-01-01")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-07-15", rows[0].Date)
}

func TestUpstreamAttrs_CRUDRoundTrip(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "重点站", BaseURL: "https://example.com", SK: "sk-test",
		Enabled: true, UserID: 7, StarMarked: true, SiteType: "sub2api",
	})
	require.NoError(t, err)
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.True(t, got.StarMarked)
	assert.Equal(t, "sub2api", got.SiteType)

	got.Name, got.SK, got.StarMarked, got.SiteType = "普通站", "", false, "rpa"
	require.NoError(t, s.UpdateUpstream(ctx, got))
	updated, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.False(t, updated.StarMarked)
	assert.Equal(t, "rpa", updated.SiteType)

	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "rpa", all[0].SiteType)
}

func TestUpstreamAttrs_DefaultAndUnknownTypeBecomeNewAPI(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	for _, typ := range []string{"", "unknown"} {
		id, err := s.CreateUpstream(ctx, UpstreamTarget{
			Name: "站-" + typ, BaseURL: "https://example.com", SK: "sk-test",
			Enabled: true, SiteType: typ,
		})
		require.NoError(t, err)
		got, err := s.GetUpstream(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "new-api", got.SiteType)
	}
}

// TestUpstreamAttrs_KimiTypePersisted 锁住 kimi 属于合法站点类型：若被 normalizeSiteType
// 降级成 new-api，采集会错误走 new-api 的 /api/user/self 而非 Kimi 官方接口。
func TestUpstreamAttrs_KimiTypePersisted(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "kimi 站", BaseURL: "https://platform.kimi.com", SK: "sk-kimi",
		Enabled: true, SiteType: "kimi",
	})
	require.NoError(t, err)

	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "kimi", got.SiteType)

	enabled, err := s.ListEnabledUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, "kimi", enabled[0].SiteType)
}

// TestUpstreamAttrs_TeamoTypePersisted 锁住 teamo 属于合法站点类型：若被 normalizeSiteType
// 降级成 new-api，采集会错误走 new-api 的 /api/user/self 而非 TeamoRouter 的
// /v1/billing/balance，且因鉴权头口径不同而静默取不到余额。
func TestUpstreamAttrs_TeamoTypePersisted(t *testing.T) {
	s := newConsumeTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "teamo 站", BaseURL: "https://teamorouter.cn", SK: "sk-teamo-xxx",
		Enabled: true, SiteType: "teamo",
	})
	require.NoError(t, err)

	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "teamo", got.SiteType)

	enabled, err := s.ListEnabledUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, "teamo", enabled[0].SiteType)
}
