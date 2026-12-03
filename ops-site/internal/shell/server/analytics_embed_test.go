package server

import (
	"encoding/json"
	"io"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newMockAnalyticsClient(fn func(*http.Request) (*http.Response, error)) *http.Client {
	return &http.Client{Transport: roundTripFunc(fn)}
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestAnalyticsEmbed_V2PerStationAndEnvFallback(t *testing.T) {
	reg := station.New([]station.Station{
		{ID: "s1", Name: "业务站一", BaseURL: "https://api1.example.com", SK: "sk-admin-station-1", UID: 11, AnalyticsURL: "https://an1.example.com"},
		{ID: "s2", Name: "业务站二", BaseURL: "https://api2.example.com", SK: "sk-admin-station-2", UID: 22},
		{ID: "s3", Name: "主站三", BaseURL: "https://api3.example.com", SK: "sk-admin-station-3", UID: 33, AnalyticsURL: "https://an3.example.com"},
	}, "s2") // 默认站 s2 未配置分析站

	t.Setenv("OPS_ANALYTICS_EMBED_URL", "https://env-an.example.com")
	t.Setenv("OPS_SITE_BASE_URL", "https://ops.example.com")

	var captured []struct {
		URL    string
		Auth   string
		UID    string
		Action string
		Page   string
		Parent string
	}
	mockClient := newMockAnalyticsClient(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Page         string `json:"page"`
			ParentOrigin string `json:"parent_origin"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		captured = append(captured, struct {
			URL    string
			Auth   string
			UID    string
			Action string
			Page   string
			Parent string
		}{
			URL:    r.URL.String(),
			Auth:   r.Header.Get("Authorization"),
			UID:    r.Header.Get("New-Api-User"),
			Action: r.Header.Get("X-Analytics-Action"),
			Page:   body.Page,
			Parent: body.ParentOrigin,
		})
		return jsonResponse(http.StatusOK, `{"frame":"framebody01234567.framesig890","ticket":"ticketbody0123456.ticketsig890"}`), nil
	})

	mgr := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: mgr, AdminUser: "ops", AdminPass: "pw",
		Deps: shell.Deps{Stations: reg},
	})
	srv.analyticsClient = mockClient

	// 1. 显式指定已配站 s1 -> 复用 s1 管理员 SK/UID 向 an1 换票，303 带 frame 与 fragment skey
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/analytics/embed?page=rank&station=s1"))
	require.Equal(t, http.StatusSeeOther, rec.Code)
	u, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "https://an1.example.com", u.Scheme+"://"+u.Host)
	assert.Equal(t, "1", u.Query().Get("embed"))
	assert.Equal(t, "rank", u.Query().Get("page"))
	assert.Equal(t, "framebody01234567.framesig890", u.Query().Get("frame"))
	assert.Equal(t, "skey=ticketbody0123456.ticketsig890", u.Fragment)

	require.Len(t, captured, 1)
	assert.Equal(t, "https://an1.example.com/api/analytics/v1/embed/ticket", captured[0].URL)
	assert.Equal(t, "Bearer sk-admin-station-1", captured[0].Auth)
	assert.Equal(t, "11", captured[0].UID)
	assert.Equal(t, "1", captured[0].Action)
	assert.Equal(t, "rank", captured[0].Page)
	assert.Equal(t, "https://ops.example.com", captured[0].Parent)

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
	srv.Handler().ServeHTTP(rec4, authedReq(t, srv, "/analytics/embed?page=overview"))
	require.Equal(t, http.StatusSeeOther, rec4.Code)
	assert.Equal(t, "https://an1.example.com/api/analytics/v1/embed/ticket", captured[len(captured)-1].URL)

	// 5. 所有站都未配 -> 回退全局 OPS_ANALYTICS_EMBED_URL + 默认站管理员凭据
	reg.Reload([]station.Station{{ID: "s2", Name: "业务站二", BaseURL: "https://api2.example.com", SK: "sk-admin-station-2", UID: 22}}, "s2")
	rec5 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec5, authedReq(t, srv, "/analytics/embed?page=logs"))
	require.Equal(t, http.StatusSeeOther, rec5.Code)
	last := captured[len(captured)-1]
	assert.Equal(t, "https://env-an.example.com/api/analytics/v1/embed/ticket", last.URL)
	assert.Equal(t, "Bearer sk-admin-station-2", last.Auth)
	assert.Equal(t, "22", last.UID)

	// 6. /api/stations 返回摘要，不泄露 SK 或分析站 URL
	reg.Reload([]station.Station{
		{ID: "s1", Name: "业务站一", BaseURL: "https://api1.example.com", SK: "sk-admin-station-1", UID: 11, AnalyticsURL: "https://an1.example.com"},
		{ID: "s2", Name: "业务站二", BaseURL: "https://api2.example.com", SK: "sk-admin-station-2", UID: 22},
	}, "s1")
	stRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(stRec, authedReq(t, srv, "/api/stations"))
	require.Equal(t, http.StatusOK, stRec.Code)
	assert.NotContains(t, stRec.Body.String(), "sk-admin-station-1")
	assert.NotContains(t, stRec.Body.String(), "an1.example.com")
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

func TestAnalyticsEmbed_UpstreamErrorPageExplainsCause(t *testing.T) {
	reg := station.New([]station.Station{
		{ID: "s1", Name: "智源业务站", BaseURL: "https://api1.example.com", SK: "sk-secret-never-leak", UID: 1, AnalyticsURL: "https://an1.example.com"},
	}, "s1")
	mgr := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: mgr, AdminUser: "ops", AdminPass: "pw",
		Deps: shell.Deps{Stations: reg},
	})
	srv.analyticsClient = newMockAnalyticsClient(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusForbidden, `{"error":"EMBED_SECURE_MIRROR_REQUIRED"}`), nil
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/analytics/embed?page=overview&station=s1"))
	require.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	assert.Equal(t, "SAMEORIGIN", rec.Header().Get("X-Frame-Options"))
	assert.Contains(t, rec.Body.String(), "EMBED_SECURE_MIRROR_REQUIRED")
	assert.Contains(t, rec.Body.String(), "ANALYTICS_INSECURE_HTTP")
	assert.NotContains(t, rec.Body.String(), "sk-secret-never-leak")
}

func TestAnalyticsEmbed_NonSuperAdminForbidden(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, err := st.ListRoles()
	require.NoError(t, err)
	require.NoError(t, st.CreateUser("reader", "secret123", roles[0].ID))

	reg := station.New([]station.Station{
		{ID: "s1", Name: "站1", BaseURL: "https://a.example.com", SK: "sk-1", UID: 1, AnalyticsURL: "https://an.example.com"},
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
 req = httptest.NewRequest(http.MethodGet, "/analytics/embed?page=overview&station=s1&describe=1", nil)
 req.AddCookie(cookieFor(mgr, "reader"))
 rec = httptest.NewRecorder()
 srv.Handler().ServeHTTP(rec, req)
 assert.Equal(t,http.StatusForbidden,rec.Code)
}

func TestAnalyticsEmbed_ParentOriginResolution(t *testing.T) {
	t.Setenv("OPS_SITE_BASE_URL", "")
	reg := station.New([]station.Station{
		{ID: "s1", Name: "智源业务站", BaseURL: "https://api1.example.com", SK: "sk-admin-station-1", UID: 1, AnalyticsURL: "https://an1.example.com"},
	}, "s1")

	var gotParents []string
	mgr := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: mgr, AdminUser: "ops", AdminPass: "pw",
		Deps: shell.Deps{Stations: reg},
	})
	srv.analyticsClient = newMockAnalyticsClient(func(r *http.Request) (*http.Response, error) {
		var body struct {
			ParentOrigin string `json:"parent_origin"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotParents = append(gotParents, body.ParentOrigin)
		return jsonResponse(http.StatusOK, `{"frame":"framebody01234567.framesig890","ticket":"ticketbody0123456.ticketsig890"}`), nil
	})

	// 1. 本地回环 HTTP（无 TLS/XFP）-> 保留 http://localhost:3002
	reqLocal := authedReq(t, srv, "http://localhost:3002/analytics/embed?page=overview&station=s1")
	reqLocal.Host = "localhost:3002"
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, reqLocal)
	require.Equal(t, http.StatusSeeOther, rec1.Code)

	// 2. 本地回环 HTTPS 反代（X-Forwarded-Proto: https）-> https://localhost:3002
	reqLocalHTTPS := authedReq(t, srv, "http://localhost:3002/analytics/embed?page=overview&station=s1")
	reqLocalHTTPS.Host = "localhost:3002"
	reqLocalHTTPS.Header.Set("X-Forwarded-Proto", "https")
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, reqLocalHTTPS)
	require.Equal(t, http.StatusSeeOther, rec2.Code)

	// 3. 公网域名无 XFP（WAF 终结 TLS）-> 默认 https://ops.example.com
	reqPublic := authedReq(t, srv, "http://ops.example.com/analytics/embed?page=overview&station=s1")
	reqPublic.Host = "ops.example.com"
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, reqPublic)
	require.Equal(t, http.StatusSeeOther, rec3.Code)

	assert.Equal(t, []string{
		"http://localhost:3002",
		"https://localhost:3002",
		"https://ops.example.com",
	}, gotParents)
}

func TestAnalyticsEmbed_DescribeAndRevision(t *testing.T) {
 st:=station.Station{ID:"s1",Name:"站一",BaseURL:"https://api.example.com",SK:"fixture-admin-secret-not-for-browser",UID:11,AnalyticsURL:"https://an.example.com"}
 reg:=station.New([]station.Station{st},st.ID)
 t.Setenv("OPS_SITE_BASE_URL","https://ops.example.com")
 srv:=New(Options{Auth:auth.New([]byte("0123456789abcdef0123456789abcdef")),AdminUser:"ops",AdminPass:"pw",Deps:shell.Deps{Stations:reg}})
 calls:=0
 srv.analyticsClient=newMockAnalyticsClient(func(r *http.Request)(*http.Response,error){
  calls++
  return jsonResponse(http.StatusOK,`{"frame":"framebody01234567.framesig890","ticket":"ticketbody0123456.ticketsig890"}`),nil
 })
 get:=func(path string)*httptest.ResponseRecorder{
  rec:=httptest.NewRecorder()
  srv.Handler().ServeHTTP(rec,authedReq(t,srv,path))
  return rec
 }
 path:="/analytics/embed?page=rank&station=s1"
 describe:=func()map[string]string{
  rec:=get(path+"&describe=1")
  require.Equal(t,http.StatusOK,rec.Code)
  require.Equal(t,"no-store",rec.Header().Get("Cache-Control"))
  assert.NotContains(t,rec.Body.String(),st.SK)
  assert.NotContains(t,rec.Body.String(),st.BaseURL)
  var value map[string]string
  require.NoError(t,json.Unmarshal(rec.Body.Bytes(),&value))
  require.Len(t,value["revision"],64)
  assert.Equal(t,"https://an.example.com",value["origin"])
  assert.Equal(t,"s1",value["station_id"])
  return value
 }
 first:=describe()
 assert.Equal(t,first,describe())
 assert.Equal(t,0,calls,"local reuse checks must not issue upstream tickets")
 bridge:="1234567890abcdef1234567890abcdef"
 rec:=get(path+"&bridge="+bridge+"&revision="+first["revision"])
 require.Equal(t,http.StatusSeeOther,rec.Code)
 dest,e:=url.Parse(rec.Header().Get("Location"));require.NoError(t,e)
 assert.Equal(t,bridge,dest.Query().Get("bridge"))
 assert.Empty(t,dest.Query().Get("revision"))
 assert.Equal(t,1,calls)
 rec=get(path+"&bridge=invalid&revision="+first["revision"])
 assert.Equal(t,http.StatusBadRequest,rec.Code)
 st.SK="rotated-fixture-secret"
 reg.Reload([]station.Station{st},st.ID)
 second:=describe()
 assert.NotEqual(t,first["revision"],second["revision"])
 assert.NotEqual(t,analyticsFrameRevision(st.AnalyticsURL,"https://ops.example.com","alice",st),analyticsFrameRevision(st.AnalyticsURL,"https://ops.example.com","bob",st))
 rec=get(path+"&bridge="+bridge+"&revision="+first["revision"])
 assert.Equal(t,http.StatusConflict,rec.Code)
 assert.Equal(t,1,calls,"stale configuration cannot issue ticket")
}
