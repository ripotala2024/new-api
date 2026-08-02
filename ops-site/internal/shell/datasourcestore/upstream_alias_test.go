package datasourcestore

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// strPtr 便于在表测试里构造 *string 字面量。
func strPtr(s string) *string { return &s }

// TestCreateUpstream_AliasRoundTrip 验证建站时别名落库并可回读；未提供别名（nil）落空串。
func TestCreateUpstream_AliasRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	withAlias, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "供应商甲", BaseURL: "https://a.example.com", SK: "sk-a", Alias: strPtr("渠道A"),
	})
	require.NoError(t, err)
	noAlias, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "供应商乙", BaseURL: "https://b.example.com", SK: "sk-b",
	})
	require.NoError(t, err)

	got, err := s.GetUpstream(ctx, withAlias)
	require.NoError(t, err)
	assert.Equal(t, "渠道A", got.AliasOrEmpty())
	assert.Equal(t, "供应商甲", got.Name, "别名不得篡改真实站点名")

	got2, err := s.GetUpstream(ctx, noAlias)
	require.NoError(t, err)
	assert.Equal(t, "", got2.AliasOrEmpty())
}

// TestUpdateUpstream_AliasPointerSemantics 是别名写语义的核心契约：
// nil=保留原值（供只切开关等局部更新）、""=清除、非空=覆盖。
func TestUpdateUpstream_AliasPointerSemantics(t *testing.T) {
	cases := []struct {
		name  string
		given *string
		want  string
	}{
		{name: "nil 保留原别名", given: nil, want: "渠道A"},
		{name: "空串清除别名", given: strPtr(""), want: ""},
		{name: "非空覆盖别名", given: strPtr("渠道B"), want: "渠道B"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newTestStore(t)
			ctx := context.Background()
			id, err := s.CreateUpstream(ctx, UpstreamTarget{
				Name: "供应商甲", BaseURL: "https://a.example.com", SK: "sk-a", Alias: strPtr("渠道A"),
			})
			require.NoError(t, err)

			require.NoError(t, s.UpdateUpstream(ctx, UpstreamTarget{
				ID: id, Name: "供应商甲", Enabled: true, Alias: c.given,
			}))

			got, err := s.GetUpstream(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, c.want, got.AliasOrEmpty())
		})
	}
}

// TestListUpstream_ReadsAlias 验证两个列表读路径都回读别名（监控页与采集 job 均依赖）。
func TestListUpstream_ReadsAlias(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	_, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "供应商甲", BaseURL: "https://a.example.com", SK: "sk-a",
		Enabled: true, Alias: strPtr("渠道A"),
	})
	require.NoError(t, err)

	all, err := s.ListAllUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "渠道A", all[0].AliasOrEmpty())

	enabled, err := s.ListEnabledUpstream(ctx)
	require.NoError(t, err)
	require.Len(t, enabled, 1)
	assert.Equal(t, "渠道A", enabled[0].AliasOrEmpty())
}

// TestAliasMigrationOnLegacyDB 验证旧库（无 alias 列 + 已有数据）跑迁移后可正常读写：
// 存量行别名为空（监控页回退显示真实名），且能后续设上别名。
func TestAliasMigrationOnLegacyDB(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	// 旧库形态：只有 alias 之前的列。
	_, err = db.Exec(`CREATE TABLE ds_upstream_targets (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL, base_url TEXT NOT NULL,
		sk_cipher BLOB NOT NULL, sk_nonce BLOB NOT NULL,
		threshold REAL NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0,
		contact_type TEXT NOT NULL DEFAULT '', contact TEXT NOT NULL DEFAULT '',
		invoice_type TEXT NOT NULL DEFAULT '')`)
	require.NoError(t, err)
	require.NoError(t, ApplyMigrations(db))
	s, err := New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	ctx := context.Background()
	id, err := s.CreateUpstream(ctx, UpstreamTarget{
		Name: "legacy", BaseURL: "https://legacy.example.com", SK: "sk-l", Enabled: true,
	})
	require.NoError(t, err)

	got, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "", got.AliasOrEmpty(), "升级后未设别名的站点应回退真实名")

	require.NoError(t, s.UpdateUpstream(ctx, UpstreamTarget{
		ID: id, Name: "legacy", Enabled: true, Alias: strPtr("渠道L"),
	}))
	got2, err := s.GetUpstream(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "渠道L", got2.AliasOrEmpty())
}
