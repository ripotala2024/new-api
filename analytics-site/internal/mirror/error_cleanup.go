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

type errorCleanupRecord struct {
 ID string `json:"id"`
 Fingerprint string `json:"fingerprint"`
 Source string `json:"source_identity"`
 Database string `json:"database,omitempty"`
 Relation uint32 `json:"relation,omitempty"`
 PlanSHA256 string `json:"plan_sha256,omitempty"`
 Operator string `json:"operator"`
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
 records []errorCleanupRecord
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
func (g *errorGovernance) persistLocked()error{
 if e:=durableJSON(filepath.Join(g.dir,errorCleanupLedgerName),g.records);e!=nil{g.broken=true;return e};return nil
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
 path:=filepath.Join(g.dir,errorCleanupLedgerName)
 if st,e:=os.Lstat(path);e==nil{
  if !st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>2*1024*1024{return errors.New("unsafe error governance audit")}
  raw,e:=readSmallBackupFile(path,2*1024*1024)
  if e!=nil||json.Unmarshal(raw,&g.records)!=nil||len(g.records)>30{return errors.New("invalid error governance audit")}
  for _,rec:=range g.records{if !validPGMaintenanceID(rec.ID)||!validPGMaintenanceSourceID(rec.Source){return errors.New("invalid error cleanup audit identity")}}
  if len(g.records)>0{
   rec:=&g.records[0]
   if errorCleanupActive(rec.State)||rec.State=="ready"{
    rec.State="interrupted";rec.Reason="ERROR_CLEANUP_RESTART_REPREVIEW";rec.Finished=time.Now().Unix()
    // A transaction might have committed before the local journal write.
    // Never silently replay a stale preview or claim an exact final count.
    if e=g.persistLocked();e!=nil{return e}
   }
   // No stale plan survives a restart. Only known audit IDs can be removed.
   for _,item:=range g.records{_ = os.Remove(errorPlanPath(g.dir,item.ID))}
  }
 }else if !errors.Is(e,os.ErrNotExist){return errors.New("cannot read error governance audit")}
 s.errLogs=g
 return nil
}
func (s *Server) errorGovernanceStatus(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil{writeJSON(w,200,map[string]any{"available":false});return}
 g.mu.Lock();defer g.mu.Unlock()
 writeJSON(w,200,map[string]any{"available":true,"write_enabled":s.opt.PGMaintenance.Enabled,"cluster_source":"postgresql","now":time.Now().Unix(),"audit_failed":g.broken,"cluster":g.cluster,"records":g.records})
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
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{ClusterID string `json:"cluster_id"`;Fingerprint string `json:"fingerprint"`;Start int64 `json:"start"`;End int64 `json:"end"`}
 if decode(w,r,&body)!=nil||!validErrorWindow(body.Start,body.End)||!cleanableErrorFingerprint(body.Fingerprint){fail(w,400,"ERROR_CLEANUP_INVALID_TARGET");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.broken{fail(w,409,"ERROR_CLEANUP_AUDIT_FAILED");return}
 if g.clusterCancel!=nil||g.cancel!=nil||len(g.records)>0&&g.records[0].State=="ready"{fail(w,409,"ERROR_CLEANUP_BUSY");return}
 if g.cluster.State!="ready"||g.cluster.ID!=body.ClusterID||g.cluster.Start!=body.Start||g.cluster.End!=body.End{fail(w,409,"ERROR_CLUSTER_RESCAN_REQUIRED");return}
 allowed:=false
 for _,item:=range g.cluster.Items{if item.Fingerprint==body.Fingerprint&&item.Cleanable{allowed=true;break}}
 if !allowed{fail(w,400,"ERROR_CLEANUP_INVALID_TARGET");return}
 id,e:=s.opt.Source.Identity()
 if e!=nil||validateActivationRoot(s.store.Root,id,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if _,e=readPGMaintenanceEndpoint(s.opt.Source);e!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if e=s.errorCleanupAdmission();e!=nil{fail(w,409,e.Error());return}
 var nonce [16]byte
 if _,e=rand.Read(nonce[:]);e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 rec:=errorCleanupRecord{ID:hex.EncodeToString(nonce[:]),Source:id,Operator:"standalone_admin",Fingerprint:body.Fingerprint,Start:body.Start,End:body.End,ScanStamp:body.Start,Created:time.Now().Unix(),State:"previewing",Phase:"scan",BatchSize:1000,IntervalMS:1000}
 g.records=append([]errorCleanupRecord{rec},g.records...)
 if len(g.records)>30{g.records=g.records[:30]}
 if e=g.persistLocked();e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 ctx,cancel:=context.WithCancel(s.jobContext);g.cancel=cancel;g.done=make(chan struct{})
 go s.runErrorPreview(ctx,rec)
 writeJSON(w,202,rec)
}
func (s *Server) startErrorCleanup(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil||!s.opt.PGMaintenance.Enabled{fail(w,409,"PG_MAINTENANCE_DISABLED");return}
 var body struct{ID string `json:"id"`;Confirm string `json:"confirm"`;Count int64 `json:"count"`;Batch int `json:"batch_size"`;Delay int `json:"interval_ms"`}
 if decode(w,r,&body)!=nil||body.Confirm!=errorCleanupConfirm||!validErrorPacing(body.Batch,body.Delay){fail(w,400,"ERROR_CLEANUP_CONFIRM_REQUIRED");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.broken||g.clusterCancel!=nil||g.cancel!=nil||len(g.records)==0{fail(w,409,"ERROR_CLEANUP_BUSY");return}
 rec:=g.records[0]
 if rec.ID!=body.ID||rec.State!="ready"||rec.Count<=0||rec.Count!=body.Count||time.Now().Unix()-rec.Ready>1800{fail(w,409,"ERROR_CLEANUP_REPREVIEW");return}
 source,e:=s.opt.Source.Identity()
 if e!=nil||source!=rec.Source||validateActivationRoot(s.store.Root,source,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if e=s.errorCleanupAdmission();e!=nil{fail(w,409,e.Error());return}
 rec.State="running";rec.Phase="delete";rec.Started=time.Now().Unix();rec.BatchSize=body.Batch;rec.IntervalMS=body.Delay;g.records[0]=rec
 if e=g.persistLocked();e!=nil{s.releaseErrorCleanup();fail(w,500,"ERROR_CLEANUP_AUDIT_FAILED");return}
 ctx,cancel:=context.WithCancel(s.jobContext);g.cancel=cancel;g.done=make(chan struct{})
 if g.cluster.State=="ready"{g.cluster.State="stale"}
 go s.runErrorDelete(ctx,rec)
 writeJSON(w,202,rec)
}
func (s *Server) controlErrorCleanup(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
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
  }else{fail(w,409,"ERROR_CLEANUP_JOB_CHANGED");return}
 case "pause":
  if g.cancel==nil||rec.Phase!="delete"||rec.State=="paused"{fail(w,409,"ERROR_CLEANUP_JOB_CHANGED");return}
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
// Only one source connection and no open transaction during waits. Require
// an indexed source with a real unique ID, no rewrite rules/user triggers,
// adequate stats visibility and a primary database. Never create indexes.
func errorCleanupConnect(ctx context.Context,source Source,write bool)(conn *pgx.Conn,db string,rel uint32,err error){
 conn,e:=source.connect(ctx);if e!=nil{return nil,"",0,errors.New("ERROR_CLEANUP_CONNECT_FAILED")}
 defer func(){if err!=nil{_ = conn.Close(context.Background());conn=nil}}()
 var locked,eligible bool
 if e=conn.QueryRow(ctx,`SELECT pg_try_advisory_lock($1)`,errorCleanupLock).Scan(&locked);e!=nil||!locked{return conn,"",0,errors.New("ERROR_CLEANUP_SOURCE_BUSY")}
 if _,e=conn.Exec(ctx,"SET application_name = 'analytics-site-error-cleanup'");e!=nil{return conn,"",0,errors.New("ERROR_CLEANUP_CONNECT_FAILED")}
 e=conn.QueryRow(ctx,`SELECT current_database(),c.oid,
 c.relkind='r' AND NOT c.relrowsecurity AND NOT pg_is_in_recovery()
 AND NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid=c.oid AND tgenabled<>'D')
 AND NOT EXISTS(SELECT 1 FROM pg_rewrite WHERE ev_class=c.oid)
 AND NOT EXISTS(SELECT 1 FROM pg_constraint WHERE confrelid=c.oid AND contype='f')
 AND (SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname='id'
 WHERE i.indrelid=c.oid AND i.indisunique AND i.indisvalid AND i.indisready AND i.indislive AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indnkeyatts=1 AND i.indkey[0]=a.attnum AND a.attnotnull)>0
 AND EXISTS(SELECT 1 FROM pg_index i JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname='created_at' JOIN pg_attribute b ON b.attrelid=c.oid AND b.attname='id' JOIN pg_class ic ON ic.oid=i.indexrelid JOIN pg_am am ON am.oid=ic.relam WHERE i.indrelid=c.oid AND i.indisvalid AND i.indisready AND i.indislive AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indnkeyatts>=2 AND i.indkey[0]=a.attnum AND i.indkey[1]=b.attnum AND am.amname='btree')
 AND has_table_privilege(current_user,c.oid,'SELECT')
 AND (NOT $1 OR has_table_privilege(current_user,c.oid,'DELETE'))
 FROM pg_class c WHERE c.oid=to_regclass('public.logs')`,write).Scan(&db,&rel,&eligible)
 if e!=nil||!eligible{return conn,"",0,errors.New("ERROR_CLEANUP_SCHEMA_OR_PRIVILEGE")}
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
 case err==nil&&preview&&ctx.Err()==nil:rec.State="ready";rec.Phase="confirm";rec.Ready=time.Now().Unix();rec.Reason=""
 case err==nil&&!preview:if rec.Skipped>0{rec.State="partial"}else{rec.State="success"};rec.Phase="done";rec.Finished=time.Now().Unix();rec.Reason=""
 case rec.InFlight:rec.State="interrupted";rec.Reason="ERROR_CLEANUP_COMMIT_UNCERTAIN";rec.Finished=time.Now().Unix()
 case ctx.Err()!=nil:rec.State="canceled";rec.Reason="ERROR_CLEANUP_CANCELED";rec.Finished=time.Now().Unix()
 default:rec.State="failed";rec.Reason=err.Error();rec.Finished=time.Now().Unix()
 }
 if g.persistLocked()!=nil{rec.State="interrupted";rec.Reason="ERROR_CLEANUP_AUDIT_FAILED"}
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
 err:=s.executeErrorPreview(ctx,rec);s.finishErrorCleanup(ctx,err,true)
}
func (s *Server) executeErrorPreview(ctx context.Context,rec errorCleanupRecord)error{
 g:=s.errLogs
 conn,db,rel,e:=errorCleanupConnect(ctx,s.opt.Source,false);if e!=nil{return e};defer conn.Close(context.Background())
 if e=g.update(func(r *errorCleanupRecord){r.Database=db;r.Relation=rel});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
 f,e:=os.OpenFile(errorPlanPath(g.dir,rec.ID),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")};defer f.Close()
 cursorStamp,cursorID:=rec.Start,int64(0)
 var matched,scanned int64
 digest:=sha256.New()
 for {
  if e=g.awaitErrorHealth(ctx,conn,"scan");e!=nil{return e}
  pace:=g.current();started:=time.Now()
  work,cancel:=context.WithTimeout(ctx,6*time.Second)
  rows,e:=conn.Query(work,`SELECT id,created_at,CASE WHEN type=5 AND octet_length(content)<=16000 THEN content ELSE NULL END
  FROM public.logs WHERE (created_at,id)>($1,$2) AND created_at<$3 ORDER BY created_at,id LIMIT $4`,cursorStamp,cursorID,rec.End,pace.BatchSize)
  if e!=nil{cancel();return errors.New("ERROR_CLEANUP_SCAN_FAILED")}
  n:=0;buf:=make([]byte,0,16*pace.BatchSize)
  for rows.Next(){
   var id,stamp int64;var content *string
   if e=rows.Scan(&id,&stamp,&content);e!=nil{break}
   cursorStamp,cursorID=stamp,id;n++
   if content!=nil&&errorFingerprint(*content)==rec.Fingerprint{
    matched++
    if matched>errorPlanLimit{e=errors.New("ERROR_CLEANUP_PLAN_LIMIT");break}
    buf=binary.BigEndian.AppendUint64(buf,uint64(id));buf=binary.BigEndian.AppendUint64(buf,uint64(stamp))
   }
  }
  rows.Close();if e==nil{e=rows.Err()};cancel()
  if e!=nil{if e.Error()=="ERROR_CLEANUP_PLAN_LIMIT"{return e};return errors.New("ERROR_CLEANUP_SCAN_FAILED")}
  if len(buf)>0{if _,e=f.Write(buf);e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")};_,_=digest.Write(buf)}
  scanned+=int64(n)
  if e=g.update(func(r *errorCleanupRecord){r.Count=matched;r.Scanned=scanned;r.ScanStamp=cursorStamp;r.LastMS=time.Since(started).Milliseconds()});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  if n<pace.BatchSize{break}
  delay:=time.Duration(pace.IntervalMS)*time.Millisecond
  if time.Since(started)>time.Second&&delay<5*time.Second{delay=5*time.Second}
  if e=cleanupSleep(ctx,delay);e!=nil{return e}
 }
 if e=f.Sync();e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 if e=f.Close();e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 return g.update(func(r *errorCleanupRecord){r.ScanStamp=r.End;r.PlanSHA256=hex.EncodeToString(digest.Sum(nil))})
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
 conn,db,rel,e:=errorCleanupConnect(ctx,s.opt.Source,true);if e!=nil{return e};defer conn.Close(context.Background())
 if db!=rec.Database||rel!=rec.Relation{return errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 for {
  if e=g.awaitErrorHealth(ctx,conn,"delete");e!=nil{return e}
  pace:=g.current()
  if pace.Processed>=rec.Count{return nil}
  n:=int64(pace.BatchSize);if remain:=rec.Count-pace.Processed;remain<n{n=remain}
  buf:=make([]byte,n*16);if _,e=io.ReadFull(f,buf);e!=nil{return errors.New("ERROR_CLEANUP_PLAN_READ_FAILED")}
  ids:=make([]int64,0,n);stamps:=make(map[int64]int64,n)
  for i:=int64(0);i<n;i++{
   id:=int64(binary.BigEndian.Uint64(buf[i*16:i*16+8]));stamp:=int64(binary.BigEndian.Uint64(buf[i*16+8:i*16+16]))
   if id<=0||stamp<rec.Start||stamp>=rec.End{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
   if _,ok:=stamps[id];ok{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
   ids=append(ids,id);stamps[id]=stamp
  }
  // Persist before the transaction; on an ambiguous commit or journal
  // failure, stop rather than inventing a count or blindly retrying.
  if e=g.update(func(r *errorCleanupRecord){r.InFlight=true});e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  started:=time.Now()
  work,cancel:=context.WithTimeout(ctx,7*time.Second)
  deleted,uncertain,batchErr:=deleteErrorBatch(work,conn,rec,ids,stamps)
  cancel()
  if batchErr!=nil{
   if !uncertain{_ = g.update(func(r *errorCleanupRecord){r.InFlight=false})}
   return batchErr
  }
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
func deleteErrorBatch(ctx context.Context,conn *pgx.Conn,rec errorCleanupRecord,ids []int64,stamps map[int64]int64)(deleted int64,uncertain bool,err error){
 tx,e:=conn.BeginTx(ctx,pgx.TxOptions{AccessMode:pgx.ReadWrite})
 if e!=nil{return 0,false,errors.New("ERROR_CLEANUP_TX_FAILED")}
 defer func(){closeCtx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel();_ = tx.Rollback(closeCtx)}()
 for _,sql:=range []string{"SET LOCAL statement_timeout='5s'","SET LOCAL lock_timeout='500ms'","SET LOCAL idle_in_transaction_session_timeout='5s'"}{
  if _,e=tx.Exec(ctx,sql);e!=nil{return 0,false,errors.New("ERROR_CLEANUP_TX_FAILED")}
 }
 // RowExclusive is compatible with ordinary reads/writes. Hold it for
 // this small transaction before rechecking schema safety, so concurrent
 // DDL cannot introduce destructive triggers or FK cascades mid-batch.
 if _,e=tx.Exec(ctx,"LOCK TABLE public.logs IN ROW EXCLUSIVE MODE");e!=nil{return 0,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
 var safe bool
 e=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM pg_class c WHERE c.oid=to_regclass('public.logs') AND c.oid=$1 AND c.relkind='r' AND NOT c.relrowsecurity AND NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid=c.oid AND tgenabled<>'D') AND NOT EXISTS(SELECT 1 FROM pg_rewrite WHERE ev_class=c.oid) AND NOT EXISTS(SELECT 1 FROM pg_constraint WHERE confrelid=c.oid AND contype='f'))`,rec.Relation).Scan(&safe)
 if e!=nil||!safe{return 0,false,errors.New("ERROR_CLEANUP_SOURCE_CHANGED")}
 rows,e:=tx.Query(ctx,`SELECT id,created_at,CASE WHEN octet_length(content)<=16000 THEN content ELSE NULL END,tableoid FROM public.logs WHERE id=ANY($1::bigint[]) AND type=5 FOR UPDATE SKIP LOCKED`,ids)
 if e!=nil{return 0,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
 eligible:=make([]int64,0,len(ids))
 for rows.Next(){
  var id,stamp int64;var raw *string;var rel uint32
  if e=rows.Scan(&id,&stamp,&raw,&rel);e!=nil{break}
  if rel!=rec.Relation{e=errors.New("ERROR_CLEANUP_SOURCE_CHANGED");break}
  if raw!=nil&&stamps[id]==stamp&&errorFingerprint(*raw)==rec.Fingerprint{eligible=append(eligible,id)}
 }
 rows.Close();if e==nil{e=rows.Err()}
 if e!=nil{return 0,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
 if len(eligible)>0{
  // All eligible rows are locked by this transaction and were checked above.
  tag,e:=tx.Exec(ctx,"DELETE FROM public.logs WHERE type=5 AND id=ANY($1::bigint[])",eligible)
  if e!=nil{return 0,false,errors.New("ERROR_CLEANUP_BATCH_FAILED")}
  deleted=tag.RowsAffected();if deleted!=int64(len(eligible)){return 0,false,errors.New("ERROR_CLEANUP_BATCH_COUNT_CHANGED")}
 }
 if e=tx.Commit(ctx);e!=nil{return 0,true,errors.New("ERROR_CLEANUP_COMMIT_UNCERTAIN")}
 return deleted,false,nil
}
