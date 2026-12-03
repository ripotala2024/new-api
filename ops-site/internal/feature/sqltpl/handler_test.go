package sqltpl

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestHandler(baseURL string) *Handler {
	reg := station.New([]station.Station{
		{ID: "cn", Name: "国内站", BaseURL: baseURL, SK: "sk-cn"},
	}, "cn")
	up := func(id string) upstream.Upstream {
		st, _ := reg.Get(id)
		return upstream.NewClient(st.ID, st.BaseURL, st.SK, st.UID, nil)
	}
	return New(reg, up)
}

func TestListPassesThrough(t *testing.T) {
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sql/templates" {
			t.Errorf("path=%s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"name":"channels_list_all"}]}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/list?station=cn", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "channels_list_all") {
		t.Errorf("body not passed through: %s", rec.Body.String())
	}
}

func TestToggleProxiesToMain(t *testing.T) {
	var gotMethod, gotPath string
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.Toggle(rec, httptest.NewRequest(http.MethodPatch, "/api/toggle?station=cn&name=channels_list_all", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if gotMethod != http.MethodPatch || gotPath != "/api/sql/templates/channels_list_all/toggle" {
		t.Errorf("got %s %s", gotMethod, gotPath)
	}
}

func TestUpstream5xxMapsTo502(t *testing.T) {
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/list?station=cn", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code=%d, want 502", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"station":"cn"`) || !strings.Contains(body, `"code":"500"`) {
		t.Errorf("error not normalized: %s", body)
	}
}

func TestStationFallbackToDefault(t *testing.T) {
	var hit bool
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit = true
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	// 不带 station 参数，应回退默认站 cn
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/list", nil))
	if rec.Code != http.StatusOK || !hit {
		t.Fatalf("code=%d hit=%v, want 200/true", rec.Code, hit)
	}
}

func TestQueryProxiesRawSQL(t *testing.T) {
	var gotPath string
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id"],"rows":[[1]],"row_count":1}}`))
	}))
	defer main.Close()

	h := newTestHandler(main.URL)
	rec := httptest.NewRecorder()
	h.Query(rec, httptest.NewRequest(http.MethodPost, "/api/query",
		strings.NewReader(`{"sql":"SELECT id FROM users","station":"cn","max_rows":50}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotPath != "/api/sql/query" {
		t.Errorf("upstream path=%s", gotPath)
	}
	if !strings.Contains(rec.Body.String(), `"row_count":1`) {
		t.Errorf("body=%s", rec.Body.String())
	}
}

type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页（web/src/features/sqltpl），
// 旧地址必须重定向到外壳并保留查询串。
func TestMountRedirectsPageToApp(t *testing.T) {
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer main.Close()

	reg := station.New([]station.Station{
		{ID: "cn", Name: "国内站", BaseURL: main.URL, SK: "sk-cn"},
	}, "cn")
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/sqltpl"}, shell.Deps{
		Stations: reg,
		Upstream: func(id string) upstream.Upstream {
			st, _ := reg.Get(id)
			return upstream.NewClient(st.ID, st.BaseURL, st.SK, st.UID, nil)
		},
	})

	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/f/sqltpl/", "/app/#%2Ff%2Fsqltpl%2F"},
		{"/f/sqltpl/?station=cn", "/app/#%2Ff%2Fsqltpl%2F%3Fstation=cn"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
		})
	}

	apiRec := httptest.NewRecorder()
	mux.ServeHTTP(apiRec, httptest.NewRequest(http.MethodGet, "/f/sqltpl/api/list?station=cn", nil))
	require.Equal(t, http.StatusOK, apiRec.Code)
	assert.Contains(t, apiRec.Body.String(), `"data"`)

	assert.Equal(t, "sqltpl", f.ID())
	assert.Equal(t, "SQL 模板", f.Title())
	assert.Nil(t, f.Jobs())
	assert.Nil(t, f.Migrations())
}
