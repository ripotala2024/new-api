package mirror

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/http"
 "os"
 "path/filepath"
 "sync"
 "time"
)

const pgMaintenanceFile="pg-maintenance.json"
const pgMaintenanceMaxRecords=30
const pgMaintenanceApp="analytics-site-pg-maintenance"
const pgMaintenanceDuration=33*time.Minute

type pgMaintenanceRecord struct{
 ID string `json:"id"`
 Action string `json:"action"`
 Window uint64 `json:"window,omitempty"`
 State string `json:"state"`
 Phase string `json:"phase"`
 SourceIdentity string `json:"source_identity"`
 SourceSite string `json:"source_site"`
 TargetHost string `json:"target_host,omitempty"`
 TargetPort int `json:"target_port,omitempty"`
 // Written only by older versions that asked the operator to type the
 // target. Kept so rewrites preserve old entries.
 TargetDatabase string `json:"target_database,omitempty"`
 TargetSystemID string `json:"target_system_identifier,omitempty"`
 Environment string `json:"target_environment,omitempty"`
 // When the hold was released. The key dates from the manual-review flow;
 // older versions refuse to start on a released record without it.
 Released int64 `json:"reviewed_at,omitempty"`
 TargetFingerprint string `json:"target_fingerprint,omitempty"`
 Database string `json:"database,omitempty"`
 Started int64 `json:"started_at"`
 Finished int64 `json:"finished_at,omitempty"`
 CancelRequested bool `json:"cancel_requested"`
 VacuumComplete bool `json:"vacuum_complete"`
 AnalyzeComplete bool `json:"analyze_complete"`
 Before json.RawMessage `json:"before,omitempty"`
 After json.RawMessage `json:"after,omitempty"`
 Error string `json:"error,omitempty"`
}
// Hold is persisted before any maintenance SQL runs and cleared when the run
// records its outcome, so a hold found at startup means the process stopped
// mid-run.
type pgMaintenanceLedger struct{
 Version int `json:"version"`
 Hold bool `json:"hold"`
 Records []pgMaintenanceRecord `json:"records"`
 CompletedWindows map[string]uint64 `json:"completed_windows,omitempty"`
}
type pgMaintenance struct{
 mu sync.Mutex
 path string
 ledger pgMaintenanceLedger
 broken bool
 // 启动时从持久化审计恢复当前窗口的关闭状态。
 closed bool
 cancel context.CancelFunc
 done chan struct{}
}
func(m *pgMaintenance) persist(next pgMaintenanceLedger)error{
 if e:=durableJSON(m.path,next);e!=nil{m.broken=true;return errors.New("PG_MAINTENANCE_AUDIT_FAILED")}
 m.ledger=next;return nil
}
func(m *pgMaintenance) update(fn func(*pgMaintenanceRecord))error{
 m.mu.Lock();defer m.mu.Unlock()
 if m.broken||!m.ledger.Hold||len(m.ledger.Records)==0{return errors.New("PG_MAINTENANCE_AUDIT_FAILED")}
 next:=m.ledger;next.Records=append([]pgMaintenanceRecord(nil),next.Records...)
 fn(&next.Records[0]);return m.persist(next)
}
func(m *pgMaintenance) phase(phase string)error{return m.update(func(r *pgMaintenanceRecord){r.Phase=phase})}
func(s *Server) initPGMaintenance()error{
 if s.opt.Runtime==nil{
  // Legacy/test Serve entry remains usable without persistent audit storage;
  // online maintenance is unavailable until managed startup supplies it.
  return nil
 }
 m:=&pgMaintenance{path:filepath.Join(s.opt.Runtime.dir,pgMaintenanceFile),ledger:pgMaintenanceLedger{Version:1,Records:[]pgMaintenanceRecord{}}}
 info,e:=os.Lstat(m.path)
 if e==nil{
  if !info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()>2*1024*1024{return errors.New("unsafe PG maintenance audit file")}
  raw,e:=readSmallBackupFile(m.path,2*1024*1024)
  if e!=nil||json.Unmarshal(raw,&m.ledger)!=nil||m.ledger.Version!=1||len(m.ledger.Records)>pgMaintenanceMaxRecords{return errors.New("invalid PG maintenance audit file")}
  for i,r:=range m.ledger.Records{
   if !validPGMaintenanceID(r.ID)||!validPGMaintenanceAction(r.Action)||!validPGMaintenanceSourceID(r.SourceIdentity)||r.Started<=0{return errors.New("invalid PG maintenance audit record")}
   if r.State!="running"&&r.State!="success"&&r.State!="failed"&&r.State!="canceled"&&r.State!="interrupted"{return errors.New("invalid PG maintenance audit state")}
   if r.State=="running"&&(i>0||!m.ledger.Hold){return errors.New("unresolved PG maintenance audit")}
  }
  if m.ledger.Hold&&len(m.ledger.Records)==0{return errors.New("missing PG maintenance hold record")}
 }else if !errors.Is(e,os.ErrNotExist){return errors.New("cannot read PG maintenance audit")}
 for id,window:=range m.ledger.CompletedWindows{
  if !validPGMaintenanceSourceID(id)||window==0{return errors.New("invalid PG maintenance completed window")}
 }
 // 旧版审计成功项没有窗口号，视为默认窗口 1。
 for _,r:=range m.ledger.Records{
  if r.State!="success"{continue}
  if m.ledger.CompletedWindows==nil{m.ledger.CompletedWindows=map[string]uint64{}}
  m.ledger.CompletedWindows[r.SourceIdentity]=max(m.ledger.CompletedWindows[r.SourceIdentity],max(1,r.Window))
 }
 if sourceID,e:=s.opt.Source.Identity();e==nil{m.closed=m.ledger.CompletedWindows[sourceID]>=max(1,s.opt.PGMaintenance.Window)}
 s.pgMaint=m
 if !m.ledger.Hold{return nil}
 // The previous process stopped during a run, or an older version was still
 // waiting for manual review. Record the interruption and release the hold;
 // sync stays paused until an operator resumes it. The next run's quiet check
 // and advisory lock keep it from overlapping a backend that is still running.
 now:=time.Now().Unix()
 next:=m.ledger;next.Hold=false;next.Records=append([]pgMaintenanceRecord(nil),next.Records...)
 r:=&next.Records[0]
 if r.State=="running"{r.State="interrupted";r.Error="PG_MAINTENANCE_RESTARTED";r.Finished=now}
 r.Released=now
 if e=m.persist(next);e!=nil{return e}
 s.syncer.mu.Lock();s.syncer.status.Paused=true;s.syncer.mu.Unlock()
 return nil
}
func(s *Server) pgMaintenanceStatus(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 m:=s.pgMaint
 if m==nil{writeJSON(w,200,map[string]any{"enabled":false,"records":[]pgMaintenanceRecord{}});return}
 view:=map[string]any{"enabled":s.opt.PGMaintenance.Enabled,"user":pgMaintenanceUser,"window":max(1,s.opt.PGMaintenance.Window),"shared_credentials":usesSharedPGMaintenanceCredentials(s.opt.Source)}
 if target,e:=readPGMaintenanceEndpoint(s.opt.Source);e==nil{view["target"]=target}else{view["target_error"]=e.Error()}
 m.mu.Lock();defer m.mu.Unlock()
 view["closed"]=m.closed;view["active"]=m.cancel!=nil;view["audit_failed"]=m.broken;view["records"]=m.ledger.Records
 writeJSON(w,200,view)
}
func(s *Server) startPGMaintenance(w http.ResponseWriter,r *http.Request){
 m:=s.pgMaint
 if m==nil||s.opt.Runtime==nil||!s.opt.PGMaintenance.Enabled||s.opt.Mode!="mirror"{fail(w,409,"PG_MAINTENANCE_DISABLED");return}
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 var body pgMaintenanceRequest
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 shared:=usesSharedPGMaintenanceCredentials(s.opt.Source)
 if shared{body.Password=""}
 if !body.valid(shared){fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 m.mu.Lock();defer m.mu.Unlock()
 if m.broken{fail(w,409,"PG_MAINTENANCE_AUDIT_FAILED");return}
 if m.ledger.Hold||m.cancel!=nil{fail(w,409,"PG_MAINTENANCE_ACTIVE");return}
 if m.closed{fail(w,409,"PG_MAINTENANCE_CLOSED");return}
 rc:=s.opt.Runtime;rc.mu.Lock();defer rc.mu.Unlock()
 if rc.hasPending()||rc.broken{fail(w,409,"CONFIG_RESTART_REQUIRED");return}
 if !s.pgHealthMu.TryLock(){fail(w,409,"PG_HEALTH_CHECK_RUNNING");return}
 if !s.backupMu.TryLock(){s.pgHealthMu.Unlock();fail(w,409,"BACKUP_BUSY");return}
 admitted:=false
 defer func(){if !admitted{s.backupMu.Unlock();s.pgHealthMu.Unlock()}}()
 sourceID,e:=s.opt.Source.Identity()
 if e!=nil||sourceID!=body.SourceIdentity||validateActivationRoot(s.store.Root,sourceID,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{fail(w,409,"PG_MAINTENANCE_SOURCE_CHANGED");return}
 endpoint,e:=readPGMaintenanceEndpoint(s.opt.Source)
 if e!=nil{fail(w,409,e.Error());return}
 // Check admission twice because network inspection must not hold Syncer.mu.
 eligible:=func()bool{return s.syncer.status.Paused&&!s.syncer.status.Running&&!s.syncer.status.PGMaintenanceHold&&!s.syncer.activationPending&&!s.activationBlocked()&&s.store.Current().Bulk==nil}
 s.syncer.mu.Lock();ok:=eligible();s.syncer.mu.Unlock()
 if !ok{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 probeCtx,done:=context.WithTimeout(r.Context(),8*time.Second)
 target,e:=probePGMaintenanceSource(probeCtx,s.opt.Source)
 done()
 if e!=nil{fail(w,409,e.Error());return}
 s.syncer.mu.Lock()
 defer s.syncer.mu.Unlock()
 if !eligible(){fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 if r.Context().Err()!=nil{fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 var id [16]byte
 if _,e=rand.Read(id[:]);e!=nil{fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 record:=pgMaintenanceRecord{ID:hex.EncodeToString(id[:]),Action:body.Action,State:"running",Phase:"preflight",SourceIdentity:sourceID,SourceSite:s.opt.Source.LocalSite,TargetHost:endpoint.Host,TargetPort:endpoint.Port,TargetFingerprint:target.fingerprint(),Database:target.Database,Started:time.Now().Unix(),Window:max(1,s.opt.PGMaintenance.Window)}
 next:=m.ledger;next.Hold=true;next.Records=append([]pgMaintenanceRecord{record},m.ledger.Records...)
 if len(next.Records)>pgMaintenanceMaxRecords{next.Records=next.Records[:pgMaintenanceMaxRecords]}
 // Persist the hold before the maintenance password is used or SQL can run.
 if e=m.persist(next);e!=nil{s.syncer.status.PGMaintenanceHold=true;fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 s.syncer.status.Running=true;s.syncer.status.PGMaintenanceHold=true
 ctx,cancel:=context.WithTimeout(s.jobContext,pgMaintenanceDuration)
 m.cancel=cancel;m.done=make(chan struct{});admitted=true
 go s.runPGMaintenance(ctx,body)
 body.Password=""
 writeJSON(w,202,record)
}
func(s *Server) runPGMaintenance(ctx context.Context,body pgMaintenanceRequest){
 s.jobs.stopWarm()
 err:=s.executePGMaintenance(ctx,&body)
 body.Password=""
 s.finishPGMaintenance(ctx,err)
}
// finishPGMaintenance records the outcome and lifts the run's fences. It runs
// after executePGMaintenance has closed its dedicated connection; a canceled
// backend may still be unwinding on PG. Sync stays paused either way.
func(s *Server) finishPGMaintenance(ctx context.Context,err error){
 m:=s.pgMaint
 m.mu.Lock()
 next:=m.ledger;next.Hold=false;next.Records=append([]pgMaintenanceRecord(nil),next.Records...)
 rec:=&next.Records[0]
 rec.Finished=time.Now().Unix();rec.Released=rec.Finished
 switch{
 case err==nil:
  rec.State="success";rec.Phase="done"
  if next.CompletedWindows==nil{next.CompletedWindows=map[string]uint64{}}
  next.CompletedWindows[rec.SourceIdentity]=max(next.CompletedWindows[rec.SourceIdentity],max(1,rec.Window))
 case rec.CancelRequested||errors.Is(ctx.Err(),context.Canceled):rec.State="canceled";rec.Error="PG_MAINTENANCE_CANCELED"
 case errors.Is(ctx.Err(),context.DeadlineExceeded):rec.State="failed";rec.Error="PG_MAINTENANCE_TIMEOUT"
 default:rec.State="failed";rec.Error=err.Error()
 }
 // Error strings come exclusively from the fixed internal error vocabulary.
 // Never record driver messages, supplied credentials or query text.
 persisted:=m.persist(next)==nil
 if !persisted{m.ledger=next}
 m.closed=err==nil
 m.cancel();m.cancel=nil
 s.pgHealthLast.Store(nil)
 // If the outcome is not on disk, keep sync fenced until a restart replays
 // the hold from the audit file.
 s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.status.Paused=true;s.syncer.status.PGMaintenanceHold=!persisted;s.syncer.mu.Unlock()
 s.backupMu.Unlock();s.pgHealthMu.Unlock()
 close(m.done)
 m.mu.Unlock()
}
func(s *Server) waitPGMaintenance(ctx context.Context)error{
 m:=s.pgMaint;if m==nil{return nil}
 m.mu.Lock();done:=m.done;m.mu.Unlock()
 if done==nil{return nil}
 select{case <-done:return nil;case <-ctx.Done():return ctx.Err()}
}
func(s *Server) cancelPGMaintenance(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 m:=s.pgMaint;if m==nil{fail(w,409,"PG_MAINTENANCE_DISABLED");return}
 var body struct{ID string `json:"id"`}
 if decode(w,r,&body)!=nil||!validPGMaintenanceID(body.ID){fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 m.mu.Lock();defer m.mu.Unlock()
 if m.cancel==nil||len(m.ledger.Records)==0||m.ledger.Records[0].ID!=body.ID{fail(w,409,"PG_MAINTENANCE_JOB_CHANGED");return}
 next:=m.ledger;next.Records=append([]pgMaintenanceRecord(nil),next.Records...);next.Records[0].CancelRequested=true
 e:=m.persist(next);m.cancel()
 if e!=nil{fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 writeJSON(w,200,next.Records[0])
}
