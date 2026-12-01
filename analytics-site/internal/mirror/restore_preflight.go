package mirror

import(
 "context"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "path/filepath"
 "time"

 "github.com/jackc/pgx/v5"
)

var errRestoreNoOverlap=errors.New("no verifiable overlap in populated backup category")
var errRestoreTooFewAnchors=errors.New("insufficient common anchors in retained overlap")
var errRestorePreflightChanged=errors.New("restore snapshot, target or retention boundary changed; repeat preflight")

type restoreWindowSelection struct{
 FromDate string
 UntilDate string
 SnapshotID string
 TargetIdentity string
 RetentionToken string
}
type restorePGRange struct{
 Kind string `json:"kind"`
 Empty bool `json:"empty"`
 FirstSecond int64 `json:"first_at,omitempty"`
 LastSecond int64 `json:"last_at,omitempty"`
 FirstNative int64 `json:"-"`
 LastNative int64 `json:"-"`
 BackupFirstDay string `json:"backup_first_day,omitempty"`
 BackupLastDay string `json:"backup_last_day,omitempty"`
}
type restorePreflightResult struct{
 Directory string `json:"directory"`
 SnapshotID string `json:"snapshot_id"`
 SourceIdentity string `json:"source_identity"`
 TargetIdentity string `json:"target_identity"`
 SameIdentity bool `json:"same_identity"`
 CoverageStart int64 `json:"coverage_start"`
 DataAsOf int64 `json:"data_as_of"`
 Ranges []restorePGRange `json:"ranges"`
 SuggestedFromDate string `json:"suggested_from_date,omitempty"`
 MaxUntilDate string `json:"max_until_date"`
 RetentionToken string `json:"retention_token"`
 ObservedAt int64 `json:"observed_at"`
}
func parseRestoreDate(raw string)(int64,error){
 d,e:=time.ParseInLocation(time.DateOnly,raw,tz)
 if e!=nil||d.Format(time.DateOnly)!=raw{return 0,errRestoreTrustInvalid}
 return d.Unix(),nil
}
func readRestorePGRanges(ctx context.Context,source Source)([]restorePGRange,error){
 ctx,cancel:=context.WithTimeout(ctx,60*time.Second);defer cancel()
 conn,e:=source.connect(ctx);if e!=nil{return nil,&restorePrepareFailure{stage:"restore_retention",cause:errRestoreTargetConnection}}
 defer conn.Close(context.Background())
 tx,e:=conn.BeginTx(ctx,pgx.TxOptions{IsoLevel:pgx.RepeatableRead,AccessMode:pgx.ReadOnly})
 if e!=nil{return nil,&restorePrepareFailure{stage:"restore_retention",cause:sourceReadFailure(ctx,"retention begin",e)}}
 defer func(){c,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel();_ = tx.Rollback(c)}()
 out:=[]restorePGRange{}
 for i,kind:=range kinds{
  reportQueryPhase(ctx,"restore_retention",i,len(kinds))
  spec:=specs[kind]
  r:=restorePGRange{Kind:kind}
  where:=" WHERE "+spec.Stamp+" > 0"
  if kind=="common"{where+=" AND type<>7"}
  // ORDER BY ... LIMIT 1 can use the source time index. Never COUNT or
  // query payloads, and keep the standard statement timeout.
  base:="SELECT "+spec.Stamp+" FROM public."+spec.Table+where
  e=tx.QueryRow(ctx,base+" ORDER BY "+spec.Stamp+" ASC,id ASC LIMIT 1").Scan(&r.FirstNative)
  if errors.Is(e,pgx.ErrNoRows){r.Empty=true;out=append(out,r);continue}
  if e!=nil{return nil,&restorePrepareFailure{stage:"restore_retention",kind:kind,cause:sourceReadFailure(ctx,"retention earliest",e)}}
  e=tx.QueryRow(ctx,base+" ORDER BY "+spec.Stamp+" DESC,id DESC LIMIT 1").Scan(&r.LastNative)
  if e!=nil{return nil,&restorePrepareFailure{stage:"restore_retention",kind:kind,cause:sourceReadFailure(ctx,"retention latest",e)}}
  r.FirstSecond=r.FirstNative/spec.Scale
  r.LastSecond=r.LastNative/spec.Scale
  // Exclude a partial millisecond drawing second at the lower boundary.
  if r.FirstNative%spec.Scale!=0{r.FirstSecond++}
  if r.FirstNative<=0||r.LastNative<r.FirstNative{return nil,&restorePrepareFailure{stage:"restore_retention",kind:kind,cause:errRestoreNoOverlap}}
  out=append(out,r)
 }
 if e=tx.Commit(ctx);e!=nil{return nil,&restorePrepareFailure{stage:"restore_retention",cause:sourceReadFailure(ctx,"retention commit",e)}}
 reportQueryPhase(ctx,"restore_retention",len(kinds),len(kinds))
 return out,nil
}
// Bind the preflight to the selected snapshot/target and observed calendar
// retention boundaries. New writes do not invalidate a preflight; losing
// an entire earliest day (or an empty/nonempty transition) does.
func restoreRetentionToken(snapshotID,target string,ranges []restorePGRange)string{
 parts:=[]string{snapshotID,target}
 for _,r:=range ranges{
  first:="empty";if !r.Empty{first=day(r.FirstNative/specs[r.Kind].Scale)}
  parts=append(parts,r.Kind,first)
 }
 raw,_:=json.Marshal(parts);return hex.EncodeToString(sha256Bytes(raw))
}
func restorePreflightView(root string,m Manifest,original,target string,ranges []restorePGRange)restorePreflightResult{
 out:=restorePreflightResult{Directory:root,SnapshotID:m.ID,SourceIdentity:original,TargetIdentity:target,SameIdentity:original==target,CoverageStart:m.CoverageStart,DataAsOf:m.DataAsOf,Ranges:append([]restorePGRange(nil),ranges...),MaxUntilDate:day(m.DataAsOf),RetentionToken:restoreRetentionToken(m.ID,target,ranges),ObservedAt:time.Now().Unix()}
 start:=day(m.CoverageStart)
 if m.CoverageStart!=todayStart(time.Unix(m.CoverageStart,0)){start=day(m.CoverageStart+86400)}
 for i:=range out.Ranges{
  r:=&out.Ranges[i]
  for _,f:=range m.Files{
   k,d,ok:=pathKindDay(f.Path);if !ok||k!=r.Kind||f.Rows==0||d<day(m.CoverageStart)||d>day(m.DataAsOf-1){continue}
   if r.BackupFirstDay==""||d<r.BackupFirstDay{r.BackupFirstDay=d}
   if d>r.BackupLastDay{r.BackupLastDay=d}
  }
  if r.Kind=="common"&&!r.Empty&&r.FirstSecond<m.DataAsOf&&day(r.FirstNative/specs[r.Kind].Scale)>start{start=day(r.FirstNative/specs[r.Kind].Scale)}
 }
 if start<out.MaxUntilDate{out.SuggestedFromDate=start}
 return out
}
func inspectStagedRestore(ctx context.Context,root string,source Source,expected,snapshotID string)(restorePreflightResult,error){
 var out restorePreflightResult
 unlock,e:=lockRoot(root);if e!=nil{return out,e};defer unlock()
 raw,e:=readSmallBackupFile(filepath.Join(root,restorePendingFile),maxBackupManifestSize)
 var result restoreResult
 if e!=nil||json.Unmarshal(raw,&result)!=nil||result.Prepared||result.Directory!=root||result.SourceIdentity!=expected||result.SnapshotID!=snapshotID{return out,errRestorePreflightChanged}
 bound,e:=readBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"));if e!=nil||bound!=expected{return out,errRestorePreflightChanged}
 if e=validateSourceSite(root,source.LocalSite);e!=nil{return out,e}
 reportQueryPhase(ctx,"restore_manifest",0,0)
 store,e:=NewStore(root,128,0);if e!=nil{return out,e}
 m:=store.Current();if m.ID!=snapshotID{return out,errRestorePreflightChanged}
 if e=validateRestoreProgress(m);e!=nil{return out,e}
 if e=validateBootstrapStartup(root,m);e!=nil{return out,e}
 target,e:=source.Identity();if e!=nil{return out,e}
 reportQueryPhase(ctx,"restore_inventory",0,0)
 if e=inventoryForBootstrap(ctx,source);e!=nil{return out,&restorePrepareFailure{stage:"restore_inventory",cause:e}}
 ranges,e:=readRestorePGRanges(ctx,source);if e!=nil{return out,e}
 return restorePreflightView(root,m,expected,target,ranges),nil
}
func(s *Server) startRestorePreflight(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 var body struct{
  Directory string `json:"directory"`
  ExpectedSource string `json:"expected_source"`
  SnapshotID string `json:"snapshot_id"`
 }
 if decode(w,r,&body)!=nil||!restoreDirName.MatchString(body.Directory)||!validBackupDigest(body.ExpectedSource)||!validBackupSnapshotID(body.SnapshotID){fail(w,400,"INVALID_BACKUP_REQUEST");return}
 st:=s.syncer.Status()
 if s.opt.Mode!="mirror"||!st.Paused||st.Running||st.Checkpoint!=nil||s.activationBlocked(){fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 dir,e:=s.restoreParent();if e!=nil{fail(w,507,"BACKUP_DISK_BUDGET");return}
 root:=filepath.Join(dir,body.Directory)
 real,e:=filepath.EvalSymlinks(root);if e!=nil||real!=root{fail(w,400,"INVALID_BACKUP_REQUEST");return}
 job,e:=s.jobs.Start(s.jobContext,fmt.Sprintf("restore-preflight:%s:%s",root,body.SnapshotID),"backup-preflight",s.store.Current().ID,10*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  release,e:=s.restoreAdmission();if e!=nil{return nil,e};defer release()
  out,e:=inspectStagedRestore(ctx,root,s.opt.Source,body.ExpectedSource,body.SnapshotID);if e!=nil{return nil,e}
  return json.Marshal(out)
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,job)
}
