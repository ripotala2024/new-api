package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "sort"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/limits"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
var errConsistencyChanged=errors.New("consistency audit no longer matches source or snapshot")
var errConsistencyUnsafe=errors.New("unsafe consistency partition replacement")

// Rebuild one explicitly authorized covered day/category. Original files
// remain referenced by the old snapshot. Empty-source replacements and
// cross-day identity conflicts require a separate reconciliation.
const maxConsistencyRepairPartitions=8
type consistencyPartition struct{
 Date string `json:"date"`
 Kind string `json:"kind"`
}
func consistencyPartitionKey(d consistencyDay)string{return d.Kind+":"+d.Date}
func(s *Store) repairConsistencyDay(ctx context.Context,expected string,source bulkSource,d consistencyDay,pacer *limits.Limiter)(Manifest,error){
 return s.repairConsistencyDays(ctx,expected,source,[]consistencyDay{d},pacer)
}
// All selected partitions are excluded from the candidate before any rebuild.
// This permits an identity to move between selected dates without publishing
// an intermediate duplicate or missing event. Publish only the entire group.
func(s *Store) repairConsistencyDays(ctx context.Context,expected string,source bulkSource,targets []consistencyDay,pacer *limits.Limiter)(result Manifest,err error){
 if len(targets)==0||len(targets)>maxConsistencyRepairPartitions{return Manifest{},errConsistencyUnsafe}
 targets=append([]consistencyDay(nil),targets...)
 sort.Slice(targets,func(i,j int)bool{return consistencyPartitionKey(targets[i])<consistencyPartitionKey(targets[j])})
 selected:=map[string]bool{}
 for _,d:=range targets{
  dt,e:=time.ParseInLocation(time.DateOnly,d.Date,tz)
  key:=consistencyPartitionKey(d)
  if e!=nil||dt.Format(time.DateOnly)!=d.Date||!kindValid(d.Kind)||!d.Covered||d.matches()||d.PGRows<=0||d.PGDuplicates!=0||len(d.SourceDigest)!=64||selected[key]{return Manifest{},errConsistencyUnsafe}
  selected[key]=true
 }
 ctx=withResourceTask(ctx,resourceMaintenance)
 if e:=s.acquire(ctx);e!=nil{return Manifest{},e};defer s.release()
 prior:=s.Current()
 if prior.ID!=expected||prior.Bulk!=nil{return prior,errConsistencyChanged}
 for _,d:=range targets{dt,_:=time.ParseInLocation(time.DateOnly,d.Date,tz);if dt.Unix()<prior.CoverageStart||dt.Unix()+86400>prior.DataAsOf{return prior,errConsistencyChanged}}
 if e:=inventoryForBootstrap(ctx,source);e!=nil{return prior,e}
 if s.stableResources(){if _,e:=s.awaitResourceAdmission(ctx);e!=nil{return prior,e}}
 budget,releaseLease,e:=s.leaseEngine(ctx,s.maintenanceBudget(),false);if e!=nil{return prior,e};defer releaseLease()
 start:=s.startEngineJob("write");s.setActiveBudget(budget)
 var db *sql.DB
 defer func(){s.finishEngineJob(ctx,db,start,err)}()
 db,err=s.dbBudget(ctx,budget);if err!=nil{return prior,err}
 seq:=time.Now().UnixNano();if seq<=prior.Sequence{seq=prior.Sequence+1}
 next:=prior;next.ID=newID(seq);next.Parent=prior.ID;next.Sequence=seq;next.GeneratedAt=time.Now().Unix();next.Files=nil
 for _,f:=range prior.Files{
  k,date,ok:=pathKindDay(f.Path)
  if ok&&(selected[k+":"+date]||(k=="rank-state"||k=="overview-state")&&selected["common:"+date]){continue}
  next.Files=append(next.Files,f)
 }
 total:=len(targets)*3
 for i,d:=range targets{
  if e:=ctx.Err();e!=nil{return prior,e}
  reportQueryPhase(ctx,"consistency_repair",i*3,total)
  if e:=s.stageConsistencyReplacement(ctx,db,prior,&next,source,d,pacer);e!=nil{return prior,fmt.Errorf("repair %s %s: %w",d.Date,d.Kind,e)}
  reportQueryPhase(ctx,"consistency_repair",(i+1)*3,total)
 }
 if e:=ctx.Err();e!=nil{return prior,e}
 encoded,e:=json.Marshal(next);if e!=nil{return prior,e}
 if e=snapshot.PublishExtended(s.Root,prior.Manifest,next.Manifest,encoded);e!=nil{
  actual,loadErr:=snapshot.Load(s.Root);if loadErr!=nil||actual.ID!=next.ID{return prior,e}
 }
 s.mu.Lock()
 s.active=next;s.versions[next.ID]=next;s.verified[next.ID]=true
 for len(s.versions)>8{
  oldest:="";var stamp int64
  for id,v:=range s.versions{if id!=next.ID&&(oldest==""||v.Sequence<stamp){oldest=id;stamp=v.Sequence}}
  if oldest==""{break};delete(s.versions,oldest);delete(s.verified,oldest)
 }
 s.mu.Unlock()
 return next,nil
}
func(s *Store) stageConsistencyReplacement(ctx context.Context,db *sql.DB,prior Manifest,next *Manifest,source bulkSource,d consistencyDay,pacer *limits.Limiter)error{
 dt,_:=time.ParseInLocation(time.DateOnly,d.Date,tz)
 left,right:=dt.Unix(),dt.Unix()+86400
 if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE bootstrap_incoming ("+schema+")");e!=nil{return e}
 digest,e:=readConsistencySource(ctx,source,d.Kind,left,right,pacer,func(rows []Row)error{
  if e:=checkFree(s.Root);e!=nil{return e}
  if pacer!=nil{var size int;for _,row:=range rows{size+=len(row.Detail)+512};if e:=paceCatchupSource(ctx,pacer,size);e!=nil{return e}}
  return insertBootstrapPage(ctx,db,rows,next.Sequence)
 })
 if e!=nil{return e};if digest!=d.SourceDigest{return errConsistencyChanged}
 if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE consistency_pg AS SELECT id,site,source_id,row_hash FROM bootstrap_incoming");e!=nil{return e}
 local:=func(m Manifest)string{
  base:=s.projectedRelation(m,d.Kind,left,right,false,1,0,"site,source_id,row_hash,created_at")
  return fmt.Sprintf("(SELECT site,source_id,row_hash FROM %s WHERE created_at >= %d AND created_at < %d)",base,left,right)
 }
 actual:=consistencyDay{Date:d.Date,Kind:d.Kind,Covered:true,SourceDigest:digest}
 if e=compareConsistencyDay(ctx,db,local(prior),&actual);e!=nil{return e}
 if actual!=d{return errConsistencyChanged}
 // Against untouched dates AND previously rebuilt selected dates. A moved
 // identity is allowed only when the old date is part of this same candidate
 // and no new partition still contains that identity.
 other:=s.projectedRelation(*next,d.Kind,left,right,true,1,0,"site,source_id")
 var duplicates int64
 if e=db.QueryRowContext(ctx,"SELECT count(*) FROM (SELECT 1 FROM consistency_pg p JOIN "+other+" o USING(site,source_id) LIMIT 1)").Scan(&duplicates);e!=nil{return e}
 if duplicates!=0{return errConsistencyUnsafe}
 n,e:=writeBootstrapDay(ctx,s,db,next,d.Kind,d.Date);if e!=nil{return e}
 if n!=d.PGRows{return errConsistencyChanged}
 after:=consistencyDay{Date:d.Date,Kind:d.Kind,Covered:true,SourceDigest:digest}
 if e=compareConsistencyDay(ctx,db,local(*next),&after);e!=nil{return e}
 if !after.matches(){return errConsistencyUnsafe}
 _,e=db.ExecContext(ctx,"DROP TABLE consistency_pg");return e
}
func(s *Server) startDataConsistencyRepair(w http.ResponseWriter,r *http.Request){
 if s.opt.Mode!="mirror"||s.activationBlocked(){fail(w,409,"SYNC_BUSY");return}
 var body struct{
  AuditJobID string `json:"audit_job_id"`
  AuditID string `json:"audit_id,omitempty"`
  Date string `json:"date"`
  Kind string `json:"kind"`
  Partitions []consistencyPartition `json:"partitions,omitempty"`
  QuietConfirmed bool `json:"quiet_confirmed"`
  RetentionConfirmed bool `json:"retention_confirmed"`
  BackupConfirmed bool `json:"backup_confirmed"`
  Ack string `json:"ack"`
 }
 if decode(w,r,&body)!=nil||!body.QuietConfirmed||!body.RetentionConfirmed||!body.BackupConfirmed||body.Ack!="replace-local-day"{fail(w,400,"INVALID_QUERY_JOB");return}
 m:=s.store.Current();st:=s.syncer.Status()
 if m.ID==""||!st.Paused||st.Running||m.Bulk!=nil||st.PGMaintenanceHold{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 var report consistencyReport
 var checkpointText *bool
 if body.AuditID!=""{
  cp,e:=s.store.consistencyCheckpoint()
  if e!=nil||cp.Report.AuditID!=body.AuditID||cp.Report.FinishedAt==0{fail(w,409,"CONSISTENCY_CHANGED");return}
  report=cp.Report;checkpointText=&cp.IncludeText
 }else{
  job,ok:=s.jobs.Get(body.AuditJobID,true)
  if !ok||job.Operation!="data-consistency"||job.State!="success"||json.Unmarshal(job.Result,&report)!=nil{fail(w,409,"CONSISTENCY_CHANGED");return}
 }
 if report.SnapshotID!=m.ID||report.SourceIdentity==""{fail(w,409,"CONSISTENCY_CHANGED");return}
 requests:=body.Partitions
 if len(requests)==0{requests=[]consistencyPartition{{Date:body.Date,Kind:body.Kind}}}
 if len(requests)>maxConsistencyRepairPartitions{fail(w,400,"CONSISTENCY_UNSAFE_REPAIR");return}
 targets:=[]consistencyDay{}
 seen:=map[string]bool{}
 for _,p:=range requests{
  var target consistencyDay
  for _,d:=range report.Days{if d.Date==p.Date&&d.Kind==p.Kind{target=d;break}}
  key:=consistencyPartitionKey(target)
  if !target.Covered||target.matches()||target.PGRows<=0||target.PGDuplicates!=0||len(target.SourceDigest)!=64||seen[key]{fail(w,409,"CONSISTENCY_UNSAFE_REPAIR");return}
  seen[key]=true;targets=append(targets,target)
 }
 sort.Slice(targets,func(i,j int)bool{return consistencyPartitionKey(targets[i])<consistencyPartitionKey(targets[j])})
 encodedTargets,_:=json.Marshal(targets)
 key:=fmt.Sprintf("consistency-repair:%s:%s",m.ID,string(encodedTargets))
 nextJob,e:=s.jobs.Start(s.jobContext,key,"data-consistency-repair",m.ID,2*time.Hour,func(ctx context.Context)(json.RawMessage,error){
  s.syncer.mu.Lock()
  if !s.syncer.status.Paused||s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.syncer.activationPending||s.store.Current().ID!=m.ID||s.store.Current().Bulk!=nil{s.syncer.mu.Unlock();return nil,errBulkBusy}
  s.syncer.status.Running=true;s.syncer.identityChecking=true
  cfg,source:=s.syncer.cfg,s.syncer.Source
  s.syncer.mu.Unlock()
  defer func(){s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.identityChecking=false;s.syncer.mu.Unlock()}()
  identity,e:=source.Identity();if e!=nil||identity!=report.SourceIdentity||checkpointText!=nil&&*checkpointText!=source.IncludeText{return nil,errConsistencyChanged}
  pacer,e:=limits.New(int64(cfg.IOBytesPerSecond),int64(cfg.IOOpsPerSecond));if e!=nil{return nil,e}
  next,e:=s.store.repairConsistencyDays(ctx,m.ID,source,targets,pacer);if e!=nil{return nil,e}
  s.queueWarm(next)
  var rows int64;for _,target:=range targets{rows+=target.PGRows}
  return json.Marshal(map[string]any{"snapshot_id":next.ID,"date":targets[0].Date,"kind":targets[0].Kind,"rows":rows,"partitions":len(targets)})
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,nextJob)
}
