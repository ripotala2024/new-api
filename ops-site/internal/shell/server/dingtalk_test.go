package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
)

func TestDingTalkWebHandoffEstablishesCookie(t *testing.T) {
	upstreamMux := http.NewServeMux()
	upstreamMux.HandleFunc("/v1.0/oauth2/accessToken", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "access-token", "expireIn": 7200})
	})
	upstreamMux.HandleFunc("/topapi/v2/user/getuserinfo", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "result": map[string]string{"userid": "user-1", "unionid": "union-1"}})
	})
	upstream := httptest.NewServer(upstreamMux)
	defer upstream.Close()

	dingAuth, err := dingtalk.New(dingtalk.Config{
		ClientID:     "client",
		ClientSecret:  "secret",
		APIBaseURL: upstream.URL, UserInfoBaseURL: upstream.URL,
		SessionKey:   []byte("0123456789abcdef0123456789abcdef"),
		UserMap:      map[string]string{"union-1": "ops"},
		HTTPClient:   upstream.Client(),
	})
	require.NoError(t, err)
	login, err := dingAuth.Login(context.Background(), "one-time-code")
	require.NoError(t, err)

	web := New(Options{
		Auth:        auth.New([]byte("0123456789abcdef0123456789abcdef")),
		AdminUser:   "ops",
		AdminPass:   "pw",
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
		DingTalk:    dingAuth,
	})
	server := httptest.NewServer(web.Handler())
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL+"/api/dingtalk/miniapp/web-session", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	resp, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var session struct {
		Path string `json:"path"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&session))
	require.True(t, strings.HasPrefix(session.Path, "/api/dingtalk/miniapp/web-login?code="))

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err = client.Get(server.URL + session.Path)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Equal(t, "/app/", resp.Header.Get("Location"))
	require.NotEmpty(t, resp.Header.Get("Set-Cookie"))

	resp, err = client.Get(server.URL + session.Path)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestDingTalkMiniappFineGrainedNavigation(t *testing.T) {
	store, mgr := newGateFixture(t)
	role, err := store.CreateRole("mobile-reader", []authz.Perm{
		{FeatureID: "latmon", Level: authz.LevelRead},
		{FeatureID: "userbalance", Level: authz.LevelRead},
	})
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("mobile", "secret123", role))
	upstreamMux := http.NewServeMux()
	upstreamMux.HandleFunc("/v1.0/oauth2/accessToken", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "access-token", "expireIn": 7200})
	})
	upstreamMux.HandleFunc("/topapi/v2/user/getuserinfo", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "result": map[string]string{"userid": "user-1", "unionid": "union-1"}})
	})
	upstream := httptest.NewServer(upstreamMux)
	defer upstream.Close()
	ding, err := dingtalk.New(dingtalk.Config{
		ClientID: "client", ClientSecret: "secret", APIBaseURL: upstream.URL, UserInfoBaseURL: upstream.URL,
		SessionKey: []byte("0123456789abcdef0123456789abcdef"),
		UserMap: map[string]string{"union-1": "mobile"}, HTTPClient: upstream.Client(),
	})
	require.NoError(t, err)
	login, err := ding.Login(context.Background(), "code")
	require.NoError(t, err)
	srv := New(Options{Auth: mgr, AdminUser: "root", Authz: store, DingTalk: ding,
		AllFeatures: []shell.Feature{gateFeature{id: "errmon"}, gateFeature{id: "latmon"}, gateFeature{id: "userbalance"}},
	})
	do := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Ops-Miniapp", "1")
		req.Header.Set("Authorization", "Bearer "+token)
		// An unrelated existing WebView cookie must not replace the native identity.
		req.AddCookie(cookieFor(mgr, "root"))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	expired := do("/f/latmon/api/x", "invalid")
	require.Equal(t, http.StatusUnauthorized, expired.Code)
	require.Empty(t, expired.Header().Get("Location"))
	require.Contains(t, expired.Header().Get("Content-Type"), "application/json")
	require.Equal(t, http.StatusForbidden, do("/f/errmon/api/x", login.Token).Code)
	require.Equal(t, http.StatusOK, do("/f/latmon/api/x", login.Token).Code)

	rec := do("/api/dingtalk/miniapp/bootstrap", login.Token)
	require.Equal(t, http.StatusOK, rec.Code)
	var boot struct {
		User map[string]string `json:"user"`
		Features []navItem `json:"features"`
		Perms map[string]string `json:"perms"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &boot))
	require.Equal(t, "mobile", boot.User["username"])
	require.Equal(t, authz.LevelRead, boot.Perms["latmon"])
	require.Empty(t, boot.Perms["errmon"])
	require.Len(t, boot.Features, 2)
	require.Equal(t, "/f/latmon/", boot.Features[0].Path)

	for _, target := range []string{"https://evil.example", "//evil.example", "/f/errmon/", "/f/latmon/api/x"} {
		require.Equal(t, http.StatusForbidden, do("/api/dingtalk/miniapp/web-session?target="+url.QueryEscape(target), login.Token).Code)
	}
	target := "/f/latmon/?event=42"
	rec = do("/api/dingtalk/miniapp/web-session?target="+url.QueryEscape(target), login.Token)
	require.Equal(t, http.StatusOK, rec.Code)
	var session map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &session))
	req := httptest.NewRequest(http.MethodGet, session["path"]+"&target=https://evil.example", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "/app/#"+url.PathEscape(target), rec.Header().Get("Location"))
	require.NotEmpty(t, rec.Header().Get("Set-Cookie"))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}
