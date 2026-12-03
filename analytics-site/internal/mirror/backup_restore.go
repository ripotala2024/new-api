package mirror

import (
 "context"
 "encoding/json"
 "errors"
 "flag"
 "fmt"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "regexp"
 "time"
)

const restorePendingFile="RESTORE_PENDING"
var restoreDirName=regexp.MustCompile("^restore-[a-zA-Z0-9_-]{1,64}$")

type restoreResult struct{
 Directory string `json:"directory"`
 SnapshotID string `json:"snapshot_id"`
 BackupID string `json:"backup_id"`
 SourceIdentity string `json:"source_identity"`
 CoverageStart int64 `json:"coverage_start"`
 DataAsOf int64 `json:"data_as_of"`
 Files int `json:"files"`
 Prepared bool `json:"prepared"`
 OriginalDataAsOf int64 `json:"original_data_as_of,omitempty"`
 OriginalCoverageStart int64 `json:"original_coverage_start,omitempty"`
 TrustedDataFrom int64 `json:"trusted_data_from,omitempty"`
 TrustedDataUntil int64 `json:"trusted_data_until,omitempty"`
 ReplayRequired bool `json:"replay_required,omitempty"`
 EmptyTails []emptyTailInfo `json:"empty_tails,omitempty"`
 TailReplay []restoreTailReplay `json:"tail_replay,omitempty"`
}
func restoreStageParent(root string)(string,error){
 real,e:=filepath.EvalSymlinks(root);if e!=nil{return "",e}
 dir:=filepath.Join(real,".restore-staging")
 if e=os.MkdirAll(dir,0700);e!=nil{return "",e}
 actual,e:=filepath.EvalSymlinks(dir);if e!=nil||actual!=dir{return "",errors.New("invalid restore staging directory")}
 return dir,nil
}
func validateRestoreProgress(m Manifest)error{
 if m.ID==""||m.Bulk!=nil||m.CoverageStart<=0||m.DataAsOf<=m.CoverageStart||m.DataAsOf>time.Now().Unix(){return errors.New("restore requires a complete published mirror interval")}
 for _,kind:=range kinds{
  p,ok:=m.Progress[kind];scale:=specs[kind].Scale
  if !ok||p.AsOf<m.DataAsOf||p.AsOf>time.Now().Unix()||p.New.Stamp/scale!=p.AsOf||p.New.ID<0{return errors.New("invalid restored source watermark")}
 }
 return nil
}
type backupEntryProcessor func(func(BackupManifest)error,func(BackupFile,io.Reader)error)(BackupManifest,error)
func restoreBackupStream(ctx context.Context,src io.Reader,destination,expectedSnapshot string,reserve func()uint64)(restoreResult,error){
 return restoreBackupEntries(ctx,destination,expectedSnapshot,reserve,func(onIndex func(BackupManifest)error,consume func(BackupFile,io.Reader)error)(BackupManifest,error){return processBackupStream(ctx,src,onIndex,consume)})
}
func restoreCloudObjects(ctx context.Context,c BackupConfig,key,destination string,reserve func()uint64)(restoreResult,error){
 id,_,format,ok:=cloudBackupKind(c,key);if !ok||format!="objects"{return restoreResult{},errors.New("invalid object backup key")}
 return restoreBackupEntries(ctx,destination,id,reserve,func(onIndex func(BackupManifest)error,consume func(BackupFile,io.Reader)error)(BackupManifest,error){return processObjectBackup(ctx,c,key,onIndex,consume)})
}
func restoreBackupEntries(ctx context.Context,destination,expectedSnapshot string,reserve func()uint64,process backupEntryProcessor)(out restoreResult,err error){
 destination,err=filepath.Abs(destination);if err!=nil{return out,err}
 parent,err:=filepath.EvalSymlinks(filepath.Dir(destination));if err!=nil{return out,err}
 destination=filepath.Join(parent,filepath.Base(destination))
 // Never accept an existing destination, including an empty live data root.
 if err=os.Mkdir(destination,0700);err!=nil{return out,err}
 success:=false
 defer func(){if !success{_ = os.RemoveAll(destination)}}()
 if err=writeBootstrapText(filepath.Join(destination,restorePendingFile),"incomplete");err!=nil{return out,err}
 diskReserve:=func()uint64{r:=backupMinimumReserve;if reserve!=nil{if v:=reserve();v>r{r=v}};return r}
 var count,total int
 idx,err:=process(func(index BackupManifest)error{
  if expectedSnapshot!=""&&index.SnapshotID!=expectedSnapshot{return errors.New("cloud object snapshot mismatch")}
  total=len(index.Files)
  var size int64
  for _,f:=range index.Files{if f.Path!="settings.json"&&f.Path!="sync-runs.json"&&f.Path!="currency.json"{size+=f.Size}}
  _,free,known:=storageCapacity(destination);r:=diskReserve()
  if !known||free<=r||uint64(size)>free-r{return errBackupDisk}
  return nil
 },func(f BackupFile,payload io.Reader)error{
  if e:=ctx.Err();e!=nil{return e}
  // Verify but never carry a test machine's engine budget or execution history.
  if f.Path=="settings.json"||f.Path=="sync-runs.json"||f.Path=="currency.json"{
   n,e:=io.Copy(io.Discard,payload);if e!=nil{return e};if n!=f.Size{return io.ErrUnexpectedEOF}
  }else{
   file:=filepath.Join(destination,filepath.FromSlash(f.Path))
   if e:=os.MkdirAll(filepath.Dir(file),0700);e!=nil{return e}
   h,e:=os.OpenFile(file,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if e!=nil{return e}
   w:=&backupBudgetWriter{ctx:ctx,w:h,remaining:f.Size,free:func()(uint64,bool){_,free,ok:=storageCapacity(destination);return free,ok},reserve:diskReserve}
   n,e:=io.CopyBuffer(w,payload,make([]byte,128*1024))
   if e==nil&&n!=f.Size{e=io.ErrUnexpectedEOF}
   if e==nil{e=h.Sync()};ce:=h.Close();if e==nil{e=ce};if e!=nil{return e}
  }
  count++;reportQueryPhase(ctx,"restore_stream",count,total)
  return nil
 })
 if err!=nil{return out,err}
 reportQueryPhase(ctx,"restore_verify",0,0)
 if err=ctx.Err();err!=nil{return out,err}
 mode,e:=readBootstrapText(filepath.Join(destination,"MODE"));if e!=nil||mode!="mirror"{return out,errors.New("restore requires mirror mode metadata")}
 bound,e:=readBootstrapText(filepath.Join(destination,"SOURCE_IDENTITY"));if e!=nil||!validBackupDigest(bound){return out,errors.New("restore requires original source identity metadata")}
 store,e:=NewStore(destination,400,0);if e!=nil{return out,e}
 m:=store.Current();if e=validateRestoreProgress(m);e!=nil{return out,e}
 if e=validateBootstrapStartup(destination,m);e!=nil{return out,e}
 out=restoreResult{Directory:destination,SnapshotID:m.ID,BackupID:idx.BackupID,SourceIdentity:bound,CoverageStart:m.CoverageStart,DataAsOf:m.DataAsOf,Files:len(idx.Files),EmptyTails:emptyTailSummary(m)}
 // Sync nested directory entries before recording a complete staged package.
 if err=filepath.WalkDir(destination,func(p string,d os.DirEntry,e error)error{if e!=nil{return e};if d.IsDir(){return syncBootstrapDir(p)};return nil});err!=nil{return restoreResult{},err}
 if err=ctx.Err();err!=nil{return restoreResult{},err}
 if err=durableJSON(filepath.Join(destination,restorePendingFile),out);err!=nil{return restoreResult{},err}
 if err=syncBootstrapDir(parent);err!=nil{return restoreResult{},err}
 success=true
 return out,nil
}

func (s *Server) cloudBackups(w http.ResponseWriter,r *http.Request){
 if s.opt.Backup.Target!="s3"{fail(w,409,"BACKUP_NOT_CONFIGURED");return}
 ctx,cancel:=context.WithTimeout(r.Context(),15*time.Second);defer cancel()
 data,e:=listCloudBackups(ctx,s.opt.Backup,r.URL.Query().Get("marker"))
 if e!=nil{fail(w,502,"CLOUD_BACKUP_LIST_FAILED");return}
 writeJSON(w,200,data)
}
func (s *Server) restoreAdmission() (func(),error){
 if s.opt.Mode!="mirror"{return nil,errors.New("mirror restore required")}
 if s.activationBlocked(){return nil,errBulkPause}
 if !s.backups.tryAcquire(backupOperationRestore){return nil,errBulkBusy}
 s.syncer.mu.Lock()
 if s.syncer.activationPending||s.activationBlocked()||!s.syncer.status.Paused||s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.store.Current().Bulk!=nil{
  s.syncer.mu.Unlock();s.backups.release();return nil,errBulkPause
 }
 s.syncer.status.Running=true;s.syncer.identityChecking=true;s.syncer.mu.Unlock()
 s.jobs.stopWarm()
 return func(){s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.identityChecking=false;s.syncer.mu.Unlock();s.backups.release()},nil
}
func(s *Server) restoreParent()(string,error){
 root:=s.store.Root;if s.opt.RestoreControlDir!=""{root=s.opt.RestoreControlDir}
 return restoreStageParent(root)
}
func (s *Server) restoreDestination()(string,error){
 dir,e:=s.restoreParent();if e!=nil{return "",e}
 return filepath.Join(dir,fmt.Sprintf("restore-%019d",time.Now().UnixNano())),nil
}
func (s *Server) startCloudRestore(w http.ResponseWriter,r *http.Request){
 var body struct{Key string `json:"key"`}
 if s.opt.Backup.Target!="s3"{fail(w,409,"BACKUP_NOT_CONFIGURED");return}
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 if _,ok:=cloudBackupSnapshot(s.opt.Backup,body.Key);!ok{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 st:=s.syncer.Status()
 if !st.Paused||st.Running||st.Checkpoint!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 job,e:=s.jobs.Start(s.jobContext,"restore-cloud:"+body.Key,"backup-restore",s.store.Current().ID,2*time.Hour,func(ctx context.Context)(json.RawMessage,error){
  release,e:=s.restoreAdmission();if e!=nil{return nil,e};defer release()
  reportQueryPhase(ctx,"restore_connect",0,0)
  dest,e:=s.restoreDestination();if e!=nil{return nil,e}
  if _,_,format,ok:=cloudBackupKind(s.opt.Backup,body.Key);ok&&format=="objects"{
   result,e:=restoreCloudObjects(ctx,s.opt.Backup,body.Key,dest,s.backupReserve);if e!=nil{return nil,e};return json.Marshal(result)
  }
  input,id,e:=openCloudBackup(ctx,s.opt.Backup,body.Key);if e!=nil{return nil,e};defer input.Close()
  result,e:=restoreBackupStream(ctx,input,dest,id,s.backupReserve);if e!=nil{return nil,e}
  return json.Marshal(result)
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,job)
}
func (s *Server) uploadRestore(w http.ResponseWriter,r *http.Request){
 if r.ContentLength>maxBackupArchiveSize{fail(w,413,"BACKUP_ARCHIVE_LIMIT");return}
 release,e:=s.restoreAdmission();if e!=nil{if errors.Is(e,errBulkBusy){fail(w,409,"BACKUP_BUSY")}else{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST")};return};defer release()
 controller:=http.NewResponseController(w)
 if e=controller.SetReadDeadline(time.Now().Add(2*time.Hour));e!=nil&&!errors.Is(e,http.ErrNotSupported){fail(w,500,"BACKUP_DEADLINE_FAILED");return}
 if e=controller.SetWriteDeadline(time.Time{});e!=nil&&!errors.Is(e,http.ErrNotSupported){fail(w,500,"BACKUP_DEADLINE_FAILED");return}
 ctx,cancel:=context.WithTimeout(r.Context(),2*time.Hour);defer cancel()
 dest,e:=s.restoreDestination();if e!=nil{fail(w,507,"BACKUP_DISK_BUDGET");return}
 result,e:=restoreBackupStream(ctx,http.MaxBytesReader(w,r.Body,maxBackupArchiveSize+1),dest,"",s.backupReserve)
 if e!=nil{
  if errors.Is(e,errBackupDisk){fail(w,507,"BACKUP_DISK_BUDGET");return}
  if errors.Is(e,errBackupArchiveLimit){fail(w,413,"BACKUP_ARCHIVE_LIMIT");return}
  fail(w,422,"BACKUP_RESTORE_FAILED");return
 }
 writeJSON(w,200,result)
}
func(s *Server) stagedRestores(w http.ResponseWriter,r *http.Request){
 result:=[]restoreResult{}
 dir,e:=s.restoreParent();if e!=nil{fail(w,507,"BACKUP_DISK_BUDGET");return}
 entries,e:=os.ReadDir(dir);if e!=nil{fail(w,500,"BACKUP_RESTORE_FAILED");return}
 for i:=len(entries)-1;i>=0&&len(result)<50;i--{
  d:=entries[i];if !d.IsDir()||!restoreDirName.MatchString(d.Name()){continue}
  root:=filepath.Join(dir,d.Name())
  var item restoreResult
  raw,e:=readSmallBackupFile(filepath.Join(root,restorePendingFile),maxBackupManifestSize)
  if e==nil&&json.Unmarshal(raw,&item)==nil&&item.Directory==root&&validBackupSnapshotID(item.SnapshotID){result=append(result,item)}
  // A prepared directory has a separate receipt. Never infer readiness
  // solely from the absence of the pending marker.
  if os.IsNotExist(e){
   raw,e=readSmallBackupFile(filepath.Join(root,"restore-binding.json"),maxBackupManifestSize)
   var receipt restoreBinding
   if e==nil&&json.Unmarshal(raw,&receipt)==nil&&receipt.Result.Directory==root&&receipt.Result.Prepared{result=append(result,receipt.Result)}
  }
 }
 writeJSON(w,200,map[string]any{"staged":result,"activation":s.activationStatus()})
}

// Bind only a complete staged directory, never change the active root.
func(s *Server) startPrepareRestore(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 var body struct{
  Directory string `json:"directory"`
  ExpectedSource string `json:"expected_source"`
  Ack string `json:"ack"`
  TrustedUntilDate string `json:"trusted_until_date,omitempty"`
  TrustedFromDate string `json:"trusted_from_date,omitempty"`
  ExpectedSnapshot string `json:"expected_snapshot,omitempty"`
  ExpectedTarget string `json:"expected_target,omitempty"`
  RetentionToken string `json:"retention_token,omitempty"`
  Resources *EngineBudget `json:"resources,omitempty"`
 }
 if decode(w,r,&body)!=nil||!restoreDirName.MatchString(body.Directory)||!validBackupDigest(body.ExpectedSource)||body.Ack!="same-source-lineage"{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 if body.TrustedFromDate!=""&&(body.TrustedUntilDate==""||!validBackupSnapshotID(body.ExpectedSnapshot)||!validBackupDigest(body.ExpectedTarget)||!validBackupDigest(body.RetentionToken)){fail(w,400,"RESTORE_PREFLIGHT_REQUIRED");return}
 st:=s.syncer.Status()
 if s.opt.Mode!="mirror"||!st.Paused||st.Running||st.Checkpoint!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 dir,e:=s.restoreParent();if e!=nil{fail(w,507,"BACKUP_DISK_BUDGET");return}
 root:=filepath.Join(dir,body.Directory)
 real,e:=filepath.EvalSymlinks(root);if e!=nil||real!=root{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 budget:=s.store.maintenanceBudget();if body.Resources!=nil{budget=*body.Resources}
 if e=s.store.validateBudget(budget,resourceSample());e!=nil{fail(w,400,"UNSAFE_ENGINE_BUDGET");return}
 if _,e=effectiveSpillWithReserve(root,budget.SpillMB,s.store.reservedSpillMB);e!=nil{fail(w,507,"SPILL_DISK_LOW");return}
 job,e:=s.jobs.Start(s.jobContext,"restore-prepare:"+root,"backup-prepare",s.store.Current().ID,30*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  release,e:=s.restoreAdmission();if e!=nil{return nil,e};defer release()
  // Prevent concurrent active-root DuckDB work during staged validation.
  if e=s.store.acquire(ctx);e!=nil{return nil,e};defer s.store.release()
  if s.selfStore!=nil&&s.selfStore.gate!=s.store.gate{if e=s.selfStore.acquire(ctx);e!=nil{return nil,e};defer s.selfStore.release()}
  if s.store.stableResources(){if _,e:=s.store.awaitResourceAdmission(ctx);e!=nil{return nil,e}}
  if s.store.recovery!=nil{
   began,before:=time.Now(),observeMemory()
   defer func(){s.store.recovery.finish("admin","restore",began,before,observeMemory(),nil)}()
  }
  reportQueryPhase(ctx,"restore_bind",0,0)
  if e=s.store.validateBudget(budget,resourceSample());e!=nil{return nil,e}
  result,e:=prepareRestoreWindow(ctx,root,s.opt.Source,body.ExpectedSource,3600,restoreWindowSelection{FromDate:body.TrustedFromDate,UntilDate:body.TrustedUntilDate,SnapshotID:body.ExpectedSnapshot,TargetIdentity:body.ExpectedTarget,RetentionToken:body.RetentionToken},budget);if e!=nil{return nil,e}
  return json.Marshal(result)
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,job)
}
func restoreCLI(ctx context.Context,args []string,out io.Writer)error{
 fs:=flag.NewFlagSet("backup "+args[0],flag.ContinueOnError)
 switch args[0]{
 case "list":
  marker:=fs.String("marker","","cloud list continuation marker")
  if e:=fs.Parse(args[1:]);e!=nil{return e};if fs.NArg()!=0{return errors.New("unexpected argument")}
  c,e:=LoadBackupConfig();if e!=nil{return e}
  result,e:=listCloudBackups(ctx,c,*marker);if e!=nil{return e};return json.NewEncoder(out).Encode(result)
 case "restore":
  archive:=fs.String("archive","","local archive file")
  object:=fs.String("object","","cloud backup object key")
  dest:=fs.String("destination","","new nonexisting restore directory")
  if e:=fs.Parse(args[1:]);e!=nil{return e}
  if fs.NArg()!=0||*dest==""||(*archive=="")==(*object==""){return errors.New("backup restore requires exactly one of --archive or --object and --destination")}
  var input io.ReadCloser;var id string;var e error
  if *archive!=""{
   var f *os.File;f,e=os.Open(*archive);if e!=nil{return e}
   st,err:=f.Stat();if err!=nil||!st.Mode().IsRegular()||st.Size()>maxBackupArchiveSize{f.Close();return errBackupArchiveLimit};input=f
  }else{
   c,err:=LoadBackupConfig();if err!=nil{return err}
   if _,_,format,ok:=cloudBackupKind(c,*object);ok&&format=="objects"{result,e:=restoreCloudObjects(ctx,c,*object,*dest,nil);if e!=nil{return e};return json.NewEncoder(out).Encode(result)}
   input,id,e=openCloudBackup(ctx,c,*object);if e!=nil{return e}
  }
  defer input.Close()
  result,e:=restoreBackupStream(ctx,input,*dest,id,nil);if e!=nil{return e}
  return json.NewEncoder(out).Encode(result)
 case "prepare":
  root:=fs.String("data-dir",bootstrapRoot(),"staged restore directory")
  expected:=fs.String("expected-source","","source_identity in restore result")
  ack:=fs.String("ack","","same-source-lineage")
  overlap:=fs.Int("overlap-seconds",3600,"overlap before restored watermarks")
  trusted:=fs.String("trusted-until-date","","verified interval ends at this Shanghai midnight (exclusive); required for cross-source restore")
  trustedFrom:=fs.String("trusted-from-date","","verified interval begins at this Shanghai midnight (inclusive)")
  if e:=fs.Parse(args[1:]);e!=nil{return e}
  if fs.NArg()!=0||*ack!="same-source-lineage"||!validBackupDigest(*expected)||*overlap<300||*overlap>86400{return errors.New("explicit source lineage acknowledgement, expected source and bounded overlap required")}
  result,e:=prepareRestoreWindow(ctx,*root,bootstrapSource(),*expected,*overlap,restoreWindowSelection{FromDate:*trustedFrom,UntilDate:*trusted});if e!=nil{return e}
  return json.NewEncoder(out).Encode(result)
 }
 return errors.New("unsupported backup command")
}
