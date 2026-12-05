package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "os"
 "strings"
 "testing"
 "time"
)

func TestErrorFingerprint(t *testing.T){
 tests:=[]struct{raw,want string}{
  {"status_code=503, No available providers (cch_session_id: sess_mxafg45e_bdd24c29349b)","status_code=503, No available providers"},
  {"status_code=503, No available providers (cch_session_id: sess_other)","status_code=503, No available providers"},
  {"status_code=429, Rate limit 10","status_code=429, Rate limit 10"},
  {"status_code=429, Rate limit 100","status_code=429, Rate limit 100"},
  {"status_code=503, No available providers (tenant: production)","status_code=503, No available providers (tenant: production)"},
  {"status_code=503, No available providers (cch_session_id: sess_x) retry","status_code=503, No available providers (cch_session_id: sess_x) retry"},
 }
 for _,tt:=range tests{if got:=errorFingerprint(tt.raw);got!=tt.want{t.Errorf("fingerprint %q != %q",got,tt.want)}}
 if cleanableErrorFingerprint("token [REDACTED]")||cleanableErrorFingerprint("truncated…"){t.Fatal("unsafe fingerprint accepted")}
}
func TestErrorClusterCounts(t *testing.T){
 groups:=map[string]errorCluster{}
 for _,row:=range []struct{raw string;stamp int64}{{"status_code=503, No available providers (cch_session_id: sess_one)",20},{"status_code=503, No available providers (cch_session_id: sess_two)",10},{"status_code=429, Rate limit",30}}{
  if e:=addErrorCluster(groups,row.raw,row.stamp);e!=nil{t.Fatal(e)}
 }
 a:=groups["status_code=503, No available providers"]
 if len(groups)!=2||a.Count!=2||a.First!=10||a.Last!=20||a.Status!="503"||!a.Cleanable{t.Fatalf("wrong cluster: %+v",a)}
}

func TestErrorClusterRawPGTextIsScrubbedAndNotCleanable(t *testing.T){
 groups:=map[string]errorCluster{}
 for _,raw:=range []string{"status_code=401, api_key=sk-firstSecretValue12345","status_code=401, api_key=sk-secondSecretValue12345","status_code=503, "+strings.Repeat("中",2500),"status_code=503, line\nfeed"}{
  if e:=addErrorCluster(groups,raw,20);e!=nil{t.Fatal(e)}
 }
 if len(groups)!=3{t.Fatalf("expected three display groups, got %d",len(groups))}
 raw,e:=json.Marshal(groups);if e!=nil{t.Fatal(e)}
 for _,secret:=range []string{"firstSecretValue","secondSecretValue"}{if strings.Contains(string(raw),secret){t.Fatal("raw credential was retained")}}
 for key,item:=range groups{
  if item.Cleanable||len(key)>4096{t.Fatalf("unsafe display is cleanable or too long: %+v",item)}
 }
 if cleanableErrorFingerprint("status_code=503, line\nfeed"){t.Fatal("control characters accepted")}
}
func TestErrorGovernanceStatusDoesNotRequireArchiveTextOrSnapshot(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror",Source:Source{IncludeText:false}},errLogs:&errorGovernance{cluster:errorClusterView{State:"idle"}}}
 r:=httptest.NewRequest(http.MethodGet,"/api/analytics/v1/admin/error-governance",nil)
 r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
 w:=httptest.NewRecorder()
 s.errorGovernanceStatus(w,r)
 if w.Code!=http.StatusOK{t.Fatalf("status %d: %s",w.Code,w.Body.String())}
 var view map[string]any
 if e:=json.Unmarshal(w.Body.Bytes(),&view);e!=nil{t.Fatal(e)}
 if view["cluster_source"]!="duckdb"||view["available"]!=true||view["now"].(float64)<=0{t.Fatalf("invalid PG status: %v",view)}
 if _,ok:=view["text_enabled"];ok{t.Fatal("archive text must not gate PG clustering")}
}
func TestErrorCleanupPreviewRequiresCurrentCleanableCluster(t *testing.T){
 end:=time.Now().Unix()-60
 g:=&errorGovernance{cluster:errorClusterView{ID:"current",State:"ready",Start:end-60,End:end,Items:[]errorCluster{{Fingerprint:"status_code=503, busy",Cleanable:false}}}}
 s:=&Server{errLogs:g}
 for _,tt:=range []struct{id string;status int;code string}{{"old",409,"ERROR_CLUSTER_RESCAN_REQUIRED"},{"current",400,"ERROR_CLEANUP_INVALID_TARGET"}}{
  body,_:=json.Marshal(map[string]any{"cluster_id":tt.id,"fingerprint":"status_code=503, busy","start":end-60,"end":end})
  r:=httptest.NewRequest(http.MethodPost,"/api/analytics/v1/admin/error-governance/preview",strings.NewReader(string(body)))
  r.Header.Set("Content-Type","application/json")
  r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
  w:=httptest.NewRecorder();s.previewErrorCleanup(w,r)
  if w.Code!=tt.status||!strings.Contains(w.Body.String(),tt.code){t.Fatalf("wrong response: %d %s",w.Code,w.Body.String())}
 }
}

func TestLocalErrorMetadataDoesNotArchiveBody(t *testing.T){
 const fp="status_code=503, No available providers"
 raw:=fp+" (cch_session_id: sess_private_unique)"
 r:=Row{ID:1,CreatedAt:1795700000,Type:5,Content:raw}
 if e:=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 var detail map[string]any
 if e:=json.Unmarshal([]byte(r.Detail),&detail);e!=nil{t.Fatal(e)}
 if detail[errorLabelKey]!=fp||detail[errorCleanableKey]!=true{t.Fatalf("bad fingerprint metadata: %v",detail)}
 if r.Content!=""||strings.Contains(r.Detail,"sess_private_unique")||detail["content"]!=nil{t.Fatal("raw body leaked to archive")}
 r=Row{ID:2,CreatedAt:1795700000,Type:2,Content:raw}
 if e:=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 if strings.Contains(r.Detail,errorLabelKey)||strings.Contains(r.Detail,fp){t.Fatal("consume metadata changed")}
 r=Row{ID:3,CreatedAt:1795700000,Type:5,Content:"status_code=401, api_key=sk-privateValue12345678"}
 if e:=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 if strings.Contains(r.Detail,"privateValue"){t.Fatal("known credential leaked")}
 var d map[string]any;_ = json.Unmarshal([]byte(r.Detail),&d)
 if d[errorCleanableKey]!=false{t.Fatal("redacted label is cleanable")}
 r=Row{ID:4,CreatedAt:1795700000,Type:5,Content:strings.Repeat("x",8000)}
 if e:=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 _ = json.Unmarshal([]byte(r.Detail),&d)
 if d[errorLabelKey]!=""||d[errorCleanableKey]!=false{t.Fatal("possibly truncated source accepted")}
}
func TestLocalErrorClustersWithUnreachablePG(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=int64(1795700000)
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 const fp="status_code=503, No available providers"
 rows:=[]Row{
  {ID:1,CreatedAt:start+1,Type:5,Content:fp+" (cch_session_id: sess_one)"},
  {ID:2,CreatedAt:start+2,Type:5,Content:fp+" (cch_session_id: sess_two)"},
  {ID:3,CreatedAt:start+3,Type:2,Content:fp},
  {ID:4,CreatedAt:start+4,Type:5,Content:"status_code=429, Rate limit"},
  {ID:5,CreatedAt:start+5,Type:5,Content:""},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 // Simulate an old immutable archive that did not have fingerprint metadata.
 rows[3].Detail="{}";rows[3].RowHash=strings.Repeat("1",64)
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+10,nil);if e!=nil{t.Fatal(e)}
 source:=Source{DSN:"postgres://unreachable:test@127.0.0.1:1/no_pg?sslmode=disable",LocalSite:"local"}
 id,e:=source.Identity();if e!=nil{t.Fatal(e)}
 job:=errorClusterView{ID:"local-test",Source:id,Snapshot:m.ID,State:"running",Start:start,End:start+10,BatchSize:100,IntervalMS:1000}
 g:=&errorGovernance{dir:t.TempDir(),cluster:job}
 s:=&Server{opt:Options{Source:source,Mode:"mirror"},errLogs:g,store:store}
 if e=s.executeErrorClusters(ctx,job,m);e!=nil{t.Fatal(e)}
 got:=g.clusterView()
 if got.Total!=4||got.Missing!=2||got.LegacyMissing!=1||len(got.Items)!=1||got.Items[0].Fingerprint!=fp||got.Items[0].Count!=2{t.Fatalf("wrong local result: %+v",got)}
 path,e:=errorCatalogPath(g.dir,id);if e!=nil{t.Fatal(e)}
 keysFile,e:=os.CreateTemp(g.dir,"keys-");if e!=nil{t.Fatal(e)};defer keysFile.Close()
 n,e:=s.exportLocalErrorKeys(ctx,path,job.ID,fp,keysFile,2);if e!=nil||n!=2{t.Fatalf("local candidate export: %d %v",n,e)}
 keys,e:=readErrorKeys(keysFile,n);if e!=nil||len(keys)!=2{t.Fatalf("local candidate read: %v %v",keys,e)}
 for _,key:=range keys{if key.ID!=1&&key.ID!=2{t.Fatal("unrelated record in candidates")}}
}
