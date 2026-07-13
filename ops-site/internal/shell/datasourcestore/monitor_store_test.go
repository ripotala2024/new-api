package datasourcestore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackfillMonitorConfig_CopiesLegacyColumns(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// 直接插一条带旧监控列的 target（绕过 CreateUpstream 以模拟迁移前数据）。
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name,base_url,sk_cipher,sk_nonce,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type)
		 VALUES('t1','https://a.internal',x'00',x'00',12.5,1,0,7,'微信','wxid_x','在线')`)
	require.NoError(t, err)

	require.NoError(t, s.BackfillMonitorConfig(ctx))

	cfg, err := s.GetMonitorConfig(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 12.5, cfg.Threshold)
	assert.Equal(t, "微信", cfg.ContactType)
	assert.Equal(t, "wxid_x", cfg.Contact)
	assert.Equal(t, "在线", cfg.InvoiceType)
}

func TestBackfillMonitorConfig_IdempotentNoOverwrite(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name,base_url,sk_cipher,sk_nonce,threshold,enabled,created_at,user_id,contact_type,contact,invoice_type)
		 VALUES('t1','https://a.internal',x'00',x'00',5,1,0,0,'','','')`)
	require.NoError(t, err)
	require.NoError(t, s.BackfillMonitorConfig(ctx))
	// 用户在监控页改了阈值。
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{TargetID: 1, Threshold: 99}))
	// 再次回填不得覆盖已改配置。
	require.NoError(t, s.BackfillMonitorConfig(ctx))
	cfg, err := s.GetMonitorConfig(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 99.0, cfg.Threshold)
}

func TestMonitorConfig_UpsertGetRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{
		TargetID: 42, Threshold: 8.5, ContactType: "钉钉", Contact: "u123", InvoiceType: "月结",
	}))
	got, err := s.GetMonitorConfig(ctx, 42)
	require.NoError(t, err)
	assert.Equal(t, int64(42), got.TargetID)
	assert.Equal(t, 8.5, got.Threshold)
	assert.Equal(t, "钉钉", got.ContactType)
	assert.Equal(t, "u123", got.Contact)
	assert.Equal(t, "月结", got.InvoiceType)
}

func TestMonitorConfig_UpsertUpdatesExisting(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// 第一次写入
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{
		TargetID: 3, Threshold: 1.0, ContactType: "微信", Contact: "wxid", InvoiceType: "按量",
	}))
	// 更新为新值
	require.NoError(t, s.UpsertMonitorConfig(ctx, MonitorConfig{
		TargetID: 3, Threshold: 3.0, ContactType: "邮件", Contact: "admin@test.com", InvoiceType: "月结",
	}))
	got, err := s.GetMonitorConfig(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, 3.0, got.Threshold)
	assert.Equal(t, "邮件", got.ContactType)
}

func TestGetMonitorConfig_MissingReturnsZero(t *testing.T) {
	s := newTestStore(t)
	got, err := s.GetMonitorConfig(context.Background(), 999)
	require.NoError(t, err)
	assert.Equal(t, MonitorConfig{TargetID: 999}, got)
	assert.Equal(t, 0.0, got.Threshold)
}
