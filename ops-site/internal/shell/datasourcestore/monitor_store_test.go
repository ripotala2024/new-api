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
