package mirror

import (
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
 "time"
)

func TestEmbedTicketAndReadOnlyRoutes(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror"}}
 now:=time.Now()
 frame:=embedClaims{Page:"rank",Parent:"https://ops.example.test",Nonce:strings.Repeat("a",32),UserID:42,Expires:now.Add(30*time.Minute).Unix()}
 f,e:=s.signEmbed("frame",frame);if e!=nil{t.Fatal(e)}
 ticket:=frame;ticket.Expires=now.Add(time.Minute).Unix()
 key,e:=s.signEmbed("ticket",ticket);if e!=nil{t.Fatal(e)}
 if _,ok:=s.verifyEmbed("ticket",key,now);!ok{t.Fatal("valid ticket rejected")}
 if _,ok:=s.verifyEmbed("ticket",key+"x",now);ok{t.Fatal("tampering accepted")}
 if _,ok:=s.verifyEmbed("ticket",key,now.Add(time.Minute));ok{t.Fatal("expired ticket accepted")}
 if _,ok:=s.verifyEmbed("ticket",f,now);ok{t.Fatal("frame grant used as ticket")}
 session,e:=s.signEmbed("session",frame);if e!=nil{t.Fatal(e)}
 r:=httptest.NewRequest("GET",apiPrefix+"/me",nil);r.Header.Set(embedFrameHeader,f);r.Header.Set(embedSessionHeader,session)
 if !s.embeddedAuthenticated(r)||s.authenticated(r){t.Fatal("embed and admin sessions not isolated")}
 other:=frame;other.Parent="https://another.example.test";otherFrame,_:=s.signEmbed("frame",other)
 r.Header.Set(embedFrameHeader,otherFrame)
 if s.embeddedAuthenticated(r){t.Fatal("different frame origin accepted")}
 for _,path:=range []string{"/admin/sync","/admin/backup","/query-jobs/123/cancel","/admin/settings","/logout","/bills"}{
  if embeddedRouteAllowed(httptest.NewRequest("POST",apiPrefix+path,nil)){t.Fatalf("mutation allowed %s",path)}
 }
 if !embeddedRouteAllowed(httptest.NewRequest("POST",apiPrefix+"/queries",nil)){t.Fatal("read query blocked")}
 r=httptest.NewRequest("POST",apiPrefix+"/admin/sync",nil);r.Header.Set(embedFrameHeader,f);r.Header.Set(embedSessionHeader,session);r.Header.Set("X-Analytics-Action","1")
 r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
 called:=false;w:=httptest.NewRecorder()
 s.auth(func(http.ResponseWriter,*http.Request){called=true})(w,r)
 if called||w.Code!=403{t.Fatal("admin cookie elevated embedded request")}
 for _,q:=range []string{"?embed=1&page=rank&frame="+f,"?embed=1&page=logs&frame="+f,"?embed=1&page=rank&frame=invalid",""}{
  parent:=s.embedFrameParent(httptest.NewRequest("GET","/"+q,nil))
  want:="";if strings.HasPrefix(q,"?embed=1&page=rank&frame="+f){want=frame.Parent}
  if parent!=want{t.Fatalf("frame ancestor %q want %q",parent,want)}
 }
 body,_:=json.Marshal(map[string]string{"skey":key,"frame":f,"page":"rank"})
 ex:=httptest.NewRequest("POST",apiPrefix+"/embed/session",strings.NewReader(string(body)));ex.Header.Set("X-Analytics-Action","1")
 w=httptest.NewRecorder();s.exchangeEmbed(w,ex)
 if w.Code!=503{t.Fatal("missing redis did not fail closed",w.Code)}
}
func TestEmbedOriginAndCredentialValidation(t *testing.T){
 for _,raw:=range []string{"http://ops.example","https://ops.example/a","https://user@ops.example","https://ops.example?x=y","https://*","https://ops.example;frame-ancestors","https://ops.example:0","https://ops.example:99999"}{
  if _,ok:=embedOrigin(raw);ok{t.Fatalf("unsafe origin accepted: %q",raw)}
 }
 if v,ok:=embedOrigin("https://OPS.Example:443/");!ok||v!="https://ops.example"{t.Fatal(v,ok)}
 if _,_,ok:=validEmbedCredential("Bearer "+strings.Repeat("a",32),"42");!ok{t.Fatal("valid credential syntax rejected")}
 if _,_,ok:=validEmbedCredential("Bearer "+strings.Repeat("a",32),"0");ok{t.Fatal("missing identity accepted")}
 for _,tc:=range []struct{raw,want string}{
  {"http://localhost:3002","http://localhost:3002"},
  {"http://127.0.0.1:80","http://127.0.0.1"},
  {"http://[::1]:3002","http://[::1]:3002"},
  {"https://localhost:3002","https://localhost:3002"},
 }{
  if v,ok:=embedOrigin(tc.raw);!ok||v!=tc.want{t.Fatalf("origin %q got %q %v",tc.raw,v,ok)}
 }
 for _,raw:=range []string{"http://localhost.evil.example","http://192.168.1.10","http://0.0.0.0","http://localhost:3002/path","http://localhost@evil.example"}{
  if _,ok:=embedOrigin(raw);ok{t.Fatalf("unsafe HTTP origin accepted: %q",raw)}
 }
 for _,insecure:=range []bool{false,true}{
  s:=&Server{opt:Options{Mode:"mirror",InsecureHTTP:insecure}}
  if !s.embedAvailable(){t.Fatal("standalone cookie policy disabled embedding")}
  r:=httptest.NewRequest("POST",apiPrefix+"/embed/ticket",nil);r.Header.Set("X-Analytics-Action","1")
  w:=httptest.NewRecorder();s.issueEmbed(w,r)
  if w.Code!=401||!strings.Contains(w.Body.String(),"EMBED_ADMIN_REQUIRED"){t.Fatal("missing admin credential not rejected",w.Code,w.Body.String())}
  frame:=embedClaims{Page:"overview",Parent:"http://localhost:3002",Nonce:strings.Repeat("c",32),UserID:42,Expires:time.Now().Add(time.Minute).Unix()}
  f,e:=s.signEmbed("frame",frame);if e!=nil{t.Fatal(e)}
  session,e:=s.signEmbed("session",frame);if e!=nil{t.Fatal(e)}
  r=httptest.NewRequest("GET",apiPrefix+"/me",nil);r.Header.Set(embedFrameHeader,f);r.Header.Set(embedSessionHeader,session)
  if !s.embeddedAuthenticated(r){t.Fatal("loopback frame auth failed")}
  if got:=s.embedFrameParent(httptest.NewRequest("GET","/?embed=1&page=overview&frame="+f,nil));got!=frame.Parent{t.Fatal("loopback parent CSP mismatch",got)}
 }
 s:=&Server{opt:Options{Mode:"demo",InsecureHTTP:true}}
 w:=httptest.NewRecorder();s.issueEmbed(w,httptest.NewRequest("POST",apiPrefix+"/embed/ticket",nil))
 if w.Code!=403||!strings.Contains(w.Body.String(),"EMBED_MIRROR_REQUIRED"){t.Fatal("demo mode accepted",w.Code,w.Body.String())}
}

// newTestEmbedHeaders produces an already-exchanged session using the same
// v2 signing contract as exchangeEmbed, without requiring PG or Redis in
// management-handler unit tests. Always prove the credentials pass /me so
// a 401 cannot masquerade as a successful authorization fence.
func newTestEmbedHeaders(t *testing.T,s *Server)http.Header{
 t.Helper()
 now:=time.Now()
 frame:=embedClaims{Page:"overview",Parent:"https://ops.example.test",Nonce:strings.Repeat("b",32),UserID:42,Expires:now.Add(embedSessionTTL+embedTicketTTL).Unix()}
 session:=frame;session.Expires=now.Add(embedSessionTTL).Unix()
 f,e:=s.signEmbed("frame",frame);if e!=nil{t.Fatal(e)}
 value,e:=s.signEmbed("session",session);if e!=nil{t.Fatal(e)}
 h:=make(http.Header)
 h.Set("X-Analytics-Embed","1")
 h.Set(embedFrameHeader,f)
 h.Set(embedSessionHeader,value)
 r:=httptest.NewRequest("GET",apiPrefix+"/me",nil)
 r.Header=h.Clone()
 if !s.embeddedAuthenticated(r)||s.authenticated(r){t.Fatal("invalid test embed identity")}
 w:=httptest.NewRecorder();s.ServeHTTP(w,r)
 var me struct{Role string `json:"role"`}
 if w.Code!=http.StatusOK||json.Unmarshal(w.Body.Bytes(),&me)!=nil||me.Role!="embed-readonly"{t.Fatalf("test embed session must be authenticated: %d %s",w.Code,w.Body.String())}
 return h
}
