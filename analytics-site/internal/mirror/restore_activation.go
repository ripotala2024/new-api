package mirror

import (
 "encoding/json"
 "errors"
 "flag"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "strings"
 "time"
)

const activationFile="ACTIVE_DATA_ROOT.json"

type dataActivation struct {
 Version int `json:"version"`
 Active string `json:"active"`
 Previous string `json:"previous"`
 RequestedAt int64 `json:"requested_at"`
 ExpectedSnapshot string `json:"expected_snapshot,omitempty"`
 FixedRoot bool `json:"fixed_root,omitempty"`
}
type dataActivationStatus struct{
 Enabled bool `json:"enabled"`
 RunningRoot string `json:"running_root"`
 NextRoot string `json:"next_root"`
 SelectedRoot string `json:"selected_root,omitempty"`
 PreviousRoot string `json:"previous_root,omitempty"`
 Pending bool `json:"pending"`
 Invalid bool `json:"invalid"`
 ExpectedSnapshot string `json:"expected_snapshot,omitempty"`
 RestartAvailable bool `json:"restart_available"`
}

// Only local relative paths beneath the configured control volume are
// accepted. Do not resolve a symlink to a different location.
func managedRootPath(base,rel string,exists bool)(string,error){
 if rel==""||filepath.IsAbs(rel)||filepath.Clean(rel)!=rel||rel==".."||strings.HasPrefix(rel,".."+string(filepath.Separator))||strings.ContainsAny(rel,"\x00\r\n"){
  return "",errors.New("invalid managed data directory")
 }
 p:=filepath.Join(base,rel)
 if exists{
  real,e:=filepath.EvalSymlinks(p);if e!=nil||real!=p{return "",errors.New("managed data directory missing or symlinked")}
  st,e:=os.Stat(p);if e!=nil||!st.IsDir(){return "",errors.New("managed data directory unavailable")}
 }
 return p,nil
}
func readDataActivation(base string)(dataActivation,bool,error){
 var a dataActivation
 raw,e:=readSmallBackupFile(filepath.Join(base,activationFile),64*1024)
 if errors.Is(e,os.ErrNotExist){return a,false,nil}
 if e!=nil{return a,false,e}
 if json.Unmarshal(raw,&a)!=nil||a.Version!=1||a.RequestedAt<=0||a.Active==a.Previous||(a.ExpectedSnapshot!=""&&!validBackupSnapshotID(a.ExpectedSnapshot)){return a,false,errors.New("invalid data activation record")}
 if _,e=managedRootPath(base,a.Active,false);e!=nil{return a,false,e}
 if _,e=managedRootPath(base,a.Previous,false);e!=nil{return a,false,e}
 return a,true,nil
}

// The legacy mirror installer emitted "off" to disable pointer switching.
// Fixed-root promotion no longer switches mounts: use the configured root as
// its own stable control volume. Never infer a new parent for a legacy
// manually selected staging/archive root; that layout needs explicit review.
func automaticMirrorControl(control string)bool{return control==""||control=="off"}
func mirrorRestoreControl(root,control string)string{
 if control!=""&&control!="off"{return control}
 for _,part:=range strings.Split(filepath.Clean(root),string(filepath.Separator)){
  if part==".restore-staging"||part==previousDataDir{return "off"}
 }
 return root
}

// The stable control-volume lock spans pointer selection and service lifetime.
// Keep the selected root's existing lock as well, so maintenance tools cannot
// acquire the directory while it is active. Never fall back silently if the
// selected root is missing.
func openManagedDataRoot(configured,control string,source Source,automatic ...bool)(root,base string,unlock func(),err error){
 root,err=filepath.Abs(configured);if err!=nil{return}
 if control==""||control=="off"{
  if err=os.MkdirAll(root,0700);err!=nil{return}
  unlock,err=lockRoot(root);return
 }
 base,err=filepath.Abs(control);if err!=nil{return}
 if err=os.MkdirAll(base,0700);err!=nil{return}
 base,err=filepath.EvalSymlinks(base);if err!=nil{return}
 baseUnlock,e:=lockRoot(base);if e!=nil{err=e;return}
 ok:=false
 var rootUnlock func()
 defer func(){if !ok{if rootUnlock!=nil{rootUnlock()};baseUnlock()}}()
 target,e:=filepath.Rel(base,root);if e!=nil{err=e;return}
 root,err=managedRootPath(base,target,false);if err!=nil{return}
 if !validPromotionTarget(target){err=errors.New("configured data root cannot be a restore staging or archive directory");return}
 if err=os.MkdirAll(root,0700);err!=nil{return}
 root,err=managedRootPath(base,target,true);if err!=nil{return}
 if root!=base{rootUnlock,e=lockRoot(root);if e!=nil{err=e;return}}
 // The control lock and the fixed data-root lock remain held through the
 // entire offline promotion and the following service lifetime.
 if err=promoteSelectedDataRoot(base,target,source,automatic...);err!=nil{return}
 unlock=func(){if rootUnlock!=nil{rootUnlock()};baseUnlock()}
 ok=true
 return
}
func(s *Server) activationStatus()dataActivationStatus{
 base:=s.opt.RestoreControlDir
 out:=dataActivationStatus{Enabled:base!="",RunningRoot:s.store.Root,NextRoot:s.store.Root,RestartAvailable:s.kube!=nil&&s.opt.Runtime!=nil}
 if base==""{return out}
 a,found,e:=readDataActivation(base)
 if e!=nil{out.Invalid=true;return out}
 if !found||s.opt.RestoreAutoControl&&!a.FixedRoot{return out}
 selected,_:=managedRootPath(base,a.Active,false)
 out.PreviousRoot,_=managedRootPath(base,a.Previous,false)
 out.Pending=selected!=out.RunningRoot
 if out.Pending{out.SelectedRoot=selected;out.ExpectedSnapshot=a.ExpectedSnapshot}
 return out
}
func(s *Server) activationBlocked()bool{
 a:=s.activationStatus()
 return a.Invalid||a.Pending
}

func validateActivationRoot(root,identity string,allowEmpty bool)error{
 if e:=checkBootstrapFiles(root);e!=nil{return e}
 mode,e:=readBootstrapText(filepath.Join(root,"MODE"));if e!=nil||mode!="mirror"{return errors.New("activation requires mirror data")}
 bound,e:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));if e!=nil||bound!=identity{return errors.New("activation source mismatch")}
 current,e:=readBootstrapText(filepath.Join(root,"CURRENT"))
 if allowEmpty&&errors.Is(e,os.ErrNotExist){return nil}
 if e!=nil||!validBackupSnapshotID(current){return errors.New("activation snapshot missing or invalid")}
 return nil
}
func validatePreparedActivation(root,identity,snapshotID string)error{
 if e:=validateActivationRoot(root,identity,false);e!=nil{return e}
 raw,e:=readSmallBackupFile(filepath.Join(root,"restore-binding.json"),maxBackupManifestSize)
 var receipt restoreBinding
 if e!=nil||json.Unmarshal(raw,&receipt)!=nil||!receipt.Result.Prepared||receipt.Result.Directory!=root||receipt.Result.SnapshotID!=snapshotID||receipt.Result.SourceIdentity!=identity||receipt.TargetSource!=identity{return errors.New("prepared source binding missing or changed")}
 if receipt.OriginalSource!=receipt.TargetSource&&receipt.TrustedDataUntil==0{return errRestoreTrustRequired}
 current,e:=readBootstrapText(filepath.Join(root,"CURRENT"))
 if e!=nil||current!=snapshotID{return errors.New("prepared snapshot changed")}
 return nil
}
func writeDataActivation(base,active,previous string)error{
 if active==previous{return errors.New("activation destination is already current")}
 for _,p:=range []string{active,previous}{if _,e:=managedRootPath(base,p,true);e!=nil{return e}}
 return durableJSON(filepath.Join(base,activationFile),dataActivation{Version:1,Active:active,Previous:previous,RequestedAt:time.Now().Unix()})
}
func(s *Server) scheduleRestoreActivation(w http.ResponseWriter,r *http.Request){
 base:=s.opt.RestoreControlDir
 if s.opt.Mode!="mirror"||base==""{fail(w,409,"RESTORE_ACTIVATION_DISABLED");return}
 var body struct{
  Directory string `json:"directory"`
  Snapshot string `json:"snapshot_id"`
  Ack string `json:"ack"`
 }
 if decode(w,r,&body)!=nil||!restoreDirName.MatchString(body.Directory)||!validBackupSnapshotID(body.Snapshot)||body.Ack!="activate-on-restart"{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 // Resolve pending config before fencing the current warehouse, so an
 // unrelated saved configuration cannot strand a scheduled restore.
 if c:=s.opt.Runtime;c!=nil{
  c.mu.Lock();defer c.mu.Unlock()
  if c.broken||c.hasPending(){fail(w,409,"RESTORE_RESTART_CONFIG_PENDING");return}
 }
 release,e:=s.restoreAdmission();if e!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return};defer release()
 root,e:=managedRootPath(base,filepath.Join(".restore-staging",body.Directory),true)
 if e!=nil||root==s.store.Root{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 unlock,e:=lockRoot(root);if e!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return};defer unlock()
 identity,e:=s.opt.Source.Identity()
 if e!=nil||validatePreparedActivation(root,identity,body.Snapshot)!=nil||validateSourceSite(root,s.opt.Source.LocalSite)!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 active,e:=filepath.Rel(base,root);if e!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 previous,e:=filepath.Rel(base,s.store.Root);if e!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 e=durableJSON(filepath.Join(base,activationFile),dataActivation{Version:1,Active:active,Previous:previous,RequestedAt:time.Now().Unix(),ExpectedSnapshot:body.Snapshot,FixedRoot:true})
 // A durability error can occur after rename; block writers if the on-disk
 // record nevertheless changed. Never advertise a successful write on error.
 state:=s.activationStatus()
 s.syncer.mu.Lock();s.syncer.activationPending=state.Pending||state.Invalid;s.syncer.mu.Unlock()
 if e!=nil{fail(w,500,"RESTORE_ACTIVATION_FAILED");return}
 // No in-process store replacement. A separately authorized restart may
 // consume this exact selection; startup verifies all referenced file hashes.
 writeJSON(w,200,s.activationStatus())
}

// Offline recovery can swap back even if the new root failed to start.
// The previous directory is never removed by activation or rollback.
func activationRollbackCLI(args []string,out io.Writer)error{
 fs:=flag.NewFlagSet("backup rollback-activation",flag.ContinueOnError)
 ack:=fs.String("ack","","rollback-activation")
 root:=os.Getenv("ANALYTICS_DATA_DIR");if root==""{root="/data"}
 control:=fs.String("control-dir",mirrorRestoreControl(root,os.Getenv("ANALYTICS_RESTORE_CONTROL_DIR")),"stable managed data volume")
 if e:=fs.Parse(args);e!=nil{return e}
 if fs.NArg()!=0||*ack!="rollback-activation"||*control==""||*control=="off"{return errors.New("stop analytics-site and explicitly acknowledge activation rollback")}
 base,e:=filepath.Abs(*control);if e!=nil{return e}
 base,e=filepath.EvalSymlinks(base);if e!=nil{return e}
 unlock,e:=lockRoot(base);if e!=nil{return e};defer unlock()
 if _,pending,e:=readRootPromotion(base);e!=nil||pending{return errors.New("finish interrupted restore promotion before scheduling rollback")}
 a,found,e:=readDataActivation(base);if e!=nil{return e};if !found{return errors.New("no managed activation to roll back")}
 prev,e:=managedRootPath(base,a.Previous,true);if e!=nil{return e}
 if prev!=base{u,e:=lockRoot(prev);if e!=nil{return e};defer u()}
 source:=bootstrapSource();if e=source.Validate();e!=nil{return e}
 identity,e:=source.Identity();if e!=nil{return e}
 if e=validateActivationRoot(prev,identity,false);e!=nil{return e}
 if e=validateSourceSite(prev,source.LocalSite);e!=nil{return e}
 // Permit rollback even if the selected new directory is missing. Only
 // the destination must exist; its full snapshot is verified on startup.
 current,e:=readBootstrapText(filepath.Join(prev,"CURRENT"));if e!=nil{return e}
 next:=dataActivation{Version:1,Active:a.Previous,Previous:a.Active,RequestedAt:time.Now().Unix(),ExpectedSnapshot:current,FixedRoot:true}
 if e=durableJSON(filepath.Join(base,activationFile),next);e!=nil{return e}
 return json.NewEncoder(out).Encode(next)
}
