package server

import(
 "context"
 "database/sql"
 "io"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
 "github.com/QuantumNous/new-api/ops-site/internal/shell/station"
 _ "modernc.org/sqlite"
)
type analyticsRoundTrip func(*http.Request)(*http.Response,error)
func(f analyticsRoundTrip)RoundTrip(r *http.Request)(*http.Response,error){return f(r)}

func TestAnalyticsEmbedReusesStationSKWithoutBrowserExposure(t *testing.T){
 st:=station.Station{ID:"a",Name:"fixture",BaseURL:"https://newapi.example.test",UID:42,SK:"fixture-admin-access-token"}
 var called int
 client:=&http.Client{Transport:analyticsRoundTrip(func(r *http.Request)(*http.Response,error){
  called++
  if r.URL.String()!="https://analytics.example.test/api/analytics/v1/embed/ticket"||r.Method!="POST"||r.Header.Get("Authorization")!="Bearer "+st.SK||r.Header.Get("New-Api-User")!="42"{t.Fatal("wrong station request")}
  b,_:=io.ReadAll(r.Body);if strings.Contains(string(b),st.SK)||!strings.Contains(string(b),"https://ops.example.test"){t.Fatal("unsafe exchange body")}
  return &http.Response{StatusCode:200,Body:io.NopCloser(strings.NewReader(`{"frame":"frameabcdefgh.signature","ticket":"ticketabcdefgh.signature"}`)),Header:make(http.Header)},nil
 })}
 ticket,e:=requestAnalyticsTicket(context.Background(),client,"https://analytics.example.test","https://ops.example.test","rank",st)
 if e!=nil||ticket.Frame==""||called!=1{t.Fatal(e,called)}
 if _,e=requestAnalyticsTicket(context.Background(),client,"http://evil.example.test","https://ops.example.test","rank",st);e==nil||called!=1{t.Fatal("insecure destination contacted")}
}
func TestAnalyticsBindingRequiresSuperAdminAndExactOrigin(t *testing.T){
 db,e:=sql.Open("sqlite",":memory:");if e!=nil{t.Fatal(e)};defer db.Close();db.SetMaxOpenConns(1)
 st:=station.Station{ID:"a",Name:"fixture",BaseURL:"https://newapi.example.test",UID:42,SK:"fixture-admin-access-token"}
 s:=newTestServer(nil);s.opts.Deps.Stations=station.New([]station.Station{st},"a");s.opts.Deps.LocalDB=func(string)*sql.DB{return db}
 run:=func(method,path,user,origin,form string)*httptest.ResponseRecorder{
  r:=httptest.NewRequest(method,"https://ops.example.test"+path,strings.NewReader(form))
  r.Header.Set("Origin",origin);r.Header.Set("Content-Type","application/x-www-form-urlencoded")
  r.AddCookie(&http.Cookie{Name:auth.CookieName,Value:s.opts.Auth.Sign(user,time.Now().Add(time.Hour))})
  w:=httptest.NewRecorder();s.Handler().ServeHTTP(w,r);return w
 }
 w:=run("GET","/analytics/embed?page=rank","ops","","")
 if w.Code!=303||!strings.Contains(w.Header().Get("Location"),"/analytics/embed/config"){t.Fatal(w.Code,w.Header().Get("Location"))}
 form:="station=a&page=rank&source=https%3A%2F%2Fnewapi.example.test&uid=42&analytics_url=https%3A%2F%2Fanalytics.example.test&confirm=1"
 for _,c:=range []struct{user,origin string}{{"other","https://ops.example.test"},{"ops","https://evil.example.test"}}{
  w=run("POST","/analytics/embed/config",c.user,c.origin,form);if w.Code!=403{t.Fatal("unauthorized binding",w.Code)}
 }
 w=run("POST","/analytics/embed/config","ops","https://ops.example.test",form)
 if w.Code!=303{t.Fatal("binding failed",w.Code,w.Body.String())}
 target,e:=analyticsTarget(context.Background(),db,st);if e!=nil||target!="https://analytics.example.test"{t.Fatal(target,e)}
 st.UID++
 target,e=analyticsTarget(context.Background(),db,st);if e!=nil||target!=""{t.Fatal("stale station binding reused",target,e)}
 w=run("GET","/analytics/embed/config?station=a&page=rank","ops","","")
 if w.Code!=200||strings.Contains(w.Body.String(),st.SK){t.Fatal("credential exposed",w.Code)}
}

func TestAnalyticsEmbedNeverFollowsCredentialRedirect(t *testing.T){
 st:=station.Station{ID:"a",BaseURL:"https://newapi.example.test",UID:42,SK:"fixture-admin-access-token"}
 calls:=0
 client:=&http.Client{Transport:analyticsRoundTrip(func(r *http.Request)(*http.Response,error){
  calls++
  if calls!=1{t.Fatal("redirect followed")}
  return &http.Response{StatusCode:307,Header:http.Header{"Location":[]string{"https://evil.example.test/collect"}},Body:io.NopCloser(strings.NewReader(""))},nil
 })}
 if _,e:=requestAnalyticsTicket(context.Background(),client,"https://analytics.example.test","https://ops.example.test","overview",st);e==nil||calls!=1{t.Fatal("redirect should fail closed",e,calls)}
}
