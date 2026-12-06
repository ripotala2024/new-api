package mirror

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "database/sql"
 "encoding/binary"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/http"
 "os"
 "path/filepath"
 "time"
)

// These rules belong to analytics-site's private configuration volume.
// They never create a PG table, job, index, trigger, or broad DELETE.
const errorAutoRulesFile="error-log-auto-rules.json"
const errorAutoRuleLimit=64
const errorAutoConfirm="ENABLE AUTO CLEANUP"
const errorAutoMaxCandidates=50000
const errorAutoOverlap int64=600
const errorAutoGrace int64=120
const errorAutoBatch=500
const errorAutoDelay=1000
const errorAutoFailureLimit=3

var errErrorAutoCandidateLimit=errors.New("ERROR_AUTO_CANDIDATE_LIMIT")

type errorAutoRule struct {
 ID string `json:"id"`
 Source string `json:"source_identity"`
 Fingerprint string `json:"fingerprint"`
 Enabled bool `json:"enabled"`
 IntervalMinutes int `json:"interval_minutes"`
 IncludeHistory bool `json:"include_history"`
 HistoryUntil int64 `json:"history_until,omitempty"`
 Floor int64 `json:"floor"`
 Cursor int64 `json:"cursor"`
 Created int64 `json:"created_at"`
 Updated int64 `json:"updated_at"`
 UpdatedBy string `json:"updated_by"`
 EnabledBy string `json:"enabled_by,omitempty"`
 NextRun int64 `json:"next_run,omitempty"`
 LastStarted int64 `json:"last_started_at,omitempty"`
 LastFinished int64 `json:"last_finished_at,omitempty"`
 LastState string `json:"last_state,omitempty"`
 LastReason string `json:"last_reason,omitempty"`
 LastMatched int64 `json:"last_matched"`
 LastDeleted int64 `json:"last_deleted"`
 LastSkipped int64 `json:"last_skipped"`
 ConsecutiveFailures int `json:"consecutive_failures"`
}

func errorAutoRuleID(source,fp string)string{
 sum:=sha256.Sum256([]byte("error-auto-rule-v1\x00"+source+"\x00"+fp))
 return hex.EncodeToString(sum[:16])
}
func validErrorAutoInterval(minutes int)bool{return minutes>=5&&minutes<=1440}
func validErrorAutoRule(r errorAutoRule)bool{
 return validPGMaintenanceSourceID(r.Source)&&r.ID==errorAutoRuleID(r.Source,r.Fingerprint)&&
  len(r.Fingerprint)<=errorLabelMaxBytes&&cleanableErrorFingerprint(r.Fingerprint)&&
  validErrorAutoInterval(r.IntervalMinutes)&&r.Floor>0&&r.Cursor>=r.Floor&&
  r.Cursor<=4102444800&&r.Created>0&&r.Updated>=r.Created&&
  (!r.Enabled||r.EnabledBy!="")&&r.ConsecutiveFailures>=0&&
  (!r.IncludeHistory&&r.HistoryUntil==0||r.IncludeHistory&&r.HistoryUntil>=r.Floor)
}
func(g *errorGovernance) autoRuleIndex(id string)int{
 for i:=range g.autoRules{if g.autoRules[i].ID==id{return i}}
 return -1
}
func(g *errorGovernance) persistAutoRulesLocked()error{
 if g.autoRulesBroken{return errors.New("ERROR_AUTO_RULE_STORAGE")}
 if e:=durableJSON(filepath.Join(g.dir,errorAutoRulesFile),g.autoRules);e!=nil{g.autoRulesBroken=true;return errors.New("ERROR_AUTO_RULE_STORAGE")}
 return nil
}
func(g *errorGovernance) loadAutoRules(){
 g.autoRules=[]errorAutoRule{}
 path:=filepath.Join(g.dir,errorAutoRulesFile)
 st,e:=os.Lstat(path)
 if errors.Is(e,os.ErrNotExist){return}
 if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0||st.Size()>256*1024{g.autoRulesBroken=true;return}
 raw,e:=readSmallBackupFile(path,256*1024)
 var rules []errorAutoRule
 if e!=nil||json.Unmarshal(raw,&rules)!=nil||len(rules)>errorAutoRuleLimit{g.autoRulesBroken=true;return}
 seen:=map[string]bool{}
 for _,r:=range rules{if !validErrorAutoRule(r)||seen[r.ID]{g.autoRulesBroken=true;return};seen[r.ID]=true}
 changed:=false
 now:=time.Now().Unix()
 for i:=range rules{
  // A crash can occur between a committed PG batch and the local journal.
  // Do not silently resume that rule, even if the plan was already removed.
  if rules[i].LastState=="running"{
   rules[i].Enabled=false;rules[i].NextRun=0;rules[i].LastState="interrupted"
   rules[i].LastReason="ERROR_AUTO_RESTART_REVIEW";rules[i].LastFinished=now;changed=true
  }
 }
 g.autoRules=rules
 if changed{_ = g.persistAutoRulesLocked()}
}

func(s *Server) saveErrorAutoRule(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 g:=s.errLogs
 if g==nil||s.opt.Mode!="mirror"||s.store==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{
  Action string `json:"action"`
  ID string `json:"id"`
  ClusterID string `json:"cluster_id"`
  Fingerprint string `json:"fingerprint"`
  IntervalMinutes int `json:"interval_minutes"`
  Enabled bool `json:"enabled"`
  IncludeHistory bool `json:"include_history"`
  Confirm string `json:"confirm"`
 }
 if decode(w,r,&body)!=nil{fail(w,400,"ERROR_AUTO_RULE_INVALID");return}
 g.mu.Lock();defer g.mu.Unlock()
 if g.autoRulesBroken{fail(w,409,"ERROR_AUTO_RULE_STORAGE");return}
 now:=time.Now().Unix();operator:=s.errorGovernanceOperator(r)
 idx:=g.autoRuleIndex(body.ID)
 if body.Action=="disable"{
  if idx<0{fail(w,404,"ERROR_AUTO_RULE_NOT_FOUND");return}
  rule:=&g.autoRules[idx];rule.Enabled=false;rule.NextRun=0;rule.Updated=now;rule.UpdatedBy=operator
  // Cancel before writing: even if persistence fails, the current process
  // stops scheduling. An already committed batch is not rolled back.
  if g.cancel!=nil&&len(g.records)>0&&g.records[0].RuleID==rule.ID{g.cancel()}
  if e:=g.persistAutoRulesLocked();e!=nil{fail(w,500,e.Error());return}
  writeJSON(w,200,*rule);return
 }
 if body.Action!="save"||!validErrorAutoInterval(body.IntervalMinutes){fail(w,400,"ERROR_AUTO_RULE_INVALID");return}
 if g.broken{fail(w,409,"ERROR_CLEANUP_AUDIT_FAILED");return}
 source,e:=s.opt.Source.Identity()
 if e!=nil||validateActivationRoot(s.store.Root,source,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil||s.activationBlocked(){fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 if _,e=readPGMaintenanceEndpoint(s.opt.Source);e!=nil{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 var rule errorAutoRule
 isNew:=body.ID==""
 if isNew{
  if len(g.autoRules)>=errorAutoRuleLimit||g.cluster.State!="ready"||g.cluster.ID!=body.ClusterID||g.cluster.Source!=source||len(body.Fingerprint)>errorLabelMaxBytes||!cleanableErrorFingerprint(body.Fingerprint){fail(w,400,"ERROR_AUTO_RULE_INVALID");return}
  allowed:=false
  for _,item:=range g.cluster.Items{if item.Fingerprint==body.Fingerprint&&item.Cleanable&&item.Count>0{allowed=true;break}}
  if !allowed{fail(w,400,"ERROR_AUTO_RULE_INVALID");return}
  m:=s.store.Current()
  if m.ID==""||m.DataAsOf<=0||m.DataAsOf<m.CoverageStart||m.DataAsOf>now||m.Bulk!=nil{fail(w,409,"ERROR_CLUSTER_NOT_COVERED");return}
  floor:=m.DataAsOf
  historyUntil:=int64(0)
  if body.IncludeHistory{
   if g.cluster.Start<m.CoverageStart||g.cluster.Start>=m.DataAsOf{fail(w,409,"ERROR_CLUSTER_NOT_COVERED");return}
   floor=g.cluster.Start;historyUntil=m.DataAsOf
  }
  rule=errorAutoRule{ID:errorAutoRuleID(source,body.Fingerprint),Source:source,Fingerprint:body.Fingerprint,Floor:floor,Cursor:floor,Created:now,IncludeHistory:body.IncludeHistory,HistoryUntil:historyUntil}
  if g.autoRuleIndex(rule.ID)>=0{fail(w,409,"ERROR_AUTO_RULE_EXISTS");return}
 }else{
  if idx<0{fail(w,404,"ERROR_AUTO_RULE_NOT_FOUND");return}
  rule=g.autoRules[idx]
  if rule.Source!=source{fail(w,409,"ERROR_CLEANUP_SOURCE_CHANGED");return}
 }
 if body.Enabled&&!rule.Enabled{
  if g.cancel!=nil&&len(g.records)>0&&g.records[0].RuleID==rule.ID{fail(w,409,"ERROR_CLEANUP_BUSY");return}
  if body.Confirm!=errorAutoConfirm{fail(w,400,"ERROR_AUTO_CONFIRM_REQUIRED");return}
  if !s.opt.PGMaintenance.Enabled{fail(w,409,"PG_MAINTENANCE_DISABLED");return}
  rule.EnabledBy=operator;rule.ConsecutiveFailures=0;rule.LastReason=""
  rule.NextRun=now
  // A prior interrupted run is deliberately not resumed from its old plan:
  // collect a fresh local candidate list and revalidate it in PG.
  if rule.LastState!="running"{rule.LastState="waiting"}
 }else if body.Enabled&&rule.Enabled&&rule.LastState!="running"{
  rule.NextRun=now+int64(body.IntervalMinutes)*60
 }
 rule.Enabled=body.Enabled;rule.IntervalMinutes=body.IntervalMinutes;rule.Updated=now;rule.UpdatedBy=operator
 if !rule.Enabled{
  rule.NextRun=0
  if g.cancel!=nil&&len(g.records)>0&&g.records[0].RuleID==rule.ID{g.cancel()}
 }
 if !validErrorAutoRule(rule){fail(w,400,"ERROR_AUTO_RULE_INVALID");return}
 if isNew{g.autoRules=append(g.autoRules,rule)}else{g.autoRules[idx]=rule}
 if e:=g.persistAutoRulesLocked();e!=nil{fail(w,500,e.Error());return}
 writeJSON(w,200,rule)
}

// One forward watermark per rule, with a bounded overlap for normal mirror
// correction lag. Never sweep all historical data each interval. Large
// backlogs advance at most six hours and 50k candidates in a single run.
func errorAutoWindow(rule errorAutoRule,m Manifest,now int64)(start,end int64,reason string){
 if m.ID==""||m.Bulk!=nil||m.DataAsOf<=0{return 0,0,"ERROR_AUTO_SYNC_WAIT"}
 if rule.Cursor<m.CoverageStart||m.DataAsOf<rule.Cursor{return 0,0,"ERROR_AUTO_COVERAGE_CHANGED"}
 cutoff:=min(m.DataAsOf,now-errorAutoGrace)
 if cutoff<=rule.Cursor{return 0,0,"ERROR_AUTO_SYNC_WAIT"}
 span:=max(int64(3600),int64(rule.IntervalMinutes)*60)
 span=min(span,int64(6*3600))
 return max(m.CoverageStart,max(rule.Floor,rule.Cursor-errorAutoOverlap)),min(cutoff,rule.Cursor+span),""
}

func(g *errorGovernance) autoRuleDue(now int64)int{
 idx:=-1
 for i,r:=range g.autoRules{
  if !r.Enabled||r.NextRun>now{continue}
  if idx<0||r.NextRun<g.autoRules[idx].NextRun{idx=i}
 }
 return idx
}
func(g *errorGovernance) deferAutoRuleLocked(idx int,now,delay int64,reason string,disable bool){
 r:=&g.autoRules[idx]
 r.LastState="waiting";r.LastReason=reason
 if disable{r.Enabled=false;r.NextRun=0;r.LastState="blocked"}else{r.NextRun=now+delay}
 _=g.persistAutoRulesLocked()
}

func(s *Server) runErrorAutoScheduler(ctx context.Context){
 if s.errLogs==nil||s.opt.Mode!="mirror"{return}
 timer:=time.NewTicker(15*time.Second);defer timer.Stop()
 for{
  select{
  case <-ctx.Done():return
  case <-timer.C:s.tickErrorAutoScheduler(ctx,time.Now().Unix())
  }
 }
}

func(s *Server) tickErrorAutoScheduler(ctx context.Context,now int64){
 g:=s.errLogs
 if g==nil||s.store==nil{return}
 g.mu.Lock();defer g.mu.Unlock()
 // Expire history even if automatic cleanup or PG writes are disabled.
 if e:=g.pruneCleanupAuditLocked(now);e!=nil{g.broken=true;return}
 if !s.opt.PGMaintenance.Enabled{return}
 if ctx.Err()!=nil||g.broken||g.autoRulesBroken||g.cancel!=nil||g.clusterCancel!=nil{return}
 idx:=g.autoRuleDue(now);if idx<0{return}
 if len(g.records)>0&&g.records[0].State=="ready"{
  // Manual confirmation has priority during its existing 30-minute validity.
  // An abandoned expired plan must not permanently block enabled schedules.
  rec:=&g.records[0];if rec.Ready<=0||now-rec.Ready<=1800{return}
  rec.State="canceled";rec.Reason="ERROR_CLEANUP_REPREVIEW";rec.Finished=now
  if e:=g.persistLocked();e!=nil{return};_ = os.Remove(errorPlanPath(g.dir,rec.ID))
 }
 rule:=g.autoRules[idx]
 source,e:=s.opt.Source.Identity()
 if e!=nil||source!=rule.Source||validateActivationRoot(s.store.Root,source,true)!=nil||validateSourceSite(s.store.Root,s.opt.Source.LocalSite)!=nil{
  g.deferAutoRuleLocked(idx,now,0,"ERROR_CLEANUP_SOURCE_CHANGED",true);return
 }
 // Pin before reading the current immutable manifest. No long-lived PG
 // transaction or engine lease spans the scheduled task.
 release:=s.store.beginGCScope("")
 m:=s.store.Current()
 start,end,reason:=errorAutoWindow(rule,m,now)
 if reason!=""{
  release();g.deferAutoRuleLocked(idx,now,int64(rule.IntervalMinutes)*60,reason,reason=="ERROR_AUTO_COVERAGE_CHANGED");return
 }
 if e=s.errorCleanupAdmission();e!=nil{
  release();g.deferAutoRuleLocked(idx,now,60,e.Error(),false);return
 }
 var nonce [16]byte
 if _,e=rand.Read(nonce[:]);e!=nil{s.releaseErrorCleanup();release();g.deferAutoRuleLocked(idx,now,60,"ERROR_AUTO_RULE_STORAGE",false);return}
 rec:=errorCleanupRecord{ID:hex.EncodeToString(nonce[:]),Source:source,RuleID:rule.ID,Trigger:"scheduled",Operator:"scheduled_rule:"+rule.ID,ConfirmedBy:rule.EnabledBy,Fingerprint:rule.Fingerprint,Start:start,End:end,ScanStamp:start,Created:now,State:"previewing",Phase:"local",BatchSize:errorAutoBatch,IntervalMS:errorAutoDelay}
 g.autoRules[idx].LastStarted=now;g.autoRules[idx].LastState="running";g.autoRules[idx].LastReason="";g.autoRules[idx].NextRun=0
 if e=g.persistAutoRulesLocked();e!=nil{s.releaseErrorCleanup();release();return}
 g.prependCleanupRecord(rec)
 if e=g.persistLocked();e!=nil{s.releaseErrorCleanup();release();return}
 work,cancel:=context.WithTimeout(ctx,30*time.Minute)
 g.cancel=cancel;g.done=make(chan struct{})
 go func(){defer release();s.runErrorAutoCleanup(work,rec,rule,m)}()
}

// Reuse the same snapshot overlay selection as the manual cluster. A
// historical backfill entry is valid only for the exact immutable row hash.
// Ordinary automatic runs never connect to PG to discover fingerprints.
func(s *Server) collectErrorAutoKeys(ctx context.Context,rule errorAutoRule,m Manifest,start,end int64)([]errorLocalKey,error){
 job:=errorClusterView{Start:start,End:end}
 seen:=make(map[errorLocalKey]bool)
 keys:=make([]errorLocalKey,0)
 path,e:=errorCatalogPath(s.errLogs.dir,rule.Source);if e!=nil{return nil,e}
 useHistory:=rule.IncludeHistory&&start<rule.HistoryUntil
 if useHistory{
  if _,e=os.Lstat(path);e!=nil{return nil,errors.New("ERROR_AUTO_HISTORY_CACHE_REQUIRED")}
 }
 for _,shard:=range errorLocalShards(m,job){
  if e=ctx.Err();e!=nil{return nil,e}
  query:=func(work context.Context,db *sql.DB)error{
   d:=shard.Range
   base:=s.store.projectedRelation(m,"common",d.start,d.end,false,shard.Parts,shard.Bucket,"id,created_at,type,row_hash,detail")
   fpExpr:="TRY(json_extract_string(c.detail,'$._error_governance_fp_v1'))"
   cleanExpr:="coalesce(TRY_CAST(json_extract_string(c.detail,'$._error_governance_cleanable_v1') AS BOOLEAN),false)"
   q:="SELECT DISTINCT c.id,c.created_at FROM "+base+" c"
   args:=[]any{}
   if useHistory&&d.start<rule.HistoryUntil{
    q+=" LEFT JOIN (SELECT id,stamp,row_hash,min(fingerprint) AS fingerprint,bool_and(cleanable) AND count(DISTINCT fingerprint)=1 AS cleanable FROM errorgov.backfill_v1 WHERE stamp>=? AND stamp<? GROUP BY id,stamp,row_hash) b ON c.id=b.id AND c.created_at=b.stamp AND c.row_hash=b.row_hash"
    args=append(args,d.start,min(d.end,rule.HistoryUntil))
    cleanExpr="CASE WHEN "+fpExpr+" IS NULL THEN coalesce(b.cleanable,false) ELSE "+cleanExpr+" END"
    fpExpr="coalesce("+fpExpr+",b.fingerprint)"
   }
   q+=" WHERE c.type=5 AND c.created_at>=? AND c.created_at<? AND ("+cleanExpr+") AND ("+fpExpr+")=? LIMIT ?"
   args=append(args,d.start,d.end,rule.Fingerprint,errorAutoMaxCandidates+1)
   rows,e:=db.QueryContext(work,q,args...);if e!=nil{return e};defer rows.Close()
   for rows.Next(){
    var key errorLocalKey
    if e=rows.Scan(&key.ID,&key.Stamp);e!=nil{return e}
    if key.ID<=0||key.Stamp<start||key.Stamp>=end{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
    if !seen[key]{seen[key]=true;keys=append(keys,key)}
    if len(keys)>errorAutoMaxCandidates{return errErrorAutoCandidateLimit}
   }
   return rows.Err()
  }
  if useHistory&&shard.Range.start<rule.HistoryUntil{e=s.withErrorCatalog(ctx,path,false,query)}else{e=s.store.readCountSlice(ctx,query)}
  if e!=nil{return nil,e}
 }
 return keys,nil
}

func(s *Server) executeErrorAutoCleanup(ctx context.Context,rec errorCleanupRecord,rule errorAutoRule,m Manifest)error{
 g:=s.errLogs
 var keys []errorLocalKey
 var e error
 // Shrink dense windows rather than truncate a candidate list and lose
 // data when advancing the watermark. A pathological one-second bucket
 // fails closed and can be handled manually.
 for{
  keys,e=s.collectErrorAutoKeys(ctx,rule,m,rec.Start,rec.End)
  if !errors.Is(e,errErrorAutoCandidateLimit){break}
  if rec.End<=rule.Cursor+1{return errErrorAutoCandidateLimit}
  rec.End=rule.Cursor+max(int64(1),(rec.End-rule.Cursor)/2)
 }
 if e!=nil{return e}
 if e=g.update(func(r *errorCleanupRecord){r.End=rec.End;r.CandidateCount=int64(len(keys));r.CandidateEstimate=int64(len(keys))});e!=nil{return e}
 if len(keys)==0{return ctx.Err()}
 if e=checkFree(g.dir);e!=nil{return errors.New("ERROR_CATALOG_DISK_LIMIT")}
 f,e:=os.CreateTemp(g.dir,".error-auto-keys-");if e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 defer func(){f.Close();_ = os.Remove(f.Name())}()
 buf:=make([]byte,0,len(keys)*16)
 for _,key:=range keys{buf=binary.BigEndian.AppendUint64(buf,uint64(key.ID));buf=binary.BigEndian.AppendUint64(buf,uint64(key.Stamp))}
 if _,e=f.Write(buf);e!=nil{return errors.New("ERROR_CLEANUP_PLAN_WRITE_FAILED")}
 if _,e=f.Seek(0,0);e!=nil{return errors.New("ERROR_CLEANUP_PLAN_INVALID")}
 // The enabled exact-fingerprint rule is the prior authorization, not
 // a bypass of the same PG preflight and checked transaction machinery.
 if e=s.executeErrorPreviewKeys(ctx,rec,f,int64(len(keys)));e!=nil{return e}
 if g.current().Count==0{return ctx.Err()}
 for{
  if e=ctx.Err();e!=nil{return e}
  g.mu.Lock()
  idx:=g.autoRuleIndex(rule.ID)
  if idx<0||!g.autoRules[idx].Enabled||g.autoRulesBroken||g.broken||!s.opt.PGMaintenance.Enabled{
   g.mu.Unlock();return errors.New("ERROR_AUTO_RULE_DISABLED")
  }
  if g.records[0].State=="paused"{
   g.mu.Unlock()
   if e=cleanupSleep(ctx,time.Second);e!=nil{return e}
   continue
  }
  if ctx.Err()!=nil{g.mu.Unlock();return ctx.Err()}
  r:=&g.records[0];r.State="running";r.Phase="delete";r.Started=time.Now().Unix();r.Reason=""
  rec=*r;e=g.persistLocked();g.mu.Unlock()
  if e!=nil{return errors.New("ERROR_CLEANUP_AUDIT_FAILED")}
  break
 }
 return s.executeErrorDelete(ctx,rec)
}

func(s *Server) runErrorAutoCleanup(ctx context.Context,rec errorCleanupRecord,rule errorAutoRule,m Manifest){
 e:=errorCatalogFailure(s.executeErrorAutoCleanup(ctx,rec,rule,m))
 s.finishErrorCleanup(ctx,e,false)
}

// Caller owns g.mu and has persisted the completed execution record first.
// On failure/partial skip do NOT advance. A fresh preflight on the same
// bounded range will discard already removed/changed rows and retry locks.
// Three consecutive unsuccessful runs, ambiguous commits, or a manual
// cancellation disable the rule rather than retrying indefinitely.
func(g *errorGovernance) finishAutoRuleLocked(ctx context.Context,rec errorCleanupRecord){
 idx:=g.autoRuleIndex(rec.RuleID);if idx<0{return}
 r:=&g.autoRules[idx];now:=time.Now().Unix()
 r.LastFinished=now;r.LastState=rec.State;r.LastReason=rec.Reason
 r.LastMatched=rec.Count;r.LastDeleted=rec.Deleted;r.LastSkipped=rec.Skipped
 if rec.State=="success"{
  r.Cursor=max(r.Cursor,rec.End);r.ConsecutiveFailures=0
 }else{
  r.ConsecutiveFailures++
  if rec.State=="partial"{r.LastReason="ERROR_AUTO_PARTIAL_RETRY"}
  if errors.Is(ctx.Err(),context.DeadlineExceeded){r.LastReason="ERROR_AUTO_RUN_TIMEOUT"}
  if rec.State=="interrupted"||errors.Is(ctx.Err(),context.Canceled)||r.ConsecutiveFailures>=errorAutoFailureLimit{r.Enabled=false}
 }
 if g.broken{r.Enabled=false;r.LastReason="ERROR_CLEANUP_AUDIT_FAILED"}
 if r.Enabled{
  // No overlap or timer pile-up. Slow jobs leave a minimum one-minute
  // rest even if the desired start-to-start interval already elapsed.
  r.NextRun=max(now+60,r.LastStarted+int64(r.IntervalMinutes)*60)
 }else{r.NextRun=0}
 _=g.persistAutoRulesLocked()
}
