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

func TestAnalyticsRequestOriginForWAFAndLocalDevelopment(t *testing.T){
 for _,tc:=range []struct{url,forwarded,want string}{
  {"http://localhost:3002/analytics/embed","","http://localhost:3002"},
  {"http://127.0.0.1:3002/analytics/embed","","http://127.0.0.1:3002"},
  {"http://[::1]:3002/analytics/embed","","http://[::1]:3002"},
  {"http://localhost:3002/analytics/embed","https","https://localhost:3002"},
  {"https://localhost:3002/analytics/embed","","https://localhost:3002"},
  {"http://ops.example.test/analytics/embed","https","https://ops.example.test"},
  {"http://ops.example.test/analytics/embed","","https://ops.example.test"},
  {"http://ops.example.test/analytics/embed","http","https://ops.example.test"},
 }{
  r:=httptest.NewRequest("GET",tc.url,nil);r.Header.Set("X-Forwarded-Proto",tc.forwarded)
  got,ok:=analyticsRequestOrigin(r);if !ok||got!=tc.want{t.Fatalf("origin for %q via %q: got %q want %q",tc.url,tc.forwarded,got,tc.want)}
 }
 for _,tc:=range []struct{target,parent string;want bool}{
  {"https://analytics.example.test","http://localhost:3002",true},
  {"https://analytics.example.test","https://ops.example.test",true},
  {"http://localhost:3004","http://localhost:3002",true},
  {"http://127.0.0.1:3004","http://localhost:3002",true},
  {"http://localhost:3004","https://ops.example.test",false},
  {"http://evil.example.test","http://localhost:3002",false},
  {"http://192.168.1.2:3004","http://localhost:3002",false},
  {"http://localhost.evil.example:3004","http://localhost:3002",false},
 }{
  if got:=analyticsTargetAllowed(tc.target,tc.parent);got!=tc.want{t.Fatalf("target policy %q %q got %v",tc.target,tc.parent,got)}
 }
}

func TestAnalyticsLocalHTTPBindingCSRFAndTicketParent(t *testing.T){
 db,e:=sql.Open("sqlite",":memory:");if e!=nil{t.Fatal(e)};defer db.Close();db.SetMaxOpenConns(1)
 st:=station.Station{ID:"a",Name:"fixture",BaseURL:"https://newapi.example.test",UID:42,SK:"fixture-admin-access-token"}
 s:=newTestServer(nil);s.opts.Deps.Stations=station.New([]station.Station{st},"a");s.opts.Deps.LocalDB=func(string)*sql.DB{return db}
 form:="station=a&page=overview&source=https%3A%2F%2Fnewapi.example.test&uid=42&analytics_url=https%3A%2F%2Fanalytics.example.test&confirm=1"
 run:=func(origin string)*httptest.ResponseRecorder{
  r:=httptest.NewRequest("POST","http://localhost:3002/analytics/embed/config",strings.NewReader(form))
  r.Header.Set("Origin",origin);r.Header.Set("Content-Type","application/x-www-form-urlencoded")
  r.AddCookie(&http.Cookie{Name:auth.CookieName,Value:s.opts.Auth.Sign("ops",time.Now().Add(time.Hour))})
  w:=httptest.NewRecorder();s.Handler().ServeHTTP(w,r);return w
 }
 if w:=run("http://localhost:3003");w.Code!=403{t.Fatal("wrong port accepted",w.Code)}
 if w:=run("https://localhost:3002");w.Code!=403{t.Fatal("wrong scheme accepted",w.Code)}
 if w:=run("http://localhost:3002");w.Code!=303{t.Fatal("local binding failed",w.Code,w.Body.String())}
 calls:=0
 client:=&http.Client{Transport:analyticsRoundTrip(func(r *http.Request)(*http.Response,error){
  calls++
  b,_:=io.ReadAll(r.Body)
  if !strings.Contains(string(b),"\"parent_origin\":\"http://localhost:3002\""){t.Fatal("incorrect local parent origin",string(b))}
  return &http.Response{StatusCode:200,Body:io.NopCloser(strings.NewReader(`{"frame":"frameabcdefgh.signature","ticket":"ticketabcdefgh.signature"}`)),Header:make(http.Header)},nil
 })}
 if _,e=requestAnalyticsTicket(context.Background(),client,"https://analytics.example.test","http://localhost:3002","overview",st);e!=nil||calls!=1{t.Fatal("local to production ticket failed",e,calls)}
 if _,e=requestAnalyticsTicket(context.Background(),client,"http://localhost:3004","http://localhost:3002","overview",st);e!=nil||calls!=2{t.Fatal("local to local ticket failed",e,calls)}
 if _,e=requestAnalyticsTicket(context.Background(),client,"http://localhost:3004","https://ops.example.test","overview",st);e==nil||calls!=2{t.Fatal("remote parent reached loopback HTTP target",e,calls)}
}
