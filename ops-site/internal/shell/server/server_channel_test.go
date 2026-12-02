package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/channel"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

// TestChannelFeatureMounted 验证 channel feature 被挂载且 /f/channel/ 经外壳重定向至 SPA 原生页。
func TestChannelFeatureMounted(t *testing.T) {
	srv := newTestServer([]shell.Feature{channel.NewFeature()})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/f/channel/", nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{
		Name:  auth.CookieName,
		Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour)),
	})
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/app/#%2Ff%2Fchannel%2F", resp.Header.Get("Location"))
}
