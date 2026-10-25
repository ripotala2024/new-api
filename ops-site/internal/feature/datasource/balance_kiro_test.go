package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestQueryBalanceKiro 锁定号池余额汇总口径：累加聚合面板给出的非 null 坑位 remaining。
//
// 这里的核心回归是「数据源必须是聚合面板而非单实例」：号池是 haproxy + 10 个 kiro-rs
// 实例的架构，打单实例的 /api/admin/credentials 只能看到一个坑位，实测北美站那条路径
// 会汇总出 0 而面板实际有 13206.40。
func TestQueryBalanceKiro(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantBal float64
		wantErr string
	}{
		{
			// 取自北美站实测响应形态：10 坑位中 2 个有可用凭据。
			name:    "多坑位累加，null 坑位跳过",
			body:    `{"balances":{"0":null,"1":null,"2":{"remaining":3254.71,"usageLimit":10000,"usagePercentage":67.45},"3":{"remaining":9951.69,"usageLimit":10000,"usagePercentage":0.48},"4":null,"5":null,"6":null,"7":null,"8":null,"9":null}}`,
			wantBal: 13206.40,
		},
		{
			name:    "单坑位有额度",
			body:    `{"balances":{"0":{"remaining":4933.95,"usageLimit":10000,"usagePercentage":50.66},"1":null}}`,
			wantBal: 4933.95,
		},
		{
			name:    "坑位余额恰为 0 是合法业务态，须计入而非当 null 跳过",
			body:    `{"balances":{"0":{"remaining":0,"usageLimit":10000,"usagePercentage":100},"1":null}}`,
			wantBal: 0,
		},
		{
			name:    "部分坑位额度耗尽，与有额度坑位一并累加",
			body:    `{"balances":{"0":{"remaining":0,"usageLimit":10000},"1":{"remaining":500.5,"usageLimit":10000}}}`,
			wantBal: 500.5,
		},
		{
			// 实测正价号池（us-t-kiro）即此态：6 个凭据全不可用，面板 10 坑位全 null。
			// 此时返回 0 会让告警指向「该充值」，而真实问题是号池不可用，故须报错。
			name:    "全部坑位无可用凭据须报错，不可静默返回 0",
			body:    `{"balances":{"0":null,"1":null,"2":null,"3":null,"4":null,"5":null,"6":null,"7":null,"8":null,"9":null}}`,
			wantErr: "均无可用凭据",
		},
		{
			name:    "balances 字段缺失（多半是 base_url 指向了单实例）",
			body:    `{"title":"自建东京号池"}`,
			wantErr: "no balances in response",
		},
		{
			name:    "balances 为空对象",
			body:    `{"balances":{}}`,
			wantErr: "均无可用凭据",
		},
		{
			name:    "汇总超限幅拦截",
			body:    `{"balances":{"0":{"remaining":1e9,"usageLimit":1e9}}}`,
			wantErr: "exceeds max",
		},
		{
			name:    "非法 JSON",
			body:    `not-json`,
			wantErr: "parse response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotAuth = r.URL.Path, r.Header.Get("x-api-key")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			bal, err := QueryBalanceKiro(context.Background(), srv.URL+"/", "kiro-admin-key", 0)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Zero(t, bal, "报错时余额必须为零值，避免调用方误用")
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.wantBal, bal, 1e-9)
			assert.Equal(t, kiroSlotBalancesPath, gotPath, "须查聚合面板，不得打单实例 admin 接口")
			assert.Equal(t, "kiro-admin-key", gotAuth, "须用 x-api-key 头鉴权")
		})
	}
}

// TestQueryBalanceKiro_AuthFailure 验证 401 被判定为鉴权失败（而非笼统的上游错误），
// 让运维能从告警文案直接看出是 API Key 配错，不必翻日志。
func TestQueryBalanceKiro_AuthFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	bal, err := QueryBalanceKiro(context.Background(), srv.URL, "wrong-key", 0)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth failed")
	assert.Zero(t, bal)
}

// TestPollJob_QueryBalanceRoutesKiro 验证 site_type=kiro 路由到号池聚合面板，
// 且消耗字段留 nil——面板只给额度余额，不给账户级消耗，填入会让累计消耗失真。
func TestPollJob_QueryBalanceRoutesKiro(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"balances":{"0":{"remaining":123.5,"usageLimit":10000},"1":null}}`))
	}))
	defer srv.Close()

	// queryFn 注入哨兵：若被调用说明分发错了分支（kiro 被当成 new-api）。
	j := &PollJob{queryFn: func(context.Context, string, string, int64) (float64, error) {
		t.Fatal("kiro 不得回落到通用 queryFn（new-api 口径）")
		return 0, nil
	}}

	snap, err := j.queryBalance(context.Background(), datasourcestore.UpstreamTarget{
		SiteType: "kiro", BaseURL: srv.URL, SK: "kiro-admin-key",
	})
	require.NoError(t, err)
	assert.InDelta(t, 123.5, snap.Balance, 1e-9)
	assert.Equal(t, kiroSlotBalancesPath, gotPath)
	assert.Nil(t, snap.Today, "面板不给账户级消耗，须留 nil 交展示层推算")
	assert.Nil(t, snap.Week)
	assert.Nil(t, snap.Month)
	assert.Nil(t, snap.Total)
}

// TestKiroSiteTypeImportExportRoundTrip 验证导出的可读标签能回导还原为 kiro 类型码。
// 导出→回导是运维实际用的批量维护路径，标签与码对不上会把站点类型静默降级成 new-api。
func TestKiroSiteTypeImportExportRoundTrip(t *testing.T) {
	assert.Equal(t, "kiro 号池", siteTypeLabel("kiro"))
	assert.Equal(t, "kiro", siteTypeCode(siteTypeLabel("kiro")))
	assert.Equal(t, "kiro", siteTypeCode("kiro"))
}
