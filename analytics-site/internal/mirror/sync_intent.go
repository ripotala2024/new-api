package mirror

import (
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "time"
)

// Local control state is deliberately outside the backup/promotion allowlist.
// Bind to source identity and activation generation, not changing snapshot ID.
const syncIntentFile = "sync-intent.json"
var errSyncIntentWrite = errors.New("SYNC_INTENT_WRITE_FAILED")
var errCatchupAutoResume = errors.New("CATCHUP_AUTO_RESUME_ACTIVE")

type syncIntentRecord struct {
 Version int `json:"version"`
 Source string `json:"source"`
 Activation string `json:"activation"`
 Enabled *bool `json:"enabled"`
 UpdatedAt int64 `json:"updated_at"`
}

type SyncIntentStatus struct {
 Enabled bool `json:"enabled"`
 Known bool `json:"known"`
 Reason string `json:"reason"`
 UpdatedAt int64 `json:"updated_at,omitempty"`
 RecoveredAt int64 `json:"recovered_at,omitempty"`
 Error string `json:"error,omitempty"`
}

func syncActivationGeneration(control string) (string,error) {
 if control==""||control=="off"{return "",nil}
 a,found,e:=readDataActivation(control)
 if e!=nil{return "",e}
 if !found{return "",nil}
 return fmt.Sprintf("%d:%s:%s",a.RequestedAt,a.Active,a.Previous),nil
}

// Called with the data-root lock held, after promotion/verification.
// Missing intent on a previously installed warehouse is not permission to sync.
func (s *Syncer) initializeSyncIntent(identity,activation string,explicitFreshAuto bool) {
 s.mu.Lock()
 defer s.mu.Unlock()
 s.intentPath=filepath.Join(s.Store.Root,syncIntentFile)
 s.intentIdentity,s.intentActivation=identity,activation
 s.status.Paused=true
 m:=s.Store.Current()
 st,e:=os.Lstat(s.intentPath)
 if errors.Is(e,os.ErrNotExist){
  reason:="first_start"
  if m.ID!=""{reason="legacy_state_unknown"}
  // Keep explicit standalone/fixture opt-in for a truly empty warehouse only.
  enabled:=explicitFreshAuto&&m.ID==""&&m.Bulk==nil&&activation==""
  _=s.setSyncIntentLocked(enabled,reason)
  return
 }
 if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>64*1024{
  s.status.Intent=SyncIntentStatus{Reason:"invalid_state",Error:"SYNC_INTENT_INVALID"}
  return
 }
 raw,e:=os.ReadFile(s.intentPath)
 var r syncIntentRecord
 if e!=nil||json.Unmarshal(raw,&r)!=nil||r.Version!=1||r.Enabled==nil||r.UpdatedAt<=0{
  s.status.Intent=SyncIntentStatus{Reason:"invalid_state",Error:"SYNC_INTENT_INVALID"}
  return
 }
 if r.Source!=identity||r.Activation!=activation{
  s.status.Intent=SyncIntentStatus{Reason:"source_or_restore_changed",Error:"SYNC_INTENT_BINDING_CHANGED"}
  return
 }
 s.status.Intent=SyncIntentStatus{Enabled:*r.Enabled,Known:true,Reason:"persisted_pause",UpdatedAt:r.UpdatedAt}
 if m.Bulk!=nil{
  _=s.setSyncIntentLocked(false,"interrupted_import")
  return
 }
 if *r.Enabled {
  s.status.Paused=false
  s.status.Intent.Reason="restart_recovered"
  s.status.Intent.RecoveredAt=time.Now().Unix()
 }
}

// Caller holds Syncer.mu. Failed writes fence this process and report an
// error: a failed filesystem write cannot guarantee persistence on restart.
func (s *Syncer) setSyncIntentLocked(enabled bool, reason string) error {
 if s.intentPath==""{
  s.status.Paused=!enabled
  return nil
 }
 now:=time.Now().Unix()
 r:=syncIntentRecord{Version:1,Source:s.intentIdentity,Activation:s.intentActivation,Enabled:&enabled,UpdatedAt:now}
 if e:=durableJSON(s.intentPath,r);e!=nil{
  s.status.Paused=true
  s.status.Intent.Error=errSyncIntentWrite.Error()
  s.status.Intent.Reason="persistence_failed"
  return errSyncIntentWrite
 }
 s.status.Paused=!enabled
 s.status.Intent=SyncIntentStatus{Enabled:enabled,Known:true,Reason:reason,UpdatedAt:now}
 return nil
}
