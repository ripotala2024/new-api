package mirror

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogCompatTraceReceiptAuthorization(t *testing.T) {
	raw := "aeg_"+strings.Repeat("a",64)
	pat := "nap_"+strings.Repeat("p",43)
	legacyCalls, checks, consumes := 0,0,0
	legacy := func() bool {legacyCalls++;return true}
	check := func(_ context.Context, uid int64, token string)(bool,error) {
		checks++
		return uid==7 && token==raw,nil
	}
	consume := func(_ context.Context, token string)(bool,error) {
		consumes++
		return consumes==1 && token==raw,nil
	}
	request := func(auth, uid string)(bool,int) {
		r:=httptest.NewRequest(http.MethodGet,"/api/log/?request_id=fixture",nil)
		r.Header.Set("Authorization",auth)
		r.Header.Set("New-Api-User",uid)
		w:=httptest.NewRecorder()
		ok:=authorizeLogCompat(w,r,legacy,check,consume)
		if w.Header().Get("Cache-Control")!="no-store" || strings.Contains(w.Body.String(),raw) || strings.Contains(w.Body.String(),pat) {t.Fatal("unsafe auth response")}
		return ok,w.Code
	}
	for _,auth:=range []string{"Bearer "+pat,"bearer "+pat,pat,"  BEARER  "+pat} {
		if ok,status:=request(auth,"7");ok||status!=403 {t.Fatal("raw PAT bypassed log scope")}
	}
	if ok,status:=request("Bearer "+raw,"8");ok||status!=403 {t.Fatal("wrong UID accepted")}
	if ok,status:=request("Bearer aeg_invalid","7");ok||status!=403 {t.Fatal("invalid receipt accepted")}
	if legacyCalls!=0||consumes!=0||checks!=1 {t.Fatal("denied credentials reached a fallback or consumed a grant")}
	if ok,_:=request("Bearer "+raw,"7");!ok {t.Fatal("valid grant denied")}
	if ok,status:=request("Bearer "+raw,"7");ok||status!=401 {t.Fatal("replayed grant accepted")}
	if ok,_:=request("Bearer legacy-test","7");!ok||legacyCalls!=1 {t.Fatal("legacy path changed")}
}

func TestLogCompatTraceReceiptFailsClosedWhenAuthorityUnavailable(t *testing.T) {
	raw:="aeg_"+strings.Repeat("b",64)
	for _,dbFails:=range []bool{true,false}{
		r:=httptest.NewRequest(http.MethodGet,"/api/log/?request_id=fixture",nil)
		r.Header.Set("Authorization","Bearer "+raw)
		r.Header.Set("New-Api-User","7")
		w:=httptest.NewRecorder()
		ok:=authorizeLogCompat(w,r,func()bool{t.Error("legacy fallback");return true},
			func(context.Context,int64,string)(bool,error){
				if dbFails{return false,errors.New("fixture DB unavailable")}
				return true,nil
			},func(context.Context,string)(bool,error){
				if dbFails{t.Error("consume called after DB failure")}
				return false,errors.New("fixture cache unavailable")
			})
		if ok||w.Code!=503 {t.Fatalf("authority unavailable returned %d",w.Code)}
	}
}
