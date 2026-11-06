package datasourcestore

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpstreamSKEncryptedRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "up1", BaseURL: "https://u.com", SK: "sk-up", Threshold: 5, Enabled: true})
	require.NoError(t, err)
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "sk-up", got.SK) // 解密回原值

	// 库内不应存明文
	var raw []byte
	require.NoError(t, s.db.QueryRow(`SELECT sk_cipher FROM ds_upstream_targets WHERE id=?`, id).Scan(&raw))
	assert.NotContains(t, string(raw), "sk-up")
}

func TestUpdateUpstreamEmptySKKeepsOriginal(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, _ := s.CreateUpstream(ctx, UpstreamTarget{Name: "u", BaseURL: "b", SK: "orig", Enabled: true})
	require.NoError(t, s.UpdateUpstream(ctx, UpstreamTarget{ID: id, Name: "u2", BaseURL: "b", SK: "", Enabled: true}))
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "orig", got.SK)
	assert.Equal(t, "u2", got.Name)
}

// 前端编辑弹窗 base_url 留空表示"不修改"（与 SK 同构）。回归：更新时 base_url 为空必须保留库中原值，
// 而非清空——否则后续采集/测试连接会因 base_url 丢失而失败。
func TestUpdateUpstreamEmptyBaseURLKeepsOriginal(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "u", BaseURL: "https://orig.com", SK: "orig", Enabled: true})
	require.NoError(t, err)

	// 只换新 SK、base_url 留空：base_url 应保留，SK 应更新。
	require.NoError(t, s.UpdateUpstream(ctx, UpstreamTarget{ID: id, Name: "u2", BaseURL: "", SK: "new-sk", Enabled: true}))
	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "https://orig.com", got.BaseURL) // base_url 留空 => 保留原值
	assert.Equal(t, "new-sk", got.SK)

	// base_url 非空时正常覆盖。
	require.NoError(t, s.UpdateUpstream(ctx, UpstreamTarget{ID: id, Name: "u2", BaseURL: "https://changed.com", SK: "", Enabled: true}))
	got2, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "https://changed.com", got2.BaseURL)
	assert.Equal(t, "new-sk", got2.SK) // SK 留空保留
}

func TestUpstreamCRUDLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "站点A", BaseURL: "https://a.com", SK: "sk-a",
		Enabled: true, UserID: 1,
	})
	require.NoError(t, err)
	// 阈值/联系人不再随建站写入 targets 表，改走监控配置表。
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{
		TargetID: id, Threshold: 10, ContactType: "email", Contact: "a@x.com", InvoiceType: "none",
	}))

	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "站点A", got.Name)
	assert.Equal(t, "sk-a", got.SK)
	assert.True(t, got.Enabled)
	assert.Equal(t, int64(1), got.UserID)
	assert.Equal(t, 10.0, got.Threshold)
	assert.Equal(t, "email", got.ContactType)
	assert.Equal(t, "a@x.com", got.Contact)
	assert.Equal(t, "none", got.InvoiceType)

	err = s.UpdateUpstream(ctx, UpstreamTarget{
		ID: id, Name: "站点A2", BaseURL: "https://a2.com", SK: "sk-a2", Enabled: false,
	})
	require.NoError(t, err)
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: id, Threshold: 20}))

	got2, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "站点A2", got2.Name)
	assert.Equal(t, "sk-a2", got2.SK)
	assert.False(t, got2.Enabled)
	assert.Equal(t, 20.0, got2.Threshold)

	require.NoError(t, s.DeleteUpstream(ctx, id))
	_, err = s.GetUpstream(ctx, id)
	assert.Error(t, err)
}

func TestListEnabledAndAllUpstream(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id1, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "en", BaseURL: "u1", SK: "sk1", Enabled: true})
	require.NoError(t, err)
	_, err = s.CreateUpstream(ctx, UpstreamTarget{Name: "dis", BaseURL: "u2", SK: "sk2", Enabled: false})
	require.NoError(t, err)

	enabled, err := s.ListEnabledUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, id1, enabled[0].ID)
	assert.Equal(t, "sk1", enabled[0].SK)

	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

func TestUpstreamHistoryLifecycle(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "u", BaseURL: "b", SK: "sk", Enabled: true})
	require.NoError(t, err)

	require.NoError(t, s.InsertUpstreamHistory(ctx, UpstreamHistory{TargetID: id, Balance: 100, OK: true, CheckedAt: 1000}))
	require.NoError(t, s.InsertUpstreamHistory(ctx, UpstreamHistory{TargetID: id, Balance: 90, OK: true, CheckedAt: 2000}))
	require.NoError(t, s.InsertUpstreamHistory(ctx, UpstreamHistory{TargetID: id, Balance: 0, OK: false, ErrMsg: "timeout", CheckedAt: 1500}))

	pts, err := s.UpstreamHistorySince(ctx, id, 500)
	require.NoError(t, err)
	require.Len(t, pts, 2) // 失败点不计入
	assert.Equal(t, float64(100), pts[0].Balance)
	assert.Equal(t, float64(90), pts[1].Balance)

	last, ok, err := s.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, float64(90), last.Balance)

	n, err := s.PurgeUpstreamHistoryBefore(ctx, 1600)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n) // 1000、1500 两点被清

	remain, err := s.UpstreamHistorySince(ctx, id, 0)
	require.NoError(t, err)
	assert.Len(t, remain, 1)
}

func TestUpstreamDailyUpsertAndSince(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "u", BaseURL: "b", SK: "sk", Enabled: true})
	require.NoError(t, err)

	require.NoError(t, s.UpsertUpstreamDaily(ctx, id, "2026-01-01", 100, 90, 10, 0, 85))
	require.NoError(t, s.UpsertUpstreamDaily(ctx, id, "2026-01-02", 90, 80, 10, 0, 75))
	// 覆盖同一天
	require.NoError(t, s.UpsertUpstreamDaily(ctx, id, "2026-01-01", 100, 85, 15, 0, 80))

	rows, err := s.UpstreamDailySince(ctx, id, "2026-01-01")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, float64(85), rows[0].CloseBalance) // 已被覆盖
	assert.Equal(t, float64(15), rows[0].Consumed)
	assert.Equal(t, "2026-01-02", rows[1].Date)
}

func TestListUpstream_ThresholdFromConfigTable(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "t1", BaseURL: "https://a.internal", SK: "sk-x", Enabled: true})
	require.NoError(t, err)
	// 阈值/联系人不经建站写入，而是走 config 表。
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: id, Threshold: 15, ContactType: "微信", Contact: "wx1"}))

	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, 15.0, all[0].Threshold)
	assert.Equal(t, "微信", all[0].ContactType)
	assert.Equal(t, "wx1", all[0].Contact)

	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 15.0, got.Threshold)
}

func TestListUpstream_NoConfigMeansZeroThreshold(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "t2", BaseURL: "https://b.internal", SK: "sk-y", Enabled: true})
	require.NoError(t, err)
	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, 0.0, all[0].Threshold) // 无 config = 不告警
}

// TestUpstreamSiteTypeNormalization 锁定 site_type 白名单的落库语义：
// 已支持类型原样保留，未知类型（含拼写变体）兜底为 new-api。
// 新增类型若漏加白名单，站点会静默按 new-api 口径采集余额且界面无任何提示，故在 store 层直接锁。
func TestUpstreamSiteTypeNormalization(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	cases := []struct{ in, want string }{
		{"kiro", "kiro"},
		{"tinsura", "tinsura"},
		{"new-api", "new-api"},
		{"sub2api", "sub2api"},
		{"rpa", "rpa"},
		{"kimi", "kimi"},
		{"teamo", "teamo"},
		{"", "new-api"},
		{"KIRO", "new-api"},    // 大小写变体不在白名单，兜底
		{"unknown", "new-api"}, // 未知类型兜底
	}
	for i, c := range cases {
		id, err := s.CreateUpstream(ctx, UpstreamTarget{
			Name: fmt.Sprintf("site-%d", i), BaseURL: "https://x.com", SK: "sk-x", Enabled: true, SiteType: c.in,
		})
		require.NoError(t, err)
		got, err := s.GetUpstream(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, c.want, got.SiteType, "input %q", c.in)
	}
}

// TestUpstreamHistoryScrapedRoundTrip 验证页面直抓消耗字段写入 history 后可原样读回，
// 且 nil（未抓到）与有值（抓到）都能正确往返（回归 scraped_today/month/total 三列）。
func TestUpstreamHistoryScrapedRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{Name: "rpa1", BaseURL: "https://x.com", SK: "cloubic", Threshold: 5, Enabled: true, SiteType: "rpa"})
	require.NoError(t, err)

	today := 3.28
	week := 9.48
	total := 80003.96
	// today/week/total 有值，month 为 nil（模拟各站只抓到部分字段）。
	require.NoError(t, s.InsertUpstreamHistory(ctx, UpstreamHistory{
		TargetID: id, Balance: 127.83, OK: true, CheckedAt: 1000,
		ScrapedToday: &today, ScrapedWeek: &week, ScrapedTotal: &total,
	}))

	got, ok, err := s.UpstreamLastSuccess(ctx, id)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 127.83, got.Balance)
	require.NotNil(t, got.ScrapedToday)
	assert.Equal(t, today, *got.ScrapedToday)
	require.NotNil(t, got.ScrapedWeek)
	assert.Equal(t, week, *got.ScrapedWeek)
	require.NotNil(t, got.ScrapedTotal)
	assert.Equal(t, total, *got.ScrapedTotal)
	assert.Nil(t, got.ScrapedMonth) // 未抓到的字段读回为 nil
}
