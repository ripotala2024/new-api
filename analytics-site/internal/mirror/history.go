package mirror
import("encoding/json";"os";"path/filepath")
type RunRecord struct{
 Started int64 `json:"started"`
 Finished int64 `json:"finished"`
 Rows int `json:"rows"`
 SnapshotID string `json:"snapshot_id"`
 Result string `json:"result"`
 Error string `json:"error,omitempty"`
 Kind string `json:"kind,omitempty"`
 JobID string `json:"job_id,omitempty"`
}
func(s *Syncer) loadRuns(){
 b,e:=os.ReadFile(filepath.Join(s.Store.Root,"sync-runs.json"));if e!=nil{return}
 var records []RunRecord
 if json.Unmarshal(b,&records)==nil{if len(records)>100{records=records[len(records)-100:]};s.runs=records}
}
func(s *Syncer) Runs()[]RunRecord{
 s.mu.Lock();defer s.mu.Unlock();out:=make([]RunRecord,len(s.runs))
 for i:=range s.runs{out[len(s.runs)-1-i]=s.runs[i]}
 return out
}
