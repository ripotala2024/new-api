package dingtalk

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestManagedApprovalKeyRotationAndOffboarding(t *testing.T) {
	ctx:=context.Background()
	mux:=http.NewServeMux()
	mux.HandleFunc("POST /v1.0/oauth2/accessToken",func(w http.ResponseWriter,r *http.Request){
		var input map[string]string
		require.NoError(t,json.NewDecoder(r.Body).Decode(&input))
		require.Equal(t,"app-test",input["appKey"])
		require.Equal(t,"secret-for-test",input["appSecret"])
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken":"app-token","expireIn":7200})
	})
	mux.HandleFunc("POST /topapi/v2/user/getuserinfo",func(w http.ResponseWriter,r *http.Request){
		require.Equal(t,"app-token",r.URL.Query().Get("access_token"))
		var input map[string]string
		require.NoError(t,json.NewDecoder(r.Body).Decode(&input))
		if input["code"]=="invalid" {
			_ = json.NewEncoder(w).Encode(map[string]any{"errcode":40001})
			return
		}
		id:="ding-1"
		if input["code"]=="second" { id="ding-2" }
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode":0,"result":map[string]string{"userid":id,"unionid":"union-"+id,"name":"员工"}})
	})
	up:=httptest.NewServer(mux)
	defer up.Close()
	t.Setenv("OPS_DINGTALK_API_BASE_URL",up.URL)
	t.Setenv("OPS_DINGTALK_USERINFO_BASE_URL",up.URL)
	t.Setenv("OPS_DINGTALK_CLIENT_ID","app-test")
	t.Setenv("OPS_DINGTALK_CLIENT_SECRET","secret-for-test")
	t.Setenv("OPS_DINGTALK_USER_MAP","ding-1=operator")
	db,err:=sql.Open("sqlite",":memory:")
	require.NoError(t,err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _,ddl:=range Migrations(){ _,err=db.Exec(ddl);require.NoError(t,err) }
	accountID:=int64(7)
	active:=true
	lookup:=func(username string)(int64,bool){return accountID,active && username=="operator"}
	rootKey:=[]byte("test-only-encryption-key-1234567890")
	a,err:=NewManaged(db,rootKey,up.Client(),lookup)
	require.NoError(t,err)
	getView:=func() SettingsView { v,err:=a.Settings();require.NoError(t,err);return v }
	lookupBinding:=func(id string) Binding {
		for _,binding:=range getView().Bindings {if binding.UserID==id{return binding}}
		t.Fatalf("binding not found: %s",id)
		return Binding{}
	}
	change:=func(id,action,username string)error{
		b:=lookupBinding(id)
		return a.ChangeBinding("admin",BindingChange{UserID:id,Action:action,Username:username,Revision:b.Revision})
	}
	verify:=func(token string)bool{
		r:=httptest.NewRequest(http.MethodGet,"/api/dingtalk/miniapp/bootstrap",nil)
		r.Header.Set("Authorization","Bearer "+token)
		_,ok:=a.VerifyRequest(r)
		return ok
	}

	initial:=getView()
	require.True(t,initial.Enabled)
	require.Equal(t,int64(1),initial.KeyVersion)
	require.Empty(t,initial.Bindings)
	_,err=a.Login(ctx,"invalid")
	require.Error(t,err)
	require.Empty(t,getView().Bindings,"invalid identity must not create an approval request")
	pending,err:=a.Login(ctx,"first")
	require.ErrorIs(t,err,ErrPendingApproval)
	require.Empty(t,pending.Token)
	first:=lookupBinding("ding-1")
	require.Equal(t,StatePending,first.State)
	require.Equal(t,"operator",first.SuggestedUsername)
	_,err=a.Login(ctx,"first")
	require.ErrorIs(t,err,ErrPendingApproval)
	require.Len(t,getView().Bindings,1)
	require.Equal(t,first.Revision,lookupBinding("ding-1").Revision)
	require.ErrorIs(t,change("ding-1","approve","root"),ErrInvalidChange)
	require.NoError(t,change("ding-1","approve","operator"))
	require.ErrorIs(t,a.ChangeBinding("admin",BindingChange{UserID:"ding-1",Action:"reject",Revision:first.Revision}),ErrConflict)
	login,err:=a.Login(ctx,"first")
	require.NoError(t,err)
	require.True(t,verify(login.Token))
	code,ok:=a.CreateWebHandoffForTarget(login.Token,"/f/channel/")
	require.True(t,ok)
	user,target,cookie,expiry,ok:=a.ConsumeWebSession(code)
	require.True(t,ok)
	require.Equal(t,"operator",user)
	require.Equal(t,"/f/channel/",target)
	require.True(t,expiry.Unix()>0)
	require.NotEmpty(t,cookie)
	_,ok=a.VerifyWebCookie(cookie)
	require.True(t,ok)
	_,ok=a.VerifyWebCookie("dt."+login.Token)
	require.False(t,ok,"native bearer cannot be replayed as a WebView cookie")
	require.False(t,verify(cookie[3:]),"web credential cannot be replayed as a bearer")
	_,_,_,_,ok=a.ConsumeWebSession(code)
	require.False(t,ok,"handoff is one-time")

	// A second verified user cannot claim the same active ops account.
	_,err=a.Login(ctx,"second")
	require.ErrorIs(t,err,ErrPendingApproval)
	require.ErrorIs(t,change("ding-2","approve","operator"),ErrConflict)
	require.NoError(t,change("ding-2","reject",""))
	_,err=a.Login(ctx,"second")
	require.ErrorIs(t,err,ErrBindingBlocked)

	require.NoError(t,a.RotateKey("admin",30))
	require.True(t,verify(login.Token))
	_,ok=a.VerifyWebCookie(cookie)
	require.True(t,ok)
	require.NotEqual(t,initial.KeyFingerprint,getView().KeyFingerprint)
	require.ErrorIs(t,a.RotateKey("admin",30),ErrConflict,"do not silently discard a still-valid previous key")
	graceCode,ok:=a.CreateWebHandoff(login.Token)
	require.True(t,ok)
	_,_,graceCookie,graceExpiry,ok:=a.ConsumeWebSession(graceCode)
	require.True(t,ok)
	require.LessOrEqual(t,graceExpiry.Unix(),getView().PreviousValidUntil,"old bearer must not extend the grace period through WebView")
	_,ok=a.VerifyWebCookie(graceCookie)
	require.True(t,ok)
	code,ok=a.CreateWebHandoff(login.Token)
	require.True(t,ok)
	require.NoError(t,a.RotateKey("admin",0))
	require.False(t,verify(login.Token))
	_,ok=a.VerifyWebCookie(cookie)
	require.False(t,ok)
	_,_,_,_,ok=a.ConsumeWebSession(code)
	require.False(t,ok)

	login,err=a.Login(ctx,"first")
	require.NoError(t,err)
	beforeRestart:=getView()
	// Environment variables are only bootstrap inputs, not ongoing overrides.
	t.Setenv("OPS_DINGTALK_CLIENT_ID","ignored-after-init")
	t.Setenv("OPS_DINGTALK_CLIENT_SECRET","ignored-after-init")
	a,err=NewManaged(db,rootKey,up.Client(),lookup)
	require.NoError(t,err)
	require.Equal(t,beforeRestart.KeyFingerprint,getView().KeyFingerprint)
	require.Equal(t,"app-test",getView().AppKey)
	require.True(t,verify(login.Token))
	var sealed []byte
	require.NoError(t,db.QueryRow("SELECT sealed FROM dt_state WHERE id=1").Scan(&sealed))
	require.False(t,bytes.Contains(sealed,[]byte("secret-for-test")))
	require.False(t,bytes.Contains(sealed,[]byte("ding-1")))
	viewJSON,err:=json.Marshal(getView())
	require.NoError(t,err)
	require.NotContains(t,string(viewJSON),"secret-for-test")
	require.NotEmpty(t,getView().Audit)

	// Account disable/recreate checks are evaluated against the stable account identity.
	active=false
	require.False(t,verify(login.Token))
	active=true
	accountID=8
	require.False(t,verify(login.Token))
	accountID=7
	require.True(t,verify(login.Token))
	code,ok=a.CreateWebHandoff(login.Token)
	require.True(t,ok)
	_,_,cookie,_,ok=a.ConsumeWebSession(code)
	require.True(t,ok)
	code,ok=a.CreateWebHandoff(login.Token)
	require.True(t,ok)
	require.NoError(t,a.RevokeAccount("admin",7))
	require.Equal(t,StateRevoked,lookupBinding("ding-1").State)
	require.False(t,verify(login.Token))
	_,ok=a.VerifyWebCookie(cookie)
	require.False(t,ok)
	_,_,_,_,ok=a.ConsumeWebSession(code)
	require.False(t,ok)
	_,err=a.Login(ctx,"first")
	require.ErrorIs(t,err,ErrBindingBlocked)
	require.NoError(t,change("ding-1","reopen",""))
	_,err=a.Login(ctx,"first")
	require.ErrorIs(t,err,ErrPendingApproval)
	require.NoError(t,change("ding-1","approve","operator"))
	fresh,err:=a.Login(ctx,"first")
	require.NoError(t,err)
	require.True(t,verify(fresh.Token))
	require.False(t,verify(login.Token),"old binding generation cannot revive")
	require.NoError(t,a.UpdateSettings("admin",SettingsUpdate{AppKey:"app-test",Enabled:false,SessionHours:8}))
	require.False(t,verify(fresh.Token))
	require.NoError(t,a.UpdateSettings("admin",SettingsUpdate{AppKey:"app-test",Enabled:true,SessionHours:8}))
	require.False(t,verify(fresh.Token),"disable and re-enable cannot revive old sessions")
	require.NoError(t,a.UpdateSettings("admin",SettingsUpdate{AppKey:"new-app",AppSecret:"new-secret",Enabled:true,SessionHours:8}))
	require.Empty(t,getView().Bindings,"different app keys require new identity approvals")
}
