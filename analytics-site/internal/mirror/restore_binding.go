package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sort"
 "strings"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/QuantumNous/new-api/analytics-site/internal/config"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

type restoreAnchor struct{Kind string;ID,SourceID,CreatedAt int64;Site,RequestID string}
type restoreBinding struct{
 Result restoreResult `json:"result"`
 OriginalSnapshot string `json:"original_snapshot"`
 OriginalSource string `json:"original_source"`
 TargetSource string `json:"target_source"`
 CheckedAnchors int `json:"checked_anchors"`
 OverlapSeconds int `json:"overlap_seconds"`
 BoundAt int64 `json:"bound_at"`
 TrustedDataUntil int64 `json:"trusted_data_until,omitempty"`
 TrustedDataFrom int64 `json:"trusted_data_from,omitempty"`
 OverlapRanges []restorePGRange `json:"overlap_ranges,omitempty"`
}

// Take first/last logical events from each nonempty category, using only
// edge-day files and the existing revision-selection rule. No full history
// materialization and no user or request identity in the receipt.
func(s *Store) restoreAnchors(ctx context.Context,m Manifest)([]restoreAnchor,error){
 return s.restoreWindowAnchors(ctx,m,nil)
}
// With ranges, sample only actual target-observed overlapping intervals.
// The same identity/revision selection applies to each sample. No
// mismatching record is skipped to find a more convenient anchor.
func(s *Store) restoreWindowAnchors(ctx context.Context,m Manifest,ranges map[string]restorePGRange)(out []restoreAnchor,err error){
 days:=map[string]map[string]int64{}
 for _,f:=range m.Files{
  k,d,ok:=pathKindDay(f.Path);if !ok||!kindValid(k)||f.Rows==0||d<day(m.CoverageStart)||d>day(m.DataAsOf-1){continue}
  if days[k]==nil{days[k]=map[string]int64{}};days[k][d]+=f.Rows
 }
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  reportQueryPhase(ctx,"restore_anchor",0,0)
  for _,kind:=range kinds{
   dates:=[]string{};for d:=range days[kind]{dates=append(dates,d)};sort.Strings(dates)
   if len(dates)==0{continue}
   lower,upper:=m.CoverageStart,m.DataAsOf
   if ranges!=nil{
    r,ok:=ranges[kind]
    if !ok||r.Empty{return &restorePrepareFailure{stage:"restore_overlap",kind:kind,cause:errRestoreNoOverlap}}
    earliest:=r.FirstSecond
    if r.FirstNative%specs[kind].Scale!=0{earliest++}
    lower=max(lower,earliest);upper=min(upper,r.LastSecond+1)
    if lower>=upper{return &restorePrepareFailure{stage:"restore_overlap",kind:kind,cause:errRestoreNoOverlap}}
   }
   search:=func(reverse bool,lo,hi int64)(restoreAnchor,error){
    for j:=range dates{
     i:=j;order:="ASC";if reverse{i=len(dates)-1-j;order="DESC"}
     dt,e:=time.ParseInLocation("2006-01-02",dates[i],tz);if e!=nil{return restoreAnchor{},e}
     from,to:=max(dt.Unix(),lo),min(dt.Unix()+86400,hi)
     if from>=to{continue}
     parts:=segmentCount(days[kind][dates[i]],32768)
     var best restoreAnchor
     e=compareSegments(ctx,parts,func(n,bucket int)error{
      if e:=ctx.Err();e!=nil{return e}
      base:=s.projectedRelation(m,kind,from,to,false,n,bucket,"id,site,source_id,created_at,request_id")
      q:=fmt.Sprintf("SELECT id,site,source_id,created_at,request_id FROM %s WHERE created_at >= %d AND created_at < %d ORDER BY created_at %s,id %s LIMIT 1",base,from,to,order,order)
      a:=restoreAnchor{Kind:kind};e:=db.QueryRowContext(ctx,q).Scan(&a.ID,&a.Site,&a.SourceID,&a.CreatedAt,&a.RequestID)
      if errors.Is(e,sql.ErrNoRows){return nil}
      if e!=nil{return &restorePrepareFailure{stage:"restore_anchor",kind:kind,day:dates[i],bucket:bucket,parts:n,cause:e}}
      if best.ID==0||restoreAnchorBefore(a,best,reverse){best=a}
      return nil
     })
     if e!=nil{return restoreAnchor{},e}
     if best.ID!=0{return best,nil}
    }
    return restoreAnchor{},nil
   }
   found:=map[int64]bool{}
   add:=func(a restoreAnchor){if a.ID!=0&&!found[a.ID]{found[a.ID]=true;out=append(out,a)}}
   first,e:=search(false,lower,upper);if e!=nil{return e};add(first)
   if ranges!=nil&&first.ID!=0{
    // Pick a middle anchor independently, rather than relying on the two
    // edge rows of the entire retained archive.
    mid:=lower+(upper-lower)/2
    a,e:=search(false,mid,upper);if e!=nil{return e};add(a)
   }
   last,e:=search(true,lower,upper);if e!=nil{return e};add(last)
   if len(found)==0{
    cause:=errRestoreAnchorMissing;if ranges!=nil{cause=errRestoreNoOverlap}
    return &restorePrepareFailure{stage:"restore_anchor",kind:kind,cause:cause}
   }
   if ranges!=nil&&kind=="common"&&len(found)<2{return &restorePrepareFailure{stage:"restore_overlap",kind:kind,cause:errRestoreTooFewAnchors}}
  }
  return nil
 })
 return
}
func restoreAnchorBefore(a,b restoreAnchor,reverse bool)bool{
 if reverse{return a.CreatedAt>b.CreatedAt||(a.CreatedAt==b.CreatedAt&&a.ID>b.ID)}
 return a.CreatedAt<b.CreatedAt||(a.CreatedAt==b.CreatedAt&&a.ID<b.ID)
}
// Keep the exact existing identity predicate, but distinguish missing
// records from differences. Only fixed field names leave the verifier.
func restoreAnchorMismatchFields(expected,actual restoreAnchor,missing bool)[]string{
 if missing{return []string{"id_not_found"}}
 fields:=[]string{}
 if actual.ID!=expected.ID{fields=append(fields,"id")}
 if actual.CreatedAt!=expected.CreatedAt{fields=append(fields,"created_at")}
 if actual.SourceID!=expected.SourceID{fields=append(fields,"source_id")}
 if actual.Site!=expected.Site{fields=append(fields,"site")}
 if actual.RequestID!=expected.RequestID{fields=append(fields,"request_id")}
 return fields
}
func verifyRestoreAnchors(ctx context.Context,source Source,anchors []restoreAnchor)error{
 conn,e:=source.connect(ctx);if e!=nil{return &restorePrepareFailure{stage:"restore_target_anchor",cause:errRestoreTargetConnection}};defer conn.Close(context.Background())
 for i,a:=range anchors{
  reportQueryPhase(ctx,"restore_target_anchor",i,len(anchors))
  var id,stamp,sourceID int64;site,requestID:=source.LocalSite,""
  spec,ok:=specs[a.Kind];if !ok{return errors.New("invalid restore anchor kind")}
  if a.Kind=="common"{
   e=conn.QueryRow(ctx,"SELECT id,created_at,coalesce(source_id,0),coalesce(site,''),coalesce(request_id,'') FROM public.logs WHERE id=$1 AND type<>7",a.ID).Scan(&id,&stamp,&sourceID,&site,&requestID)
   site=strings.TrimSpace(site);if sourceID==0{sourceID=id;if site==""{site=source.LocalSite}}
   requestID=strings.TrimSpace(requestID)
  }else{
   e=conn.QueryRow(ctx,"SELECT id,"+spec.Stamp+" FROM public."+spec.Table+" WHERE id=$1",a.ID).Scan(&id,&stamp)
   sourceID=id
  }
  detail:=&restorePrepareFailure{stage:"restore_target_anchor",kind:a.Kind,day:day(a.CreatedAt),anchorID:a.ID,anchorCreatedAt:a.CreatedAt}
  if e!=nil&&!errors.Is(e,pgx.ErrNoRows){detail.cause=sourceReadFailure(ctx,"target anchor",e);return detail}
  mismatch:=restoreAnchorMismatchFields(a,restoreAnchor{Kind:a.Kind,ID:id,SourceID:sourceID,Site:site,RequestID:requestID,CreatedAt:stamp/spec.Scale},errors.Is(e,pgx.ErrNoRows))
  if len(mismatch)>0{
   detail.cause=errRestoreAnchorMismatch
   detail.mismatchFields=mismatch
   if e==nil{detail.targetCreatedAt=stamp/spec.Scale}
   return detail
  }
  reportQueryPhase(ctx,"restore_target_anchor",i+1,len(anchors))
 }
 return nil
}

var errRestoreTrustRequired=errors.New("cross-source restore requires an explicitly verified historical cutoff")
var errRestoreTrustInvalid=errors.New("invalid trusted historical cutoff")

// Retain an explicitly certified prefix only. An empty source scan is not a
// certificate of production coverage. Untrusted files are excluded from the
// new manifest, never deleted from staging or the original backup.
func restoreTrustedPrefix(m Manifest,cutoff int64)(Manifest,error){
 return restoreTrustedRange(m,m.CoverageStart,cutoff)
}
func restoreTrustedRange(m Manifest,start,cutoff int64)(Manifest,error){
 if start<m.CoverageStart||start>=cutoff||cutoff>m.DataAsOf||cutoff!=todayStart(time.Unix(cutoff,0))||start!=m.CoverageStart&&start!=todayStart(time.Unix(start,0)){return Manifest{},errRestoreTrustInvalid}
 next:=m
 next.CoverageStart=start
 next.DataAsOf=cutoff
 next.Files=nil
 next.Progress=map[string]Progress{}
 for _,f:=range m.Files{
  _,d,ok:=pathKindDay(f.Path);if !ok{return Manifest{},errRestoreTrustInvalid}
  if d>=day(start)&&d<day(cutoff){next.Files=append(next.Files,f)}
 }
 if len(next.Files)==0{return Manifest{},errRestoreTrustInvalid}
 for _,kind:=range kinds{next.Progress[kind]=Progress{New:Cursor{Stamp:cutoff*specs[kind].Scale},AsOf:cutoff,HandoffFrom:cutoff}}
 return next,nil
}
func prepareRestore(ctx context.Context,root string,source Source,expected string,overlap int,budgets ...EngineBudget)(restoreResult,error){
 return prepareRestoreTrusted(ctx,root,source,expected,overlap,"",budgets...)
}
func prepareRestoreTrusted(ctx context.Context,root string,source Source,expected string,overlap int,trustedDate string,budgets ...EngineBudget)(restoreResult,error){
 return prepareRestoreWindow(ctx,root,source,expected,overlap,restoreWindowSelection{UntilDate:trustedDate},budgets...)
}
func prepareRestoreWindow(ctx context.Context,root string,source Source,expected string,overlap int,selection restoreWindowSelection,budgets ...EngineBudget)(restoreResult,error){
 var result restoreResult
 if !validBackupDigest(expected)||overlap<300||overlap>86400{return result,errors.New("invalid source lineage or overlap")}
 root,e:=filepath.Abs(root);if e!=nil{return result,e}
 root,e=filepath.EvalSymlinks(root);if e!=nil{return result,e}
 // Only the staged directory created by restore is eligible; never rewrite
 // an ordinary live data directory or accept a backup with a partial import.
 raw,e:=readSmallBackupFile(filepath.Join(root,restorePendingFile),maxBackupManifestSize)
 if e!=nil||json.Unmarshal(raw,&result)!=nil||result.Prepared||result.SourceIdentity!=expected||result.Directory!=root||!validBackupSnapshotID(result.SnapshotID){return restoreResult{},errors.New("verified staged restore and expected source required")}
 unlock,e:=lockRoot(root);if e!=nil{return restoreResult{},e};defer unlock()
 if e=source.Validate();e!=nil{return restoreResult{},e}
 target,e:=source.Identity();if e!=nil{return restoreResult{},e}
 reportQueryPhase(ctx,"restore_inventory",0,0)
 if e=inventoryForBootstrap(ctx,source);e!=nil{return restoreResult{},&restorePrepareFailure{stage:"restore_inventory",cause:e}}
 reportQueryPhase(ctx,"restore_manifest",0,0)
 bound,e:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));if e!=nil||bound!=expected{return restoreResult{},errors.New("staged source binding changed")}
 if e=validateSourceSite(root,source.LocalSite);e!=nil{return restoreResult{},e}
 var budget EngineBudget
 if len(budgets)>0{budget=budgets[0]}else{cfg,e:=config.Load();if e!=nil{return restoreResult{},e};budget=configBudget(cfg)}
 if e=validateEngineBudget(budget,resourceSample());e!=nil{return restoreResult{},e}
 store,e:=NewStore(root,budget.MemoryMB,0);if e!=nil{return restoreResult{},e};store.setBudget(budget)
 m:=store.Current()
 if m.ID!=result.SnapshotID{return restoreResult{},errors.New("staged snapshot changed; restage original archive")}
 if selection.SnapshotID!=""&&selection.SnapshotID!=m.ID||selection.TargetIdentity!=""&&selection.TargetIdentity!=target{return restoreResult{},errRestorePreflightChanged}
 if e=validateRestoreProgress(m);e!=nil{return restoreResult{},e}
 if e=validateBootstrapStartup(root,m);e!=nil{return restoreResult{},e}
 original:=m
 trustedFrom,trustedUntil:=int64(0),int64(0)
 if bound!=target&&selection.UntilDate==""{return restoreResult{},errRestoreTrustRequired}
 if selection.FromDate!=""&&selection.UntilDate==""{return restoreResult{},errRestoreTrustInvalid}
 var ranges []restorePGRange
 if selection.UntilDate!=""{
  cutoff,parseErr:=parseRestoreDate(selection.UntilDate);if parseErr!=nil{return restoreResult{},parseErr}
  trustedUntil=cutoff;trustedFrom=m.CoverageStart
  if selection.FromDate!=""{trustedFrom,e=parseRestoreDate(selection.FromDate);if e!=nil{return restoreResult{},e}}
  m,e=restoreTrustedRange(m,trustedFrom,trustedUntil);if e!=nil{return restoreResult{},e}
  reportQueryPhase(ctx,"restore_retention",0,len(kinds))
  ranges,e=readRestorePGRanges(ctx,source);if e!=nil{return restoreResult{},e}
  if selection.RetentionToken!=""&&selection.RetentionToken!=restoreRetentionToken(original.ID,target,ranges){return restoreResult{},errRestorePreflightChanged}
 }
 // Read actual edge records even for legacy manifests with no empty-tail
 // provenance, including same-endpoint disaster recovery.
 reportQueryPhase(ctx,"restore_anchor_open",0,0)
 anchors,e:=store.restoreAnchors(ctx,m);if e!=nil{var detail *restorePrepareFailure;if errors.As(e,&detail){return restoreResult{},e};return restoreResult{},&restorePrepareFailure{stage:"restore_anchor_open",cause:e}}
 checked:=0
 if bound!=target||trustedUntil!=0{
  // Keep the complete selected window's true edge anchors for tail replay.
  // The verification anchors must instead lie within target retention.
  byKind:=map[string]restorePGRange{};for _,r:=range ranges{byKind[r.Kind]=r}
  samples,e:=store.restoreWindowAnchors(ctx,m,byKind);if e!=nil{return restoreResult{},e}
  common:=0;for _,a:=range samples{if a.Kind=="common"{common++}}
  if common<2{return restoreResult{},&restorePrepareFailure{stage:"restore_overlap",kind:"common",cause:errRestoreTooFewAnchors}}
  reportQueryPhase(ctx,"restore_target_anchor",0,len(samples))
  if e=verifyRestoreAnchors(ctx,source,samples);e!=nil{return restoreResult{},e};checked=len(samples)
 }
 if e=ctx.Err();e!=nil{return restoreResult{},e}
 // Probe the target for rows in the apparently empty, already scanned
 // suffix; rewind before activation, so normal and fast sync both see it.
 var tailReplay []restoreTailReplay
 reportQueryPhase(ctx,"restore_tail",0,0)
 m,tailReplay,e=probeRestoreTails(ctx,m,source,anchors);if e!=nil{return restoreResult{},&restorePrepareFailure{stage:"restore_tail",cause:e}}
 next:=m;seq:=time.Now().UnixNano();if seq<=m.Sequence{seq=m.Sequence+1}
 next.Sequence=seq;next.ID=newID(seq);next.Parent=original.ID;next.GeneratedAt=time.Now().Unix();next.Progress=copyProgress(m.Progress)
 if trustedUntil!=0||len(tailReplay)>0{next.RestoreFloorSequence=seq}
 if trustedUntil!=0{next.RestoreTrustedUntil=trustedUntil;next.RestoreTrustedFrom=trustedFrom}
 from:=m.DataAsOf-int64(overlap);if from<m.CoverageStart{from=m.CoverageStart}
 for _,kind:=range kinds{
  p:=next.Progress[kind];if p.HandoffFrom==0||p.HandoffFrom>from{p.HandoffFrom=from}
  if trustedUntil!=0&&kind=="task"{old:=original.Progress[kind];if old.Repair.Stamp>0&&old.Repair.Stamp<p.HandoffFrom{p.HandoffFrom=old.Repair.Stamp};if p.HandoffFrom<m.CoverageStart{p.HandoffFrom=m.CoverageStart}}
  // Do not lose a correction interval that was only partially scanned at
  // backup time. Tasks use updated_at seconds; drawing uses milliseconds.
  if (p.RepairEnd>0||kind=="task")&&p.Repair.Stamp>0{
   unfinished:=p.Repair.Stamp/specs[kind].Scale
   if unfinished<m.CoverageStart{unfinished=m.CoverageStart}
   if unfinished<p.HandoffFrom{p.HandoffFrom=unfinished}
  }
  p.Repair=Cursor{};p.RepairEnd=0;next.Progress[kind]=p
 }
 reportQueryPhase(ctx,"restore_publish",0,0)
 encoded,e:=json.Marshal(next);if e!=nil{return restoreResult{},e}
 if e=snapshot.PublishExtended(root,original.Manifest,next.Manifest,encoded);e!=nil{return restoreResult{},e}
 result.SnapshotID=next.ID;result.SourceIdentity=target;result.Prepared=true
 if trustedUntil!=0||len(tailReplay)>0{result.OriginalDataAsOf=original.DataAsOf;result.OriginalCoverageStart=original.CoverageStart;result.TrustedDataFrom=trustedFrom;result.TrustedDataUntil=trustedUntil;result.CoverageStart=next.CoverageStart;result.DataAsOf=next.DataAsOf;result.ReplayRequired=true}
 result.EmptyTails=emptyTailSummary(next);result.TailReplay=tailReplay
 receipt:=restoreBinding{Result:result,OriginalSnapshot:original.ID,OriginalSource:expected,TargetSource:target,CheckedAnchors:checked,OverlapSeconds:overlap,BoundAt:time.Now().Unix(),TrustedDataUntil:trustedUntil,TrustedDataFrom:trustedFrom,OverlapRanges:ranges}
 if e=durableJSON(filepath.Join(root,"restore-binding.json"),receipt);e!=nil{return restoreResult{},e}
 if e=writeBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"),target);e!=nil{return restoreResult{},e}
 if e=persistSourceSite(root,source.LocalSite);e!=nil{return restoreResult{},e}
 // The marker is the startup safety fence. A crash before this point is
 // fail-closed; restage from the archive rather than editing marker by hand.
 if e=os.Remove(filepath.Join(root,restorePendingFile));e!=nil{return restoreResult{},e}
 if e=syncBootstrapDir(root);e!=nil{return restoreResult{},e}
 return result,nil
}
