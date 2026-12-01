package mirror

import(
 "encoding/json"
 "os"
 "path/filepath"
 "time"
)

// The plan contains date windows and shapes only. The cache contents remain
// in Redis. Re-read the current snapshot and fingerprint before every retry.
type dailyWarmDiskTarget struct{
 Query Query `json:"query"`
 Shape string `json:"shape"`
}
type dailyWarmDisk struct{
 Status dailyWarmStatus `json:"status"`
 Targets []dailyWarmDiskTarget `json:"targets"`
 Index int `json:"index"`
 Attempts int `json:"attempts"`
}
func(c *dailyWarmControl)saveLocked(){
 if c.checkpointPath==""{return}
 targets:=make([]dailyWarmDiskTarget,0,len(c.targets))
 for _,t:=range c.targets{targets=append(targets,dailyWarmDiskTarget{t.q,t.shape})}
 c.status.PersistenceError=""
 if e:=durableJSON(c.checkpointPath,dailyWarmDisk{c.status,targets,c.index,c.attempts});e!=nil{c.status.PersistenceError="WARM_CHECKPOINT_WRITE_FAILED"}
}
func(c *dailyWarmControl)load(root string){
 c.mu.Lock();defer c.mu.Unlock()
 c.checkpointPath=filepath.Join(root,"daily-warm-state.json")
 b,e:=os.ReadFile(c.checkpointPath)
 if os.IsNotExist(e){return}
 if e!=nil||len(b)>4*1024*1024{c.status.PersistenceError="WARM_CHECKPOINT_READ_FAILED";return}
 var d dailyWarmDisk
 if json.Unmarshal(b,&d)!=nil||!validDailyWarmDisk(d){c.status.PersistenceError="WARM_CHECKPOINT_READ_FAILED";return}
 c.status,c.index,c.attempts=d.Status,d.Index,d.Attempts
 c.generation++
 for _,t:=range d.Targets{c.targets=append(c.targets,warmTarget{t.Query,t.Shape})}
 // Never skip a target merely because it was running at crash time.
 if c.status.State=="running"{c.status.State="waiting";c.status.Error="WARM_INTERRUPTED";c.status.Updated=time.Now().Unix();c.saveLocked()}
}
func validDailyWarmDisk(d dailyWarmDisk)bool{
 s:=d.Status
 if s.ID==""||s.Total<0||s.Done<0||s.Failed<0||s.Skipped<0||s.Skipped>s.Done||s.Done+s.Failed>s.Total||d.Attempts<0||d.Attempts>3||d.Index<0{return false}
 switch s.State{
 case "running","waiting","paused":
  if d.Index>=len(d.Targets)||s.Total<len(d.Targets)||s.Done+s.Failed!=s.Total-len(d.Targets)+d.Index{return false}
 case "success","failed","canceled":
  if len(d.Targets)!=0{return false}
 default:return false
 }
 for _,t:=range d.Targets{
  q:=t.Query
  if q.Category!="common"||q.Start<946684800||q.End>4102444800||q.End-q.Start!=86400||len(q.Filters)>0||todayStart(time.Unix(q.Start,0))!=q.Start||(t.Shape!=overviewHistoryShape&&t.Shape!=bundleWarmShape){return false}
 }
 return true
}
