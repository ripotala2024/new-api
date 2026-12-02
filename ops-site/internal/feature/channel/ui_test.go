package channel

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// muxRouter 复刻外壳 server.muxRouter 的前缀拼接（method+" "+prefix+pattern），
// 用真 ServeMux 验证页面重定向与 API 路由的匹配行为。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页（web/src/features/channel）：
// 旧地址必须 302 重定向到外壳对应路由，且不吞掉 /f/channel/api/* 接口。
func TestMountRedirectsPageToApp(t *testing.T) {
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/channel"}, shell.Deps{
		Upstream: func(string) upstream.Upstream { return nil },
	})

	cases := []struct {
		target string
		want   string
	}{
		{"/f/channel/", "/app/#%2Ff%2Fchannel%2F"},
		{"/f/channel/?station=cn", "/app/#%2Ff%2Fchannel%2F%3Fstation=cn"},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))

			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		})
	}

	// API 仍由 channel handler 处理（无上游时回 502 invalid_station，而非被 GET / 重定向吞掉）。
	apiRec := httptest.NewRecorder()
	mux.ServeHTTP(apiRec, httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=cn", nil))
	require.Equal(t, http.StatusBadGateway, apiRec.Code)
	assert.Contains(t, apiRec.Body.String(), "invalid_station")
}
