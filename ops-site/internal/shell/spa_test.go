package shell

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 迁移为原生 React 的页面，旧地址（书签、钉钉告警链接）必须落到 SPA 外壳的同一页面。
// hash 与 SPA 的 routeHash 同为 encodeURIComponent 语义，SPA 用 decodeURIComponent 还原。
func TestRedirectToAppKeepsPathAndQueryInHash(t *testing.T) {
	cases := []struct {
		target string
		want   string
	}{
		{"/f/errmon/", "/app/#%2Ff%2Ferrmon%2F"},
		{"/f/errmon/detail?event=12", "/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent=12"},
		{"/f/datasource/monitor", "/app/#%2Ff%2Fdatasource%2Fmonitor"},
		{"/f/userbalance/?station=a%20b&x=1", "/app/#%2Ff%2Fuserbalance%2F%3Fstation=a%2520b&x=1"},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			RedirectToApp(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))

			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
		})
	}
}
