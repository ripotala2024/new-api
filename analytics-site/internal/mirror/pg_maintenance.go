package mirror

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/http"
 "net/url"
 "os"
 "path/filepath"
 "strings"
 "sync"
 "time"
)

const pgMaintenanceFile="pg-maintenance.json"
const pgMaintenanceMaxRecords=30
const pgMaintenanceApp="analytics-site-pg-maintenance"
const pgMaintenanceDuration=33*time.Minute

type pgMaintenanceConfig struct{
 Enabled bool
 Origin,Transport string
}
func readPGMaintenanceConfig(get func(string)string,mode string,insecure bool)(c pgMaintenanceConfig,e error){
 raw:=get("ANALYTICS_PG_MAINTENANCE_ENABLED")
 if raw!=""&&raw!="0"&&raw!="1"{return c,errors.New("invalid ANALYTICS_PG_MAINTENANCE_ENABLED")}
 c.Enabled=raw=="1";c.Origin=strings.TrimSuffix(get("ANALYTICS_PG_MAINTENANCE_ORIGIN"),"/")
 c.Transport=get("ANALYTICS_PG_MAINTENANCE_TRANSPORT")
 if c.Transport==""{c.Transport="verify-full"}
 if c.Transport!="verify-full"&&c.Transport!="trusted-private-network"{return c,errors.New("invalid PG maintenance transport")}
 if c.Origin!=""{
  u,err:=url.Parse(c.Origin)
  if err!=nil||u==nil||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.Path!=""||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""{return c,errors.New("PG maintenance requires exact HTTPS origin")}
 }
 if c.Enabled&&(mode!="mirror"||insecure||c.Origin==""){return c,errors.New("PG maintenance requires mirror mode, secure cookies and explicit HTTPS origin")}
 return c,nil
}

type pgMaintenanceRecord struct{
 ID string `json:"id"`
 Action string `json:"action"`
 State string `json:"state"`
 Phase string `json:"phase"`
 SourceIdentity string `json:"source_identity"`
 SourceSite string `json:"source_site"`
 TargetFingerprint string `json:"target_fingerprint,omitempty"`
 Database string `json:"database,omitempty"`
 Started int64 `json:"started_at"`
 Finished int64 `json:"finished_at,omitempty"`
 Reviewed int64 `json:"reviewed_at,omitempty"`
 CancelRequested bool `json:"cancel_requested"`
 VacuumComplete bool `json:"vacuum_complete"`
 AnalyzeComplete bool `json:"analyze_complete"`
 Before json.RawMessage `json:"before,omitempty"`
 After json.RawMessage `json:"after,omitempty"`
 Error string `json:"error,omitempty"`
}
type pgMaintenanceLedger struct{
 Version int `json:"version"`
 Hold bool `json:"hold"`
 Records []pgMaintenanceRecord `json:"records"`
}
type pgMaintenance struct{
 mu sync.Mutex
 path string
 ledger pgMaintenanceLedger
 broken bool
 cancel context.CancelFunc
 done chan struct{}
}
func validPGMaintenanceAction(action string)bool{return action=="vacuum-analyze"||action=="vacuum"||action=="analyze"}
func validPGMaintenanceID(id string)bool{b,e:=hex.DecodeString(id);return e==nil&&len(b)==16}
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
  if s.opt.PGMaintenance.Enabled{return errors.New("PG maintenance requires stable managed configuration storage")}
  return nil
 }
 m:=&pgMaintenance{path:filepath.Join(s.opt.Runtime.dir,pgMaintenanceFile),ledger:pgMaintenanceLedger{Version:1,Records:[]pgMaintenanceRecord{}}}
 info,e:=os.Lstat(m.path)
 if e==nil{
  if !info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()>2*1024*1024{return errors.New("unsafe PG maintenance audit file")}
  raw,e:=readSmallBackupFile(m.path,2*1024*1024)
  if e!=nil||json.Unmarshal(raw,&m.ledger)!=nil||m.ledger.Version!=1||len(m.ledger.Records)>pgMaintenanceMaxRecords{return errors.New("invalid PG maintenance audit file")}
  for i,r:=range m.ledger.Records{
   if !validPGMaintenanceID(r.ID)||!validPGMaintenanceAction(r.Action)||!validBackupDigest(r.SourceIdentity)||r.Started<=0{return errors.New("invalid PG maintenance audit record")}
   if r.State!="running"&&r.State!="success"&&r.State!="failed"&&r.State!="canceled"&&r.State!="interrupted"{return errors.New("invalid PG maintenance audit state")}
   if (i>0||!m.ledger.Hold)&&(r.State=="running"||r.Reviewed<=0){return errors.New("unresolved PG maintenance audit")}
  }
  if m.ledger.Hold&&len(m.ledger.Records)==0{return errors.New("missing PG maintenance hold record")}
 }else if !errors.Is(e,os.ErrNotExist){return errors.New("cannot read PG maintenance audit")}
 s.pgMaint=m
 if m.ledger.Hold{
  s.syncer.mu.Lock();s.syncer.status.Paused=true;s.syncer.status.PGMaintenanceHold=true;s.syncer.mu.Unlock()
  if m.ledger.Records[0].State=="running"{
   if e=m.update(func(r *pgMaintenanceRecord){r.State="interrupted";r.Error="PG_MAINTENANCE_RESTARTED";r.Finished=time.Now().Unix()});e!=nil{return e}
  }
 }
 return nil
}
func(s *Server) pgMaintenanceStatus(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 m:=s.pgMaint
 if m==nil{writeJSON(w,200,map[string]any{"enabled":false,"hold":false,"records":[]pgMaintenanceRecord{}});return}
 m.mu.Lock();defer m.mu.Unlock()
 writeJSON(w,200,map[string]any{"enabled":s.opt.PGMaintenance.Enabled,"origin":s.opt.PGMaintenance.Origin,"transport":s.opt.PGMaintenance.Transport,"hold":m.ledger.Hold||m.broken,"audit_failed":m.broken,"active":m.cancel!=nil,"records":m.ledger.Records})
}
// Existing secure-cookie authentication is required in addition to the exact
// deployment origin and the trusted reverse proxy's HTTPS indication. The
// operator must isolate direct service access and overwrite proxy headers.
func(s *Server) maintenanceHTTPS(r *http.Request)bool{
 return s.authenticated(r)&&!s.opt.InsecureHTTP&&s.opt.PGMaintenance.Origin!=""&&r.Header.Get("Origin")==s.opt.PGMaintenance.Origin&&(r.TLS!=nil||r.Header.Get("X-Forwarded-Proto")=="https")
}
type pgMaintenanceRequest struct{
 Action string `json:"action"`
 SourceIdentity string `json:"source_identity"`
 Confirmation string `json:"confirmation"`
 User string `json:"username"`
 Password string `json:"password"`
 Stopped bool `json:"stopped"`
 Backup bool `json:"backup_verified"`
 Space bool `json:"disk_wal_verified"`
}
func(r pgMaintenanceRequest) valid(site string)bool{
 return validPGMaintenanceAction(r.Action)&&validBackupDigest(r.SourceIdentity)&&r.Confirmation=="MAINTAIN "+site&&r.Stopped&&r.Backup&&r.Space&&len(r.User)>0&&len(r.User)<=63&&strings.TrimSpace(r.User)==r.User&&!strings.ContainsAny(r.User,"\x00\r\n")&&len(r.Password)>0&&len(r.Password)<=4096&&!strings.ContainsRune(r.Password,0)
}
func(s *Server) startPGMaintenance(w http.ResponseWriter,r *http.Request){
 m:=s.pgMaint
 if m==nil||!s.opt.PGMaintenance.Enabled||s.opt.Mode!="mirror"{fail(w,409,"PG_MAINTENANCE_DISABLED");return}
 if !s.maintenanceHTTPS(r){fail(w,403,"PG_MAINTENANCE_HTTPS_REQUIRED");return}
 var body pgMaintenanceRequest
 if decode(w,r,&body)!=nil||!body.valid(s.opt.Source.LocalSite){fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 m.mu.Lock();defer m.mu.Unlock()
 if m.ledger.Hold||m.cancel!=nil||m.broken{fail(w,409,"PG_MAINTENANCE_REVIEW_REQUIRED");return}
 rc:=s.opt.Runtime;rc.mu.Lock();defer rc.mu.Unlock()
 if rc.hasPending()||rc.broken{fail(w,409,"CONFIG_RESTART_REQUIRED");return}
 if !s.pgHealthMu.TryLock(){fail(w,409,"PG_HEALTH_CHECK_RUNNING");return}
 if !s.backupMu.TryLock(){s.pgHealthMu.Unlock();fail(w,409,"BACKUP_BUSY");return}
 admitted:=false
 defer func(){if !admitted{s.backupMu.Unlock();s.pgHealthMu.Unlock()}}()
 sourceID,e:=s.opt.Source.Identity()
 if e!=nil||sourceID!=body.SourceIdentity||validateActivationRoot(s.store.Root,sourceID,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{fail(w,409,"PG_MAINTENANCE_SOURCE_CHANGED");return}
 if e=validatePGMaintenanceLogin(s.opt.Source,body.User,s.opt.PGMaintenance.Transport);e!=nil{fail(w,400,e.Error());return}
 s.syncer.mu.Lock()
 defer s.syncer.mu.Unlock()
 if !s.syncer.status.Paused||s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.syncer.activationPending||s.activationBlocked()||s.store.Current().Bulk!=nil{
  fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return
 }
 if r.Context().Err()!=nil{fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 var id [16]byte
 if _,e=rand.Read(id[:]);e!=nil{fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 record:=pgMaintenanceRecord{ID:hex.EncodeToString(id[:]),Action:body.Action,State:"running",Phase:"preflight",SourceIdentity:sourceID,SourceSite:s.opt.Source.LocalSite,Started:time.Now().Unix()}
 next:=pgMaintenanceLedger{Version:1,Hold:true,Records:append([]pgMaintenanceRecord{record},m.ledger.Records...)}
 if len(next.Records)>pgMaintenanceMaxRecords{next.Records=next.Records[:pgMaintenanceMaxRecords]}
 // Persist the hold before any maintenance credential is used or SQL can run.
 if e=m.persist(next);e!=nil{s.syncer.status.PGMaintenanceHold=true;fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 s.syncer.status.Running=true;s.syncer.status.PGMaintenanceHold=true
 ctx,cancel:=context.WithTimeout(s.jobContext,pgMaintenanceDuration)
 m.cancel=cancel;m.done=make(chan struct{});admitted=true
 go s.runPGMaintenance(ctx,body)
 body.Password="";body.User=""
 writeJSON(w,202,record)
}
func(s *Server) runPGMaintenance(ctx context.Context,body pgMaintenanceRequest){
 m:=s.pgMaint
 s.jobs.stopWarm()
 err:=s.executePGMaintenance(ctx,&body)
 body.Password="";body.User=""
 // executePGMaintenance has returned and closed its dedicated connection.
 // A canceled/disconnected backend may still be unwinding; the hold survives.
 m.mu.Lock()
 next:=m.ledger;next.Records=append([]pgMaintenanceRecord(nil),next.Records...)
 rec:=&next.Records[0]
 rec.Finished=time.Now().Unix()
 switch{
 case err==nil:rec.State="success";rec.Phase="done"
 case rec.CancelRequested||errors.Is(ctx.Err(),context.Canceled):rec.State="canceled";rec.Error="PG_MAINTENANCE_CANCELED"
 case errors.Is(ctx.Err(),context.DeadlineExceeded):rec.State="failed";rec.Error="PG_MAINTENANCE_TIMEOUT"
 default:rec.State="failed";rec.Error=err.Error()
 }
 // Error strings come exclusively from the fixed internal error vocabulary.
 // Never record driver messages, supplied credentials or query text.
 if e:=m.persist(next);e!=nil{m.ledger=next;m.broken=true}
 m.cancel();m.cancel=nil
 s.pgHealthLast=nil
 s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.status.Paused=true;s.syncer.mu.Unlock()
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
 m:=s.pgMaint;if m==nil||!s.maintenanceHTTPS(r){fail(w,403,"PG_MAINTENANCE_HTTPS_REQUIRED");return}
 var body struct{ID string `json:"id"`}
 if decode(w,r,&body)!=nil||!validPGMaintenanceID(body.ID){fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 m.mu.Lock();defer m.mu.Unlock()
 if m.cancel==nil||len(m.ledger.Records)==0||m.ledger.Records[0].ID!=body.ID{fail(w,409,"PG_MAINTENANCE_JOB_CHANGED");return}
 next:=m.ledger;next.Records=append([]pgMaintenanceRecord(nil),next.Records...);next.Records[0].CancelRequested=true
 e:=m.persist(next);m.cancel()
 if e!=nil{fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 writeJSON(w,200,next.Records[0])
}
func(s *Server) reviewPGMaintenance(w http.ResponseWriter,r *http.Request){
 m:=s.pgMaint;if m==nil||!s.maintenanceHTTPS(r){fail(w,403,"PG_MAINTENANCE_HTTPS_REQUIRED");return}
 var body struct{ID string `json:"id"`;Confirmation string `json:"confirmation"`}
 if decode(w,r,&body)!=nil||!validPGMaintenanceID(body.ID)||body.Confirmation!="REVIEW "+s.opt.Source.LocalSite{fail(w,400,"INVALID_PG_MAINTENANCE_REQUEST");return}
 m.mu.Lock();defer m.mu.Unlock()
 if m.broken||m.cancel!=nil||!m.ledger.Hold||len(m.ledger.Records)==0||m.ledger.Records[0].ID!=body.ID{fail(w,409,"PG_MAINTENANCE_JOB_CHANGED");return}
 rec:=m.ledger.Records[0]
 identity,e:=s.opt.Source.Identity()
 if e!=nil||identity!=rec.SourceIdentity{fail(w,409,"PG_MAINTENANCE_SOURCE_CHANGED");return}
 if !s.pgHealthMu.TryLock(){fail(w,409,"PG_HEALTH_CHECK_RUNNING");return}
 defer s.pgHealthMu.Unlock()
 ctx,cancel:=context.WithTimeout(r.Context(),8*time.Second);defer cancel()
 if e=verifyPGMaintenanceStopped(ctx,s.opt.Source,rec.TargetFingerprint);e!=nil{fail(w,409,e.Error());return}
 next:=m.ledger;next.Records=append([]pgMaintenanceRecord(nil),next.Records...);next.Hold=false;next.Records[0].Reviewed=time.Now().Unix()
 if e=m.persist(next);e!=nil{fail(w,500,"PG_MAINTENANCE_AUDIT_FAILED");return}
 s.syncer.mu.Lock();s.syncer.status.PGMaintenanceHold=false;s.syncer.status.Paused=true;s.syncer.mu.Unlock()
 writeJSON(w,200,map[string]bool{"reviewed":true,"paused":true})
}
