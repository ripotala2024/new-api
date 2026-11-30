package mirror
import(
 "context"
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
 "sort"
 "time"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

type SnapshotInfo struct{
 ID string `json:"snapshot_id"`
 Parent string `json:"parent_snapshot_id"`
 DataAsOf int64 `json:"data_as_of"`
 GeneratedAt int64 `json:"generated_at"`
 CoverageStart int64 `json:"coverage_start"`
 Files int `json:"files"`
 RowsPhysical int64 `json:"physical_rows"`
 Progress map[string]Progress `json:"progress"`
 RuleVersion string `json:"rule_version"`
 RestoreTrustedUntil int64 `json:"restore_trusted_until,omitempty"`
}
func Info(m Manifest)SnapshotInfo{
 var rows int64;for _,f:=range m.Files{k,_,ok:=pathKindDay(f.Path);if ok&&kindValid(k){rows+=f.Rows}}
 return SnapshotInfo{m.ID,m.Parent,m.DataAsOf,m.GeneratedAt,m.CoverageStart,len(m.Files),rows,copyProgress(m.Progress),m.RuleVersion,m.RestoreTrustedUntil}
}
func(s *Store) Snapshots()[]SnapshotInfo{
 s.mu.RLock();defer s.mu.RUnlock();result:=[]SnapshotInfo{}
 for _,v:=range s.versions{result=append(result,Info(v))}
 sort.Slice(result,func(i,j int)bool{return result[i].GeneratedAt>result[j].GeneratedAt||result[i].GeneratedAt==result[j].GeneratedAt&&result[i].ID>result[j].ID})
 return result
}
func(s *Store) Verify(ctx context.Context)(SnapshotInfo,error){
 if e:=s.acquire(ctx);e!=nil{return SnapshotInfo{},e};defer s.release()
 m,e:=snapshot.Load(s.Root);if e!=nil{return SnapshotInfo{},e}
 current:=s.Current();if m.ID!=current.ID{return SnapshotInfo{},errors.New("CURRENT changed outside service")}
 return Info(current),nil
}
// Rollback publishes a new manifest referencing a prior validated version.
// This rolls data and source progress back together, not a PG write.
func(s *Store) Rollback(ctx context.Context,targetID,expected string)(Manifest,error){
 if e:=s.acquire(ctx);e!=nil{return Manifest{},e};defer s.release()
 current:=s.Current();if expected!=current.ID||targetID==current.ID{return current,errors.New("snapshot changed or already active")}
 target,e:=s.Version(targetID);if e!=nil{return current,e}
 seq:=time.Now().UnixNano();if seq<=current.Sequence{seq=current.Sequence+1}
 next:=target;next.Bulk=nil;next.Sequence=seq;next.ID=newID(seq);next.Parent=current.ID;next.GeneratedAt=time.Now().Unix()
 data,e:=json.Marshal(next);if e!=nil{return current,e}
 if e=snapshot.PublishExtended(s.Root,current.Manifest,next.Manifest,data);e!=nil{return current,e}
 s.mu.Lock();s.active=next;s.versions[next.ID]=next;s.verified[next.ID]=true;s.mu.Unlock()
 return next,nil
}
func durableJSON(path string,value any)error{
 b,e:=json.MarshalIndent(value,"","  ");if e!=nil{return e}
 dir:=filepath.Dir(path);f,e:=os.CreateTemp(dir,".settings-");if e!=nil{return e}
 tmp:=f.Name();defer os.Remove(tmp);defer f.Close()
 if _,e=f.Write(b);e!=nil{return e};if e=f.Sync();e!=nil{return e};if e=f.Close();e!=nil{return e}
 if e=os.Rename(tmp,path);e!=nil{return e}
 d,e:=os.Open(dir);if e!=nil{return e};defer d.Close();return d.Sync()
}
