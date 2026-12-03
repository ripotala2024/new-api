package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
)

func TestDingTalkWebHandoffEstablishesCookie(t *testing.T) {
	upstreamMux := http.NewServeMux()
	upstreamMux.HandleFunc("/v1.0/oauth2/userAccessToken", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"accessToken": "access-token"})
	})
	upstreamMux.HandleFunc("/v1.0/contact/users/me", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"unionId": "union-1"})
	})
	upstream := httptest.NewServer(upstreamMux)
	defer upstream.Close()

	dingAuth, err := dingtalk.New(dingtalk.Config{
		ClientID:     "client",
		ClientSecret:  "secret",
		APIBaseURL:   upstream.URL,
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
