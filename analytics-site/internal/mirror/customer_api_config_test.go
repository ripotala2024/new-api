package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomerAPIConfigLifecycle(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/user/self", r.URL.Path)
		assert.Empty(t, r.Header.Get("Cookie"), "Portal 会话不能替代 New API 凭据")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "message": "New API authentication required"})
	}))
	t.Cleanup(upstream.Close)
	env := customerAPITestEnv()
	client := redis.NewClient(&redis.Options{MaxRetries: -1, Dialer: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("Redis not needed for this fixture")
	}})
	t.Cleanup(func() { _ = client.Close() })
	configDir := t.TempDir()
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	start := func() *Server {
		t.Helper()
		runtime, err := readRuntimeConfig(configDir, runtimeTestLookup(env))
		require.NoError(t, err)
		options, cfg, err := validateRuntimeValues(runtime.active)
		require.NoError(t, err)
		options.Runtime = runtime
		store, err := NewStore(dataDir, cfg.DuckDBMemoryMB, 0)
		require.NoError(t, err)
		srv, err := NewServer(options, store, NewSyncer(store, options.Source, cfg, options.HistoryDays), &ResultCache{client: client}, fstest.MapFS{})
		require.NoError(t, err)
		t.Cleanup(srv.billService.Close)
		return srv
	}
	call := func(srv *Server, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Analytics-Action", "1")
		r.AddCookie(&http.Cookie{Name: "analytics_session", Value: srv.session()})
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	checkAvailability := func(srv *Server, want bool) {
		t.Helper()
		w := call(srv, http.MethodGet, "/api/analytics/v1/status", "")
		require.Equal(t, http.StatusOK, w.Code)
		var state struct {
			Available *bool `json:"customer_api_available"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
		require.NotNil(t, state.Available)
		assert.Equal(t, want, *state.Available)
		wantCode := http.StatusNotFound
		if want {
			wantCode = http.StatusUnauthorized
		}
		for _, path := range []string{"/api/log/self/ranking?scope=model", "/api/log/?request_id=fixture"} {
			w := call(srv, http.MethodGet, path, "")
			assert.Equal(t, wantCode, w.Code, "%s: %s", path, w.Body.String())
		}
	}

	srv := start()
	const configPath = "/api/analytics/v1/admin/config"
	w := call(srv, http.MethodGet, configPath, "")
	require.Equal(t, http.StatusOK, w.Code)
	var view struct {
		Fields []struct {
			Key, Group, Kind string
			Value            string
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	var switches []string
	for _, f := range view.Fields {
		if f.Group == "api" && f.Kind == "choice" {
			switches = append(switches, f.Key)
			assert.Equal(t, "0", f.Value, "默认关闭")
		}
	}
	require.Equal(t, []string{"ANALYTICS_CUSTOMER_API_ENABLED"}, switches)
	checkAvailability(srv, false)

	change, err := json.Marshal(map[string]any{"expected_version": 0, "confirm": true, "changes": map[string]string{
		"ANALYTICS_CUSTOMER_API_ENABLED":     "1",
		"ANALYTICS_CUSTOMER_API_AUTH_ORIGIN": upstream.URL,
		"ANALYTICS_CUSTOMER_API_SOURCE_FROM": "2024-01-01",
	}})
	require.NoError(t, err)
	w = call(srv, http.MethodPut, configPath, string(change))
	require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
	assert.Contains(t, w.Body.String(), `"restart_required":true`)
	checkAvailability(srv, false)

	srv = start()
	checkAvailability(srv, true)
	w = call(srv, http.MethodPut, configPath, `{"expected_version":1,"confirm":true,"changes":{"ANALYTICS_CUSTOMER_API_ENABLED":"0"}}`)
	require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
	assert.Contains(t, w.Body.String(), `"restart_required":true`)
	checkAvailability(srv, true)
	checkAvailability(start(), false)
}

func TestCustomerAPIConfigCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings map[string]string
		rank     bool
		log      bool
		wantErr  string
	}{
		{name: "默认关闭"},
		{name: "只保留旧个人排行", settings: map[string]string{"ANALYTICS_SELF_RANKING_ENABLED": "1"}, rank: true},
		{name: "只保留旧日志兼容", settings: map[string]string{"ANALYTICS_LOG_COMPAT_ENABLED": "1"}, log: true},
		{name: "统一启用", settings: map[string]string{"ANALYTICS_CUSTOMER_API_ENABLED": "1"}, rank: true, log: true},
		{name: "统一关闭覆盖旧开关", settings: map[string]string{"ANALYTICS_CUSTOMER_API_ENABLED": "0", "ANALYTICS_SELF_RANKING_ENABLED": "1", "ANALYTICS_LOG_COMPAT_ENABLED": "1"}},
		{name: "不能代替个人排行验收", settings: map[string]string{"ANALYTICS_CUSTOMER_API_ENABLED": "1", "ANALYTICS_SELF_RANKING_ACK": ""}, wantErr: "self ranking requires explicit"},
		{name: "不能代替日志脱敏验收", settings: map[string]string{"ANALYTICS_CUSTOMER_API_ENABLED": "1", "ANALYTICS_LOG_COMPAT_ACK": ""}, wantErr: "log compatibility requires explicit"},
		{name: "不能在演示模式开启", settings: map[string]string{"ANALYTICS_CUSTOMER_API_ENABLED": "1", "ANALYTICS_MODE": "demo"}, wantErr: "self ranking requires explicit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := customerAPITestEnv()
			env["ANALYTICS_CUSTOMER_API_AUTH_ORIGIN"] = "https://single-source.example.test"
			env["ANALYTICS_CUSTOMER_API_SOURCE_FROM"] = "2024-01-02"
			env["ANALYTICS_CUSTOMER_API_MAX_LAG_SECONDS"] = "480"
			for k, v := range tc.settings {
				env[k] = v
			}
			o, err := readOptionsFrom(valueGetter(env))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.rank, o.SelfRanking.Enabled)
			require.Equal(t, tc.log, o.LogCompat.Enabled)
			if env["ANALYTICS_CUSTOMER_API_ENABLED"] == "" && (tc.rank || tc.log) {
				cfg, err := readRuntimeConfig(t.TempDir(), runtimeTestLookup(env))
				require.NoError(t, err)
				fields := map[string]runtimeFieldView{}
				for _, field := range cfg.view()["fields"].([]runtimeFieldView) {
					fields[field.Key] = field
				}
				switchField := fields["ANALYTICS_CUSTOMER_API_ENABLED"]
				require.NotNil(t, switchField.Value)
				assert.Empty(t, *switchField.Value, "沿用旧接口不等同于统一启用，仍应能显式选择启用")
				origin := fields["ANALYTICS_CUSTOMER_API_AUTH_ORIGIN"]
				require.NotNil(t, origin.Value)
				require.NotNil(t, origin.ActiveValue)
				assert.Equal(t, "https://single-source.example.test", *origin.Value)
				assert.Empty(t, *origin.ActiveValue, "旧接口不应显示一个并未使用的共享鉴权来源")
			}
			if tc.rank && tc.log {
				for _, cfg := range []SelfRankingConfig{o.SelfRanking, o.LogCompat.Auth} {
					assert.Equal(t, "https://single-source.example.test", cfg.AuthOrigin)
					assert.Equal(t, "2024-01-02", time.Unix(cfg.SourceFrom, 0).In(cfg.Location).Format(time.DateOnly))
					assert.Equal(t, 480, cfg.MaxLagSeconds)
				}
			}
		})
	}
}

func customerAPITestEnv() map[string]string {
	env := runtimeTestEnv("")
	env["ANALYTICS_MODE"] = "mirror"
	env["ANALYTICS_MIRROR_ACK"] = "isolated-readonly"
	env["ANALYTICS_MIRROR_PG_DSN"] = "postgres://fixture@127.0.0.1:1/fixture?sslmode=disable"
	env["ANALYTICS_LOCAL_SITE"] = "fixture"
	env["ANALYTICS_SELF_RANKING_ACK"] = "isolated-compatibility-test"
	env["ANALYTICS_SELF_RANKING_AUTH_ORIGIN"] = "https://ranking.example.test"
	env["ANALYTICS_SELF_RANKING_SOURCE_FROM"] = "2024-01-01"
	env["ANALYTICS_LOG_COMPAT_ACK"] = "isolated-redacted-compatibility-test"
	env["ANALYTICS_LOG_COMPAT_AUTH_ORIGIN"] = "https://logs.example.test"
	env["ANALYTICS_LOG_COMPAT_SOURCE_FROM"] = "2024-01-01"
	return env
}
