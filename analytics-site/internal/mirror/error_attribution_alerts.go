package mirror

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "database/sql"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "sync"
 "time"
)

const errorAlertRuleLimit=32
const errorAlertEventLimit=500
const errorAlertFreshness int64=300
const errorAlertClaimTTL int64=120
const errorAlertPendingTTL int64=1800

type errorAlertRule struct {
 ID string `json:"id"`
 TargetKind string `json:"target_kind"`
 Target string `json:"target"`
 Mode string `json:"mode"`
 WindowMinutes int `json:"window_minutes"`
 Threshold int64 `json:"threshold"`
 CooldownMinutes int `json:"cooldown_minutes"`
 NotifyRecovery bool `json:"notify_recovery"`
 Enabled bool `json:"enabled"`
 Revision int64 `json:"revision"`
 UpdatedAt int64 `json:"updated_at"`
 UpdatedBy string `json:"updated_by"`
 LastEnd int64 `json:"last_end"`
 LastCount int64 `json:"last_count"`
 PreviousCount int64 `json:"previous_count"`
 LastAlertAt int64 `json:"last_alert_at"`
 Active bool `json:"active"`
}

type errorAlertEvent struct {
 ID string `json:"id"`
 RuleID string `json:"rule_id"`
 TargetKind string `json:"target_kind"`
 Target string `json:"target"`
 Mode string `json:"mode"`
 WindowMinutes int `json:"window_minutes"`
 Threshold int64 `json:"threshold"`
 Count int64 `json:"count"`
 PreviousCount int64 `json:"previous_count"`
 WindowEnd int64 `json:"window_end"`
 Kind string `json:"kind"`
 CreatedAt int64 `json:"created_at"`
 State string `json:"state"`
 Claim string `json:"claim,omitempty"`
 ClaimedAt int64 `json:"claimed_at,omitempty"`
 FinishedAt int64 `json:"finished_at,omitempty"`
}

type errorAlertLedger struct {
 Version int `json:"version"`
 Rules []errorAlertRule `json:"rules"`
 Events []errorAlertEvent `json:"events"`
}

type errorAlertService struct {
 mu sync.Mutex
 path,source string
 ledger errorAlertLedger
 broken bool
 health string
 lastCheck,watermark,lastPoll int64
}

func validErrorAlertTarget(kind,target string)bool{
 if kind=="status" {
  if target==errorUnknownCode{return true}
  n,e:=strconv.Atoi(target)
  return e==nil&&n>=100&&n<=599&&strconv.Itoa(n)==target
 }
 return kind=="fingerprint"&&len(target)<=512&&cleanableErrorFingerprint(target)
}
func validErrorAlertRule(r errorAlertRule)bool{
 return validPGMaintenanceID(r.ID)&&validErrorAlertTarget(r.TargetKind,r.Target)&&
  (r.Mode=="count"||r.Mode=="increase")&&r.WindowMinutes>=1&&r.WindowMinutes<=60&&
  r.Threshold>=1&&r.Threshold<=1000000000&&r.CooldownMinutes>=1&&r.CooldownMinutes<=1440&&r.Revision>0
}
func newErrorAlertService(dir,source string)*errorAlertService{
 a:=&errorAlertService{path:filepath.Join(dir,"error-attribution-alerts-"+source+".json"),source:source,
  ledger:errorAlertLedger{Version:1,Rules:[]errorAlertRule{},Events:[]errorAlertEvent{}},health:"waiting"}
 st,e:=os.Lstat(a.path)
 if errors.Is(e,os.ErrNotExist){return a}
 if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>2*1024*1024{a.broken=true;return a}
 raw,e:=readSmallBackupFile(a.path,2*1024*1024)
 var ledger errorAlertLedger
 if e!=nil||json.Unmarshal(raw,&ledger)!=nil||ledger.Version!=1||len(ledger.Rules)>errorAlertRuleLimit||len(ledger.Events)>errorAlertEventLimit{a.broken=true;return a}
 seen:=map[string]bool{}
 for _,r:=range ledger.Rules{
  if !validErrorAlertRule(r)||seen[r.ID]{a.broken=true;return a};seen[r.ID]=true
 }
 for _,v:=range ledger.Events{
  if !validPGMaintenanceID(v.ID)||!validPGMaintenanceID(v.RuleID)||!validErrorAlertTarget(v.TargetKind,v.Target)||(v.Kind!="trigger"&&v.Kind!="recovery"){
   a.broken=true;return a
  }
  switch v.State{case "pending","sending","sent","failed","unknown","expired","canceled":default:a.broken=true;return a}
 }
 a.ledger=ledger
 // A worker might have sent a claimed message before either side restarted.
 // Never automatically re-deliver an uncertain claim.
 changed:=false
 for i:=range a.ledger.Events{v:=&a.ledger.Events[i];if v.State=="sending"{v.State="unknown";v.Claim="";v.FinishedAt=time.Now().Unix();changed=true}}
 if changed{_ = a.persistLocked()}
 return a
}
func(a *errorAlertService) persistLocked()error{
 if a.broken{return errors.New("ERROR_ALERT_STORAGE")}
 if e:=durableJSON(a.path,a.ledger);e!=nil{a.broken=true;return errors.New("ERROR_ALERT_STORAGE")}
 return nil
}
func(a *errorAlertService) pruneLocked(now int64)bool{
 changed:=false
 for i:=range a.ledger.Events{
  v:=&a.ledger.Events[i]
  if v.State=="pending"&&now-v.CreatedAt>=errorAlertPendingTTL{v.State="expired";v.FinishedAt=now;changed=true}
  if v.State=="sending"&&now-v.ClaimedAt>=errorAlertClaimTTL{v.State="unknown";v.Claim="";v.FinishedAt=now;changed=true}
 }
 return changed
}
func(a *errorAlertService) appendLocked(v errorAlertEvent)bool{
 // Preserve unsent/in-flight events; evict only completed audit records.
 if len(a.ledger.Events)>=errorAlertEventLimit{
  remove:=-1
  for i,x:=range a.ledger.Events{if x.State!="pending"&&x.State!="sending"{remove=i;break}}
  if remove<0{return false}
  a.ledger.Events=append(a.ledger.Events[:remove],a.ledger.Events[remove+1:]...)
 }
 a.ledger.Events=append(a.ledger.Events,v);return true
}

func(s *Server) errorAlertStatus(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 a:=s.errorAlerts
 if a==nil{writeJSON(w,200,map[string]any{"available":false});return}
 a.mu.Lock();defer a.mu.Unlock()
 events:=make([]errorAlertEvent,len(a.ledger.Events))
 for i,v:=range a.ledger.Events{v.Claim="";events[len(events)-1-i]=v}
 writeJSON(w,200,map[string]any{"available":true,"broken":a.broken,"health":a.health,"last_check":a.lastCheck,"watermark":a.watermark,"last_delivery_poll":a.lastPoll,"rules":a.ledger.Rules,"events":events})
}
func(s *Server) saveErrorAlertRule(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 a:=s.errorAlerts
 if a==nil||s.activationBlocked(){fail(w,409,"ERROR_ALERT_UNAVAILABLE");return}
 var b struct{
  Action string `json:"action"`
  ID string `json:"id"`
  TargetKind string `json:"target_kind"`
  Target string `json:"target"`
  Mode string `json:"mode"`
  WindowMinutes int `json:"window_minutes"`
  Threshold int64 `json:"threshold"`
  CooldownMinutes int `json:"cooldown_minutes"`
  NotifyRecovery bool `json:"notify_recovery"`
  Enabled bool `json:"enabled"`
 }
 if decode(w,r,&b)!=nil{fail(w,400,"ERROR_ALERT_RULE_INVALID");return}
 a.mu.Lock();defer a.mu.Unlock()
 if a.broken{fail(w,409,"ERROR_ALERT_STORAGE");return}
 idx:=-1
 for i,v:=range a.ledger.Rules{if v.ID==b.ID{idx=i;break}}
 now:=time.Now().Unix()
 if b.Action=="delete"{
  if idx<0{fail(w,404,"ERROR_ALERT_RULE_NOT_FOUND");return}
  a.ledger.Rules=append(a.ledger.Rules[:idx],a.ledger.Rules[idx+1:]...)
 }else if b.Action=="save"{
  v:=errorAlertRule{ID:b.ID,TargetKind:b.TargetKind,Target:b.Target,Mode:b.Mode,WindowMinutes:b.WindowMinutes,Threshold:b.Threshold,CooldownMinutes:b.CooldownMinutes,NotifyRecovery:b.NotifyRecovery,Enabled:b.Enabled,Revision:1,UpdatedAt:now,UpdatedBy:s.errorGovernanceOperator(r)}
  if b.ID==""{
   if len(a.ledger.Rules)>=errorAlertRuleLimit{fail(w,409,"ERROR_ALERT_RULE_LIMIT");return}
   var id [16]byte;if _,e:=rand.Read(id[:]);e!=nil{fail(w,500,"ERROR_ALERT_STORAGE");return}
   v.ID=hex.EncodeToString(id[:])
  }else{
   if idx<0{fail(w,404,"ERROR_ALERT_RULE_NOT_FOUND");return}
   old:=a.ledger.Rules[idx];v.Revision=old.Revision+1
   // Preserve the cooldown when editing an enabled rule to prevent a
   // notification storm. Recalculate its next complete window.
   if old.Enabled&&v.Enabled{v.LastAlertAt=old.LastAlertAt;v.Active=old.Active}
  }
  if !validErrorAlertRule(v){fail(w,400,"ERROR_ALERT_RULE_INVALID");return}
  if idx<0{a.ledger.Rules=append(a.ledger.Rules,v)}else{a.ledger.Rules[idx]=v}
 }else{fail(w,400,"ERROR_ALERT_RULE_INVALID");return}
 // An edited/deleted rule must not send previously queued notifications.
 for i:=range a.ledger.Events{v:=&a.ledger.Events[i];if v.RuleID==b.ID&&v.State=="pending"{v.State="canceled";v.FinishedAt=now}}
 if e:=a.persistLocked();e!=nil{fail(w,500,"ERROR_ALERT_STORAGE");return}
 writeJSON(w,200,map[string]bool{"ok":true})
}

type errorAlertCounts struct{Current,Previous int64}

// All configured rules share one bounded local scan per day. Conditional
// aggregates return two integers per rule, never individual logs. The
// previous window has the same length as the current window.
func(s *Store) scanErrorAlertCounts(ctx context.Context,m Manifest,rules []errorAlertRule,end int64)([]errorAlertCounts,error){
 out:=make([]errorAlertCounts,len(rules))
 if len(rules)==0{return out,nil}
 start:=end
 for _,r:=range rules{start=min(start,end-int64(r.WindowMinutes)*120)}
 for _,d:=range logDays(m,Query{Category:"common",Start:start,End:end}){
  e:=compareSegments(ctx,1,func(parts,bucket int)error{
   values:=make([]int64,len(rules)*2)
   e:=s.readCountSlice(ctx,func(work context.Context,db *sql.DB)error{
    base:=s.errorAttributionRelation(m,d,parts,bucket)
    args:=[]any{d.start,d.end};exprs:=[]string{}
    dest:=make([]any,len(values))
    for i,r:=range rules{
     col:="code";if r.TargetKind=="fingerprint"{col="fingerprint"}
     from:=end-int64(r.WindowMinutes)*60
     for _,w:=range [][2]int64{{from,end},{from-int64(r.WindowMinutes)*60,from}}{
      exprs=append(exprs,"count(*) FILTER (WHERE "+col+"=? AND created_at>=? AND created_at<?)")
      args=append(args,r.Target,w[0],w[1])
     }
     dest[2*i]=&values[2*i];dest[2*i+1]=&values[2*i+1]
    }
    q:="WITH classified AS (SELECT created_at,"+errorAttributionCode+" AS code,"+errorAttributionFP+" AS fingerprint FROM "+base+" WHERE type=5 AND created_at>=? AND created_at<?) SELECT "+strings.Join(exprs,",")+" FROM classified"
    return db.QueryRowContext(work,q,args...).Scan(dest...)
   })
   if e!=nil{return e}
   for i:=range out{out[i].Current+=values[2*i];out[i].Previous+=values[2*i+1]}
   return nil
  })
  if e!=nil{return nil,e}
 }
 return out,nil
}

func errorAlertHit(r errorAlertRule,v errorAlertCounts)bool{
 if r.Mode=="increase"{return v.Current-v.Previous>=r.Threshold}
 return v.Current>=r.Threshold
}
func(a *errorAlertService) applyEvaluationLocked(rule errorAlertRule,v errorAlertCounts,end,now int64)bool{
 for i:=range a.ledger.Rules{
  r:=&a.ledger.Rules[i]
  if r.ID!=rule.ID||r.Revision!=rule.Revision||!r.Enabled||r.LastEnd>=end{continue}
  hit:=errorAlertHit(*r,v)
  kind:=""
  if hit&&(!r.Active||now-r.LastAlertAt>=int64(r.CooldownMinutes)*60){
   if r.LastAlertAt==0||now-r.LastAlertAt>=int64(r.CooldownMinutes)*60{kind="trigger"}
  }else if !hit&&r.Active&&r.NotifyRecovery{kind="recovery"}
  if kind!=""{
   sum:=sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s",r.ID,r.Revision,end,kind)))
   event:=errorAlertEvent{ID:hex.EncodeToString(sum[:16]),RuleID:r.ID,TargetKind:r.TargetKind,Target:r.Target,Mode:r.Mode,WindowMinutes:r.WindowMinutes,Threshold:r.Threshold,Count:v.Current,PreviousCount:v.Previous,WindowEnd:end,Kind:kind,CreatedAt:now,State:"pending"}
   if !a.appendLocked(event){a.health="queue_full";return false}
   if kind=="trigger"{r.LastAlertAt=now}
  }
  r.Active=hit;r.LastEnd=end;r.LastCount=v.Current;r.PreviousCount=v.Previous
  return true
 }
 return true
}

func(s *Server) evaluateErrorAlerts(ctx context.Context,now int64){
 a:=s.errorAlerts;if a==nil||s.store==nil{return}
 a.mu.Lock()
 if a.broken{a.mu.Unlock();return}
 if a.pruneLocked(now){if a.persistLocked()!=nil{a.mu.Unlock();return}}
 a.lastCheck=now
 enabled:=false
 for _,r:=range a.ledger.Rules{enabled=enabled||r.Enabled}
 if !enabled{a.health="disabled";a.mu.Unlock();return}
 a.mu.Unlock()
 if s.activationBlocked(){a.mu.Lock();a.health="source_blocked";a.mu.Unlock();return}
 release:=s.store.beginGCScope("");defer release()
 m:=s.store.Current()
 end:=m.DataAsOf/60*60
 a.mu.Lock()
 a.watermark=end
 if m.ID==""||m.Bulk!=nil||m.DataAsOf>now||now-m.DataAsOf>errorAlertFreshness||end<=0{
  a.health="stale";a.mu.Unlock();return
 }
 due:=[]errorAlertRule{}
 uncovered:=false
 for _,r:=range a.ledger.Rules{
  if !r.Enabled{continue}
  if end-int64(r.WindowMinutes)*120<m.CoverageStart{uncovered=true;continue}
  if r.LastEnd>end{uncovered=true;continue}
  if r.LastEnd<end{due=append(due,r)}
 }
 if len(due)==0{if uncovered{a.health="coverage"}else{a.health="healthy"};a.mu.Unlock();return}
 a.health="evaluating";a.mu.Unlock()
 work,cancel:=context.WithTimeout(ctx,45*time.Second)
 counts,e:=s.store.scanErrorAlertCounts(work,m,due,end);cancel()
 a.mu.Lock();defer a.mu.Unlock()
 if a.broken{return}
 finished:=time.Now().Unix()
 if e!=nil||ctx.Err()!=nil{a.health="query_unavailable";return}
 if finished-m.DataAsOf>errorAlertFreshness{a.health="stale";return}
 a.health="healthy";if uncovered{a.health="coverage"}
 for i,r:=range due{if !a.applyEvaluationLocked(r,counts[i],end,finished){break}}
 _=a.persistLocked()
}
func(s *Server) runErrorAlertScheduler(ctx context.Context){
 if s.errorAlerts==nil{return}
 ticker:=time.NewTicker(30*time.Second);defer ticker.Stop()
 for{select{case <-ctx.Done():return;case <-ticker.C:s.evaluateErrorAlerts(ctx,time.Now().Unix())}}
}

// The only consumer is the separately scoped, server-to-server ops-site
// delivery worker. Persist a claim before disclosing it. Failed/uncertain
// sends remain visible in history, not silently retried.
func(s *Server) claimErrorAlert(w http.ResponseWriter,r *http.Request){
 if !s.embeddedErrorAlertDelivery(r){fail(w,403,"EMBED_READ_ONLY");return}
 a:=s.errorAlerts
 if a==nil||s.activationBlocked(){fail(w,409,"ERROR_ALERT_UNAVAILABLE");return}
 var b struct{}
 if decode(w,r,&b)!=nil{fail(w,400,"ERROR_ALERT_RULE_INVALID");return}
 a.mu.Lock();defer a.mu.Unlock()
 if a.broken{fail(w,409,"ERROR_ALERT_STORAGE");return}
 now:=time.Now().Unix();a.lastPoll=now
 changed:=a.pruneLocked(now)
 for i:=range a.ledger.Events{
  v:=&a.ledger.Events[i];if v.State!="pending"{continue}
  var claim [16]byte;if _,e:=rand.Read(claim[:]);e!=nil{fail(w,500,"ERROR_ALERT_STORAGE");return}
  v.State="sending";v.Claim=hex.EncodeToString(claim[:]);v.ClaimedAt=now
  if a.persistLocked()!=nil{fail(w,500,"ERROR_ALERT_STORAGE");return}
  writeJSON(w,200,map[string]any{"event":v});return
 }
 if changed&&a.persistLocked()!=nil{fail(w,500,"ERROR_ALERT_STORAGE");return}
 writeJSON(w,200,map[string]any{"event":nil})
}
func(s *Server) ackErrorAlert(w http.ResponseWriter,r *http.Request){
 if !s.embeddedErrorAlertDelivery(r){fail(w,403,"EMBED_READ_ONLY");return}
 a:=s.errorAlerts;if a==nil{fail(w,409,"ERROR_ALERT_UNAVAILABLE");return}
 var b struct{ID string `json:"id"`;Claim string `json:"claim"`;State string `json:"state"`}
 if decode(w,r,&b)!=nil||!validPGMaintenanceID(b.ID)||!validPGMaintenanceID(b.Claim)||(b.State!="sent"&&b.State!="failed"&&b.State!="unknown"){fail(w,400,"ERROR_ALERT_RULE_INVALID");return}
 a.mu.Lock();defer a.mu.Unlock()
 if a.broken{fail(w,409,"ERROR_ALERT_STORAGE");return}
 for i:=range a.ledger.Events{
  v:=&a.ledger.Events[i]
  if v.ID==b.ID&&v.State=="sending"&&v.Claim==b.Claim{
   v.State=b.State;v.Claim="";v.FinishedAt=time.Now().Unix()
   if a.persistLocked()!=nil{fail(w,500,"ERROR_ALERT_STORAGE");return}
   writeJSON(w,200,map[string]bool{"ok":true});return
  }
 }
 fail(w,409,"ERROR_ALERT_CLAIM_CHANGED")
}
