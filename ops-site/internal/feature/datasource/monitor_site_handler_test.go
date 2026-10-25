package datasource

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// newMonitorSiteTestHandler 构造带隔离内存库的 handler。
// 不复用 newDSStore —— 它用 cache=shared，同包内所有测试共享一个库，
// 而本组测试断言「全量列表」内容，串库会读到别的测试插的行。
func newMonitorSiteTestHandler(t *testing.T) *monitorSiteHandler {
	t.Helper()
	return newMonitorSiteHandler(newLinkedTestStore(t))
}

// postMonitorSite 发一次 Create 请求，返回响应记录器。
func postMonitorSite(t *testing.T, h *monitorSiteHandler, row datasourcestore.MonitorSite) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(row)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.Create(rec, httptest.NewRequest(http.MethodPost, "/api/monitor-sites", bytes.NewReader(body)))
	return rec
}

func listMonitorSites(t *testing.T, h *monitorSiteHandler) []datasourcestore.MonitorSite {
	t.Helper()
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/monitor-sites", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var resp struct {
		Sites []datasourcestore.MonitorSite `json:"sites"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&resp))
	return resp.Sites
}

func TestMonitorSiteCreateThenList(t *testing.T) {
	h := newMonitorSiteTestHandler(t)

	rec := postMonitorSite(t, h, datasourcestore.MonitorSite{
		Name: "模型智力", URL: "https://cctest.example.com", Note: "外部测评", Sort: 1, Enabled: true,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	sites := listMonitorSites(t, h)
	require.Len(t, sites, 1)
	assert.Equal(t, "模型智力", sites[0].Name)
	assert.Equal(t, "https://cctest.example.com", sites[0].URL)
	assert.True(t, sites[0].Enabled)
}

// 空表必须回 []（非 null）：前端 Array.isArray(j.sites) 判定与分段条渲染都依赖它。
func TestMonitorSiteListEmptyIsJSONArray(t *testing.T) {
	h := newMonitorSiteTestHandler(t)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/monitor-sites", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"sites":[]`)
}

// URL 要被 iframe 直接内嵌，写错 scheme 的后果是手机上一片空白，故保存时就拦。
func TestMonitorSiteURLValidation(t *testing.T) {
	h := newMonitorSiteTestHandler(t)
	cases := []struct {
		name string
		url  string
		want int
	}{
		{"https 外部站", "https://cctest.example.com", http.StatusOK},
		{"http 内网 IP 带端口", "http://10.1.2.3:8080/check", http.StatusOK},
		{"缺 scheme 的裸域名", "cctest.example.com", http.StatusBadRequest},
		{"缺 host", "https://", http.StatusBadRequest},
		{"非 http 协议", "ftp://10.1.2.3", http.StatusBadRequest},
		{"javascript 伪协议", "javascript:alert(1)", http.StatusBadRequest},
		{"空串", "", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := postMonitorSite(t, h, datasourcestore.MonitorSite{Name: "检测", URL: c.url, Enabled: true})
			assert.Equal(t, c.want, rec.Code, rec.Body.String())
		})
	}
}

// Name 直接当分段条标签用，过长会在 390px 下截断成不可读的省略号。
func TestMonitorSiteNameValidation(t *testing.T) {
	h := newMonitorSiteTestHandler(t)

	rec := postMonitorSite(t, h, datasourcestore.MonitorSite{Name: "", URL: "http://10.0.0.1", Enabled: true})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "名称必填")

	rec = postMonitorSite(t, h, datasourcestore.MonitorSite{Name: "   ", URL: "http://10.0.0.1", Enabled: true})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "纯空白等同空名")

	rec = postMonitorSite(t, h, datasourcestore.MonitorSite{
		Name: strings.Repeat("长", maxMonitorSiteNameLen), URL: "http://10.0.0.1", Enabled: true,
	})
	assert.Equal(t, http.StatusOK, rec.Code, "正好到上限应放行")

	rec = postMonitorSite(t, h, datasourcestore.MonitorSite{
		Name: strings.Repeat("长", maxMonitorSiteNameLen+1), URL: "http://10.0.0.1", Enabled: true,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code, "超上限一个字就该拒")

	// 长度按 rune 算而非 byte：8 个汉字是 24 字节，按字节算会把合法名字误拒。
	sites := listMonitorSites(t, h)
	require.Len(t, sites, 1)
	assert.Equal(t, maxMonitorSiteNameLen, len([]rune(sites[0].Name)))
}

func TestMonitorSiteUpdateAndDelete(t *testing.T) {
	h := newMonitorSiteTestHandler(t)
	require.Equal(t, http.StatusOK, postMonitorSite(t, h,
		datasourcestore.MonitorSite{Name: "智力", URL: "https://a.example.com", Enabled: true}).Code)
	sites := listMonitorSites(t, h)
	require.Len(t, sites, 1)

	row := sites[0]
	row.Name, row.Enabled, row.URL = "可用性", false, "http://10.9.9.9:3000"
	body, err := json.Marshal(row)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/api/monitor-sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	after := listMonitorSites(t, h)
	require.Len(t, after, 1)
	assert.Equal(t, "可用性", after[0].Name)
	assert.False(t, after[0].Enabled)
	assert.Equal(t, "http://10.9.9.9:3000", after[0].URL)

	rec = httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete,
		"/api/monitor-sites?id="+strconv.FormatInt(row.ID, 10), nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, listMonitorSites(t, h))
}

// 不存在的 id 必须回 404 而非静默 200——否则前端提示「已保存」但数据没落。
func TestMonitorSiteUpdateMissingReturns404(t *testing.T) {
	h := newMonitorSiteTestHandler(t)
	body, err := json.Marshal(datasourcestore.MonitorSite{ID: 4242, Name: "幽灵", URL: "http://10.0.0.1"})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/api/monitor-sites", bytes.NewReader(body)))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// 更新同样走校验：不能靠先建合法行、再 PUT 一个非法 URL 绕过内嵌保护。
func TestMonitorSiteUpdateRevalidates(t *testing.T) {
	h := newMonitorSiteTestHandler(t)
	require.Equal(t, http.StatusOK, postMonitorSite(t, h,
		datasourcestore.MonitorSite{Name: "智力", URL: "https://a.example.com", Enabled: true}).Code)
	row := listMonitorSites(t, h)[0]
	row.URL = "javascript:alert(1)"
	body, err := json.Marshal(row)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/api/monitor-sites", bytes.NewReader(body)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	after := listMonitorSites(t, h)
	require.Len(t, after, 1)
	assert.Equal(t, "https://a.example.com", after[0].URL, "校验失败不得落库")
}

func TestMonitorSiteDeleteBadID(t *testing.T) {
	h := newMonitorSiteTestHandler(t)
	rec := httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, "/api/monitor-sites?id=abc", nil))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
