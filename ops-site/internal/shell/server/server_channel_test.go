package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/channel"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

// TestChannelFeatureMounted 验证 channel feature 在 OPS_FEATURES 含 channel 时
// 被挂载、内嵌 UI 路由 /f/channel/ 可达（全链路：注册→外壳→Feature→内嵌 UI）。
func TestChannelFeatureMounted(t *testing.T) {
	srv := newTestServer([]string{"channel"}, []shell.Feature{channel.NewFeature()})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/f/channel/", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName,
		Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/f/channel/ status = %d", resp.StatusCode)
	}
	body := make([]byte, 512)
	n, _ := resp.Body.Read(body)
	if !strings.Contains(string(body[:n]), "渠道管理") {
		t.Error("channel UI not served")
	}
}
