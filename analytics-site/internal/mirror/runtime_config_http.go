package mirror

import (
 "context"
 "errors"
 "net/http"
 "net/url"
 "os"
 "strconv"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
 "github.com/go-redis/redis/v8"
)
type runtimeFieldView struct{
 runtimeField
 Value *string `json:"value,omitempty"`
 ActiveValue *string `json:"active_value,omitempty"`
 Configured bool `json:"configured"`
 ActiveConfigured bool `json:"active_configured"`
 Source string `json:"source"`
 Locked bool `json:"locked"`
 Pending bool `json:"pending"`
 Editable bool `json:"editable"`
 Legacy bool `json:"legacy,omitempty"`
 Storage string `json:"storage,omitempty"`
 ConfigMapValue *string `json:"configmap_value,omitempty"`
 PortalOverride bool `json:"portal_override,omitempty"`
}
type runtimeConfigDiff struct{
 Key string `json:"key"`
 Label string `json:"label"`
 From string `json:"from"`
 To string `json:"to"`
 Apply string `json:"apply"`
 Secret bool `json:"secret"`
}
type runtimeEdit struct{
 ExpectedVersion uint64 `json:"expected_version"`
 KubeVersion string `json:"kube_resource_version,omitempty"`
 KubeRollback bool `json:"kube_rollback,omitempty"`
 Changes map[string]*string `json:"changes,omitempty"`
 RestoreVersion *uint64 `json:"restore_version,omitempty"`
 Confirm bool `json:"confirm,omitempty"`
 TestGroup string `json:"test_group,omitempty"`
}
func equalRuntimeValues(a,b map[string]string)bool{
 if len(a)!=len(b){return false};for k,v:=range a{if x,ok:=b[k];!ok||x!=v{return false}};return true
}
func(c *runtimeConfig) hasPending()bool{return !equalRuntimeValues(c.active,c.effective(c.state.Current.Values))}
func(c *runtimeConfig) view()map[string]any{
 values:=c.effective(c.state.Current.Values);active:=c.active
 fields:=[]runtimeFieldView{}
 for _,f:=range runtimeFields(){
  key:=f.Key;if retiredEmbedKey(key){continue};v,a:=values[key],active[key];pending:=v!=a
  _,saved:=c.state.Current.Values[key]
  legacy:=sharedCustomerAPIKey(key)!=""
  if legacy{
   // 旧字段只在仍沿用旧开关、留有 Portal 旧值或待生效时只读显示，供核对和清除。
   sw:="ANALYTICS_LOG_COMPAT_ENABLED";if strings.HasPrefix(key,"ANALYTICS_SELF_RANKING_"){sw="ANALYTICS_SELF_RANKING_ENABLED"}
   inUse:=values[customerAPIEnabled]==""&&values[sw]=="1"||active[customerAPIEnabled]==""&&active[sw]=="1"
   if !saved&&!pending&&!inUse{continue}
   if active[customerAPIEnabled]!=""{a=""}
  }else if key==customerAPIEnabled{v=customerAPISwitchValue(values);a=customerAPISwitchValue(active)}else if strings.HasPrefix(key,"ANALYTICS_CUSTOMER_API_")&&active[customerAPIEnabled]!="1"{a=""}
  row:=runtimeFieldView{runtimeField:f,Configured:v!="",ActiveConfigured:a!="",Source:"default",Locked:c.locked[key],Pending:pending,Editable:!c.locked[key]&&(!f.Secret||len(c.key)==32)&&!c.broken&&(!legacy||saved),Legacy:legacy}
  if key=="ANALYTICS_CONFIG_MASTER_KEY"{row.Configured=len(c.key)==32;row.ActiveConfigured=row.Configured}
  if c.fromEnv[key]{row.Source="environment"}
  if _,ok:=c.state.Current.Values[key];ok&&!c.locked[key]{row.Source="portal"}
  if c.locked[key]{row.Source="deployment"}
  if !f.Secret{row.Value=&v;row.ActiveValue=&a}
  fields=append(fields,row)
 }
 applyRuntimeBudgetBounds(fields,values,resourceSample())
 history:=[]map[string]any{}
 for _,r:=range c.state.History{history=append(history,map[string]any{"version":r.Version,"at":r.At})}
 return map[string]any{"version":c.state.Current.Version,"active_version":c.activeVersion,"restart_required":c.hasPending(),"encrypted":len(c.key)==32,"broken":c.broken,"fields":fields,"history":history,"directory":c.dir}
}
// Use the effective saved configuration, including ConfigMap and legacy
// switch semantics. The active engine limit remains separately observable
// in /status. Recompute from the static schema instead of clamping a
// previously narrowed field when a saved setting disables the peer.
func applyRuntimeBudgetBounds(fields []runtimeFieldView,values map[string]string,sample ResourceSample){
 peer:=0
 enabled:=values[customerAPIEnabled]
 if enabled==""{enabled=values["ANALYTICS_SELF_RANKING_ENABLED"]}
 if enabled=="1"{
  var e error
  peer,e=envIntFrom(valueGetter(values),"ANALYTICS_SELF_RANKING_MEMORY_MB",128,128,512)
  if e!=nil{peer=512} // invalid desired configuration must not advertise extra headroom
 }
 memory,threads:=ordinaryBudgetCeiling(sample,peer)
 for i:=range fields{
  switch fields[i].Key{
  case "ANALYTICS_DUCKDB_MEMORY_MB":fields[i].Max=max(0,min(config.MaxDuckDBMemoryMB,memory))
  case "ANALYTICS_DUCKDB_THREADS":fields[i].Max=min(4,threads)
  }
 }
}
func(c *runtimeConfig) diff(before,after map[string]string)[]runtimeConfigDiff{
 out:=[]runtimeConfigDiff{}
 for _,f:=range runtimeFields(){if before[f.Key]==after[f.Key]{continue}
  a,b:=before[f.Key],after[f.Key]
  if f.Key==customerAPIEnabled{a=customerAPISwitchValue(before);b=customerAPISwitchValue(after);if a==b{continue}}
  if f.Secret{if a!=""{a="已配置（不回显）"}else{a="未配置"};if b!=""{b="已更换 / 已配置（不回显）"}else{b="已清空"}}
  out=append(out,runtimeConfigDiff{Key:f.Key,Label:f.Label,From:a,To:b,Apply:f.Apply,Secret:f.Secret})
 }
 return out
}
// 单个对客接口解析后的实际状态；起点按该接口自己的业务时区显示。
func customerAPIStateText(c SelfRankingConfig)string{
 if !c.Enabled{return "关闭"}
 return "启用 · 鉴权 "+c.AuthOrigin+" · 起点 "+time.Unix(c.SourceFrom,0).In(c.Location).Format(time.DateOnly)+" · 最大延迟 "+strconv.Itoa(c.MaxLagSeconds)+" 秒"
}
func changedRuntimeGroup(c *runtimeConfig,before,after map[string]string,group string)bool{
 for k,f:=range c.fields{if f.Group==group&&before[k]!=after[k]{return true}}
 return false
}
func changedRuntimeKeys(a,b map[string]string,keys ...string)bool{for _,k:=range keys{if a[k]!=b[k]{return true}};return false}

func(s *Server) validateRuntimeCandidate(values map[string]string)(Options,config.Config,error){
 c:=s.opt.Runtime
 o,cfg,e:=validateRuntimeValues(values);if e!=nil{return o,cfg,e}
 if _,e=redis.ParseURL(o.RedisURL);e!=nil{return o,cfg,errors.New("invalid Redis URL")}
 if o.Mode=="mirror"{
  identity,e:=o.Source.Identity();if e!=nil{return o,cfg,e}
  active,e:=s.opt.Source.Identity();if e!=nil||identity!=active{return o,cfg,errors.New("CONFIG_SOURCE_REBIND_REQUIRED")}
 }
 if o.SelfRanking.Enabled&&changedRuntimeKeys(c.active,values,customerAPIEnabled,"ANALYTICS_SELF_RANKING_ENABLED","ANALYTICS_SELF_RANKING_MEMORY_MB","ANALYTICS_DUCKDB_MEMORY_MB"){
  ceiling,_:=ordinaryBudgetCeiling(resourceSample(),o.SelfRanking.Budget.MemoryMB);if cfg.DuckDBMemoryMB>ceiling{return o,cfg,errors.New("combined DuckDB memory budget exceeds container admission ceiling")}
 }
 // Don't expose mutable endpoints that can forward browser credentials to
 // another origin without an explicit reviewed restart. URLs are fixed in
 // the candidate and validated by the existing option parsers.
 if changedRuntimeKeys(c.active,values,"ANALYTICS_BACKUP_S3_ENDPOINT","ANALYTICS_BACKUP_S3_ACCESS_KEY","ANALYTICS_BACKUP_S3_SECRET_KEY","ANALYTICS_BACKUP_S3_SESSION_TOKEN")&&o.Backup.Target=="s3"{
  u,e:=url.Parse(o.Backup.S3Endpoint);if e!=nil||u.Scheme!="https"{return o,cfg,errors.New("online S3 credential changes require an HTTPS endpoint")}
 }
 return o,cfg,nil
}
func(s *Server) testRuntimeConnection(ctx context.Context,o Options,group string)error{
 if group=="source"&&s.syncer.Status().PGMaintenanceHold{return errors.New("PG_MAINTENANCE_ACTIVE")}
 switch group{
 case "source":
  if o.Mode!="mirror"{return errors.New("demo mode has no PostgreSQL source")}
  inventory,e:=o.Source.Inventory(ctx);if e!=nil{return errors.New("read-only PostgreSQL connection or inventory check failed")}
  for _,k:=range append(append([]string{},kinds...),"channels","users"){if !inventory[k]{return errors.New("missing required PostgreSQL SELECT permission")}}
 case "cache":
  client,e:=NewResultCache(ctx,o.RedisURL,o.RedisNamespace);if e!=nil{return errors.New("Redis connection test failed")};client.Close()
 case "backup":
  switch o.Backup.Target{
  case "none":return nil
  case "local":
   st,e:=os.Stat(o.Backup.LocalDir);if e!=nil||!st.IsDir(){return errors.New("local backup directory missing")}
  case "s3":
   if _,e:=listCloudBackups(ctx,o.Backup,"");e!=nil{return errors.New("COS/S3 list test failed; verify endpoint, bucket, signature and ListBucket permission")}
  }
 case "embed":
  return testEmbedConfig(ctx,o)
 case "api","auth","resources","sync","display":
  // Existing parsers validate syntax/limits, not actual upstream user
  // authentication or iframe behavior. Never send credentials to probe auth.
  return nil
 default:return errors.New("unknown connection test group")
 }
 return nil
}
func runtimeHTTPError(w http.ResponseWriter,e error){
 msg:=e.Error()
 status:=400
 switch{
 case errors.Is(e,errKubeConflict)||msg=="CONFIG_REVISION_CONFLICT"||msg=="CONFIG_RESTART_REQUIRED"||msg=="CONFIG_SOURCE_REBIND_REQUIRED"||errors.Is(e,errBulkBusy):status=409
 case strings.Contains(msg,"persist failed"):status=500
 }
 // All callers supply fixed messages or registered field names. Never
 // include DSNs, credential values, raw provider responses or driver errors.
 writeJSON(w,status,map[string]string{"error":"CONFIG_CHANGE_REJECTED","reason":msg})
}
func(s *Server) runtimeConfigView(w http.ResponseWriter,r *http.Request){
 c:=s.opt.Runtime;if c==nil{fail(w,404,"CONFIG_CENTER_DISABLED");return}
 c.mu.Lock();defer c.mu.Unlock();writeJSON(w,200,s.unifiedConfigView(r.Context()))
}
func(s *Server) runtimeConfigPreview(w http.ResponseWriter,r *http.Request){
 c:=s.opt.Runtime;if c==nil{fail(w,404,"CONFIG_CENTER_DISABLED");return}
 var req runtimeEdit;if decode(w,r,&req)!=nil{fail(w,400,"INVALID_CONFIG_REQUEST");return}
 c.mu.Lock();defer c.mu.Unlock()
 if s.routesKubeEdit(req){
  plan,e:=s.planKubeRuntime(r.Context(),req);if e!=nil{runtimeHTTPError(w,e);return}
  writeJSON(w,200,s.kubeRuntimePreview(plan));return
 }
 values,e:=s.localRuntimeCandidate(req);if e!=nil{runtimeHTTPError(w,e);return}
 effective:=c.effective(values)
 o,_,e:=s.validateRuntimeCandidate(effective);if e!=nil{runtimeHTTPError(w,e);return}
 diff:=c.diff(c.effective(c.state.Current.Values),effective)
 activeDiff:=c.diff(c.active,effective)
 // 统一开关改变时按接口列出实际结果，避免恢复未配置后旧版值静默生效。
 if c.active[customerAPIEnabled]!=effective[customerAPIEnabled]{
  for _,x:=range []struct{key,label,from,to string}{
   {"customer_api.ranking","个人排行实际状态",customerAPIStateText(s.opt.SelfRanking),customerAPIStateText(o.SelfRanking)},
   {"customer_api.log_detail","Request ID 日志实际状态",customerAPIStateText(s.opt.LogCompat.Auth),customerAPIStateText(o.LogCompat.Auth)},
  }{if x.from!=x.to{activeDiff=append(activeDiff,runtimeConfigDiff{Key:x.key,Label:x.label,From:x.from,To:x.to,Apply:"restart"})}}
 }
 writeJSON(w,200,map[string]any{"version":c.state.Current.Version,"restart_required":c.pending(effective),"changes":diff,"active_changes":activeDiff,"tests_required":runtimeRequiredTests(c.active,effective)})
}
func runtimeRequiredTests(active,desired map[string]string)[]string{
 groups:=[]string{}
 if changedRuntimeKeys(active,desired,"ANALYTICS_MIRROR_PG_DSN"){groups=append(groups,"source")}
 if changedRuntimeKeys(active,desired,"ANALYTICS_REDIS_URL","ANALYTICS_REDIS_NAMESPACE"){groups=append(groups,"cache")}
 if changedRuntimeKeys(active,desired,"ANALYTICS_BACKUP_TARGET","ANALYTICS_BACKUP_LOCAL_DIR","ANALYTICS_BACKUP_S3_ENDPOINT","ANALYTICS_BACKUP_S3_BUCKET","ANALYTICS_BACKUP_S3_PREFIX","ANALYTICS_BACKUP_S3_REGION","ANALYTICS_BACKUP_S3_ACCESS_KEY","ANALYTICS_BACKUP_S3_SECRET_KEY","ANALYTICS_BACKUP_S3_SESSION_TOKEN","ANALYTICS_BACKUP_S3_PATH_STYLE"){groups=append(groups,"backup")}
 return groups
}
func(s *Server) runtimeConfigTest(w http.ResponseWriter,r *http.Request){
 c:=s.opt.Runtime;if c==nil{fail(w,404,"CONFIG_CENTER_DISABLED");return}
 var req runtimeEdit;if decode(w,r,&req)!=nil{fail(w,400,"INVALID_CONFIG_REQUEST");return}
 c.mu.Lock();defer c.mu.Unlock()
 if s.routesKubeEdit(req){
  plan,e:=s.planKubeRuntime(r.Context(),req);if e!=nil{runtimeHTTPError(w,e);return}
  ctx,cancel:=context.WithTimeout(r.Context(),12*time.Second);defer cancel()
  if e=s.testRuntimeConnection(ctx,plan.options,req.TestGroup);e!=nil{runtimeHTTPError(w,e);return}
  scope:="syntax-and-budget";if req.TestGroup=="embed"{scope=embedTestScope(plan.options)}
  writeJSON(w,200,map[string]any{"ok":true,"scope":scope});return
 }
 values:=cloneValues(c.state.Current.Values);var e error
 if req.ExpectedVersion!=c.state.Current.Version{runtimeHTTPError(w,errors.New("CONFIG_REVISION_CONFLICT"));return}
 if len(req.Changes)>0||req.RestoreVersion!=nil{values,e=s.localRuntimeCandidate(req);if e!=nil{runtimeHTTPError(w,e);return}}
 o,_,e:=s.validateRuntimeCandidate(c.effective(values));if e!=nil{runtimeHTTPError(w,e);return}
 ctx,cancel:=context.WithTimeout(r.Context(),12*time.Second);defer cancel()
 if e=s.testRuntimeConnection(ctx,o,req.TestGroup);e!=nil{runtimeHTTPError(w,e);return}
 scope:="syntax-and-budget"
 switch req.TestGroup{case "embed":scope=embedTestScope(o);case "source":scope="readonly-inventory";case "cache":scope="redis-ping";case "backup":if o.Backup.Target=="s3"{scope="bucket-list"}else if o.Backup.Target=="local"{scope="directory-exists"}else{scope="disabled"}}
 writeJSON(w,200,map[string]any{"ok":true,"scope":scope})
}
// Caller holds c.mu. A batch containing restart-only edits is persisted as
// one desired revision, but the live process remains entirely on active.
// For hot-only edits, reserve the writer and engine slots, persist first,
// then swap in-memory policy; no mutation occurs on validation failure.
func(s *Server) commitRuntime(ctx context.Context,req runtimeEdit)error{
 if s.routesKubeEdit(req){p,e:=s.planKubeRuntime(ctx,req);if e!=nil{return e};_,e=s.applyKubeRuntime(ctx,p);return e}
 c:=s.opt.Runtime
 if s.syncer.Status().PGMaintenanceHold{return errors.New("PG_MAINTENANCE_ACTIVE")}
 values,e:=s.localRuntimeCandidate(req);if e!=nil{return e}
 desired:=c.effective(values);o,cfg,e:=s.validateRuntimeCandidate(desired);if e!=nil{return e}
 if equalRuntimeValues(values,c.state.Current.Values){return nil}
 if s.activationBlocked(){return errors.New("CONFIG_RESTART_REQUIRED")}
 restart:=c.pending(desired)
 if changedRuntimeKeys(c.active,desired,"ANALYTICS_MIRROR_PG_DSN"){
  st:=s.syncer.Status();if !st.Paused||st.Running||st.Checkpoint!=nil{return errors.New("pause ordinary sync before source credential change")}
 }
 for _,group:=range runtimeRequiredTests(c.active,desired){
  testCtx,cancel:=context.WithTimeout(ctx,10*time.Second)
  e=s.testRuntimeConnection(testCtx,o,group);cancel();if e!=nil{return e}
 }
 if e=ctx.Err();e!=nil{return errors.New("configuration request timed out")}
 s.jobs.stopWarm()
 if restart{
  s.syncer.mu.Lock();defer s.syncer.mu.Unlock()
  if s.syncer.status.Running||s.store.Current().Bulk!=nil{return errBulkBusy}
  return c.persist(c.next(values))
 }
 // The gate covers existing connections, including ongoing exports.
 // A new ordinary sync may reserve the writer during the wait: recheck
 // under Syncer.mu before persisting.
 acquireCtx,cancel:=context.WithTimeout(ctx,5*time.Second);defer cancel()
 if e=s.store.acquire(acquireCtx);e!=nil{return errBulkBusy};defer s.store.release()
 if s.selfStore!=nil&&s.selfStore.gate!=s.store.gate{if e=s.selfStore.acquire(acquireCtx);e!=nil{return errBulkBusy};defer s.selfStore.release()}
 s.syncer.mu.Lock();defer s.syncer.mu.Unlock()
 if s.syncer.status.Running||s.store.Current().Bulk!=nil{return errBulkBusy}
 if e=c.persist(c.next(values));e!=nil{return e}
 s.syncer.cfg=cfg.WithDefaults()
 s.store.setBudget(configBudget(s.syncer.cfg))
 if s.selfStore!=nil{s.selfStore.reservedSpillMB=cfg.DuckDBSpillMB}
 s.currencyMu.Lock();s.opt.Currency=o.Currency;s.rate=o.Currency.Rate;s.currencyMu.Unlock()
 s.cache.setPolicy(o.CachePolicy)
 s.queueWarm(s.store.Current())
 c.markActive(desired)
 // Run wakes, and then re-reads configuration on the next loop.
 s.syncer.Trigger()
 return nil
}
func(s *Server) runtimeConfigSave(w http.ResponseWriter,r *http.Request){
 c:=s.opt.Runtime;if c==nil{fail(w,404,"CONFIG_CENTER_DISABLED");return}
 var req runtimeEdit;if decode(w,r,&req)!=nil||!req.Confirm{fail(w,400,"CONFIG_CONFIRM_REQUIRED");return}
 c.mu.Lock();defer c.mu.Unlock()
 if e:=s.commitRuntime(r.Context(),req);e!=nil{runtimeHTTPError(w,e);return}
 writeJSON(w,200,s.unifiedConfigView(r.Context()))
}
func(s *Server) saveLegacySettings(w http.ResponseWriter,r *http.Request,cfg config.Config){
 c:=s.opt.Runtime;c.mu.Lock();defer c.mu.Unlock()
 if c.hasPending(){runtimeHTTPError(w,errors.New("CONFIG_RESTART_REQUIRED"));return}
 changes:=map[string]*string{}
 for k,v:=range syncConfigValues(cfg){if c.active[k]!=v{value:=v;changes[k]=&value}}
 if len(changes)>0{req:=runtimeEdit{ExpectedVersion:c.state.Current.Version,Changes:changes,Confirm:true};if e:=s.bindLegacyKubeVersion(r.Context(),&req);e!=nil{runtimeHTTPError(w,e);return};if e:=s.commitRuntime(r.Context(),req);e!=nil{runtimeHTTPError(w,e);return}}
 writeJSON(w,200,s.syncer.Config())
}
func(s *Server) saveLegacyCurrency(w http.ResponseWriter,r *http.Request,rate float64){
 c:=s.opt.Runtime;c.mu.Lock();defer c.mu.Unlock()
 if c.hasPending(){runtimeHTTPError(w,errors.New("CONFIG_RESTART_REQUIRED"));return}
 value:=strconv.FormatFloat(rate,'g',-1,64)
 if c.active["ANALYTICS_CURRENCY_RATE"]!=value{
  req:=runtimeEdit{ExpectedVersion:c.state.Current.Version,Changes:map[string]*string{"ANALYTICS_CURRENCY_RATE":&value},Confirm:true};if e:=s.bindLegacyKubeVersion(r.Context(),&req);e!=nil{runtimeHTTPError(w,e);return};if e:=s.commitRuntime(r.Context(),req);e!=nil{runtimeHTTPError(w,e);return}
 }
 writeJSON(w,200,s.currency())
}
