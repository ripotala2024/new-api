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
)
func TestPGMaintenanceConfigAndSQLAllowlist(t *testing.T){
 env:=map[string]string{}
 get:=func(k string)string{return env[k]}
 c,e:=readPGMaintenanceConfig(get,"mirror",true);if e!=nil||c.Enabled||c.Transport!="verify-full"{t.Fatalf("default config %+v %v",c,e)}
 env["ANALYTICS_PG_MAINTENANCE_ENABLED"]="1"
 if _,e=readPGMaintenanceConfig(get,"mirror",false);e==nil{t.Fatal("enabled without HTTPS origin")}
 env["ANALYTICS_PG_MAINTENANCE_ORIGIN"]="https://analytics.example.invalid"
 if _,e=readPGMaintenanceConfig(get,"mirror",true);e==nil{t.Fatal("enabled with insecure cookies")}
 if _,e=readPGMaintenanceConfig(get,"demo",false);e==nil{t.Fatal("enabled in demo")}
 if c,e=readPGMaintenanceConfig(get,"mirror",false);e!=nil||!c.Enabled{t.Fatalf("valid config %+v %v",c,e)}
 env["ANALYTICS_PG_MAINTENANCE_ORIGIN"]="https://analytics.example.invalid/path"
 if _,e=readPGMaintenanceConfig(get,"mirror",false);e==nil{t.Fatal("accepted non-origin URL")}
 for _,v:=range []string{"VACUUM FULL","ALTER SYSTEM","select 1","vacuum;drop table public.logs",""}{
  if validPGMaintenanceAction(v)||len(pgMaintenanceCommands(v))!=0||len(pgMaintenanceSQL(v))!=0{t.Fatal("unknown operation accepted")}
 }
 if got:=pgMaintenanceCommands("vacuum-analyze");len(got)!=2||got[0]!="vacuum"||got[1]!="analyze"{t.Fatal("invalid verified sequence",got)}
 vacuum:=pgMaintenanceSQL("vacuum");analyze:=pgMaintenanceSQL("analyze")
 if len(vacuum)!=5||vacuum[4]!="VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs"||len(analyze)!=4||analyze[3]!="ANALYZE public.logs (request_id)"{t.Fatal("maintenance SQL changed")}
 req:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:strings.Repeat("a",64),Confirmation:"MAINTAIN site",User:"maintenance",Password:"test-secret",Stopped:true,Backup:true,Space:true}
 if !req.valid("site"){t.Fatal("valid one-shot request rejected")}
 req.Stopped=false;if req.valid("site"){t.Fatal("accepted missing stop acknowledgement")}
}
func TestPGMaintenanceSeparateLoginAndTransport(t *testing.T){
 source:=Source{DSN:"postgres://readonly:test@127.0.0.1:5432/fixture?sslmode=disable",LocalSite:"fixture"}
 if e:=validatePGMaintenanceLogin(source,"readonly","trusted-private-network");e==nil{t.Fatal("shared role allowed")}
 if e:=validatePGMaintenanceLogin(source,"maint","verify-full");e==nil{t.Fatal("unverified PG transport allowed by default")}
 if e:=validatePGMaintenanceLogin(source,"maint","trusted-private-network");e!=nil{t.Fatal(e)}
 target:=pgMaintenanceTarget{Database:"fixture",DatabaseOID:"1",LogsOID:"2",Address:"127.0.0.1",PostmasterStarted:"1",Primary:true,RequestID:true,Version:150000,Port:5432}
 restarted:=target;restarted.PostmasterStarted="2"
 if target==restarted||target.fingerprint()!=restarted.fingerprint(){t.Fatal("restart review fingerprint mismatch")}
 restarted.LogsOID="3";if target.fingerprint()==restarted.fingerprint(){t.Fatal("table identity change not fenced")}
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
 s.opt.PGMaintenance.Enabled=true;s.pgMaint=&pgMaintenance{}
 if w:=do("POST",path+"/start","{}",admin,"https://wrong.example.invalid","https",true);w.Code!=403{t.Fatalf("origin check %d",w.Code)}
 if w:=do("POST",path+"/start","{}",admin,"https://analytics.example.invalid","http",true);w.Code!=403{t.Fatalf("HTTPS check %d",w.Code)}
 if w:=do("POST",path+"/start","{}",admin,"https://analytics.example.invalid","https",false);w.Code!=403{t.Fatalf("action header check %d",w.Code)}
 if w:=do("POST",path+"/start",`{"action":"vacuum","sql":"DROP TABLE logs"}`,admin,"https://analytics.example.invalid","https",true);w.Code!=400{t.Fatalf("arbitrary SQL accepted %d",w.Code)}
}
