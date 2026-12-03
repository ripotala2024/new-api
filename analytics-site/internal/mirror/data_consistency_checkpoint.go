package mirror

import (
 "encoding/json"
 "errors"
 "net/http"
 "os"
 "path/filepath"
 "time"
)

const consistencyCheckpointName="consistency-checkpoint-v1.json"
type consistencyCheckpoint struct{
 Version int `json:"version"`
 Rule string `json:"rule"`
 IncludeText bool `json:"include_text"`
 Updated int64 `json:"updated"`
 Report consistencyReport `json:"report"`
}
func(s *Store) consistencyCheckpoint()(consistencyCheckpoint,error){
 var cp consistencyCheckpoint
 path:=filepath.Join(s.Root,consistencyCheckpointName)
 if _,e:=os.Stat(path);e!=nil{return cp,e}
 raw,e:=readSmallBackupFile(path,2*1024*1024)
 if e!=nil{return cp,e}
 if e=json.Unmarshal(raw,&cp);e!=nil{return cp,e}
 if !validConsistencyCheckpoint(cp){return consistencyCheckpoint{},errConsistencyChanged}
 return cp,nil
}
func validConsistencyCheckpoint(cp consistencyCheckpoint)bool{
 r:=cp.Report
 if cp.Version!=1||cp.Rule!=RuleVersion||r.AuditID==""||r.SnapshotID==""||r.SourceIdentity==""||r.StartedAt<=0||cp.Updated<r.StartedAt{return false}
 from,e1:=time.ParseInLocation(time.DateOnly,r.FromDate,tz);to,e2:=time.ParseInLocation(time.DateOnly,r.ToDate,tz)
 if e1!=nil||e2!=nil||from.Format(time.DateOnly)!=r.FromDate||to.Format(time.DateOnly)!=r.ToDate||!validBulkRange(from.Unix(),to.Unix())||r.TotalDays!=int((to.Unix()-from.Unix())/86400)||len(r.Days)>r.TotalDays*len(kinds){return false}
 for i,d:=range r.Days{
  if d.Date!=day(from.Unix()+int64(i/len(kinds))*86400)||d.Kind!=kinds[i%len(kinds)]||len(d.SourceDigest)!=64||d.PGRows<0||d.LocalRows<0||d.Missing<0||d.LocalOnly<0||d.Changed<0||d.PGDuplicates<0{return false}
 }
 if r.FinishedAt>0{
  if len(r.Days)!=r.TotalDays*len(kinds){return false}
  matched:=0
  for i:=0;i<len(r.Days);i+=len(kinds){ok:=true;for _,d:=range r.Days[i:i+len(kinds)]{ok=ok&&d.matches()};if ok{matched++}}
  if r.MatchedDays!=matched||r.AllMatched!=(matched==r.TotalDays){return false}
 }
 return true
}
func(s *Store) saveConsistencyCheckpoint(cp consistencyCheckpoint)error{
 if !validConsistencyCheckpoint(cp){return errConsistencyChanged}
 return durableJSON(filepath.Join(s.Root,consistencyCheckpointName),cp)
}
// Only a reserved sync maintenance job can start/resume a checkpoint.
// A completed result stays on disk even when QueryJobs expires in memory.
func(s *Store) beginConsistencyCheckpoint(m Manifest,source string,includeText bool,from,to,resume string)(consistencyCheckpoint,error){
 if resume!=""{
  cp,e:=s.consistencyCheckpoint();if e!=nil{return cp,errConsistencyChanged}
  r:=cp.Report
  if r.AuditID!=resume||r.FinishedAt!=0||r.SnapshotID!=m.ID||r.SourceIdentity!=source||cp.IncludeText!=includeText||r.FromDate!=from||r.ToDate!=to{return consistencyCheckpoint{},errConsistencyChanged}
  cp.Report.Resumed=true;cp.Updated=time.Now().Unix()
  return cp,s.saveConsistencyCheckpoint(cp)
 }
 a,e:=time.ParseInLocation(time.DateOnly,from,tz);if e!=nil{return consistencyCheckpoint{},e}
 b,e:=time.ParseInLocation(time.DateOnly,to,tz);if e!=nil{return consistencyCheckpoint{},e}
 now:=time.Now()
 cp:=consistencyCheckpoint{Version:1,Rule:RuleVersion,IncludeText:includeText,Updated:now.Unix(),Report:consistencyReport{AuditID:"audit-"+now.UTC().Format("20060102T150405.000000000"),SnapshotID:m.ID,SourceIdentity:source,FromDate:from,ToDate:to,StartedAt:now.Unix(),TotalDays:int((b.Unix()-a.Unix())/86400),Days:[]consistencyDay{}}}
 return cp,s.saveConsistencyCheckpoint(cp)
}
func(s *Server) consistencyCheckpointStatus(w http.ResponseWriter,r *http.Request){
 cp,e:=s.store.consistencyCheckpoint()
 if errors.Is(e,os.ErrNotExist){writeJSON(w,200,map[string]any{"checkpoint":nil});return}
 if e!=nil{fail(w,409,"CONSISTENCY_CHANGED");return}
 writeJSON(w,200,map[string]any{"checkpoint":cp,"current":cp.Report.SnapshotID==s.store.Current().ID})
}
