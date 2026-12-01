package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "os"
 "strings"
 "testing"
 "testing/fstest"
 "time"
)
func TestPGHealthAdminOnlyAndDemoFence(t *testing.T){
 s:=&Server{opt:Options{Mode:"demo",Embed:EmbedConfig{Secret:strings.Repeat("a",40)}},mux:http.NewServeMux()}
 s.routes(fstest.MapFS{})
 req:=func(cookie *http.Cookie)*httptest.ResponseRecorder{
  r:=httptest.NewRequest("GET",apiPrefix+"/admin/pg-health",nil)
  if cookie!=nil{r.AddCookie(cookie)}
  w:=httptest.NewRecorder();s.ServeHTTP(w,r);return w
 }
 if w:=req(nil);w.Code!=401{t.Fatalf("no auth: %d",w.Code)}
 value,e:=s.embedSession();if e!=nil{t.Fatal(e)}
 if w:=req(&http.Cookie{Name:embedCookie,Value:value});w.Code!=403{t.Fatalf("embed allowed: %d",w.Code)}
 admin:=&http.Cookie{Name:"analytics_session",Value:s.session()}
 if w:=req(admin);w.Code!=409||!strings.Contains(w.Body.String(),"PG_HEALTH_MIRROR_ONLY"){t.Fatalf("demo probe: %d %s",w.Code,w.Body.String())}
 s.opt.Mode="mirror"
 s.pgHealthMu.Lock()
 w:=req(admin);s.pgHealthMu.Unlock()
 if w.Code!=200||!strings.Contains(w.Body.String(),`"refresh_deferred":true`)||!strings.Contains(w.Body.String(),`"checked_at":0`){t.Fatalf("concurrent health check: %d %s",w.Code,w.Body.String())}
 // No external connection needed to exercise cache and response contract.
 s.pgHealthLast.Store(&pgHealthReport{CheckedAt:time.Now().Unix(),Connected:true,SourceSite:"fixture",Sections:map[string]pgHealthSection{"identity":{OK:true,Data:json.RawMessage(`{"read_only":true}`)}}})
 s.pgHealthMu.Lock();w=req(admin);s.pgHealthMu.Unlock()
 if w.Code!=200||!strings.Contains(w.Body.String(),`"refresh_deferred":true`)||!strings.Contains(w.Body.String(),`"read_only":true`){t.Fatalf("busy health cache %d %s",w.Code,w.Body.String())}
 w=req(admin)
 if w.Code!=200||!strings.Contains(w.Body.String(),"\"read_only\":true")||w.Header().Get("Cache-Control")!="no-store"{t.Fatalf("cached health: %d %s",w.Code,w.Body.String())}
}
func TestPGHealthIsolatedPostgres(t *testing.T){
 dsn:=os.Getenv("ANALYTICS_TEST_PG_HEALTH_DSN")
 if dsn==""{t.Skip("explicit isolated PG health DSN required")}
 ctx,cancel:=context.WithTimeout(context.Background(),pgHealthTimeout);defer cancel()
 r:=collectPGHealth(ctx,Source{DSN:dsn,LocalSite:"isolated-health-fixture"})
 if !r.Connected{t.Fatal("isolated fixture connection failed")}
 for _,name:=range []string{"identity","settings","logs","indexes","activity"}{if !r.Sections[name].OK{t.Fatalf("catalog section %s: %s",name,r.Sections[name].Error)}}
 var identity struct{ReadOnly bool `json:"read_only"`}
 if e:=json.Unmarshal(r.Sections["identity"].Data,&identity);e!=nil||!identity.ReadOnly{t.Fatal("health queries not in read-only transaction")}
 var settings []struct{Name string `json:"name"`}
 if e:=json.Unmarshal(r.Sections["settings"].Data,&settings);e!=nil||len(settings)<15{t.Fatal("expected PG settings not returned")}
 var logs map[string]any
 if e:=json.Unmarshal(r.Sections["logs"].Data,&logs);e!=nil||logs==nil{t.Fatal("fixture public.logs required")}
}
