package mirror

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "sort"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
const overviewHistoryShape="statistics-history"
const recentRateShape="statistics-recent"
const bundleWarmShape="rankings::50:0:"

// Only operations whose full dependencies are known use the window
// fingerprint. Physical revisions and derived state changes inside a day
// invalidate conservatively. No date-only key and no approximate aggregates.
func adminCacheQuery(m Manifest,q Query,shape string)Query{
 k:=q.Category
 derived:=""
 switch{
 case shape==overviewHistoryShape||shape==overviewPrefixShape: k="common";derived="overview-state";q=commonFilters(q,true)
 case shape==recentRateShape: k="common";q=recentRateQuery(m,q)
 case strings.HasPrefix(shape,"rankings:")||strings.HasPrefix(shape,"ranking:"):k="common";derived="rank-state";q=commonFilters(q,false)
 case shape=="log-count"||shape=="log-count-day-v1":
 default:return q
 }
 files:=[]snapshot.File{}
 from,to:=day(q.Start),day(q.End-1)
 for _,f:=range m.Files{
  kind,d,ok:=pathKindDay(f.Path)
  if ok&&(kind==k||derived!=""&&kind==derived)&&d>=from&&d<=to{files=append(files,f)}
 }
 sort.Slice(files,func(i,j int)bool{return files[i].Path<files[j].Path})
 raw,_:=json.Marshal(struct{Schema int;Rule,Zone string;Files []snapshot.File}{m.SchemaVersion,m.RuleVersion,m.Timezone,files})
 sum:=sha256.Sum256(raw)
 q.SnapshotID="admin-window-v3-"+hex.EncodeToString(sum[:])
 return q
}
func mergeOverviewJSON(history,recent []byte)([]byte,error){
 var core,rate map[string]json.RawMessage
 if json.Unmarshal(history,&core)!=nil||core==nil||json.Unmarshal(recent,&rate)!=nil||rate==nil||rate["rpm"]==nil||rate["tpm"]==nil{return nil,errors.New("invalid cached overview")}
 core["rpm"]=rate["rpm"];core["tpm"]=rate["tpm"]
 return json.Marshal(core)
}
func(s *Server) cachedAdminResult(ctx context.Context,m Manifest,q Query,shape string)([]byte,bool,error){
 if shape!="statistics"{return s.cache.getCached(ctx,adminCacheQuery(m,q,shape),shape)}
 h,ok,e:=s.cache.getCached(ctx,adminCacheQuery(m,q,overviewHistoryShape),overviewHistoryShape);if !ok||e!=nil{return nil,false,e}
 r,ok,e:=s.cache.getCached(ctx,adminCacheQuery(m,q,recentRateShape),recentRateShape);if !ok||e!=nil{return nil,false,e}
 result,e:=mergeOverviewJSON(h,r);return result,e==nil,e
}
type cacheLoader func(context.Context,Query,string,func(context.Context)(any,error))([]byte,error)
func(s *Server) computeAdminResult(ctx context.Context,m Manifest,q Query,shape string,load cacheLoader,fn func(context.Context)(any,error))([]byte,error){
 if shape!="statistics"{return load(ctx,adminCacheQuery(m,q,shape),shape,fn)}
 h,e:=load(ctx,adminCacheQuery(m,q,overviewHistoryShape),overviewHistoryShape,fn);if e!=nil{return nil,e}
 r,e:=load(ctx,adminCacheQuery(m,q,recentRateShape),recentRateShape,func(work context.Context)(any,error){
  if e:=s.waitAdminMaintenance(work);e!=nil{return nil,e}
  return s.store.RecentRates(work,m,q)
 });if e!=nil{return nil,e}
 return mergeOverviewJSON(h,r)
}
func(s *Server) waitAdminMaintenance(ctx context.Context)error{
 for {
  st:=s.syncer.Status()
  if st.Bulk.State!="running"&&st.Bulk.State!="stopping"{return ctx.Err()}
  reportQueryPhase(ctx,"maintenance",0,0)
  timer:=time.NewTimer(time.Second)
  select{case <-ctx.Done():timer.Stop();return ctx.Err();case <-timer.C:}
 }
}
type warmTarget struct{q Query;shape string}
func warmTargetLabel(t warmTarget)string{
 start,end:=day(t.q.Start),day(t.q.End-1)
 if start!=end{start+="~"+end}
 return start+" · "+t.shape
}
func historicalDayQueries(m Manifest)[]Query{return historicalDayQueriesLimit(m,60)}
func historicalDayQueriesLimit(m Manifest,limit int)[]Query{
 out:=[]Query{}
 if m.ID==""||m.DataAsOf<=m.CoverageStart||m.Bulk!=nil{return out}
 end:=todayStart(time.Unix(m.DataAsOf,0))
 for i:=0;i<limit;i++{
  start:=end-86400
  if start<m.CoverageStart{break}
  out=append(out,Query{SnapshotID:m.ID,Category:"common",Start:start,End:end})
  end=start
 }
 return out
}
func warmTargets(m Manifest,daily bool)[]warmTarget{return warmTargetsLimit(m,daily,60)}
func warmTargetsLimit(m Manifest,daily bool,limit int)[]warmTarget{
 out:=[]warmTarget{}
 qs:=historicalDayQueriesLimit(m,limit)
 if !daily{
  qs=nil
  // Keep the automatic targets identical to the visible hot-window table.
  // The existing round-robin, single worker, resource gate and backoff
  // still apply. WarmDays controls complete historical days only.
  for _,preset:=range warmPresets{if q,e:=warmQuery(m,preset);e==nil{qs=append(qs,q)}}
 }
 for i,q:=range qs{
  out=append(out,warmTarget{q,overviewHistoryShape})
  if !daily&&i==0{out=append(out,warmTarget{q,recentRateShape})}
  out=append(out,warmTarget{q,bundleWarmShape})
 }
 return out
}
// Index single-day warm fingerprints once per scan, not once per target.
// The fingerprint still includes the exact same relevant manifest entries.
func warmDayManifestIndex(m Manifest)map[string][]snapshot.File{
 out:=map[string][]snapshot.File{}
 for _,f:=range m.Files{
  k,d,ok:=pathKindDay(f.Path)
  if ok&&(k=="common"||k=="overview-state"||k=="rank-state"){out[d]=append(out[d],f)}
 }
 return out
}
func indexedWarmQuery(m Manifest,t warmTarget,idx map[string][]snapshot.File)Query{
 if idx!=nil&&t.shape!=recentRateShape&&t.q.End-t.q.Start==86400&&day(t.q.Start)==day(t.q.End-1){m.Files=idx[day(t.q.Start)]}
 return adminCacheQuery(m,t.q,t.shape)
}
func(s *Server) warmOne(ctx context.Context,m Manifest,targets []warmTarget,cursor *int)bool{
 if len(targets)==0||!s.canAutoWarm(m){return false}
 lookup,cancel:=context.WithTimeout(ctx,2*time.Second)
 pipe:=s.cache.client.Pipeline()
 commands:=make([]func()int64,len(targets))
 keys:=make([]string,len(targets));idx:=warmDayManifestIndex(m)
 for i,t:=range targets{keys[i]=s.cache.key(indexedWarmQuery(m,t,idx),t.shape);cmd:=pipe.Exists(lookup,keys[i]);commands[i]=cmd.Val}
 _,e:=pipe.Exec(lookup);cancel();if e!=nil{s.warmControl.recordAuto("failed","", "REDIS_CACHE_WRITE_FAILED");return false}
 for step:=0;step<len(targets);step++{
  i:=(*cursor+step)%len(targets)
  if commands[i]()>0||s.warmControl.autoCooling(keys[i])||s.warmGuard.targetCooling(time.Now(),warmTargetLabel(targets[i])){continue}
  *cursor=(i+1)%len(targets)
  t:=targets[i]
  job,cancel:=context.WithTimeout(ctx,5*time.Minute)
  finish,ok:=s.jobs.beginWarm(job,cancel)
  if !ok{cancel();return false}
  label:=warmTargetLabel(t)
  s.warmControl.recordAuto("running",label,"")
  if s.canAutoWarm(m){
   e:=s.fillWarmTarget(job,m,t)
   if e==nil{s.warmControl.autoResult(keys[i],label,nil)}else if errors.Is(job.Err(),context.Canceled){s.warmControl.recordAuto("waiting",label,"WARM_PREEMPTED")}else{s.warmControl.autoResult(keys[i],label,e)}
  }else{s.warmControl.recordAuto("waiting",label,"WARM_DEFERRED")}
  finish();cancel()
  return true
 }
 return false
}
func(s *Server) warmDailyStatus(ctx context.Context,m Manifest,activeKey string)[]WarmState{
 days:=allHistoricalDayQueries(m)
 result:=make([]WarmState,len(days))
 pipe:=s.cache.client.Pipeline()
 type stateReader struct{overview,rank func()int64;overviewKey,rankKey string}
 readers:=make([]stateReader,len(days));idx:=warmDayManifestIndex(m)
 for i,q:=range days{
  result[i].Preset=day(q.Start)
  overviewKey:=s.cache.key(indexedWarmQuery(m,warmTarget{q,overviewHistoryShape},idx),overviewHistoryShape)
  rankKey:=s.cache.key(indexedWarmQuery(m,warmTarget{q,bundleWarmShape},idx),bundleWarmShape)
  a:=pipe.Exists(ctx,overviewKey);b:=pipe.Exists(ctx,rankKey)
  readers[i]=stateReader{a.Val,b.Val,overviewKey,rankKey}
 }
 if len(days)>0{if _,e:=pipe.Exec(ctx);e==nil{for i,rd:=range readers{x,y:=rd.overview()>0,rd.rank()>0;result[i].Overview=&x;result[i].Ranking=&y}}}
 for i,rd:=range readers{result[i].markWarming(activeKey,rd.overviewKey,rd.rankKey)}
 return result
}

const logDayCountShape="log-count-day-v1"
func(s *Server) countLogsCachedDays(ctx context.Context,m Manifest,q Query)(int64,error){
 return s.store.countLogsWithDays(ctx,m,q,func(work context.Context,daily Query,compute func(context.Context)(int64,error))(int64,error){
  // The date bounds, category and exact filters are retained in the key.
  // Today's watermark and historical corrections change only affected keys.
  cacheQuery:=adminCacheQuery(m,daily,logDayCountShape)
  if daily.End-daily.Start==86400&&day(daily.Start)==day(daily.End-1){
   // Reuse only exact daily counts, not physical Parquet row totals.
   if raw,ok,_:=s.cache.getCached(work,cacheQuery,logDayCountShape);ok{
    var n *int64
    if json.Unmarshal(raw,&n)==nil&&n!=nil&&*n>=0{return *n,nil}
   }
  }
  // Do not cache unfinished or failed slices. The ordinary cache fallback
  // must not change correctness if Redis is unavailable.
  n,e:=compute(work);if e!=nil{return 0,e}
  if e=work.Err();e!=nil{return 0,e}
  if daily.End-daily.Start==86400&&day(daily.Start)==day(daily.End-1){
   raw,_:=json.Marshal(n)
   if e=s.cache.client.Set(work,s.cache.key(cacheQuery,logDayCountShape),raw,s.cache.resultTTL(cacheQuery,logDayCountShape)).Err();e!=nil{s.cache.failures.Add(1)}
  }
  return n,nil
 })
}
