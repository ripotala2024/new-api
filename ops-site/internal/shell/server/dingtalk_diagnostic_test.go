package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"sync/atomic"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
	"github.com/stretchr/testify/require"
)

func TestDingTalkV3DiagnosticDoesNotGrantSession(t *testing.T) {
	store,mgr:=newGateFixture(t)
	var appFailure atomic.Bool
	appFailure.Store(true)
	up:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			if appFailure.Load() {
				w.WriteHeader(http.StatusForbidden)
				_,_=w.Write([]byte("private-test-secret-do-not-leak"))
				return
			}
			_=json.NewEncoder(w).Encode(map[string]any{"accessToken":"test-token","expireIn":7200})
		case "/topapi/v2/user/getuserinfo":
			_=json.NewEncoder(w).Encode(map[string]any{"errcode":40078,"errmsg":"private-test-auth-code-do-not-leak"})
		default: http.NotFound(w,r)
		}
	}))
	defer up.Close()
	t.Setenv("OPS_DINGTALK_API_BASE_URL",up.URL)
	t.Setenv("OPS_DINGTALK_USERINFO_BASE_URL",up.URL)
	t.Setenv("OPS_DINGTALK_CLIENT_ID","test-app")
	t.Setenv("OPS_DINGTALK_CLIENT_SECRET","private-test-secret-do-not-leak")
	t.Setenv("OPS_DINGTALK_USER_MAP","")
	db,err:=sql.Open("sqlite",":memory:")
	require.NoError(t,err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _,ddl:=range dingtalk.Migrations(){_,err=db.Exec(ddl);require.NoError(t,err)}
	ding,err:=dingtalk.NewManaged(db,[]byte("test-only-encryption-key-1234567890"),up.Client(),func(username string)(int64,bool){return 0,false})
	require.NoError(t,err)
	srv:=New(Options{Auth:mgr,AdminUser:"root",Authz:store,DingTalk:ding})
	login:=func(protocol string)*httptest.ResponseRecorder{
		r:=httptest.NewRequest(http.MethodPost,"/api/dingtalk/miniapp/login",bytes.NewBufferString(`{"auth_code":"private-test-auth-code-do-not-leak"}`))
		r.Header.Set("X-Ops-Auth-Protocol",protocol)
		w:=httptest.NewRecorder()
		srv.Handler().ServeHTTP(w,r)
		require.NotContains(t,w.Body.String(),"private-test-")
		require.NotContains(t,w.Body.String(),"\"token\"")
		return w
	}
	check:=func(cookie bool)*httptest.ResponseRecorder{
		r:=httptest.NewRequest(http.MethodPost,"/admin/api/dingtalk/check-connection",bytes.NewBufferString("{}"))
		r.Header.Set("Content-Type","application/json")
		if cookie {r.AddCookie(cookieFor(mgr,"root"))}
		w:=httptest.NewRecorder()
		srv.Handler().ServeHTTP(w,r)
		require.NotContains(t,w.Body.String(),"private-test-")
		require.NotContains(t,w.Body.String(),"test-token")
		return w
	}
	// Legacy response remains non-2xx; v3 gets explicit failure with no session.
	require.Equal(t,http.StatusUnauthorized,login("").Code)
	w:=login("3")
	require.Equal(t,http.StatusOK,w.Code)
	require.Contains(t,w.Body.String(),"\"state\":\"error\"")
	require.Contains(t,w.Body.String(),"\"stage\":\"app_token\"")
	require.Contains(t,w.Body.String(),"\"upstream_http_status\":403")
	require.NotEqual(t,http.StatusOK,check(false).Code)
	w=check(true)
	require.Equal(t,http.StatusOK,w.Code)
	require.Contains(t,w.Body.String(),"\"state\":\"error\"")
	appFailure.Store(false)
	w=check(true)
	require.Equal(t,http.StatusOK,w.Code)
	require.Contains(t,w.Body.String(),"\"state\":\"ok\"")
	w=login("3")
	require.Equal(t,http.StatusOK,w.Code)
	require.Contains(t,w.Body.String(),"\"stage\":\"user_identity\"")
	require.Contains(t,w.Body.String(),"\"platform_code\":40078")
	r:=httptest.NewRequest(http.MethodGet,"/admin/api/dingtalk",nil)
	r.AddCookie(cookieFor(mgr,"root"))
	w=httptest.NewRecorder()
	srv.Handler().ServeHTTP(w,r)
	require.Equal(t,http.StatusOK,w.Code)
	require.Contains(t,w.Body.String(),"\"last_login\"")
	require.Contains(t,w.Body.String(),"\"platform_code\":40078")
	require.NotContains(t,w.Body.String(),"private-test-")
	view,err:=ding.Settings()
	require.NoError(t,err)
	require.Empty(t,view.Bindings,"failed identity must not create a binding")
}
