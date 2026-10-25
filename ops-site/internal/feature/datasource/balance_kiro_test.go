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

// kiroStubServer 起一个假号池 Admin API，按路径返回两份响应体，并回传收到的鉴权头。
func kiroStubServer(t *testing.T, credsBody, balBody string, status int) (*httptest.Server, *string) {
	t.Helper()
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("x-api-key")
		w.Header().Set("Content-Type", "application/json")
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"type":"authentication_error"}}`))
			return
		}
		switch r.URL.Path {
		case kiroCredentialsPath:
			_, _ = w.Write([]byte(credsBody))
		case kiroCachedBalancePath:
			_, _ = w.Write([]byte(balBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &gotAuth
}

// TestQueryBalanceKiro 锁定号池余额汇总口径：只累加「未禁用且未冷却」坑位的 remaining。
// 这是本功能的核心业务不变量——禁用/冷却号计入会掩盖号池可用性下滑，而阈值告警正是为抓它。
func TestQueryBalanceKiro(t *testing.T) {
	tests := []struct {
		name      string
		credsBody string
		balBody   string
		wantBal   float64
		wantErr   string
	}{
		{
			name:      "三坑全可用，余额累加",
			credsBody: `{"total":3,"available":3,"credentials":[{"id":1,"disabled":false},{"id":2,"disabled":false},{"id":3,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":100.5,"ttlSecs":1800},{"id":2,"remaining":50.25,"ttlSecs":600},{"id":3,"remaining":9.25,"ttlSecs":86400}]}`,
			wantBal:   160.0,
		},
		{
			name:      "禁用坑位的余额不计入",
			credsBody: `{"credentials":[{"id":1,"disabled":false},{"id":2,"disabled":true}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":100,"ttlSecs":1800},{"id":2,"remaining":900,"ttlSecs":1800}]}`,
			wantBal:   100,
		},
		{
			name:      "冷却中坑位的余额不计入",
			credsBody: `{"credentials":[{"id":1,"disabled":false},{"id":2,"disabled":false,"cooldown":{"reason":"rate_limit","remainingMs":60000,"triggerCount":2}}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":100,"ttlSecs":1800},{"id":2,"remaining":900,"ttlSecs":1800}]}`,
			wantBal:   100,
		},
		{
			name:      "可用坑位数为 0 返回 0，是合法业务态须让阈值告警触发",
			credsBody: `{"credentials":[{"id":1,"disabled":true},{"id":2,"disabled":false,"cooldown":{"reason":"quota_exhausted"}}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":500,"ttlSecs":1800},{"id":2,"remaining":500,"ttlSecs":1800}]}`,
			wantBal:   0,
		},
		{
			name:      "号池空（无坑位）返回 0",
			credsBody: `{"total":0,"available":0,"credentials":[]}`,
			balBody:   `{"balances":[]}`,
			wantBal:   0,
		},
		{
			// 上游对未初始化缓存填 remaining=0 + ttlSecs=0，与「余额真为 0」同形，
			// 全未初始化时必须报错而非返回 0，否则号池刚重启就误报低余额告警。
			name:      "可用坑位缓存全未初始化须报错",
			credsBody: `{"credentials":[{"id":1,"disabled":false},{"id":2,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":0,"ttlSecs":0},{"id":2,"remaining":0,"ttlSecs":0}]}`,
			wantErr:   "均未初始化",
		},
		{
			name:      "部分坑位缓存未初始化，只累加可信值",
			credsBody: `{"credentials":[{"id":1,"disabled":false},{"id":2,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":77,"ttlSecs":1800},{"id":2,"remaining":0,"ttlSecs":0}]}`,
			wantBal:   77,
		},
		{
			name:      "坑位在余额响应中缺失时跳过，不当 0 累加",
			credsBody: `{"credentials":[{"id":1,"disabled":false},{"id":9,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":42,"ttlSecs":1800}]}`,
			wantBal:   42,
		},
		{
			name:      "余额缓存含已删除坑位时不计入",
			credsBody: `{"credentials":[{"id":1,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":30,"ttlSecs":1800},{"id":99,"remaining":9999,"ttlSecs":1800}]}`,
			wantBal:   30,
		},
		{
			name:      "单坑余额恰为 0 是合法业务态",
			credsBody: `{"credentials":[{"id":1,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":0,"ttlSecs":86400}]}`,
			wantBal:   0,
		},
		{
			name:      "汇总超限幅拦截",
			credsBody: `{"credentials":[{"id":1,"disabled":false}]}`,
			balBody:   `{"balances":[{"id":1,"remaining":1e9,"ttlSecs":1800}]}`,
			wantErr:   "exceeds max",
		},
		{
			name:      "坑位列表响应非法 JSON",
			credsBody: `not-json`,
			balBody:   `{"balances":[]}`,
			wantErr:   "坑位列表",
		},
		{
			name:      "余额响应非法 JSON",
			credsBody: `{"credentials":[{"id":1,"disabled":false}]}`,
			balBody:   `not-json`,
			wantErr:   "坑位余额",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, gotAuth := kiroStubServer(t, tc.credsBody, tc.balBody, http.StatusOK)

			bal, err := QueryBalanceKiro(context.Background(), srv.URL+"/", "kiro-admin-key", 0)

			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Zero(t, bal, "报错时余额必须为零值，避免调用方误用")
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.wantBal, bal, 1e-9)
			assert.Equal(t, "kiro-admin-key", *gotAuth, "须用 x-api-key 头鉴权")
		})
	}
}

// TestQueryBalanceKiro_AuthFailure 验证 401 被判定为鉴权失败（而非笼统的上游错误），
// 让运维能从告警文案直接看出是 adminApiKey 配错，不必翻日志。
func TestQueryBalanceKiro_AuthFailure(t *testing.T) {
	srv, _ := kiroStubServer(t, "", "", http.StatusUnauthorized)

	bal, err := QueryBalanceKiro(context.Background(), srv.URL, "wrong-key", 0)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "auth failed")
	assert.Zero(t, bal)
}

// TestPollJob_QueryBalanceRoutesKiro 验证 site_type=kiro 路由到号池 Admin API，
// 且消耗字段留 nil——号池只给额度余额，不给账户级消耗，填入会让累计消耗失真。
func TestPollJob_QueryBalanceRoutesKiro(t *testing.T) {
	var hitPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitPaths = append(hitPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case kiroCredentialsPath:
			_, _ = w.Write([]byte(`{"credentials":[{"id":1,"disabled":false}]}`))
		default:
			_, _ = w.Write([]byte(`{"balances":[{"id":1,"remaining":123.5,"ttlSecs":1800}]}`))
		}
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
	assert.Equal(t, []string{kiroCredentialsPath, kiroCachedBalancePath}, hitPaths,
		"须批量取缓存余额，不得逐号实时查")
	assert.Nil(t, snap.Today, "号池不给账户级消耗，须留 nil 交展示层推算")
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
