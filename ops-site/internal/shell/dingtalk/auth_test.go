package dingtalk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoginAndVerify(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.0/oauth2/accessToken", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
				t.Errorf("method=%s, want POST", r.Method)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["appKey"] != "client" || body["appSecret"] != "secret" {
			t.Error("invalid enterprise app credentials request")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "access-token", "expireIn": 7200})
	})
	mux.HandleFunc("/topapi/v2/user/getuserinfo", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("access_token"); got != "access-token" {
			t.Errorf("access token=%q, want access-token", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "result": map[string]string{"userid": "user-1", "unionid": "union-1"}})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	a, err := New(Config{
		ClientID:     "client",
		ClientSecret:  "secret",
		APIBaseURL: ts.URL, UserInfoBaseURL: ts.URL,
		SessionKey:   []byte("0123456789abcdef0123456789abcdef"),
		UserMap:      map[string]string{"union-1": "ops"},
		SessionTTL:   time.Hour,
		HTTPClient:   ts.Client(),
	})
	require.NoError(t, err)

	result, err := a.Login(context.Background(), "one-time-code")
	require.NoError(t, err)
	require.Equal(t, "ops", result.Username)
	require.NotEmpty(t, result.Token)

	req := httptest.NewRequest(http.MethodGet, "/api/dingtalk/miniapp/bootstrap", nil)
	req.Header.Set("Authorization", "Bearer "+result.Token)
	user, ok := a.VerifyRequest(req)
	require.True(t, ok)
	require.Equal(t, "ops", user)
}

func TestWebHandoffIsSingleUse(t *testing.T) {
	a, err := New(Config{
		ClientID:     "client",
		ClientSecret:  "secret",
		SessionKey:   []byte("0123456789abcdef0123456789abcdef"),
		UserMap:      map[string]string{"union-1": "ops"},
		HTTPClient:   http.DefaultClient,
	})
	require.NoError(t, err)

	token := a.sign("ops", "union-1", time.Now().Add(time.Hour))
	code, ok := a.CreateWebHandoff(token)
	require.True(t, ok)
	username, ok := a.ConsumeWebHandoff(code)
	require.True(t, ok)
	require.Equal(t, "ops", username)

	_, ok = a.ConsumeWebHandoff(code)
	require.False(t, ok)
}

func TestUnmappedUserIsRejected(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1.0/oauth2/accessToken", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "access-token", "expireIn": 7200})
	})
	mux.HandleFunc("/topapi/v2/user/getuserinfo", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "result": map[string]string{"userid": "unknown"}})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	a, err := New(Config{
		ClientID:     "client",
		ClientSecret:  "secret",
		APIBaseURL: ts.URL, UserInfoBaseURL: ts.URL,
		SessionKey:   []byte("0123456789abcdef0123456789abcdef"),
		UserMap:      map[string]string{"union-1": "ops"},
		HTTPClient:   ts.Client(),
	})
	require.NoError(t, err)

	_, err = a.Login(context.Background(), "one-time-code")
	require.ErrorIs(t, err, ErrUnmappedUser)
}
