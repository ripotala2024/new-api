package mirror

import (
 "bytes"
 "context"
 "crypto/tls"
 "crypto/x509"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net/http"
 "os"
 "regexp"
 "sort"
 "strings"
 "time"
)

const kubeConfigHistoryAnnotation="analytics-site/config-history-v1"
const kubeTokenDir="/var/run/analytics-kube"
const kubeLockKey="ANALYTICS_CONFIG_LOCKED"
var kubeNamePattern=regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var errKubeConflict=errors.New("K3S_CONFIG_CONFLICT")
type kubeConfigClient struct {
 namespace,name,pod,uid,base,tokenPath string
 http *http.Client
}
type kubeMeta struct{
 Name string `json:"name"`
 Namespace string `json:"namespace"`
 UID string `json:"uid"`
 ResourceVersion string `json:"resourceVersion"`
 Annotations map[string]string `json:"annotations"`
 Owners []struct{Kind string `json:"kind"`; Name string `json:"name"`; Controller bool `json:"controller"`} `json:"ownerReferences"`
}
type kubeConfigMap struct{
 Metadata kubeMeta `json:"metadata"`
 Data map[string]string `json:"data"`
 Immutable bool `json:"immutable"`
}
type kubeChange struct{
 At int64 `json:"at"`
 Before map[string]string `json:"before"`
 After map[string]string `json:"after"`
}
type kubeEdit struct{
 Version string `json:"resource_version"`
 Changes map[string]string `json:"changes"`
 Rollback bool `json:"rollback"`
 Confirm bool `json:"confirm"`
}
func newKubeConfigClient()(*kubeConfigClient,error){
 name:=os.Getenv("ANALYTICS_KUBE_CONFIGMAP")
 if name==""{if os.Getenv("KUBERNETES_SERVICE_HOST")!=""{return nil,errors.New("K3s 专用配置权限尚未安装")};return nil,nil}
 ns,pod,uid:=os.Getenv("ANALYTICS_KUBE_NAMESPACE"),os.Getenv("ANALYTICS_KUBE_POD"),os.Getenv("ANALYTICS_KUBE_POD_UID")
 if !kubeNamePattern.MatchString(ns)||!kubeNamePattern.MatchString(name)||!kubeNamePattern.MatchString(pod)||!strings.HasSuffix(name,"-config")||pod!=strings.TrimSuffix(name,"-config")+"-0"||uid==""{return nil,errors.New("invalid K3s application identity")}
 ca,e:=os.ReadFile(kubeTokenDir+"/ca.crt");if e!=nil{return nil,errors.New("K3s CA unavailable")}
 pool:=x509.NewCertPool();if !pool.AppendCertsFromPEM(ca){return nil,errors.New("K3s CA invalid")}
 tr:=&http.Transport{TLSClientConfig:&tls.Config{RootCAs:pool,MinVersion:tls.VersionTLS12},MaxIdleConnsPerHost:2,IdleConnTimeout:30*time.Second}
 return &kubeConfigClient{ns,name,pod,uid,"https://kubernetes.default.svc",kubeTokenDir+"/token",&http.Client{Transport:tr,Timeout:8*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}},nil
}
func(k *kubeConfigClient) path(kind,name string)string{return "/api/v1/namespaces/"+k.namespace+"/"+kind+"/"+name}
func(k *kubeConfigClient) call(ctx context.Context,method,path,contentType string,body any,out any)error{
 token,e:=os.ReadFile(k.tokenPath);if e!=nil||len(token)==0||len(token)>32768{return errors.New("K3S_TOKEN_UNAVAILABLE")}
 var reader io.Reader
 if body!=nil{raw,e:=json.Marshal(body);if e!=nil{return e};reader=bytes.NewReader(raw)}
 req,e:=http.NewRequestWithContext(ctx,method,k.base+path,reader);if e!=nil{return errors.New("K3S_REQUEST_INVALID")}
 req.Header.Set("Authorization","Bearer "+strings.TrimSpace(string(token)))
 req.Header.Set("Accept","application/json")
 if contentType!=""{req.Header.Set("Content-Type",contentType)}
 resp,e:=k.http.Do(req);if e!=nil{return errors.New("K3S_API_UNAVAILABLE")}
 defer resp.Body.Close()
 if resp.StatusCode==409{return errKubeConflict}
 if resp.StatusCode==401||resp.StatusCode==403{return errors.New("K3S_RBAC_DENIED")}
 if resp.StatusCode<200||resp.StatusCode>=300{return fmt.Errorf("K3S_API_HTTP_%d",resp.StatusCode)}
 if out==nil{return nil}
 raw,e:=io.ReadAll(io.LimitReader(resp.Body,2*1024*1024+1));if e!=nil||len(raw)>2*1024*1024||json.Unmarshal(raw,out)!=nil{return errors.New("K3S_RESPONSE_INVALID")}
 return nil
}
func(k *kubeConfigClient) get(ctx context.Context)(m kubeConfigMap,e error){
 e=k.call(ctx,"GET",k.path("configmaps",k.name),"",nil,&m)
 if e==nil&&(m.Metadata.Name!=k.name||m.Metadata.Namespace!=k.namespace||m.Metadata.ResourceVersion==""||m.Data==nil){e=errors.New("K3S_CONFIG_IDENTITY_CHANGED")}
 return
}
func kubeEditable(key string)bool{
 switch strings.TrimPrefix(key,"ANALYTICS_"){
 case "ENVIRONMENT_NAME","PG_MAINTENANCE_ENABLED","START_PAUSED","HISTORY_SCAN_DAYS","CATCHUP_BATCH_SIZE","CATCHUP_IO_BYTES_PER_SEC","SYNC_INTERVAL_SECONDS","CORRECTION_SECONDS","IO_BYTES_PER_SEC","IO_OPS_PER_SEC","DUCKDB_MEMORY_MB","DUCKDB_THREADS","DUCKDB_SPILL_MB","AUTO_WARM_ENABLED","HISTORY_WARM_DAYS","HISTORY_CACHE_TTL_SECONDS","ROLLING_CACHE_TTL_SECONDS","SELF_CACHE_TTL_SECONDS","SELF_RANKING_MEMORY_MB","SELF_RANKING_SPILL_MB","SELF_RANKING_HTTP_CONCURRENCY","SELF_RANKING_COLD_CONCURRENCY","SELF_RANKING_TIMEOUT_SECONDS","CUSTOMER_API_MAX_LAG_SECONDS","QUOTA_PER_UNIT","CURRENCY_RATE","BACKUP_STAGING_MAX_MB":
  return strings.HasPrefix(key,"ANALYTICS_")
 }
 return false
}
func kubeHistory(m kubeConfigMap)([]kubeChange,error){
 h:=[]kubeChange{}
 raw:=m.Metadata.Annotations[kubeConfigHistoryAnnotation]
 if raw==""{return h,nil}
 if len(raw)>65536||json.Unmarshal([]byte(raw),&h)!=nil||len(h)>12{return nil,errors.New("K3S_HISTORY_INVALID")}
 for _,r:=range h{
  if r.At<=0||len(r.Before)==0||len(r.Before)!=len(r.After){return nil,errors.New("K3S_HISTORY_INVALID")}
  for k:=range r.Before{if k!=kubeLockKey&&!kubeEditable(k){return nil,errors.New("K3S_HISTORY_INVALID")};if _,ok:=r.After[k];!ok{return nil,errors.New("K3S_HISTORY_INVALID")}}
 }
 return h,nil
}
func kubeLocks(raw string)map[string]bool{
 out:=map[string]bool{};for _,k:=range strings.Split(raw,","){if k=strings.TrimSpace(k);k!=""{out[k]=true}}
 return out
}
func kubeLockString(locks map[string]bool)string{
 keys:=[]string{};for k:=range locks{keys=append(keys,k)};sort.Strings(keys);return strings.Join(keys,",")
}
func kubeCandidate(m kubeConfigMap,req kubeEdit,fields map[string]runtimeField)(kubeChange,error){
 var change kubeChange
 if req.Version!=m.Metadata.ResourceVersion{return change,errKubeConflict}
 if m.Immutable{return change,errors.New("K3S_CONFIG_IMMUTABLE")}
 h,e:=kubeHistory(m);if e!=nil{return change,e}
 if req.Rollback{
  if len(req.Changes)>0||len(h)==0{return change,errors.New("K3S_ROLLBACK_UNAVAILABLE")}
  last:=h[0]
  for k,v:=range last.After{if m.Data[k]!=v{return change,errKubeConflict}}
  a,b:=kubeLocks(last.Before[kubeLockKey]),kubeLocks(last.After[kubeLockKey])
  for k:=range a{if !b[k]&&!kubeEditable(k){return change,errors.New("K3S_HISTORY_INVALID")}}
  for k:=range b{if !a[k]&&!kubeEditable(k){return change,errors.New("K3S_HISTORY_INVALID")}}
  change=kubeChange{time.Now().Unix(),cloneValues(last.After),cloneValues(last.Before)}
 }else{
  if len(req.Changes)==0||len(req.Changes)>32{return change,errors.New("K3S_NO_CHANGES")}
  change=kubeChange{time.Now().Unix(),map[string]string{},map[string]string{}}
  locks:=kubeLocks(m.Data[kubeLockKey])
  for k,v:=range req.Changes{
   old,exists:=m.Data[k];f,ok:=fields[k]
   if !exists||!ok||f.Secret||!kubeEditable(k){return kubeChange{},errors.New("K3S_FIELD_PROTECTED")}
   if e=f.validate(v);e!=nil{return kubeChange{},e}
   if k=="ANALYTICS_ENVIRONMENT_NAME"&&len([]rune(v))>80{return kubeChange{},errors.New("invalid ANALYTICS_ENVIRONMENT_NAME")}
   if old==v&&locks[k]{continue}
   change.Before[k]=old;change.After[k]=v;locks[k]=true
  }
  if len(change.After)==0{return change,errors.New("K3S_NO_CHANGES")}
  change.Before[kubeLockKey]=m.Data[kubeLockKey];change.After[kubeLockKey]=kubeLockString(locks)
 }
 for k,v:=range change.After{
  if k==kubeLockKey{for key:=range kubeLocks(v){if _,ok:=fields[key];!ok{return kubeChange{},errors.New("K3S_LOCK_INVALID")}};continue}
  f,ok:=fields[k];if !ok||f.Secret||!kubeEditable(k)||f.validate(v)!=nil{return kubeChange{},errors.New("K3S_FIELD_PROTECTED")}
 }
 return change,nil
}
func(k *kubeConfigClient) patch(ctx context.Context,m kubeConfigMap,change kubeChange)(kubeConfigMap,error){
 var out kubeConfigMap
 h,e:=kubeHistory(m);if e!=nil{return out,e}
 h=append([]kubeChange{change},h...);if len(h)>12{h=h[:12]}
 raw,e:=json.Marshal(h);if e!=nil||len(raw)>65536{return out,errors.New("K3S_HISTORY_LIMIT")}
 patch:=map[string]any{"metadata":map[string]any{"resourceVersion":m.Metadata.ResourceVersion,"annotations":map[string]string{kubeConfigHistoryAnnotation:string(raw)}},"data":change.After}
 e=k.call(ctx,"PATCH",k.path("configmaps",k.name),"application/merge-patch+json",patch,&out)
 if e==nil&&(out.Metadata.Name!=k.name||out.Metadata.Namespace!=k.namespace||out.Metadata.ResourceVersion==""){e=errors.New("K3S_RESPONSE_INVALID")}
 return out,e
}
func(s *Server) kubeView(m kubeConfigMap)map[string]any{
 c:=s.opt.Runtime
 h,herr:=kubeHistory(m)
 if herr!=nil{h=nil}
 locks:=kubeLocks(m.Data[kubeLockKey])
 fields:=[]map[string]any{}
 pending:=false
 for _,f:=range runtimeFields(){
  v,ok:=m.Data[f.Key];if !ok||!kubeEditable(f.Key)||f.Secret{continue}
  active:=c.active[f.Key];_,override:=c.state.Current.Values[f.Key]
  fieldPending:=c.base[f.Key]!=v||locks[f.Key]&&active!=v||c.locked[f.Key]!=locks[f.Key]&&runtimeEditable(f)
  pending=pending||fieldPending||c.base[f.Key]!=v
  fields=append(fields,map[string]any{"field":f,"value":v,"active":active,"portal_override":override&&!c.locked[f.Key],"locked":locks[f.Key],"pending":fieldPending,"editable":!m.Immutable})
 }
 return map[string]any{"enabled":true,"namespace":s.kube.namespace,"name":s.kube.name,"pod":s.kube.pod,"resource_version":m.Metadata.ResourceVersion,"fields":fields,"history":h,"restart_required":pending||c.hasPending(),"immutable":m.Immutable}
}
func(s *Server) kubeConfigStatus(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 if s.kube==nil||s.opt.Runtime==nil{writeJSON(w,200,map[string]any{"enabled":false,"reason":s.kubeError});return}
 m,e:=s.kube.get(r.Context());if e!=nil{writeJSON(w,200,map[string]any{"enabled":true,"error":e.Error()});return}
 c:=s.opt.Runtime;c.mu.Lock();defer c.mu.Unlock()
 writeJSON(w,200,s.kubeView(m))
}
func(s *Server) kubeConfigEdit(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 c:=s.opt.Runtime
 if s.kube==nil||c==nil{fail(w,409,"K3S_CONFIG_DISABLED");return}
 var req kubeEdit
 if decode(w,r,&req)!=nil{fail(w,400,"INVALID_CONFIG_REQUEST");return}
 c.mu.Lock();defer c.mu.Unlock()
 m,e:=s.kube.get(r.Context());if e!=nil{runtimeHTTPError(w,e);return}
 change,e:=kubeCandidate(m,req,c.fields);if e!=nil{runtimeHTTPError(w,e);return}
 base:=cloneValues(c.base)
 for k,v:=range m.Data{if f,ok:=c.fields[k];ok&&!f.Secret{if v==""&&f.Default!=""{v=f.Default};base[k]=v}}
 for k,v:=range change.After{base[k]=v}
 for k:=range kubeLocks(base[kubeLockKey]){if _,ok:=c.fields[k];!ok{runtimeHTTPError(w,errors.New("K3S_LOCK_INVALID"));return}}
 locks:=kubeLocks(base[kubeLockKey])
 desired:=cloneValues(base)
 for k,v:=range c.state.Current.Values{
  f:=c.fields[k]
  if runtimeEditable(f)&&!locks[k]&&(sharedCustomerAPIKey(k)==""||!locks[sharedCustomerAPIKey(k)]){desired[k]=v}
 }
 if _,_,e=s.validateRuntimeCandidate(desired);e!=nil{runtimeHTTPError(w,e);return}
 // Never use ConfigMap edits to bypass explicit source/backup validation.
 if len(runtimeRequiredTests(c.active,desired))>0{runtimeHTTPError(w,errors.New("K3S_PENDING_CONNECTION_CHANGE"));return}
 if !req.Confirm{writeJSON(w,200,map[string]any{"change":change,"restart_required":true});return}
 st:=s.syncer.Status()
 if st.Running||st.PGMaintenanceHold||st.Checkpoint!=nil||s.activationBlocked(){fail(w,409,"SYNC_BUSY");return}
 updated,e:=s.kube.patch(r.Context(),m,change);if e!=nil{runtimeHTTPError(w,e);return}
 writeJSON(w,200,s.kubeView(updated))
}
