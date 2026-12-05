package mirror

import (
 "context"
 "errors"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

type kubeRuntimePlan struct {
 current kubeConfigMap
 change kubeChange
 base,desired map[string]string
 locks map[string]bool
 options Options
 cfg config.Config
 restart bool
}
func(s *Server) routesKubeEdit(req runtimeEdit)bool{
 if req.KubeRollback{return true}
 if s.kube==nil&&s.kubeError==""{return false}
 for k:=range req.Changes{if kubeEditable(k){return true}}
 return false
}
func(s *Server) bindLegacyKubeVersion(ctx context.Context,req *runtimeEdit)error{
 if !s.routesKubeEdit(*req){return nil}
 if s.kube==nil{return errors.New("K3S_CONFIG_DISABLED")}
 m,e:=s.kube.get(ctx);if e!=nil{return e};req.KubeVersion=m.Metadata.ResourceVersion;return nil
}
func(s *Server) localRuntimeCandidate(req runtimeEdit)(map[string]string,error){
 c:=s.opt.Runtime
 values,e:=c.candidate(req.ExpectedVersion,req.Changes,req.RestoreVersion);if e!=nil{return nil,e}
 // A local history rollback must not undo a ConfigMap-owned parameter.
 if (s.kube!=nil||s.kubeError!="")&&req.RestoreVersion!=nil{
  for k:=range c.fields{if kubeEditable(k){if v,ok:=c.state.Current.Values[k];ok{values[k]=v}else{delete(values,k)}}}
 }
 return values,nil
}
func normalizedKubeValue(f runtimeField,v string)string{
 if v==""&&f.Default!=""{return f.Default};return v
}
func kubeEffective(c *runtimeConfig,m kubeConfigMap)(base,desired map[string]string,locks map[string]bool){
 base=cloneValues(c.base)
 locks=map[string]bool{}
 for k,v:=range c.locked{locks[k]=v}
 declared:=kubeLocks(m.Data[kubeLockKey])
 for k,v:=range m.Data{
  f,ok:=c.fields[k];if !ok||!kubeEditable(k)||f.Secret{continue}
  base[k]=normalizedKubeValue(f,v)
  locks[k]=declared[k]||!runtimeEditable(f)
 }
 if v,ok:=m.Data[kubeLockKey];ok{base[kubeLockKey]=v}
 desired=cloneValues(base)
 for k,v:=range c.state.Current.Values{if !locks[k]{desired[k]=v}}
 ignoreRetiredEmbed(desired)
 return
}
func kubeNeedsRestart(c *runtimeConfig,desired map[string]string)bool{
 for k,f:=range c.fields{
  if k==kubeLockKey{continue}
  if f.Apply!="hot"&&desired[k]!=c.active[k]{return true}
 }
 return false
}
func(s *Server) unifiedConfigView(ctx context.Context)map[string]any{
 c:=s.opt.Runtime;v:=c.view()
 v["embed"]=s.embedConfigurationStatus(c)
 if s.kube==nil{
  if s.kubeError!=""{fields:=v["fields"].([]runtimeFieldView);for i:=range fields{if kubeEditable(fields[i].Key){fields[i].Editable=false;fields[i].Storage="configmap"}};v["fields"]=fields;v["k3s"]=map[string]any{"enabled":false,"error":s.kubeError}}
  return v
 }
 fields:=v["fields"].([]runtimeFieldView)
 m,e:=s.kube.get(ctx)
 if e!=nil{
  for i:=range fields{if kubeEditable(fields[i].Key){fields[i].Editable=false;fields[i].Storage="configmap"}}
  v["fields"]=fields;v["k3s"]=map[string]any{"enabled":true,"error":e.Error()};return v
 }
 _,desired,locks:=kubeEffective(c,m)
 for i:=range fields{
  row:=&fields[i]
  if !kubeEditable(row.Key)||row.Secret{continue}
  raw,ok:=m.Data[row.Key]
  row.Storage="configmap"
  if !ok{row.Editable=false;continue}
  value:=desired[row.Key]
  row.ConfigMapValue=&raw;row.Value=&value;row.Configured=value!=""
  _,saved:=c.state.Current.Values[row.Key]
  row.PortalOverride=saved&&!locks[row.Key]
  row.Locked=locks[row.Key];row.Source="configmap"
  if row.PortalOverride{row.Source="portal"}
  row.Pending=value!=c.active[row.Key]
  row.Editable=!m.Immutable&&!c.broken&&!row.Legacy
 }
 applyRuntimeBudgetBounds(fields,desired,resourceSample())
 v["fields"]=fields;v["restart_required"]=!equalRuntimeValuesIgnoringLock(c.active,desired)
 h,e:=kubeHistory(m)
 state:=map[string]any{"enabled":true,"namespace":s.kube.namespace,"name":s.kube.name,"pod":s.kube.pod,"resource_version":m.Metadata.ResourceVersion,"history":h}
 if e!=nil{state["error"]=e.Error()}
 v["k3s"]=state
 return v
}
func equalRuntimeValuesIgnoringLock(a,b map[string]string)bool{
 x,y:=cloneValues(a),cloneValues(b);delete(x,kubeLockKey);delete(y,kubeLockKey);return equalRuntimeValues(x,y)
}
func(s *Server) planKubeRuntime(ctx context.Context,req runtimeEdit)(p kubeRuntimePlan,e error){
 c:=s.opt.Runtime
 if s.kube==nil{return p,errors.New("K3S_CONFIG_DISABLED")}
 if c.broken{return p,errors.New("CONFIG_RESTART_REQUIRED")}
 if req.ExpectedVersion!=c.state.Current.Version{return p,errors.New("CONFIG_REVISION_CONFLICT")}
 if req.RestoreVersion!=nil{return p,errors.New("K3S_MIXED_STORAGE")}
 p.current,e=s.kube.get(ctx);if e!=nil{return}
 edit:=kubeEdit{Version:req.KubeVersion,Rollback:req.KubeRollback,Changes:map[string]string{}}
 for k,v:=range req.Changes{
  if !kubeEditable(k){return p,errors.New("K3S_MIXED_STORAGE: 请分别保存部署参数与安全存储参数")}
  if v==nil{return p,errors.New("K3S_EXPLICIT_VALUE_REQUIRED")}
  edit.Changes[k]=*v
 }
 // An external edit to protected fields or locks must be reviewed and
 // restarted separately. Never hot-apply or silently mask it.
 for k,v:=range p.current.Data{
  f,ok:=c.fields[k];if !ok||f.Secret||kubeEditable(k)||k==kubeLockKey||retiredEmbedKey(k){continue}
  if normalizedKubeValue(f,v)!=c.base[k]{return p,errors.New("K3S_EXTERNAL_CONFIG_RESTART_REQUIRED")}
 }
 declared,known:=kubeLocks(p.current.Data[kubeLockKey]),kubeLocks(c.base[kubeLockKey])
 for k:=range declared{if _,ok:=c.fields[k];!ok{return p,errors.New("K3S_LOCK_INVALID")};if !retiredEmbedKey(k)&&!kubeEditable(k)&&!known[k]{return p,errors.New("K3S_EXTERNAL_CONFIG_RESTART_REQUIRED")}}
 for k:=range known{if !retiredEmbedKey(k)&&!kubeEditable(k)&&!declared[k]{return p,errors.New("K3S_EXTERNAL_CONFIG_RESTART_REQUIRED")}}
 p.change,e=kubeCandidate(p.current,edit,c.fields);if e!=nil{return}
 candidate:=p.current;candidate.Data=cloneValues(p.current.Data)
 for k,v:=range p.change.After{candidate.Data[k]=v}
 p.base,p.desired,p.locks=kubeEffective(c,candidate)
 p.options,p.cfg,e=s.validateRuntimeCandidate(p.desired);if e!=nil{return}
 if len(runtimeRequiredTests(c.active,p.desired))>0{return p,errors.New("K3S_PENDING_CONNECTION_CHANGE")}
 p.restart=kubeNeedsRestart(c,p.desired)
 return
}
func(s *Server) kubeRuntimePreview(p kubeRuntimePlan)map[string]any{
 c:=s.opt.Runtime
 diff:=c.diff(c.active,p.desired)
 for i:=range diff{if p.restart{diff[i].Apply="restart"}}
 // Include ownership-only migration and rollback even when values match.
 for k:=range p.change.After{
  if k==kubeLockKey{continue}
  found:=false;for _,d:=range diff{if d.Key==k{found=true;break}}
  if !found{f:=c.fields[k];mode:=f.Apply;if p.restart{mode="restart"};diff=append(diff,runtimeConfigDiff{Key:k,Label:f.Label,From:c.active[k],To:p.desired[k],Apply:mode})}
 }
 return map[string]any{"version":c.state.Current.Version,"restart_required":p.restart,"changes":diff,"active_changes":diff,"tests_required":[]string{},"storage":"configmap"}
}
func(s *Server) applyKubeRuntime(ctx context.Context,p kubeRuntimePlan)(kubeConfigMap,error){
 c:=s.opt.Runtime
 if s.activationBlocked()||s.syncer.Status().PGMaintenanceHold{return kubeConfigMap{},errors.New("CONFIG_RESTART_REQUIRED")}
 s.jobs.stopWarm()
 if !p.restart{
  acquire,cancel:=context.WithTimeout(ctx,5*time.Second);defer cancel()
  if e:=s.store.acquire(acquire);e!=nil{return kubeConfigMap{},errBulkBusy};defer s.store.release()
  if s.selfStore!=nil&&s.selfStore.gate!=s.store.gate{if e:=s.selfStore.acquire(acquire);e!=nil{return kubeConfigMap{},errBulkBusy};defer s.selfStore.release()}
 }
 s.syncer.mu.Lock();defer s.syncer.mu.Unlock()
 if s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.store.Current().Bulk!=nil||s.activationBlocked(){return kubeConfigMap{},errBulkBusy}
 updated,e:=s.kube.patch(ctx,p.current,p.change);if e!=nil{return kubeConfigMap{},e}
 for k,v:=range p.change.After{if updated.Data[k]!=v{return kubeConfigMap{},errors.New("K3S_PATCH_UNCONFIRMED")}}
 for k,v:=range p.current.Data{if _,changed:=p.change.After[k];!changed&&updated.Data[k]!=v{return kubeConfigMap{},errors.New("K3S_PATCH_UNCONFIRMED")}}
 for k:=range updated.Data{if _,existed:=p.current.Data[k];!existed{if _,changed:=p.change.After[k];!changed{return kubeConfigMap{},errors.New("K3S_PATCH_UNCONFIRMED")}}}
 // ConfigMap and its lock history are the only durable write. No local
 // overlay rewrite can fail after the cluster has accepted a change.
 c.base=p.base;c.locked=p.locks
 for k:=range p.change.After{c.fromEnv[k]=true}
 if p.restart{return updated,nil}
 s.syncer.cfg=p.cfg.WithDefaults()
 s.store.setBudget(configBudget(s.syncer.cfg))
 if s.selfStore!=nil{s.selfStore.reservedSpillMB=p.cfg.DuckDBSpillMB}
 s.currencyMu.Lock();s.opt.Currency=p.options.Currency;s.rate=p.options.Currency.Rate;s.currencyMu.Unlock()
 s.cache.setPolicy(p.options.CachePolicy)
 c.markActive(p.desired)
 s.queueWarm(s.store.Current());s.syncer.Trigger()
 return updated,nil
}
