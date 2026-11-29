package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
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
	configDir := t.TempDir()
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	start := func() *Server { return startCustomerAPIServer(t, configDir, dataDir, env) }
	call := callCustomerAPIServer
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

func TestCustomerAPIConfigLocks(t *testing.T) {
	enable := "1"
	origin := "https://locked.example.test"
	for _, tc := range []struct {
		name   string
		locked string
		key    string
		value  *string
	}{
		{name: "锁定旧开关时不能在线启用统一开关", locked: "ANALYTICS_SELF_RANKING_ENABLED", key: "ANALYTICS_CUSTOMER_API_ENABLED", value: &enable},
		{name: "锁定旧来源时不能在线修改共享来源", locked: "ANALYTICS_LOG_COMPAT_AUTH_ORIGIN", key: "ANALYTICS_CUSTOMER_API_AUTH_ORIGIN", value: &origin},
		{name: "锁定统一开关时不能清除旧开关", locked: "ANALYTICS_CUSTOMER_API_ENABLED", key: "ANALYTICS_LOG_COMPAT_ENABLED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := customerAPITestEnv()
			env["ANALYTICS_CONFIG_LOCKED"] = tc.locked
			c, err := readRuntimeConfig(t.TempDir(), runtimeTestLookup(env))
			require.NoError(t, err)
			_, err = c.candidate(0, map[string]*string{tc.key: tc.value}, nil)
			require.EqualError(t, err, "CONFIG_FIELD_LOCKED_OR_UNKNOWN")
		})
	}
}

func TestCustomerAPIConfigRestoreKeepsDeploymentLock(t *testing.T) {
	for _, tc := range []struct {
		name        string
		locked      string
		wantRanking bool
	}{
		{name: "未锁定时回退恢复旧版开关", wantRanking: true},
		{name: "锁定统一开关时旧版开关不生效", locked: "ANALYTICS_CUSTOMER_API_ENABLED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			env := customerAPITestEnv()
			// v1 模拟旧版本在 Portal 保存的个人排行开关，v2 已清除。
			seed, err := readRuntimeConfig(dir, runtimeTestLookup(env))
			require.NoError(t, err)
			require.NoError(t, seed.persist(seed.next(map[string]string{"ANALYTICS_SELF_RANKING_ENABLED": "1"})))
			require.NoError(t, seed.persist(seed.next(map[string]string{})))

			env["ANALYTICS_CONFIG_LOCKED"] = tc.locked
			c, err := readRuntimeConfig(dir, runtimeTestLookup(env))
			require.NoError(t, err)
			restore := uint64(1)
			values, err := c.candidate(2, nil, &restore)
			require.NoError(t, err)
			o, _, err := validateRuntimeValues(c.effective(values))
			require.NoError(t, err)
			assert.Equal(t, tc.wantRanking, o.SelfRanking.Enabled)
			assert.False(t, o.LogCompat.Enabled)
		})
	}
}

func TestCustomerAPIConfigLegacyRows(t *testing.T) {
	const (
		rankingSwitch = "ANALYTICS_SELF_RANKING_ENABLED"
		rankingOrigin = "ANALYTICS_SELF_RANKING_AUTH_ORIGIN"
		rankingFrom   = "ANALYTICS_SELF_RANKING_SOURCE_FROM"
		rankingLag    = "ANALYTICS_SELF_RANKING_MAX_LAG_SECONDS"
		logOrigin     = "ANALYTICS_LOG_COMPAT_AUTH_ORIGIN"
	)
	for _, tc := range []struct {
		name  string
		env   map[string]string
		saved map[string]string
		idle  bool
		want  map[string]string
	}{
		{name: "新部署不显示旧版字段", want: map[string]string{}},
		{name: "沿用旧部署时只读显示正在使用的接口", env: map[string]string{rankingSwitch: "1"}, want: map[string]string{rankingSwitch: "environment", rankingOrigin: "environment", rankingFrom: "environment", rankingLag: "default"}},
		{name: "旧版 Portal 值可见", saved: map[string]string{rankingSwitch: "1", rankingOrigin: "https://legacy-portal.example.test"}, want: map[string]string{rankingSwitch: "portal", rankingOrigin: "portal", rankingFrom: "environment", rankingLag: "default"}},
		{name: "统一开关已设置时仍可见待清除的旧值", saved: map[string]string{"ANALYTICS_CUSTOMER_API_ENABLED": "0", logOrigin: "https://legacy-portal.example.test"}, idle: true, want: map[string]string{logOrigin: "portal"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			env := customerAPITestEnv()
			for k, v := range tc.env {
				env[k] = v
			}
			if tc.saved != nil {
				seed, err := readRuntimeConfig(dir, runtimeTestLookup(env))
				require.NoError(t, err)
				require.NoError(t, seed.persist(seed.next(tc.saved)))
			}
			c, err := readRuntimeConfig(dir, runtimeTestLookup(env))
			require.NoError(t, err)
			got := map[string]string{}
			for _, row := range c.view()["fields"].([]runtimeFieldView) {
				if !row.Legacy {
					continue
				}
				got[row.Key] = row.Source
				assert.Equal(t, row.Source == "portal", row.Editable, "%s 只允许清除 Portal 旧值", row.Key)
				require.NotNil(t, row.ActiveValue)
				if tc.idle {
					assert.Empty(t, *row.ActiveValue, "%s 在统一开关已设置时并未使用", row.Key)
				}
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCustomerAPIConfigLegacyPortalValuesCanBeCleared(t *testing.T) {
	dir := t.TempDir()
	env := customerAPITestEnv()
	seed, err := readRuntimeConfig(dir, runtimeTestLookup(env))
	require.NoError(t, err)
	require.NoError(t, seed.persist(seed.next(map[string]string{
		"ANALYTICS_SELF_RANKING_ENABLED":     "1",
		"ANALYTICS_SELF_RANKING_AUTH_ORIGIN": "https://legacy-portal.example.test",
	})))
	c, err := readRuntimeConfig(dir, runtimeTestLookup(env))
	require.NoError(t, err)

	other := "https://other.example.test"
	_, err = c.candidate(1, map[string]*string{"ANALYTICS_SELF_RANKING_AUTH_ORIGIN": &other}, nil)
	require.EqualError(t, err, "CONFIG_FIELD_LEGACY_READONLY", "新取值只能写入共享字段")
	values, err := c.candidate(1, map[string]*string{"ANALYTICS_SELF_RANKING_ENABLED": nil, "ANALYTICS_SELF_RANKING_AUTH_ORIGIN": nil}, nil)
	require.NoError(t, err)
	assert.Empty(t, values)
	o, _, err := validateRuntimeValues(c.effective(values))
	require.NoError(t, err)
	assert.False(t, o.SelfRanking.Enabled, "清除旧 Portal 值后回到部署默认")
	require.NoError(t, c.persist(c.next(values)))

	restarted, err := readRuntimeConfig(dir, runtimeTestLookup(env))
	require.NoError(t, err)
	for _, row := range restarted.view()["fields"].([]runtimeFieldView) {
		assert.False(t, row.Legacy, "%s 清除并重启后不应再显示", row.Key)
	}
}

func TestCustomerAPIConfigPreviewShowsInterfaceStates(t *testing.T) {
	const shared = "https://shared.example.test"
	enabled := func(origin, from string) string {
		return "启用 · 鉴权 " + origin + " · 起点 " + from + " · 最大延迟 300 秒"
	}
	for _, tc := range []struct {
		name    string
		saved   map[string]string
		changes string
		want    map[string][2]string
	}{
		{name: "未配置改为关闭不产生有效变化", changes: `{"ANALYTICS_CUSTOMER_API_ENABLED":"0"}`, want: map[string][2]string{}},
		{name: "统一启用列出两个接口", changes: `{"ANALYTICS_CUSTOMER_API_ENABLED":"1","ANALYTICS_CUSTOMER_API_AUTH_ORIGIN":"` + shared + `","ANALYTICS_CUSTOMER_API_SOURCE_FROM":"2024-01-02"}`, want: map[string][2]string{
			"ANALYTICS_CUSTOMER_API_ENABLED":     {"0", "1"},
			"ANALYTICS_CUSTOMER_API_AUTH_ORIGIN": {"", shared},
			"ANALYTICS_CUSTOMER_API_SOURCE_FROM": {"", "2024-01-02"},
			"customer_api.ranking":               {"关闭", enabled(shared, "2024-01-02")},
			"customer_api.log_detail":            {"关闭", enabled(shared, "2024-01-02")},
		}},
		{name: "恢复未配置时提示旧版值重新生效", saved: map[string]string{
			"ANALYTICS_CUSTOMER_API_ENABLED":     "1",
			"ANALYTICS_CUSTOMER_API_AUTH_ORIGIN": shared,
			"ANALYTICS_CUSTOMER_API_SOURCE_FROM": "2024-01-02",
			"ANALYTICS_SELF_RANKING_ENABLED":     "1",
		}, changes: `{"ANALYTICS_CUSTOMER_API_ENABLED":null}`, want: map[string][2]string{
			"ANALYTICS_CUSTOMER_API_ENABLED": {"1", ""},
			"customer_api.ranking":           {enabled(shared, "2024-01-02"), enabled("https://ranking.example.test", "2024-01-01")},
			"customer_api.log_detail":        {enabled(shared, "2024-01-02"), "关闭"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := customerAPITestEnv()
			configDir := t.TempDir()
			dataDir, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			version := 0
			if tc.saved != nil {
				seed, err := readRuntimeConfig(configDir, runtimeTestLookup(env))
				require.NoError(t, err)
				require.NoError(t, seed.persist(seed.next(tc.saved)))
				version = 1
			}
			srv := startCustomerAPIServer(t, configDir, dataDir, env)
			body := `{"expected_version":` + strconv.Itoa(version) + `,"changes":` + tc.changes + `}`
			w := callCustomerAPIServer(srv, http.MethodPost, "/api/analytics/v1/admin/config/preview", body)
			require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
			var preview struct {
				ActiveChanges []runtimeConfigDiff `json:"active_changes"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &preview))
			got := map[string][2]string{}
			for _, d := range preview.ActiveChanges {
				got[d.Key] = [2]string{d.From, d.To}
			}
			assert.Equal(t, tc.want, got)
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

// 每次调用都从同一配置目录重新读取，等同于重启分析站。
func startCustomerAPIServer(t *testing.T, configDir, dataDir string, env map[string]string) *Server {
	t.Helper()
	runtime, err := readRuntimeConfig(configDir, runtimeTestLookup(env))
	require.NoError(t, err)
	options, cfg, err := validateRuntimeValues(runtime.active)
	require.NoError(t, err)
	options.Runtime = runtime
	store, err := NewStore(dataDir, cfg.DuckDBMemoryMB, 0)
	require.NoError(t, err)
	client := redis.NewClient(&redis.Options{MaxRetries: -1, Dialer: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("Redis not needed for this fixture")
	}})
	t.Cleanup(func() { _ = client.Close() })
	srv, err := NewServer(options, store, NewSyncer(store, options.Source, cfg, options.HistoryDays), &ResultCache{client: client}, fstest.MapFS{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, srv.billService.Close(context.Background())) })
	return srv
}

func callCustomerAPIServer(srv *Server, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Analytics-Action", "1")
	r.AddCookie(&http.Cookie{Name: "analytics_session", Value: srv.session()})
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}
