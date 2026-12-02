package errmon

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateConfig 锁定配置边界：两项全 0 表示关闭；只填一项或越界一律拒绝。
func TestValidateConfig(t *testing.T) {
	cases := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{"全 0 关闭", Config{}, false},
		{"最小合法值", Config{RealertWindowMin: 1, RealertMinLogs: 1}, false},
		{"最大合法值", Config{RealertWindowMin: 1440, RealertMinLogs: 100000}, false},
		{"只填窗口", Config{RealertWindowMin: 30}, true},
		{"只填条数", Config{RealertMinLogs: 50}, true},
		{"窗口超上限", Config{RealertWindowMin: 1441, RealertMinLogs: 1}, true},
		{"条数超上限", Config{RealertWindowMin: 30, RealertMinLogs: 100001}, true},
		{"负数", Config{RealertWindowMin: -1, RealertMinLogs: 10}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateConfig(tc.cfg)
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestConfigDefaultsToDisabled 验证从未保存过配置时再次告警为关闭，保持只告警一次的原行为。
func TestConfigDefaultsToDisabled(t *testing.T) {
	s := newTestStore(t)
	cfg, err := s.GetConfig(context.Background())
	require.NoError(t, err)
	assert.False(t, cfg.RealertEnabled())
}

// TestConfigAPIRoundTrip 验证配置接口：非法值 400 且不落库；合法值保存后可读回，并记录操作人。
func TestConfigAPIRoundTrip(t *testing.T) {
	s := newTestStore(t)
	mux := newTestServer(t, s)

	code, _ := doJSON(t, mux, http.MethodPut, "/api/config", `{"realert_window_min":30}`)
	assert.Equal(t, http.StatusBadRequest, code, "只填一项应拒绝")
	cfg, err := s.GetConfig(context.Background())
	require.NoError(t, err)
	assert.False(t, cfg.RealertEnabled(), "非法请求不应落库")

	code, _ = doJSON(t, mux, http.MethodPut, "/api/config",
		`{"realert_window_min":30,"realert_min_logs":50,"operator":"ops"}`)
	require.Equal(t, http.StatusOK, code)

	code, out := doJSON(t, mux, http.MethodGet, "/api/config", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 30, out["realert_window_min"])
	assert.EqualValues(t, 50, out["realert_min_logs"])
	assert.Equal(t, "ops", out["updated_by"])

	// 两项改回 0 即关闭。
	code, _ = doJSON(t, mux, http.MethodPut, "/api/config",
		`{"realert_window_min":0,"realert_min_logs":0}`)
	require.Equal(t, http.StatusOK, code)
	cfg, err = s.GetConfig(context.Background())
	require.NoError(t, err)
	assert.False(t, cfg.RealertEnabled())

	// 单独保存保留期与单独保存再次告警阈值互不覆盖。
	code, _ = doJSON(t, mux, http.MethodPut, "/api/config", `{"retention_days":21}`)
	require.Equal(t, http.StatusOK, code)
	code, _ = doJSON(t, mux, http.MethodPut, "/api/config", `{"realert_window_min":15,"realert_min_logs":20}`)
	require.Equal(t, http.StatusOK, code)
	code, out = doJSON(t, mux, http.MethodGet, "/api/config", "")
	require.Equal(t, http.StatusOK, code)
	assert.EqualValues(t, 21, out["retention_days"])
	assert.EqualValues(t, 15, out["realert_window_min"])
	assert.EqualValues(t, 20, out["realert_min_logs"])
}
