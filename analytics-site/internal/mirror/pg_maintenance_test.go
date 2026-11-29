package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "testing/fstest"
 "time"

 "github.com/stretchr/testify/require"
)
func TestPGMaintenanceSeparateLoginAndTransport(t *testing.T){
 source:=Source{DSN:"postgres://readonly:test@127.0.0.1:5432/fixture?sslmode=disable",LocalSite:"fixture"}
 req:=pgMaintenanceRequest{TargetHost:"127.0.0.1",TargetPort:5432,TargetDatabase:"fixture"}
 if e:=validatePGMaintenanceEndpoint(source,req);e!=nil{t.Fatal(e)}
 req.TargetDatabase="production";if e:=validatePGMaintenanceEndpoint(source,req);e==nil{t.Fatal("different target admitted")}
 req.User="readonly"; req.Environment="test"
 policy:=pgMaintenanceConfig{Enabled:true,Transport:"trusted-private-network"}
 require.EqualError(t,validatePGMaintenanceLogin(source,req,policy),"PG_MAINTENANCE_SEPARATE_ROLE_REQUIRED")
 policy.AllowSourceRole=true
 require.NoError(t,validatePGMaintenanceLogin(source,req,policy))
 req.Environment="production"
 require.EqualError(t,validatePGMaintenanceLogin(source,req,policy),"PG_MAINTENANCE_SEPARATE_ROLE_REQUIRED")
 req.User="maint"
 policy.Transport="verify-full"
 require.EqualError(t,validatePGMaintenanceLogin(source,req,policy),"PG_MAINTENANCE_VERIFIED_TLS_REQUIRED")
 policy.Transport="trusted-private-network"
 require.NoError(t,validatePGMaintenanceLogin(source,req,policy))
}
func TestPGMaintenanceAuditRestartFence(t *testing.T){
 dir:=t.TempDir()
 record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum-analyze",State:"running",Phase:"vacuum",SourceIdentity:strings.Repeat("a",64),SourceSite:"fixture",Started:time.Now().Unix()}
 ledger:=pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{record}}
 p:=filepath.Join(dir,pgMaintenanceFile)
 if e:=durableJSON(p,ledger);e!=nil{t.Fatal(e)}
 store,e:=NewStore(t.TempDir(),128,0);if e!=nil{t.Fatal(e)}
 syncer:=&Syncer{Store:store}
 s:=&Server{opt:Options{Mode:"mirror",Runtime:&runtimeConfig{dir:dir}},syncer:syncer}
 if e=s.initPGMaintenance();e!=nil{t.Fatal(e)}
 st:=syncer.Status()
 if !st.Paused||!st.PGMaintenanceHold||syncer.Resume(){t.Fatalf("interrupted maintenance failed open %+v",st)}
 syncer.Pause(false);if !syncer.Status().Paused{t.Fatal("internal pause helper bypassed hold")}
 if _,_,e=syncer.reserveBulk(context.Background(),1700000000,1700000100,1,true);e==nil{t.Fatal("bulk admitted despite hold")}
 m:=s.pgMaint
 if m.ledger.Records[0].State!="interrupted"||m.ledger.Records[0].Finished<=0||m.cancel!=nil{t.Fatalf("restart history %+v",m.ledger)}
 raw,e:=os.ReadFile(p);if e!=nil{t.Fatal(e)}
 var disk pgMaintenanceLedger
 if json.Unmarshal(raw,&disk)!=nil||!disk.Hold||disk.Records[0].State!="interrupted"{t.Fatal("restart fence not persisted")}
 // A fully reviewed record does not re-establish the hold on next boot.
 disk.Hold=false;disk.Records[0].Reviewed=time.Now().Unix()
 if e=durableJSON(p,disk);e!=nil{t.Fatal(e)}
 s=&Server{opt:s.opt,syncer:&Syncer{Store:store}}
 if e=s.initPGMaintenance();e!=nil||s.syncer.Status().PGMaintenanceHold{t.Fatal("reviewed hold was resurrected",e)}
}
func TestPGMaintenanceHTTPFences(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror",PGMaintenance:pgMaintenanceConfig{Enabled:false,Origin:"https://analytics.example.invalid"},Embed:EmbedConfig{Secret:strings.Repeat("a",40)}},mux:http.NewServeMux()}
 s.routes(fstest.MapFS{})
 do:=func(method,path,body string,cookie *http.Cookie,origin,scheme string,action bool)*httptest.ResponseRecorder{
  r:=httptest.NewRequest(method,apiPrefix+path,strings.NewReader(body))
  if cookie!=nil{r.AddCookie(cookie)}
  if action{r.Header.Set("X-Analytics-Action","1")}
  r.Header.Set("Origin",origin);r.Header.Set("X-Forwarded-Proto",scheme)
  w:=httptest.NewRecorder();s.ServeHTTP(w,r);return w
 }
 const path="/admin/pg-maintenance"
 if w:=do("GET",path,"",nil,"","",false);w.Code!=401{t.Fatalf("unauthenticated %d",w.Code)}
 embed,e:=s.embedSession();if e!=nil{t.Fatal(e)}
 if w:=do("GET",path,"",&http.Cookie{Name:embedCookie,Value:embed},"","",false);w.Code!=403{t.Fatalf("embed access %d",w.Code)}
 admin:=&http.Cookie{Name:"analytics_session",Value:s.session()}
 if w:=do("POST",path+"/start","{}",admin,"https://analytics.example.invalid","https",true);w.Code!=409{t.Fatalf("disabled start %d",w.Code)}
 s.opt.PGMaintenance.Enabled=true;s.opt.Runtime=&runtimeConfig{};s.pgMaint=&pgMaintenance{}
 if w:=do("POST",path+"/start","{}",admin,"https://wrong.example.invalid","https",true);w.Code!=403{t.Fatalf("origin check %d",w.Code)}
 if w:=do("POST",path+"/start","{}",admin,"https://analytics.example.invalid","http",true);w.Code!=403{t.Fatalf("HTTPS check %d",w.Code)}
 if w:=do("POST",path+"/start","{}",admin,"https://analytics.example.invalid","https",false);w.Code!=403{t.Fatalf("action header check %d",w.Code)}
 if w:=do("POST",path+"/start",`{"action":"vacuum","sql":"DROP TABLE logs"}`,admin,"https://analytics.example.invalid","https",true);w.Code!=400{t.Fatalf("arbitrary SQL accepted %d",w.Code)}
}


func TestPGMaintenanceLegacyReviewKeepsHold(t *testing.T){
 // Old audit files may lack independent instance evidence. Do not
 // reconstruct it from whatever happens to answer the current DSN.
 record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),State:"interrupted",SourceSite:"fixture",SourceIdentity:strings.Repeat("a",64)}
 m:=&pgMaintenance{path:filepath.Join(t.TempDir(),pgMaintenanceFile)}
 if e:=m.persist(pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{record}});e!=nil{t.Fatal(e)}
 s:=&Server{opt:Options{Mode:"mirror",Source:Source{LocalSite:"fixture"},PGMaintenance:pgMaintenanceConfig{Origin:"https://analytics.example.invalid"}},pgMaint:m,syncer:&Syncer{status:SyncStatus{Paused:true,PGMaintenanceHold:true}}}
 req:=httptest.NewRequest("POST",apiPrefix+"/admin/pg-maintenance/review",strings.NewReader(`{"id":"`+record.ID+`","confirmation":"REVIEW fixture"}`))
 req.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
 req.Header.Set("Origin","https://analytics.example.invalid")
 req.Header.Set("X-Forwarded-Proto","https")
 w:=httptest.NewRecorder()
 s.reviewPGMaintenance(w,req)
 if w.Code!=409||!strings.Contains(w.Body.String(),"PG_MAINTENANCE_REVIEW_ID_MISSING")||!m.ledger.Hold||!s.syncer.status.PGMaintenanceHold||!s.syncer.status.Paused{t.Fatalf("unsafe review: %d %s",w.Code,w.Body.String())}
 raw,e:=os.ReadFile(m.path);if e!=nil{t.Fatal(e)}
 var disk pgMaintenanceLedger
 if json.Unmarshal(raw,&disk)!=nil||!disk.Hold||disk.Records[0].Reviewed!=0{t.Fatal("rejected review changed durable hold")}
}
