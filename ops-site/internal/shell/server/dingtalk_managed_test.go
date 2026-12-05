package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
	"github.com/stretchr/testify/require"
)

func TestManagedDingTalkApprovalAndHTTPRevocation(t *testing.T) {
	store,mgr:=newGateFixture(t)
	role,err:=store.CreateRole("mobile-reader",[]authz.Perm{{FeatureID:"errmon",Level:authz.LevelRead}})
	require.NoError(t,err)
	require.NoError(t,store.CreateUserWithRealName("employee","测试员工","secret123",role))
	employee,ok:=store.UserByUsername("employee")
	require.True(t,ok)
	mux:=http.NewServeMux()
	mux.HandleFunc("POST /v1.0/oauth2/accessToken",func(w http.ResponseWriter,r *http.Request){
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken":"app-token","expireIn":7200})
	})
	mux.HandleFunc("POST /topapi/v2/user/getuserinfo",func(w http.ResponseWriter,r *http.Request){
		var input struct { Code string `json:"code"` }
		if err:=json.NewDecoder(r.Body).Decode(&input);err!=nil ||
			(input.Code!="verified-code" && input.Code!="opaque+code/=%&") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode":0,"result":map[string]string{"userid":"ding-user","unionid":"union-user","name":"员工"}})
	})
	up:=httptest.NewServer(mux)
	defer up.Close()
	t.Setenv("OPS_DINGTALK_API_BASE_URL",up.URL)
	t.Setenv("OPS_DINGTALK_USERINFO_BASE_URL",up.URL)
	t.Setenv("OPS_DINGTALK_CLIENT_ID","app")
	t.Setenv("OPS_DINGTALK_CLIENT_SECRET","test-only-app-secret")
	t.Setenv("OPS_DINGTALK_USER_MAP","")
	db,err:=sql.Open("sqlite",":memory:")
	require.NoError(t,err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _,ddl:=range dingtalk.Migrations(){_,err=db.Exec(ddl);require.NoError(t,err)}
	ding,err:=dingtalk.NewManaged(db,[]byte("test-only-encryption-key-1234567890"),up.Client(),func(username string)(int64,bool){
		u,ok:=store.UserByUsername(username)
		if !ok{return 0,false}
		return u.ID,true
	})
	require.NoError(t,err)
	srv:=New(Options{Auth:mgr,AdminUser:"root",Authz:store,DingTalk:ding,AllFeatures:[]shell.Feature{gateFeature{id:"errmon"}}})
	rootCookie:=cookieFor(mgr,"root")
	employeeCookie:=cookieFor(mgr,"employee")
	req:=func(method,path string,body any,cookie *http.Cookie,bearer string)*httptest.ResponseRecorder{
		var data []byte
		if body!=nil{var err error;data,err=json.Marshal(body);require.NoError(t,err)}
		r:=httptest.NewRequest(method,path,bytes.NewReader(data))
		if body!=nil{r.Header.Set("Content-Type","application/json")}
		if cookie!=nil{r.AddCookie(cookie)}
		if bearer!=""{r.Header.Set("Authorization","Bearer "+bearer);r.Header.Set("X-Ops-Miniapp","1")}
		w:=httptest.NewRecorder()
		srv.Handler().ServeHTTP(w,r)
		return w
	}
	login:=func()map[string]any{
		w:=req(http.MethodPost,"/api/dingtalk/miniapp/login",map[string]string{"auth_code":"verified-code"},nil,"")
		require.Equal(t,http.StatusOK,w.Code,w.Body.String())
		var out map[string]any
		require.NoError(t,json.Unmarshal(w.Body.Bytes(),&out))
		return out
	}
	// Exercise the actual native form body, not just a mocked JavaScript object.
	form:=url.Values{"auth_code":{"opaque+code/=%&"}}.Encode()
	formReq:=httptest.NewRequest(http.MethodPost,"/api/dingtalk/miniapp/login",strings.NewReader(form))
	formReq.Header.Set("Content-Type","application/x-www-form-urlencoded")
	formReq.Header.Set("X-Ops-Auth-Protocol","3")
	formRec:=httptest.NewRecorder()
	srv.Handler().ServeHTTP(formRec,formReq)
	require.Equal(t,http.StatusOK,formRec.Code)
	var pending map[string]any
	require.NoError(t,json.Unmarshal(formRec.Body.Bytes(),&pending))
	require.Equal(t,"pending",pending["state"])
	require.Empty(t,pending["token"])
	require.Equal(t,"pending",login()["state"],"legacy JSON retries share the existing pending application")
	require.Equal(t,http.StatusForbidden,req(http.MethodGet,"/admin/api/dingtalk",nil,employeeCookie,"").Code)
	res:=req(http.MethodGet,"/admin/api/dingtalk",nil,rootCookie,"")
	require.Equal(t,http.StatusOK,res.Code)
	require.NotContains(t,res.Body.String(),"test-only-app-secret")
	var settings dingtalk.SettingsView
	require.NoError(t,json.Unmarshal(res.Body.Bytes(),&settings))
	require.Len(t,settings.Bindings,1)
	change:=dingtalk.BindingChange{UserID:"ding-user",Revision:settings.Bindings[0].Revision,Action:"approve",Username:"employee"}
	require.Equal(t,http.StatusForbidden,req(http.MethodPost,"/admin/api/dingtalk/binding",change,employeeCookie,"").Code)
	require.Equal(t,http.StatusOK,req(http.MethodPost,"/admin/api/dingtalk/binding",change,rootCookie,"").Code)
	token,ok:=login()["token"].(string)
	require.True(t,ok)
	require.NotEmpty(t,token)
	require.Equal(t,http.StatusOK,req(http.MethodGet,"/f/errmon/api/x",nil,nil,token).Code)
	require.Equal(t,http.StatusForbidden,req(http.MethodPost,"/f/errmon/api/x",map[string]bool{"x":true},nil,token).Code)
	require.Equal(t,http.StatusForbidden,req(http.MethodGet,"/admin/api/dingtalk",nil,nil,token).Code)

	// The new H5 shell mode is only selected by a verified, scoped WebView
	// cookie; neither an ordinary browser cookie nor a native bearer can select it.
	meFor:=func(cookie *http.Cookie,bearer string) map[string]any{
		w:=req(http.MethodGet,"/api/me",nil,cookie,bearer)
		require.Equal(t,http.StatusOK,w.Code)
		var me map[string]any
		require.NoError(t,json.Unmarshal(w.Body.Bytes(),&me))
		return me
	}
	require.Equal(t,false,meFor(employeeCookie,"")["is_dingtalk_webview"])
	require.Equal(t,false,meFor(nil,token)["is_dingtalk_webview"])
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,"/api/dingtalk/miniapp/web-session?target="+url.QueryEscape(miniappWorkspaceTarget),nil,employeeCookie,"").Code)
	require.Equal(t,miniappReauthPath,req(http.MethodGet,"/app/?client=dingtalk",nil,employeeCookie,"").Header().Get("Location"))
	workspaceHandoff:=func()string {
		w:=req(http.MethodGet,"/api/dingtalk/miniapp/web-session?target="+url.QueryEscape(miniappWorkspaceTarget),nil,nil,token)
		require.Equal(t,http.StatusOK,w.Code,w.Body.String())
		var out map[string]string
		require.NoError(t,json.Unmarshal(w.Body.Bytes(),&out))
		require.NotEmpty(t,out["path"])
		return out["path"]+"&client=dingtalk"
	}
	startWithoutOverview:=req(http.MethodGet,workspaceHandoff(),nil,nil,"")
	require.Equal(t,http.StatusFound,startWithoutOverview.Code)
	require.Equal(t,"/app/?client=dingtalk#"+url.PathEscape(miniappMorePath),startWithoutOverview.Header().Get("Location"))
	require.NoError(t,store.UpdateRole(role,"mobile-reader",[]authz.Perm{
		{FeatureID:"errmon",Level:authz.LevelRead},
		{FeatureID:permAnalyticsOverview,Level:authz.LevelRead},
	}))
	workspaceURL:=workspaceHandoff()
	startWithOverview:=req(http.MethodGet,workspaceURL,nil,nil,"")
	require.Equal(t,http.StatusFound,startWithOverview.Code)
	require.Equal(t,"/app/?client=dingtalk#"+url.PathEscape("/analytics/embed?page=overview"),startWithOverview.Header().Get("Location"))
	require.Equal(t,miniappReauthPath,req(http.MethodGet,workspaceURL,nil,nil,"").Header().Get("Location"),"one-time handoff must not be reusable")
	var workspaceCookie *http.Cookie
	for _,c:=range startWithOverview.Result().Cookies(){if c.Name==auth.CookieName{workspaceCookie=c}}
	require.NotNil(t,workspaceCookie)
	require.True(t,workspaceCookie.HttpOnly && workspaceCookie.Secure)
	require.Positive(t,workspaceCookie.MaxAge)
	require.LessOrEqual(t,workspaceCookie.MaxAge,12*60*60)
	// A suspended native view can reload the already-consumed original src.
	// The current cookie alone authorizes recovery, never the old handoff.
	for _,path:=range []string{workspaceURL,"/api/dingtalk/miniapp/web-login?client=dingtalk&code=expired-or-unknown"} {
		resumed:=req(http.MethodGet,path,nil,workspaceCookie,"")
		require.Equal(t,http.StatusFound,resumed.Code)
		require.Equal(t,startWithOverview.Header().Get("Location"),resumed.Header().Get("Location"))
		require.Empty(t,resumed.Header().Get("Set-Cookie"),"resume must not extend the session or issue a new credential")
	}
	require.Equal(t,miniappReauthPath,req(http.MethodGet,workspaceURL,nil,employeeCookie,"").Header().Get("Location"),"ordinary cookie must not resume a DingTalk session")
	forged:=&http.Cookie{Name:auth.CookieName,Value:"dt.invalid"}
	require.Equal(t,miniappReauthPath,req(http.MethodGet,workspaceURL,nil,forged,"").Header().Get("Location"))
	profile:=meFor(workspaceCookie,"")
	require.Equal(t,true,profile["is_dingtalk_webview"])
	require.Equal(t,"测试员工",profile["real_name"])
	require.Equal(t,"employee",profile["username"])
	require.Equal(t,"mobile-reader",profile["role_name"])
	recovery:=req(http.MethodGet,miniappReauthPath,nil,nil,"")
	require.Equal(t,http.StatusOK,recovery.Code)
	require.Equal(t,"no-store",recovery.Header().Get("Cache-Control"))
	require.Contains(t,recovery.Body.String(),"ops-reauth-v1")
	require.NotContains(t,recovery.Body.String(),token)
	handoff:=func()string{
		w:=req(http.MethodGet,"/api/dingtalk/miniapp/web-session",nil,nil,token)
		require.Equal(t,http.StatusOK,w.Code,w.Body.String())
		var out map[string]string
		require.NoError(t,json.Unmarshal(w.Body.Bytes(),&out))
		return out["path"]
	}
	web:=req(http.MethodGet,handoff(),nil,nil,"")
	require.Equal(t,http.StatusFound,web.Code)
	var webCookie *http.Cookie
	for _,c:=range web.Result().Cookies(){if c.Name==auth.CookieName{webCookie=c}}
	require.NotNil(t,webCookie)
	require.True(t,strings.HasPrefix(webCookie.Value,"dt."))
	require.Equal(t,http.StatusOK,req(http.MethodGet,"/f/errmon/api/x",nil,webCookie,"").Code)
	keepalive:=req(http.MethodGet,"/api/session/keepalive",nil,webCookie,"")
	require.Equal(t,http.StatusNoContent,keepalive.Code)
	require.Empty(t,keepalive.Header().Get("Set-Cookie"))
	unusedHandoff:=handoff()
	require.Equal(t,http.StatusOK,req(http.MethodPost,"/admin/api/users/status",map[string]any{"id":employee.ID,"status":0},rootCookie,"").Code)
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,"/f/errmon/api/x",nil,nil,token).Code)
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,"/f/errmon/api/x",nil,webCookie,"").Code)
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,"/api/session/keepalive",nil,webCookie,"").Code)
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,"/api/me",nil,workspaceCookie,"").Code)
	require.Equal(t,miniappReauthPath,req(http.MethodGet,"/app/?client=dingtalk",nil,workspaceCookie,"").Header().Get("Location"))
	revokedResume:=req(http.MethodGet,workspaceURL,nil,workspaceCookie,"")
	require.Equal(t,miniappReauthPath,revokedResume.Header().Get("Location"))
	require.Empty(t,revokedResume.Header().Get("Set-Cookie"))
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,unusedHandoff,nil,nil,"").Code)
	require.Equal(t,http.StatusOK,req(http.MethodPost,"/admin/api/users/status",map[string]any{"id":employee.ID,"status":1},rootCookie,"").Code)
	require.Equal(t,"blocked",login()["state"])
	require.Equal(t,http.StatusUnauthorized,req(http.MethodGet,"/f/errmon/api/x",nil,nil,token).Code)
	// Ordinary Web superadmin is not signed with the miniapp key.
	require.Equal(t,http.StatusOK,req(http.MethodPost,"/admin/api/dingtalk/rotate",map[string]int{"grace_minutes":0},rootCookie,"").Code)
	require.Equal(t,http.StatusOK,req(http.MethodGet,"/admin/api/dingtalk",nil,rootCookie,"").Code)
}
