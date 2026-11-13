package datasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseTinsuraBalance 锁定万数余额口径：取 available_balance_usd（已扣在途/预留），
// 缺失才回退 balance_usd。
//
// 核心回归是「两个余额字段不可混用」：balance_usd 是账面值，在有大额在途结算时显著高于
// 可用额，拿它做阈值判断会漏报低余额。另一处是字符串解析——实测响应形如 "0.000000000"，
// 用 float64 直解会 unmarshal 失败。
func TestParseTinsuraBalance(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantBal float64
		wantErr string
	}{
		{
			// 取自实测响应形态（7 字段全在）。available 低于 balance 时必须取 available。
			name:    "available 与 balance 并存时取 available",
			body:    `{"available_balance_usd":"12.340000000","balance_usd":"20.000000000","in_flight_usd":"5.000000000","low_balance":false,"low_balance_threshold_usd":"1.000000000","pending_settlement_usd":"2.660000000","reserved_usd":"0.000000000"}`,
			wantBal: 12.34,
		},
		{
			// 实测该 key 的真实返回：账户空仓。0 是合法业务态，不可当字段缺失。
			name:    "余额全零是合法业务态",
			body:    `{"available_balance_usd":"0.000000000","balance_usd":"0.000000000","in_flight_usd":"0.000000000","low_balance":false,"low_balance_threshold_usd":"0.000000000","pending_settlement_usd":"0.000000000","reserved_usd":"0.000000000"}`,
			wantBal: 0,
		},
		{
			name:    "available 缺失回退 balance_usd",
			body:    `{"balance_usd":"88.500000000","reserved_usd":"0.000000000"}`,
			wantBal: 88.5,
		},
		{
			// 欠费场景：负余额照常入库，由阈值告警去管，不在采集层拦。
			name:    "负余额（欠费）照常返回",
			body:    `{"available_balance_usd":"-3.250000000","balance_usd":"-3.250000000"}`,
			wantBal: -3.25,
		},
		{
			name:    "两个余额字段都缺失须报错",
			body:    `{"low_balance":false,"reserved_usd":"0.000000000"}`,
			wantErr: "no balance in response",
		},
		{
			name:    "余额非数字字符串须报错而非静默 0",
			body:    `{"available_balance_usd":"N/A"}`,
			wantErr: "parse available_balance_usd",
		},
		{
			name:    "超限幅余额须报错",
			body:    `{"available_balance_usd":"2000000000"}`,
			wantErr: "exceeds max",
		},
		{
			name:    "响应非 JSON 须报错",
			body:    `<html>502 Bad Gateway</html>`,
			wantErr: "parse response",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseTinsuraBalance([]byte(tc.body))
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tc.wantBal, got, 1e-9)
		})
	}
}

// TestQueryBalanceTinsuraRequest 锁定请求契约：路径拼接与 Bearer 鉴权头。
// 万数的管理密钥走 Authorization: Bearer（非 x-api-key，与 kiro 不同），走错头上游回 401。
func TestQueryBalanceTinsuraRequest(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.Write([]byte(`{"available_balance_usd":"7.500000000","balance_usd":"9.000000000"}`))
	}))
	defer srv.Close()

	// base_url 带尾斜杠：登记页粘贴地址常带，不能拼出双斜杠路径。
	bal, err := QueryBalanceTinsura(context.Background(), srv.URL+"/", "sk-prov-test", 0)
	require.NoError(t, err)
	assert.InDelta(t, 7.5, bal, 1e-9)
	assert.Equal(t, "/api/v1/balance", gotPath)
	assert.Equal(t, "Bearer sk-prov-test", gotAuth)
}

// TestQueryBalanceTinsuraErrors 锁定 HTTP 状态码分流：401/403 报鉴权失效（指向换 key），
// 其余非 2xx 报上游状态（指向站点故障）。两类错误的处置动作不同，不可混为一谈。
func TestQueryBalanceTinsuraErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr string
	}{
		{"管理密钥失效", http.StatusUnauthorized, "auth failed"},
		{"密钥权限不足", http.StatusForbidden, "auth failed"},
		{"上游故障", http.StatusBadGateway, "upstream status 502"},
		{"端点不存在（多半是 base_url 填错）", http.StatusNotFound, "upstream status 404"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			_, err := QueryBalanceTinsura(context.Background(), srv.URL, "sk-prov-test", 0)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

// TestSiteTypeTinsuraRoundTrip 锁定导出标签与回导还原的往返一致性。
// 导出的 xlsx 回导时若类型还原不回来，站点会静默降级成 new-api 口径采集。
func TestSiteTypeTinsuraRoundTrip(t *testing.T) {
	assert.Equal(t, "tinsura 万数", siteTypeLabel("tinsura"))
	assert.Equal(t, "tinsura", siteTypeCode(siteTypeLabel("tinsura")))
	assert.Equal(t, "tinsura", siteTypeCode("tinsura"))
	assert.Equal(t, "tinsura", siteTypeCode("万数"))
}
