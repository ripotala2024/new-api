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
}
type dataActivationStatus struct{
 Enabled bool `json:"enabled"`
 RunningRoot string `json:"running_root"`
 NextRoot string `json:"next_root"`
 PreviousRoot string `json:"previous_root,omitempty"`
 Pending bool `json:"pending"`
 Invalid bool `json:"invalid"`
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
 if json.Unmarshal(raw,&a)!=nil||a.Version!=1||a.RequestedAt<=0||a.Active==a.Previous{return a,false,errors.New("invalid data activation record")}
 if _,e=managedRootPath(base,a.Active,false);e!=nil{return a,false,e}
 if _,e=managedRootPath(base,a.Previous,false);e!=nil{return a,false,e}
 return a,true,nil
}

// The stable control-volume lock spans pointer selection and service lifetime.
// Keep the selected root's existing lock as well, so maintenance tools cannot
// acquire the directory while it is active. Never fall back silently if the
// selected root is missing.
func openManagedDataRoot(configured,control string)(root,base string,unlock func(),err error){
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
 defer func(){if !ok{baseUnlock()}}()
 a,found,e:=readDataActivation(base);if e!=nil{err=e;return}
 if found{
  root,err=managedRootPath(base,a.Active,true);if err!=nil{return}
  // A selected restored directory must never be initialized as a new empty
  // warehouse merely because CURRENT or source metadata was lost.
  if strings.HasPrefix(a.Active,".restore-staging"+string(filepath.Separator)){
   current,e:=readBootstrapText(filepath.Join(root,"CURRENT"));if e!=nil||!validBackupSnapshotID(current){err=errors.New("selected restore CURRENT missing or invalid; roll back activation");return}
   for _,name:=range []string{"MODE","SOURCE_IDENTITY"}{st,e:=os.Stat(filepath.Join(root,name));if e!=nil||!st.Mode().IsRegular(){err=errors.New("selected restore metadata missing; roll back activation");return}}
  }
 }else{
  rel,e:=filepath.Rel(base,root);if e!=nil{err=e;return}
  root,err=managedRootPath(base,rel,false);if err!=nil{return}
  if err=os.MkdirAll(root,0700);err!=nil{return}
  root,err=managedRootPath(base,rel,true);if err!=nil{return}
 }
 if root==base{unlock=baseUnlock}else{
  rootUnlock,e:=lockRoot(root);if e!=nil{err=e;return}
  unlock=func(){rootUnlock();baseUnlock()}
 }
 ok=true
 return
}
func(s *Server) activationStatus()dataActivationStatus{
 base:=s.opt.RestoreControlDir
 out:=dataActivationStatus{Enabled:base!="",RunningRoot:s.store.Root,NextRoot:s.store.Root}
 if base==""{return out}
 a,found,e:=readDataActivation(base)
 if e!=nil{out.Invalid=true;return out}
 if !found{return out}
 out.NextRoot,_=managedRootPath(base,a.Active,false)
 out.PreviousRoot,_=managedRootPath(base,a.Previous,false)
 out.Pending=out.NextRoot!=out.RunningRoot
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
 release,e:=s.restoreAdmission();if e!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return};defer release()
 root,e:=managedRootPath(base,filepath.Join(".restore-staging",body.Directory),true)
 if e!=nil||root==s.store.Root{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 unlock,e:=lockRoot(root);if e!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return};defer unlock()
 identity,e:=s.opt.Source.Identity()
 if e!=nil||validatePreparedActivation(root,identity,body.Snapshot)!=nil||validateSourceSite(root,s.opt.Source.LocalSite)!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 active,e:=filepath.Rel(base,root);if e!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 previous,e:=filepath.Rel(base,s.store.Root);if e!=nil{fail(w,409,"RESTORE_ACTIVATION_FAILED");return}
 e=writeDataActivation(base,active,previous)
 // A durability error can occur after rename; block writers if the on-disk
 // record nevertheless changed. Never advertise a successful write on error.
 state:=s.activationStatus()
 s.syncer.mu.Lock();s.syncer.activationPending=state.Pending||state.Invalid;s.syncer.mu.Unlock()
 if e!=nil{fail(w,500,"RESTORE_ACTIVATION_FAILED");return}
 // No runtime privilege or in-process store replacement. The operator
 // restarts only this service; startup verifies all referenced file hashes.
 writeJSON(w,200,s.activationStatus())
}

// Offline recovery can swap back even if the new root failed to start.
// The previous directory is never removed by activation or rollback.
func activationRollbackCLI(args []string,out io.Writer)error{
 fs:=flag.NewFlagSet("backup rollback-activation",flag.ContinueOnError)
 ack:=fs.String("ack","","rollback-activation")
 control:=fs.String("control-dir",os.Getenv("ANALYTICS_RESTORE_CONTROL_DIR"),"stable managed data volume")
 if e:=fs.Parse(args);e!=nil{return e}
 if fs.NArg()!=0||*ack!="rollback-activation"||*control==""||*control=="off"{return errors.New("stop analytics-site and explicitly acknowledge activation rollback")}
 base,e:=filepath.Abs(*control);if e!=nil{return e}
 base,e=filepath.EvalSymlinks(base);if e!=nil{return e}
 unlock,e:=lockRoot(base);if e!=nil{return e};defer unlock()
 a,found,e:=readDataActivation(base);if e!=nil{return e};if !found{return errors.New("no managed activation to roll back")}
 prev,e:=managedRootPath(base,a.Previous,true);if e!=nil{return e}
 if prev!=base{u,e:=lockRoot(prev);if e!=nil{return e};defer u()}
 source:=bootstrapSource();if e=source.Validate();e!=nil{return e}
 identity,e:=source.Identity();if e!=nil{return e}
 if e=validateActivationRoot(prev,identity,true);e!=nil{return e}
 if e=validateSourceSite(prev,source.LocalSite);e!=nil{return e}
 // Permit rollback even if the selected new directory is missing. Only
 // the destination must exist; its full snapshot is verified on startup.
 next:=dataActivation{Version:1,Active:a.Previous,Previous:a.Active,RequestedAt:time.Now().Unix()}
 if e=durableJSON(filepath.Join(base,activationFile),next);e!=nil{return e}
 return json.NewEncoder(out).Encode(next)
}
