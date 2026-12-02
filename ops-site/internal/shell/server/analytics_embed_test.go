package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

func verifyTestEmbedRedirect(t *testing.T, location, wantOrigin, wantPage, secret string) {
	t.Helper()
	u, err := url.Parse(location)
	require.NoError(t, err)
	assert.Equal(t, wantOrigin, u.Scheme+"://"+u.Host)
	assert.Equal(t, "1", u.Query().Get("embed"))
	assert.Equal(t, wantPage, u.Query().Get("page"))

	frag, err := url.ParseQuery(u.Fragment)
	require.NoError(t, err)
	ticket := frag.Get("skey")
	body, sig, ok := strings.Cut(ticket, ".")
	require.True(t, ok, "ticket should have body.sig")

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(analyticsEmbedAudience + "|" + body))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	assert.Equal(t, wantSig, sig)

	raw, err := base64.RawURLEncoding.DecodeString(body)
	require.NoError(t, err)
	var claims map[string]any
	require.NoError(t, json.Unmarshal(raw, &claims))
	assert.Equal(t, analyticsEmbedAudience, claims["aud"])
	assert.Equal(t, wantPage, claims["page"])
}

func TestAnalyticsEmbed_PerStationAndEnvFallback(t *testing.T) {
	s1Secret := "station-one-analytics-secret-1234567890"
	s2Secret := "station-two-analytics-secret-0987654321"
	envSecret := "global-env-analytics-secret-abcdef123456"

	reg := station.New([]station.Station{
		{ID: "s1", Name: "业务站一", BaseURL: "https://api1.example.com", SK: "sk-1", UID: 1, AnalyticsURL: "https://an1.example.com", AnalyticsSK: s1Secret},
		{ID: "s2", Name: "业务站二", BaseURL: "https://api2.example.com", SK: "sk-2", UID: 1},
		{ID: "s3", Name: "主站三", BaseURL: "https://api3.example.com", SK: "sk-3", UID: 1, AnalyticsURL: "https://an3.example.com", AnalyticsSK: s2Secret},
	}, "s2") // 默认站 s2 未配置分析站

	t.Setenv("OPS_ANALYTICS_EMBED_URL", "https://env-an.example.com")
	t.Setenv("OPS_ANALYTICS_EMBED_SKEY_SECRET", envSecret)

	mgr := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: mgr, AdminUser: "ops", AdminPass: "pw",
		Deps: shell.Deps{Stations: reg},
	})

	// 1. 显式指定已配站 s1 -> 签发 s1 的分析站 ticket
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/analytics/embed?page=rank&station=s1"))
	require.Equal(t, http.StatusSeeOther, rec.Code)
	verifyTestEmbedRedirect(t, rec.Header().Get("Location"), "https://an1.example.com", "rank", s1Secret)

	// 2. 显式指定未配站 s2 -> 返回 503，绝不串用 s1 或 env
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, authedReq(t, srv, "/analytics/embed?page=overview&station=s2"))
	assert.Equal(t, http.StatusServiceUnavailable, rec2.Code)

	// 3. 指定不存在的站 -> 404
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, authedReq(t, srv, "/analytics/embed?page=overview&station=missing"))
	assert.Equal(t, http.StatusNotFound, rec3.Code)

	// 4. 未传 station -> 默认站 s2 未配，自动选首个已配站 s1
	rec4 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec4, authedReq(t, srv, "/analytics/embed?page=bills"))
	require.Equal(t, http.StatusSeeOther, rec4.Code)
	verifyTestEmbedRedirect(t, rec4.Header().Get("Location"), "https://an1.example.com", "bills", s1Secret)

	// 5. 所有站都未配 -> 回退全局 env
	reg.Reload([]station.Station{{ID: "s2", Name: "业务站二", BaseURL: "https://api2.example.com", SK: "sk-2", UID: 1}}, "s2")
	rec5 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec5, authedReq(t, srv, "/analytics/embed?page=logs"))
	require.Equal(t, http.StatusSeeOther, rec5.Code)
	verifyTestEmbedRedirect(t, rec5.Header().Get("Location"), "https://env-an.example.com", "logs", envSecret)

	// 6. /api/stations 返回摘要，不泄露 SK 或分析站 URL/SK
	reg.Reload([]station.Station{
		{ID: "s1", Name: "业务站一", BaseURL: "https://api1.example.com", SK: "sk-1", UID: 1, AnalyticsURL: "https://an1.example.com", AnalyticsSK: s1Secret},
		{ID: "s2", Name: "业务站二", BaseURL: "https://api2.example.com", SK: "sk-2", UID: 1},
	}, "s1")
	stRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(stRec, authedReq(t, srv, "/api/stations"))
	require.Equal(t, http.StatusOK, stRec.Code)
	assert.NotContains(t, stRec.Body.String(), s1Secret)
	assert.NotContains(t, stRec.Body.String(), "an1.example.com")
	assert.NotContains(t, stRec.Body.String(), "sk-1")
	var stBody struct {
		Stations []struct {
			ID                  string `json:"id"`
			Name                string `json:"name"`
			IsDefault           bool   `json:"is_default"`
			AnalyticsConfigured bool   `json:"analytics_configured"`
		} `json:"stations"`
		AnalyticsEnvConfigured bool `json:"analytics_env_configured"`
	}
	require.NoError(t, json.Unmarshal(stRec.Body.Bytes(), &stBody))
	require.Len(t, stBody.Stations, 2)
	assert.True(t, stBody.Stations[0].IsDefault)
	assert.True(t, stBody.Stations[0].AnalyticsConfigured)
	assert.False(t, stBody.Stations[1].IsDefault)
	assert.False(t, stBody.Stations[1].AnalyticsConfigured)
	assert.True(t, stBody.AnalyticsEnvConfigured)
}

func TestAnalyticsEmbed_NonSuperAdminForbidden(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, err := st.ListRoles()
	require.NoError(t, err)
	require.NoError(t, st.CreateUser("reader", "secret123", roles[0].ID))

	reg := station.New([]station.Station{
		{ID: "s1", Name: "站1", BaseURL: "https://a.example.com", SK: "sk-1", UID: 1, AnalyticsURL: "https://an.example.com", AnalyticsSK: "station-one-analytics-secret-1234567890"},
	}, "s1")
	srv := New(Options{
		Auth: mgr, AdminUser: "root", AdminPass: "pw", Authz: st,
		Deps: shell.Deps{Stations: reg},
	})
	req := httptest.NewRequest(http.MethodGet, "/analytics/embed?page=overview&station=s1", nil)
	req.AddCookie(cookieFor(mgr, "reader"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}
