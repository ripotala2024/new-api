package mirror

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "encoding/binary"
 "encoding/hex"
 "encoding/json"
 "errors"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "sync"
 "time"

 "github.com/jackc/pgx/v5"
)

const errorPlanLimit int64 = 5_000_000
const errorCleanupLock int64 = 0x414e4552524c4f47
const errorCleanupConfirm = "DELETE ERROR LOGS"
const errorCleanupLedgerName = "error-log-governance.json"
const errorCleanupManualRetention=30
const errorCleanupAutoRetention=150

type errorCleanupRecord struct {
 ID string `json:"id"`
 RuleID string `json:"rule_id,omitempty"`
 Trigger string `json:"trigger,omitempty"`
 ClusterID string `json:"cluster_id,omitempty"`
 CandidateCount int64 `json:"candidate_count"`
 CandidateEstimate int64 `json:"candidate_estimate"`
 ReceiptSkipped int64 `json:"receipt_skipped"`
 ReceiptScope string `json:"receipt_scope,omitempty"`
 ReceiptWarning string `json:"receipt_warning,omitempty"`
 ForceRecheck bool `json:"force_recheck,omitempty"`
 Fingerprint string `json:"fingerprint"`
 Source string `json:"source_identity"`
 Database string `json:"database,omitempty"`
 Relation uint32 `json:"relation,omitempty"`
 PlanSHA256 string `json:"plan_sha256,omitempty"`
 Operator string `json:"operator"`
 ConfirmedBy string `json:"confirmed_by,omitempty"`
 State string `json:"state"`
 Phase string `json:"phase"`
 Reason string `json:"reason,omitempty"`
 Start int64 `json:"start"`
 End int64 `json:"end"`
 Created int64 `json:"created_at"`
 Ready int64 `json:"ready_at,omitempty"`
 Started int64 `json:"started_at,omitempty"`
 Finished int64 `json:"finished_at,omitempty"`
 ScanStamp int64 `json:"scan_stamp"`
 Scanned int64 `json:"scanned"`
 Count int64 `json:"count"`
 Processed int64 `json:"processed"`
 Deleted int64 `json:"deleted"`
 Skipped int64 `json:"skipped"`
 Batches int64 `json:"batches"`
 LastMS int64 `json:"last_ms"`
 BatchSize int `json:"batch_size"`
 IntervalMS int `json:"interval_ms"`
 Rate float64 `json:"rate"`
 InFlight bool `json:"in_flight"`
}
type errorGovernance struct {
 mu sync.Mutex
 dir string
 records []errorCleanupRecord // only the current task, including transient last result
 auditEntries []errorCleanupAuditEntry
 auditIDs map[string]bool
 autoRules []errorAutoRule
 autoRulesBroken bool
 broken bool
 cancel context.CancelFunc
 done chan struct{}
 cluster errorClusterView
 clusterCancel context.CancelFunc
 clusterDone chan struct{}
}
func validErrorWindow(start,end int64)bool{
 return start>0&&end>start&&end-start<=31*86400&&end<=time.Now().Unix()
}
func validErrorPacing(batch,delay int)bool{return batch>=100&&batch<=1000&&delay>=1000&&delay<=60000}
func errorPlanPath(dir,id string)string{return filepath.Join(dir,"error-log-plan-"+id+".bin")}
func errorCleanupActive(state string)bool{return state=="previewing"||state=="running"||state=="paused"||state=="pressure_paused"}
// Caller holds g.mu. The durable history is independent of current task
// progress, so normal zero-delete runs never consume history capacity.
func(g *errorGovernance) prependCleanupRecord(rec errorCleanupRecord){g.records=[]errorCleanupRecord{rec}}
func (g *errorGovernance) persistLocked()error{
 journal:=[]errorCleanupRecord{}
 if len(g.records)>0{
  rec:=g.records[0]
  if errorCleanupActive(rec.State)||rec.State=="ready"{journal=append(journal,rec)}else{
   if e:=g.archiveCleanupRecordLocked(rec,time.Now().Unix());e!=nil{g.broken=true;return e}
  }
 }
 if e:=durableJSON(filepath.Join(g.dir,errorCleanupLedgerName),journal);e!=nil{g.broken=true;return e};return nil
}
func (g *errorGovernance) update(fn func(*errorCleanupRecord))error{
 g.mu.Lock();defer g.mu.Unlock()
 if g.broken||len(g.records)==0{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
 fn(&g.records[0]);return g.persistLocked()
}
func (g *errorGovernance) current()errorCleanupRecord{
 g.mu.Lock();defer g.mu.Unlock();return g.records[0]
}
func (s *Server) initErrorGovernance()error{
 if s.opt.Runtime==nil||s.opt.Mode!="mirror"{return nil}
 g:=&errorGovernance{dir:s.opt.Runtime.dir,records:[]errorCleanupRecord{},cluster:errorClusterView{State:"idle",Items:[]errorCluster{}}}
 if e:=g.loadCleanupAuditLocked(time.Now().Unix());e!=nil{return e}
 path:=filepath.Join(g.dir,errorCleanupLedgerName)
 if st,e:=os.Lstat(path);e==nil{
  if !st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>2*1024*1024{return errors.New("unsafe error governance audit")}
  raw,e:=readSmallBackupFile(path,2*1024*1024)
  if e!=nil||json.Unmarshal(raw,&g.records)!=nil||len(g.records)>errorCleanupManualRetention+errorCleanupAutoRetention{return errors.New("invalid error governance audit")}
  for _,rec:=range g.records{if !validPGMaintenanceID(rec.ID)||!validPGMaintenanceSourceID(rec.Source){return errors.New("invalid error cleanup audit identity")}}
  // Migrate the legacy mixed task/history ledger before replacing it.
  // Files are idempotent by task ID if startup is interrupted.
  now:=time.Now().Unix()
  for i:=range g.records{
   rec:=&g.records[i]
   if errorCleanupActive(rec.State)||rec.State=="ready"{
    rec.State="interrupted";rec.Reason="ERROR_CLEANUP_RESTART_REPREVIEW";rec.Finished=now
   }
   if e=g.archiveCleanupRecordLocked(*rec,now);e!=nil{return e}
  }
  for _,item:=range g.records{_ = os.Remove(errorPlanPath(g.dir,item.ID))}
  if len(g.records)>0{g.records=g.records[:1]}
  if e=g.persistLocked();e!=nil{return e}
 }else if !errors.Is(e,os.ErrNotExist){return errors.New("cannot read error governance audit")}
 g.loadAutoRules()
 s.errLogs=g
 return nil
}
func (s *Server) errorGovernanceStatus(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil{writeJSON(w,200,map[string]any{"available":false});return}
 g.mu.Lock();defer g.mu.Unlock()
 view:=map[string]any{"available":true,"write_enabled":s.opt.PGMaintenance.Enabled,"cluster_source":"duckdb","now":time.Now().Unix(),"audit_failed":g.broken,"cluster":g.cluster,"records":g.records,"audit_total":len(g.auditEntries),"audit_retention_days":7,"rules":g.autoRules,"rule_error":g.autoRulesBroken}
 if s.store!=nil{m:=s.store.Current();view["data_as_of"]=m.DataAsOf;view["coverage_start"]=m.CoverageStart;view["snapshot_id"]=m.ID}
 if source,e:=s.opt.Source.Identity();e==nil{view["rule_source_identity"]=source}
 writeJSON(w,200,view)
}
func (s *Server) errorCleanupAdmission()error{
 if s.opt.Mode!="mirror"||s.opt.Runtime==nil||s.errLogs==nil{return errors.New("ERROR_GOVERNANCE_UNAVAILABLE")}
 rc:=s.opt.Runtime
 rc.mu.Lock();defer rc.mu.Unlock()
 if rc.hasPending()||rc.broken{return errors.New("CONFIG_RESTART_REQUIRED")}
 if !s.pgHealthMu.TryLock(){return errors.New("PG_HEALTH_CHECK_RUNNING")}
 if !s.backups.tryAcquire(backupOperationPG){s.pgHealthMu.Unlock();return errors.New("BACKUP_BUSY")}
 if s.activationBlocked(){s.backups.release();s.pgHealthMu.Unlock();return errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 return nil
}
func (s *Server) releaseErrorCleanup(){s.backups.release();s.pgHealthMu.Unlock()}

func (s *Server) previewErrorCleanup(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{ClusterID string `json:"cluster_id"`;Fingerprint string `json:"fingerprint"`;Start int64 `json:"start"`;End int64 `json:"end"`;ForceRecheck bool `json:"force_recheck"`}
 if decode(w,r,&body)!=nil||!validErrorWindow(body.Start,body.End)||!cleanableErrorFingerprint(body.Fingerprint){fail(w,400,"ERROR_CLEANUP_INVALID_TARGET");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.broken{fail(w,409,"ERROR_CLEANUP_AUDIT_FAILED");return}
 if g.clusterCancel!=nil||g.cancel!=nil||len(g.records)>0&&g.records[0].State=="ready"{fail(w,409,"ERROR_CLEANUP_BUSY");return}
 if g.cluster.State!="ready"||g.cluster.ID!=body.ClusterID||g.cluster.Start!=body.Start||g.cluster.End!=body.End{fail(w,409,"ERROR_CLUSTER_RESCAN_REQUIRED");return}
 var estimate int64
 for _,item:=range g.cluster.Items{if item.Fingerprint==body.Fingerprint&&item.Cleanable{estimate=item.Count;break}}
 if estimate<=0{fail(w,400,"ERROR_CLEANUP_INVALID_TARGET");return}
 id,e:=s.opt.Source.Identity()
 if e!=nil||id!=g.cluster.Source||validateActivationRoot(s.store.Root,id,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if _,e=readPGMaintenanceEndpoint(s.opt.Source);e!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if e=s.errorCleanupAdmission();e!=nil{fail(w,409,e.Error());return}
 var nonce [16]byte
 if _,e=rand.Read(nonce[:]);e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 rec:=errorCleanupRecord{ID:hex.EncodeToString(nonce[:]),Source:id,ClusterID:g.cluster.ID,CandidateEstimate:estimate,ForceRecheck:body.ForceRecheck,Operator:s.errorGovernanceOperator(r),Fingerprint:body.Fingerprint,Start:body.Start,End:body.End,ScanStamp:body.Start,Created:time.Now().Unix(),State:"previewing",Phase:"local",BatchSize:1000,IntervalMS:1000}
 g.prependCleanupRecord(rec)
 if e=g.persistLocked();e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 ctx,cancel:=context.WithCancel(s.jobContext);g.cancel=cancel;g.done=make(chan struct{})
 go s.runErrorPreview(ctx,rec)
 writeJSON(w,202,rec)
}
func (s *Server) startErrorCleanup(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil||!s.opt.PGMaintenance.Enabled{fail(w,409,"PG_MAINTENANCE_DISABLED");return}
 var body struct{ID string `json:"id"`;Confirm string `json:"confirm"`;Count int64 `json:"count"`;Batch int `json:"batch_size"`;Delay int `json:"interval_ms"`}
 if decode(w,r,&body)!=nil||body.Confirm!=errorCleanupConfirm||!validErrorPacing(body.Batch,body.Delay){fail(w,400,"ERROR_CLEANUP_CONFIRM_REQUIRED");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.broken||g.clusterCancel!=nil||g.cancel!=nil||len(g.records)==0{fail(w,409,"ERROR_CLEANUP_BUSY");return}
 rec:=g.records[0]
 if rec.RuleID!=""||rec.ID!=body.ID||rec.State!="ready"||rec.Count<=0||rec.Count!=body.Count||time.Now().Unix()-rec.Ready>1800{fail(w,409,"ERROR_CLEANUP_REPREVIEW");return}
 source,e:=s.opt.Source.Identity()
 if e!=nil||source!=rec.Source||validateActivationRoot(s.store.Root,source,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if e=s.errorCleanupAdmission();e!=nil{fail(w,409,e.Error());return}
 rec.State="running";rec.Phase="delete";rec.Started=time.Now().Unix();rec.BatchSize=body.Batch;rec.IntervalMS=body.Delay;rec.ConfirmedBy=s.errorGovernanceOperator(r);g.records[0]=rec
 if e=g.persistLocked();e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 ctx,cancel:=context.WithCancel(s.jobContext);g.cancel=cancel;g.done=make(chan struct{})
 // The local historical counts remain valid after PG deletion. Every
 // subsequent cleanup still requires a new PG preflight.
 go s.runErrorDelete(ctx,rec)
 writeJSON(w,202,rec)
}
func (s *Server) controlErrorCleanup(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs;if g==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{ID string `json:"id"`;Action string `json:"action"`;Batch int `json:"batch_size"`;Delay int `json:"interval_ms"`}
 if decode(w,r,&body)!=nil{fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.broken||len(g.records)==0||g.records[0].ID!=body.ID{fail(w,409,"ERROR_CLEANUP_JOB_CHANGED");return}
 rec:=&g.records[0]
 switch body.Action{
 case "cancel":
  if rec.State=="ready"&&g.cancel==nil{rec.State="canceled";rec.Finished=time.Now().Unix();_ = os.Remove(errorPlanPath(g.dir,rec.ID))
  }else if g.cancel!=nil{g.cancel();rec.Reason="ERROR_CLEANUP_CANCEL_REQUESTED"
   if idx:=g.autoRuleIndex(rec.RuleID);rec.RuleID!=""&&idx>=0{
    rule:=&g.autoRules[idx];rule.Enabled=false;rule.NextRun=0;rule.Updated=time.Now().Unix();rule.UpdatedBy=s.errorGovernanceOperator(r)
    if e:=g.persistAutoRulesLocked();e!=nil{fail(w,500,e.Error());return}
   }
  }else{fail(w,409,"ERROR_CLEANUP_JOB_CHANGED");return}
 case "pause":
  if g.cancel==nil||(rec.Phase!="delete"&&rec.Phase!="scan")||rec.State=="paused"{fail(w,409,"ERROR_CLEANUP_JOB_CHANGED");return}
  rec.State="paused";rec.Reason="manual"
 case "resume":
  if g.cancel==nil||rec.State!="paused"{fail(w,409,"ERROR_CLEANUP_JOB_CHANGED");return}
  rec.State="pressure_paused";rec.Reason="health_check"
 case "pace":
  if g.cancel==nil||!validErrorPacing(body.Batch,body.Delay){fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return}
  rec.BatchSize=body.Batch;rec.IntervalMS=body.Delay
 default:fail(w,400,"ERROR_CLEANUP_INVALID_CONTROL");return
 }
 if e:=g.persistLocked();e!=nil{if g.cancel!=nil{g.cancel()};fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 writeJSON(w,200,*rec)
}
func cleanupSleep(ctx context.Context,delay time.Duration)error{
 timer:=time.NewTimer(delay);defer timer.Stop()
 select{case <-ctx.Done():return ctx.Err();case <-timer.C:return nil}
}
// Read admission only requires the existing columns and an index suitable
// for physical-key point lookups. No uniqueness, triggers, write privileges
// or (created_at,id) index is imposed on local statistics or read-only
// historical backfill. Write admission independently checks safe DELETE.
const errorPGIndexCatalog=`SELECT
 EXISTS(SELECT 1 FROM pg_index i JOIN pg_class ic ON ic.oid=i.indexrelid JOIN pg_am am ON am.oid=ic.relam
 JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attname='id'
 JOIN pg_attribute b ON b.attrelid=i.indrelid AND b.attname='created_at'
 WHERE i.indrelid=$1 AND i.indisvalid AND i.indisready AND i.indislive AND i.indpred IS NULL AND i.indexprs IS NULL AND am.amname='btree'
 AND (i.indkey[0]=a.attnum OR (i.indnkeyatts>=2 AND i.indkey[0]=b.attnum AND i.indkey[1]=a.attnum))),
 EXISTS(SELECT 1 FROM pg_index i JOIN pg_class ic ON ic.oid=i.indexrelid JOIN pg_am am ON am.oid=ic.relam
 JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attname='id'
 JOIN pg_attribute b ON b.attrelid=i.indrelid AND b.attname='created_at'
 WHERE i.indrelid=$1 AND i.indisunique AND i.indisvalid AND i.indisready AND i.indislive AND i.indpred IS NULL AND i.indexprs IS NULL AND am.amname='btree'
 AND ((i.indnkeyatts=1 AND i.indkey[0]=a.attnum) OR
 (i.indnkeyatts=2 AND ((i.indkey[0]=a.attnum AND i.indkey[1]=b.attnum) OR (i.indkey[0]=b.attnum AND i.indkey[1]=a.attnum)))))`

const errorPGWriteSafety=`SELECT EXISTS(
 SELECT 1 FROM pg_class c WHERE c.oid=to_regclass('public.logs') AND c.oid=$1
 AND c.relkind='r' AND NOT c.relrowsecurity AND NOT pg_is_in_recovery()
 AND NOT EXISTS(SELECT 1 FROM pg_inherits WHERE inhparent=c.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid=c.oid AND tgenabled<>'D' AND (tgtype::int & 8)<>0)
 AND NOT EXISTS(SELECT 1 FROM pg_rewrite WHERE ev_class=c.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_constraint WHERE confrelid=c.oid AND contype='f')
 AND has_table_privilege(current_user,c.oid,'DELETE'))`

func errorCleanupConnect(ctx context.Context,source Source,write bool)(conn *pgx.Conn,db string,rel uint32,err error){
 if _,e:=readPGMaintenanceEndpoint(source);e!=nil{return nil,"",0,errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 conn,e:=source.connect(ctx);if e!=nil{return nil,"",0,errors.New("ERROR_CLEANUP_CONNECT_FAILED")}
 defer func(){if err!=nil&&conn!=nil{closePGMaintenanceConn(conn);conn=nil}}()
 if e=pgMaintenanceDirectBackend(ctx,conn);e!=nil{return conn,"",0,e}
 var locked bool
 if e=conn.QueryRow(ctx,`SELECT pg_try_advisory_lock($1)`,errorCleanupLock).Scan(&locked);e!=nil||!locked{return conn,"",0,errors.New("ERROR_CLEANUP_SOURCE_BUSY")}
 for _,q:=range []string{"SET application_name = 'analytics-site-error-governance'","SET enable_seqscan=off","SET statement_timeout='5s'","SET lock_timeout='500ms'"}{
  if _,e=conn.Exec(ctx,q);e!=nil{return conn,"",0,errors.New("ERROR_CLEANUP_CONNECT_FAILED")}
 }
 var readable bool
 e=conn.QueryRow(ctx,`SELECT current_database(),c.oid,
 c.relkind IN ('r','p') AND NOT row_security_active(c.oid) AND NOT pg_is_in_recovery()
 AND (SELECT count(*) FROM pg_attribute a WHERE a.attrelid=c.oid AND NOT a.attisdropped AND a.attname IN ('id','created_at','type','content','site','source_id') AND has_column_privilege(current_user,c.oid,a.attnum,'SELECT'))=6
 FROM pg_class c WHERE c.oid=to_regclass('public.logs')`).Scan(&db,&rel,&readable)
 if e!=nil||!readable{return conn,"",0,errors.New("ERROR_CLEANUP_READ_SCHEMA")}
 var indexed,unique bool
 if e=conn.QueryRow(ctx,errorPGIndexCatalog,rel).Scan(&indexed,&unique);e!=nil||!indexed{return conn,"",0,errors.New("ERROR_CLEANUP_POINT_INDEX_MISSING")}
 if write{
  if !unique{return conn,"",0,errors.New("ERROR_CLEANUP_UNIQUE_KEY_REQUIRED")}
  var safe bool
  if e=conn.QueryRow(ctx,errorPGWriteSafety,rel).Scan(&safe);e!=nil||!safe{return conn,"",0,errors.New("ERROR_CLEANUP_WRITE_UNSAFE")}
 }
 return conn,db,rel,nil
}
// Conservative guard. The SQL round-trip is a latency signal, not a direct
// CPU/IO metric. Unknown stats/replication state pauses rather than guesses.
func errorCleanupHealth(ctx context.Context,conn *pgx.Conn)(string,error){
 started:=time.Now()
 var visible,ok bool
 e:=conn.QueryRow(ctx,`SELECT pg_has_role(current_user,'pg_read_all_stats','USAGE') OR EXISTS(SELECT 1 FROM pg_roles WHERE rolname=current_user AND rolsuper),
 (SELECT count(*) FROM pg_stat_activity WHERE backend_type='client backend' AND pid<>pg_backend_pid() AND state='active') < greatest(4,current_setting('max_connections')::int/2)
 AND (SELECT count(*) FROM pg_stat_activity WHERE backend_type='client backend') < greatest(4,current_setting('max_connections')::int*4/5)
 AND NOT EXISTS(SELECT 1 FROM pg_locks WHERE relation=to_regclass('public.logs') AND pid IS DISTINCT FROM pg_backend_pid() AND (NOT granted OR mode IN ('ShareLock','ShareRowExclusiveLock','ExclusiveLock','AccessExclusiveLock')))
 AND NOT EXISTS(SELECT 1 FROM pg_stat_replication WHERE replay_lsn IS NULL OR pg_wal_lsn_diff(pg_current_wal_lsn(),replay_lsn)>67108864 OR replay_lag>interval '10 seconds')`).Scan(&visible,&ok)
 if e!=nil||!visible{return "health_unknown",e}
 if !ok{return "pg_busy_or_replication_lag",nil}
 if time.Since(started)>500*time.Millisecond{return "pg_probe_slow",nil}
 return "",nil
}
func (g *errorGovernance) awaitErrorHealth(ctx context.Context,conn *pgx.Conn,phase string)error{
 healthy:=0
 for {
  if e:=ctx.Err();e!=nil{return e}
  g.mu.Lock();broken:=g.broken;rec:=g.records[0];g.mu.Unlock()
  if broken{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  if rec.State=="paused"{healthy=0;if e:=cleanupSleep(ctx,time.Second);e!=nil{return e};continue}
  probe,done:=context.WithTimeout(ctx,2*time.Second)
  reason,e:=errorCleanupHealth(probe,conn);done()
  if conn.IsClosed(){return errors.New("ERROR_CLEANUP_CONNECT_FAILED")}
  if e!=nil&&reason==""{reason="health_unknown"}
  if reason==""{
   healthy++
   if rec.State!="pressure_paused"||healthy>=2{
    if rec.State=="pressure_paused"{if e:=g.update(func(r *errorCleanupRecord){if r.State=="pressure_paused"{if phase=="scan"{r.State="previewing"}else{r.State="running"};r.Reason=""}});e!=nil{return e}}
    // A pause/cancel may have arrived while the probe was running.
    if g.current().State=="paused"{continue}
    return ctx.Err()
   }
  }else{
   healthy=0
   if e:=g.update(func(r *errorCleanupRecord){if r.State!="paused"{r.State="pressure_paused";r.Reason=reason}});e!=nil{return e}
  }
  if e:=cleanupSleep(ctx,10*time.Second);e!=nil{return e}
 }
}
func (s *Server) finishErrorCleanup(ctx context.Context,err error,preview bool){
 g:=s.errLogs
 g.mu.Lock()
 rec:=&g.records[0]
 switch{
 case err==nil&&preview&&ctx.Err()==nil:
  rec.Reason=""
  if rec.Count==0{rec.State="no_match";rec.Phase="done";rec.Finished=time.Now().Unix()}else{rec.State="ready";rec.Phase="confirm";rec.Ready=time.Now().Unix()}
 case err==nil&&!preview:if rec.Skipped>0{rec.State="partial"}else{rec.State="success"};rec.Phase="done";rec.Finished=time.Now().Unix();rec.Reason=""
 case rec.InFlight:rec.State="interrupted";rec.Reason="ERROR_CLEANUP_COMMIT_UNCERTAIN";rec.Finished=time.Now().Unix()
 case ctx.Err()!=nil:rec.State="canceled";rec.Reason="ERROR_CLEANUP_CANCELED";rec.Finished=time.Now().Unix()
 default:rec.State="failed";rec.Reason=err.Error();rec.Finished=time.Now().Unix()
 }
 if g.persistLocked()!=nil{rec.State="interrupted";rec.Reason="ERROR_CLEANUP_AUDIT_FAILED"}
 if rec.RuleID!=""{g.finishAutoRuleLocked(ctx,*rec)}
 if rec.State!="ready"{_ = os.Remove(errorPlanPath(g.dir,rec.ID))}
 g.cancel();g.cancel=nil
 s.releaseErrorCleanup()
 close(g.done)
 g.mu.Unlock()
}
func (s *Server) waitErrorCleanup(ctx context.Context)error{
 g:=s.errLogs;if g==nil{return nil};g.mu.Lock();done,clusterDone:=g.done,g.clusterDone;g.mu.Unlock()
 for _,ch:=range []chan struct{}{done,clusterDone}{if ch!=nil{select{case <-ch:case <-ctx.Done():return ctx.Err()}}}
 return nil
}
func (s *Server) runErrorPreview(ctx context.Context,rec errorCleanupRecord){
 err:=errorCatalogFailure(s.executeErrorPreview(ctx,rec));s.finishErrorCleanup(ctx,err,true)
}
func (s *Server) executeErrorPreview(ctx context.Context,rec errorCleanupRecord)error{
 g:=s.errLogs
 path,e:=errorCatalogPath(g.dir,rec.Source);if e!=nil{return e}
 keysFile,e:=os.CreateTemp(g.dir,".error-candidate-keys-");if e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 defer func(){keysFile.Close();_ = os.Remove(keysFile.Name())}()
 count,e:=s.exportLocalErrorKeys(ctx,path,rec.ClusterID,rec.Fingerprint,keysFile,rec.CandidateEstimate)
 if e!=nil{return e}
 return s.executeErrorPreviewKeys(ctx,rec,keysFile,count)
}

// Both manual and explicitly authorized scheduled rules use this exact
// source verification and frozen-plan creation path.
func(s *Server) executeErrorPreviewKeys(ctx context.Context,rec errorCleanupRecord,keysFile io.ReadSeeker,count int64)error{
 g:=s.errLogs
 if e:=ctx.Err();e!=nil{return e}
 if e:=g.update(func(r *errorCleanupRecord){r.CandidateCount=count;r.Phase="local"});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
 // Freeze only records currently present and matching, after the exact
 // deduplicated list was exported locally. No full-range PG scan.
 conn,db,rel,e:=errorCleanupConnect(ctx,s.opt.Source,false);if e!=nil{return e};defer closePGMaintenanceConn(conn)
 rec.Database=db;rec.Relation=rel
 identity:=s.errorReceiptIdentity(ctx,conn,rec,db,rel)
 rec.ReceiptScope=identity.Scope
 receipts:=s.newErrorReceiptBuffer(rec,identity.Scope);defer receipts.finish()
 if rec.ForceRecheck{
  receiptPath,pathErr:=errorReceiptPath(g.dir,rec.Source)
  if pathErr!=nil{return pathErr}
  if e=s.resetErrorReceipts(ctx,receiptPath);e!=nil{return errors.New("ERROR_CLEANUP_RECEIPT_RESET_FAILED")}
 }
 filtered,excluded,e:=s.filterErrorReceipts(ctx,rec,identity,keysFile,count,receipts);if e!=nil{return e}
 if filtered!=nil{defer func(){filtered.Close();_ = os.Remove(filtered.Name())}();keysFile=filtered}
 count-=excluded
 if e=g.update(func(r *errorCleanupRecord){r.Database=db;r.Relation=rel;r.ReceiptScope=identity.Scope;r.ReceiptSkipped=excluded;r.Phase="scan"});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
 f,e:=os.OpenFile(errorPlanPath(g.dir,rec.ID),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")};defer f.Close()
 var matched,scanned int64
 digest:=sha256.New()
 for scanned<count{
  if e=g.awaitErrorHealth(ctx,conn,"scan");e!=nil{return e}
  pace:=g.current();started:=time.Now()
  n:=int64(pace.BatchSize);if remaining:=count-scanned;remaining<n{n=remaining}
  keys,e:=readErrorKeys(keysFile,n);if e!=nil{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
  for _,k:=range keys{if k.Stamp<rec.Start||k.Stamp>=rec.End{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}}
  work,cancel:=context.WithTimeout(ctx,6*time.Second);found,e:=lookupPGErrorRows(work,conn,keys,false);cancel()
  if e!=nil{return errors.New("ERROR_CLEANUP_SCAN_FAILED")}
  buf:=make([]byte,0,n*16)
  missing:=make([]errorLocalKey,0,len(keys))
  for _,k:=range keys{
   matches:=found[k]
   if len(matches)==0{missing=append(missing,k);continue}
   if len(matches)!=1||matches[0].Content==nil||matches[0].Relation!=rel||errorFingerprint(*matches[0].Content)!=rec.Fingerprint{continue}
   matched++
   buf=binary.BigEndian.AppendUint64(buf,uint64(k.ID));buf=binary.BigEndian.AppendUint64(buf,uint64(k.Stamp))
  }
  if len(buf)>0{if _,e=f.Write(buf);e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")};_,_=digest.Write(buf)}
  receipts.add(ctx,missing)
  scanned+=n
  elapsed:=time.Since(started)
  if e=g.update(func(r *errorCleanupRecord){r.Count=matched;r.Scanned=scanned;r.LastMS=elapsed.Milliseconds();r.Batches++});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  if scanned>=count{break}
  delay:=time.Duration(pace.IntervalMS)*time.Millisecond
  if elapsed>time.Second&&delay<5*time.Second{delay=5*time.Second}
  if e=cleanupSleep(ctx,delay);e!=nil{return e}
 }
 if e=f.Sync();e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 if e=f.Close();e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 return g.update(func(r *errorCleanupRecord){r.ScanStamp=r.End;r.PlanSHA256=hex.EncodeToString(digest.Sum(nil));r.Batches=0})
}
func (s *Server) runErrorDelete(ctx context.Context,rec errorCleanupRecord){
 err:=s.executeErrorDelete(ctx,rec);s.finishErrorCleanup(ctx,err,false)
}
func (s *Server) executeErrorDelete(ctx context.Context,rec errorCleanupRecord)error{
 g:=s.errLogs
 path:=errorPlanPath(g.dir,rec.ID)
 st,e:=os.Lstat(path);if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()!=rec.Count*16{return errors.New("ERROR_CLEANUP_REPREVIEW")}
 f,e:=os.Open(path);if e!=nil{return errors.New("ERROR_CLEANUP_REPREVIEW")};defer f.Close()
 digest:=sha256.New();if _,e=io.Copy(digest,f);e!=nil||hex.EncodeToString(digest.Sum(nil))!=rec.PlanSHA256{return errors.New("ERROR_CLEANUP_REPREVIEW")}
 if _,e=f.Seek(0,io.SeekStart);e!=nil{return errors.New("ERROR_CLEANUP_REPREVIEW")}
 conn,db,rel,e:=errorCleanupConnect(ctx,s.opt.Source,true);if e!=nil{return e};defer closePGMaintenanceConn(conn)
 if db!=rec.Database||rel!=rec.Relation{return errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 identity:=s.errorReceiptIdentity(ctx,conn,rec,db,rel)
 if rec.ReceiptScope!=""&&identity.Scope!=rec.ReceiptScope{return errors.New("ERROR_CLEANUP_REPREVIEW")}
 receipts:=s.newErrorReceiptBuffer(rec,identity.Scope);defer receipts.finish()
 for {
  if e=g.awaitErrorHealth(ctx,conn,"delete");e!=nil{return e}
  pace:=g.current()
  if pace.Processed>=rec.Count{return nil}
  n:=int64(pace.BatchSize);if remain:=rec.Count-pace.Processed;remain<n{n=remain}
  keys,e:=readErrorKeys(f,n);if e!=nil{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
  for _,k:=range keys{if k.Stamp<rec.Start||k.Stamp>=rec.End{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}}
  // Persist before the transaction; on an ambiguous commit or journal
  // failure, stop rather than inventing a count or blindly retrying.
  if e=g.update(func(r *errorCleanupRecord){r.InFlight=true});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  started:=time.Now()
  work,cancel:=context.WithTimeout(ctx,7*time.Second)
  deletedKeys,uncertain,batchErr:=deleteErrorBatch(work,conn,rec,keys)
  cancel()
  if batchErr!=nil{
   if !uncertain{_ = g.update(func(r *errorCleanupRecord){r.InFlight=false})}
   return batchErr
  }
  deleted:=int64(len(deletedKeys))
  receipts.add(ctx,deletedKeys)
  elapsed:=time.Since(started)
  if e=g.update(func(r *errorCleanupRecord){r.Processed+=n;r.Deleted+=deleted;r.Skipped+=n-deleted;r.Batches++;r.LastMS=elapsed.Milliseconds();r.Rate=float64(deleted)/(elapsed.Seconds()+float64(pace.IntervalMS)/1000);r.InFlight=false});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  if pace.Processed+n>=rec.Count{return nil}
  delay:=time.Duration(pace.IntervalMS)*time.Millisecond
  if elapsed>time.Second&&delay<5*time.Second{delay=5*time.Second}
  if e=cleanupSleep(ctx,delay);e!=nil{return e}
 }
}
// Every delete must revalidate the frozen ID, timestamp, error type and exact
// normalized content. Locked, removed or modified rows are skipped/reported,
// never used to broaden a predicate. No arbitrary client SQL.
func deleteErrorBatch(ctx context.Context,conn *pgx.Conn,rec errorCleanupRecord,keys []errorLocalKey)(deleted []errorLocalKey,uncertain bool,err error){
 tx,e:=conn.BeginTx(ctx,pgx.TxOptions{AccessMode:pgx.ReadWrite})
 if e!=nil{return nil,false,errors.New("ERROR_CLEANUP_TX_FAILED")}
 defer func(){closeCtx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel();_ = tx.Rollback(closeCtx)}()
 for _,q:=range []string{"SET LOCAL statement_timeout='5s'","SET LOCAL lock_timeout='500ms'","SET LOCAL idle_in_transaction_session_timeout='5s'","SET LOCAL enable_seqscan=off"}{
  if _,e=tx.Exec(ctx,q);e!=nil{return nil,false,errors.New("ERROR_CLEANUP_TX_FAILED")}
 }
 // Keep DDL/DELETE triggers and cascading side effects fenced for each
 // small transaction. Normal SELECT/INSERT/UPDATE remain compatible.
 if _,e=tx.Exec(ctx,"LOCK TABLE ONLY public.logs IN ROW EXCLUSIVE MODE");e!=nil{return nil,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
 var safe,indexed,unique bool
 if e=tx.QueryRow(ctx,errorPGWriteSafety,rec.Relation).Scan(&safe);e!=nil||!safe{return nil,false,errors.New("ERROR_CLEANUP_WRITE_UNSAFE")}
 if e=tx.QueryRow(ctx,errorPGIndexCatalog,rec.Relation).Scan(&indexed,&unique);e!=nil||!indexed||!unique{return nil,false,errors.New("ERROR_CLEANUP_UNIQUE_KEY_REQUIRED")}
 found,e:=lookupPGErrorRows(ctx,tx,keys,true)
 if e!=nil{return nil,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
 tids:=make([]string,0,len(keys))
 matched:=make([]errorLocalKey,0,len(keys))
 for _,k:=range keys{
  matches:=found[k]
  if len(matches)!=1{continue}
  row:=matches[0]
  if row.Relation!=rec.Relation{return nil,false,errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
  if row.Content!=nil&&errorFingerprint(*row.Content)==rec.Fingerprint{tids=append(tids,row.TID);matched=append(matched,k)}
 }
 if len(tids)>0{
  // Delete only the exact tuples locked and revalidated above. An existing
  // unique (created_at,id) key is as safe as a single-column ID primary key;
  // ctid is never persisted or reused outside this transaction.
  tag,e:=tx.Exec(ctx,"DELETE FROM ONLY public.logs WHERE type=5 AND ctid=ANY(($1::text[])::tid[])",tids)
  if e!=nil{return nil,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
  if tag.RowsAffected()!=int64(len(tids)){return nil,false,errors.New("ERROR_CLEANUP_BATCH_COUNT_CHANGED")}
 }
 if e=tx.Commit(ctx);e!=nil{return nil,true,errors.New("ERROR_CLEANUP_COMMIT_UNCERTAIN")}
 return matched,false,nil
}
