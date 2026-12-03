package mirror

import (
 "context"
 "encoding/json"
 "errors"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "testing/fstest"
 "time"

 "github.com/stretchr/testify/assert"
 "github.com/stretchr/testify/require"
)

func TestPGMaintenanceEndpointComesFromSource(t *testing.T){
 got,err:=readPGMaintenanceEndpoint(Source{DSN:"postgres://readonly:test@postgres.new-api:5432/new-api?sslmode=disable"})
 require.NoError(t,err)
 assert.Equal(t,pgMaintenanceEndpoint{Host:"postgres.new-api",Port:5432,Database:"new-api"},got)
 _,err=readPGMaintenanceEndpoint(Source{DSN:"postgres://readonly:test@pg-a:5432,pg-b:5432/new-api?sslmode=disable"})
 require.EqualError(t,err,"PG_MAINTENANCE_MULTIPLE_TARGETS")
}

func TestPGMaintenanceRestartReleasesHold(t *testing.T){
 base:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum-analyze",SourceIdentity:strings.Repeat("a",64),SourceSite:"fixture",Started:time.Now().Unix()}
 running:=base
 running.State,running.Phase="running","vacuum"
 // Written by the previous version, which kept the hold until a manual review.
 awaitingReview:=base
 awaitingReview.State,awaitingReview.Phase,awaitingReview.Error,awaitingReview.Finished="failed","preflight","PG_MAINTENANCE_NOT_QUIET",base.Started+5
 awaitingReview.TargetSystemID="12345678901234567890"
 for _,tc:=range []struct{
  name string
  record pgMaintenanceRecord
  state,code string
 }{
  {name:"执行中被重启记为中断",record:running,state:"interrupted",code:"PG_MAINTENANCE_RESTARTED"},
  {name:"旧版本待核验记录升级后直接放开",record:awaitingReview,state:"failed",code:"PG_MAINTENANCE_NOT_QUIET"},
 }{
  t.Run(tc.name,func(t *testing.T){
   dir:=t.TempDir()
   p:=filepath.Join(dir,pgMaintenanceFile)
   require.NoError(t,durableJSON(p,pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{tc.record}}))
   store,err:=NewStore(t.TempDir(),128,0)
   require.NoError(t,err)
   syncer:=&Syncer{Store:store}
   s:=&Server{opt:Options{Mode:"mirror",Runtime:&runtimeConfig{dir:dir}},syncer:syncer}
   require.NoError(t,s.initPGMaintenance())

   st:=syncer.Status()
   assert.True(t,st.Paused,"同步保持暂停，由人手动恢复")
   assert.False(t,st.PGMaintenanceHold)
   raw,err:=os.ReadFile(p)
   require.NoError(t,err)
   var disk pgMaintenanceLedger
   require.NoError(t,json.Unmarshal(raw,&disk))
   assert.False(t,disk.Hold)
   require.Len(t,disk.Records,1)
   assert.Equal(t,tc.state,disk.Records[0].State)
   assert.Equal(t,tc.code,disk.Records[0].Error)
   assert.Positive(t,disk.Records[0].Finished)
   assert.Positive(t,disk.Records[0].Released,"旧版本要求已释放的记录带 reviewed_at，否则回退后无法启动")
   assert.Equal(t,tc.record.TargetSystemID,disk.Records[0].TargetSystemID,"改写审计时保留旧记录字段")
   assert.True(t,syncer.Resume(),"不需要页面解锁即可恢复同步")
  })
 }
}

func TestPGMaintenanceFinishReleasesFence(t *testing.T){
 canceled,cancel:=context.WithCancel(context.Background())
 cancel()
 for _,tc:=range []struct{
  name string
  ctx context.Context
  err error
  state,code string
 }{
  {name:"成功后结束任务并释放执行门禁",ctx:context.Background(),state:"success"},
  {name:"失败后可以重试",ctx:context.Background(),err:errors.New("PG_MAINTENANCE_NOT_QUIET"),state:"failed",code:"PG_MAINTENANCE_NOT_QUIET"},
  {name:"取消后可以重试",ctx:canceled,err:errors.New("PG_MAINTENANCE_CANCELED"),state:"canceled",code:"PG_MAINTENANCE_CANCELED"},
 }{
  t.Run(tc.name,func(t *testing.T){
   record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum",State:"running",Phase:"vacuum",SourceIdentity:strings.Repeat("a",64),SourceSite:"fixture",Started:time.Now().Unix()}
   m:=&pgMaintenance{path:filepath.Join(t.TempDir(),pgMaintenanceFile)}
   require.NoError(t,m.persist(pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{record}}))
   _,stop:=context.WithCancel(context.Background())
   m.cancel,m.done=stop,make(chan struct{})
   store,err:=NewStore(t.TempDir(),128,0)
   require.NoError(t,err)
   s:=&Server{pgMaint:m,syncer:&Syncer{Store:store,status:SyncStatus{Paused:true,Running:true,PGMaintenanceHold:true}}}
   // startPGMaintenance hands both locks to the run.
   s.pgHealthMu.Lock()
   require.True(t, s.backups.tryAcquire(backupOperationPG))
   s.finishPGMaintenance(tc.ctx,tc.err)

   st:=s.syncer.Status()
   assert.True(t,st.Paused)
   assert.False(t,st.Running)
   assert.False(t,st.PGMaintenanceHold)
   assert.Nil(t,m.cancel)
   select{
   case <-m.done:
   default:
    t.Fatal("等待维护结束的关停流程不会被唤醒")
   }
   raw,err:=os.ReadFile(m.path)
   require.NoError(t,err)
   var disk pgMaintenanceLedger
   require.NoError(t,json.Unmarshal(raw,&disk))
   assert.False(t,disk.Hold)
   assert.Equal(t,tc.state,disk.Records[0].State)
   assert.Equal(t,tc.code,disk.Records[0].Error)
   assert.Equal(t,disk.Records[0].Finished,disk.Records[0].Released)
   assert.True(t,s.pgHealthMu.TryLock(),"诊断锁已释放")
   assert.Nil(t, s.backups.status().Active, "备份锁已释放")
  })
 }
}

func TestPGMaintenanceHTTPFences(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror"},mux:http.NewServeMux()}
 s.routes(fstest.MapFS{})
 embedded:=newTestEmbedHeaders(t,s)
 do:=func(method,path,body string,cookie *http.Cookie,action bool,headers ...http.Header)*httptest.ResponseRecorder{
  r:=httptest.NewRequest(method,apiPrefix+path,strings.NewReader(body))
  if len(headers)>0{r.Header=headers[0].Clone()}
  if cookie!=nil{r.AddCookie(cookie)}
  if action{r.Header.Set("X-Analytics-Action","1")}
  w:=httptest.NewRecorder()
  s.ServeHTTP(w,r)
  return w
 }
 const path="/admin/pg-maintenance"
 valid:=`{"action":"vacuum","source_identity":"`+strings.Repeat("a",64)+`","password":"test-secret","stopped":true,"backup_verified":true,"disk_wal_verified":true}`
 assert.Equal(t,http.StatusUnauthorized,do("GET",path,"",nil,false).Code)
 admin:=&http.Cookie{Name:"analytics_session",Value:s.session()}
 for _,cookie:=range []*http.Cookie{nil,admin}{
  for _,tc:=range []struct{method,path,body string;action bool}{
   {"GET",path,"",false},
   {"POST",path+"/start",valid,true},
   {"POST",path+"/cancel","{}",true},
  }{
   w:=do(tc.method,tc.path,tc.body,cookie,tc.action,embedded)
   assert.Equal(t,http.StatusForbidden,w.Code)
   assert.Contains(t,w.Body.String(),"EMBED_READ_ONLY")
  }
 }
 w:=do("POST",path+"/start",valid,admin,true)
 assert.Equal(t,http.StatusConflict,w.Code)
 assert.Contains(t,w.Body.String(),"PG_MAINTENANCE_DISABLED")

 s.opt.PGMaintenance.Enabled=true
 s.opt.Runtime=&runtimeConfig{}
 s.pgMaint=&pgMaintenance{}
 assert.Equal(t,http.StatusForbidden,do("POST",path+"/start",valid,admin,false).Code,"缺少操作头")
 for _,body:=range []string{
  `{"action":"vacuum","sql":"DROP TABLE logs"}`,
  strings.Replace(valid,`"password"`,`"target_host":"other.example.invalid","password"`,1),
  strings.Replace(valid,`"password"`,`"username":"other","password"`,1),
 }{
  assert.Equal(t,http.StatusBadRequest,do("POST",path+"/start",body,admin,true).Code,"请求不能指定目标或账号：%s",body)
 }
 // A plain HTTP request without Origin or forwarded-proto headers passes the
 // entry gates and stops at the source binding check.
 w=do("POST",path+"/start",valid,admin,true)
 assert.Equal(t,http.StatusConflict,w.Code)
 assert.Contains(t,w.Body.String(),"PG_MAINTENANCE_SOURCE_CHANGED")
}

func TestPGMaintenanceKeepsPastSuccessAsAuditOnly(t *testing.T) {
 dir:=t.TempDir()
 source:=Source{DSN:"postgres://root:fixture@postgres:5432/new-api?sslmode=disable",LocalSite:"fixture"}
 id,e:=source.Identity();require.NoError(t,e)
 record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum-analyze",State:"success",SourceIdentity:id,Started:time.Now().Unix(),Window:8}
 require.NoError(t,durableJSON(filepath.Join(dir,pgMaintenanceFile),pgMaintenanceLedger{Version:1,Records:[]pgMaintenanceRecord{record},CompletedWindows:map[string]uint64{id:8}}))
 s:=&Server{mux:http.NewServeMux(),opt:Options{Mode:"mirror",Source:source,Runtime:&runtimeConfig{dir:dir},PGMaintenance:pgMaintenanceConfig{Enabled:true}}}
 require.NoError(t,s.initPGMaintenance())
 s.routes(fstest.MapFS{})
 r:=httptest.NewRequest(http.MethodGet,apiPrefix+"/admin/pg-maintenance",nil)
 r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
 w:=httptest.NewRecorder();s.ServeHTTP(w,r)
 require.Equal(t,http.StatusOK,w.Code)
 var status struct{Enabled,Closed,Active bool;Records []pgMaintenanceRecord}
 require.NoError(t,json.Unmarshal(w.Body.Bytes(),&status))
 assert.True(t,status.Enabled);assert.False(t,status.Closed);assert.False(t,status.Active)
 require.Len(t,status.Records,1);assert.Equal(t,"success",status.Records[0].State)
}

func TestPGOnlineMaintenanceRestoresSyncIntent(t *testing.T){
 for _,tc:=range []struct{name string; wasRunning,manualPause bool;err error;wantPaused bool}{
  {"running before successful maintenance",true,false,nil,false},
  {"already paused",false,false,nil,true},
  {"operator paused during maintenance",true,true,nil,true},
  {"backend exit verified after cancellation",true,false,&pgMaintenanceExitedError{errors.New("PG_MAINTENANCE_ONLINE_BLOCKING")},false},
  {"unconfirmed backend exit",true,false,errors.New("PG_MAINTENANCE_VACUUM_UNCONFIRMED"),true},
 }{
  t.Run(tc.name,func(t *testing.T){
   m:=&pgMaintenance{path:filepath.Join(t.TempDir(),pgMaintenanceFile)}
   record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum",State:"running",SourceIdentity:strings.Repeat("a",64),Started:time.Now().Unix(),SyncWasRunning:tc.wasRunning}
   require.NoError(t,m.persist(pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{record}}))
   _,m.cancel=context.WithCancel(context.Background());m.done=make(chan struct{})
   store,e:=NewStore(t.TempDir(),128,0);require.NoError(t,e)
   syncer:=&Syncer{Store:store,status:SyncStatus{Paused:true,Running:true,PGMaintenanceHold:true},pgMaintenanceKeepPaused:tc.manualPause}
   s:=&Server{pgMaint:m,syncer:syncer}
   s.pgHealthMu.Lock();require.True(t,s.backups.tryAcquire(backupOperationPG))
   s.finishPGMaintenance(context.Background(),tc.err)
   assert.Equal(t,tc.wantPaused,syncer.Status().Paused)
   assert.Equal(t,!tc.wantPaused,m.ledger.Records[0].SyncResumed)
  })
 }
}
