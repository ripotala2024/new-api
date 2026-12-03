package mirror

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/limits"
)

type consistencyDay struct {
 Date string `json:"date"`
 Kind string `json:"kind"`
 Covered bool `json:"covered"`
 PGRows int64 `json:"pg_rows"`
 LocalRows int64 `json:"local_rows"`
 Missing int64 `json:"missing"`
 LocalOnly int64 `json:"local_only"`
 Changed int64 `json:"changed"`
 PGDuplicates int64 `json:"pg_duplicates"`
 SourceDigest string `json:"source_digest"`
}
func(d consistencyDay) matches()bool{return d.Covered&&d.Missing==0&&d.LocalOnly==0&&d.Changed==0&&d.PGDuplicates==0&&d.PGRows==d.LocalRows}
type consistencyReport struct{
 AuditID string `json:"audit_id,omitempty"`
 Resumed bool `json:"resumed,omitempty"`
 SnapshotID string `json:"snapshot_id"`
 SourceIdentity string `json:"source_identity,omitempty"`
 FromDate string `json:"from_date"`
 ToDate string `json:"to_date"`
 StartedAt int64 `json:"started_at"`
 FinishedAt int64 `json:"finished_at"`
 MatchedDays int `json:"matched_days"`
 TotalDays int `json:"total_days"`
 AllMatched bool `json:"all_matched"`
 Days []consistencyDay `json:"days"`
}

// The comparison uses logical latest identities, never physical Parquet
// row counts. The source is normalized with the same contract as sync.
// No identities or content are returned in the report.
func compareConsistencyDay(ctx context.Context,db *sql.DB,local string,d *consistencyDay)error{
 if e:=db.QueryRowContext(ctx,"SELECT count(*)-count(DISTINCT (site,source_id)) FROM consistency_pg").Scan(&d.PGDuplicates);e!=nil{return e}
 pg:="(SELECT site,source_id,row_hash FROM consistency_pg QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY id DESC)=1)"
 statement:="SELECT count(p.source_id),count(l.source_id),count(*) FILTER(WHERE p.source_id IS NOT NULL AND l.source_id IS NULL),count(*) FILTER(WHERE p.source_id IS NULL AND l.source_id IS NOT NULL),count(*) FILTER(WHERE p.source_id IS NOT NULL AND l.source_id IS NOT NULL AND p.row_hash IS DISTINCT FROM l.row_hash) FROM "+pg+" p FULL OUTER JOIN "+local+" l USING(site,source_id)"
 return db.QueryRowContext(ctx,statement).Scan(&d.PGRows,&d.LocalRows,&d.Missing,&d.LocalOnly,&d.Changed)
}
func(s *Store) auditDataConsistency(ctx context.Context,m Manifest,source bulkSource,from,to int64,pacer *limits.Limiter)(consistencyReport,error){
 return s.auditDataConsistencyResume(ctx,m,source,from,to,pacer,nil,nil)
}
func(s *Store) auditDataConsistencyResume(ctx context.Context,m Manifest,source bulkSource,from,to int64,pacer *limits.Limiter,previous *consistencyReport,save func(consistencyReport)error)(out consistencyReport,err error){
 if m.ID==""||m.Bulk!=nil||!validBulkRange(from,to)||from!=todayStart(time.Unix(from,0))||to!=todayStart(time.Unix(to,0))||to>todayStart(time.Now()){return out,errors.New("invalid consistency audit window")}
 if e:=inventoryForBootstrap(ctx,source);e!=nil{return out,e}
 out=consistencyReport{SnapshotID:m.ID,FromDate:day(from),ToDate:day(to),StartedAt:time.Now().Unix(),TotalDays:int((to-from)/86400),Days:[]consistencyDay{}}
 if previous!=nil{
  out=*previous;out.Days=append([]consistencyDay(nil),previous.Days...);out.MatchedDays=0;out.AllMatched=false;out.FinishedAt=0
 }
 total:=out.TotalDays*len(kinds)
 done:=0
 for left:=from;left<to;left+=86400{
  right:=left+86400
  all:=true
  for _,kind:=range kinds{
   if e:=ctx.Err();e!=nil{return consistencyReport{},e}
   if done<len(out.Days){all=all&&out.Days[done].matches();done++;continue}
   reportQueryPhase(ctx,"consistency",done,total)
   d:=consistencyDay{Date:day(left),Kind:kind,Covered:left>=m.CoverageStart&&right<=m.DataAsOf}
   // One day/category per engine admission. Narrow identity/hash staging
   // is bounded by DuckDB memory/spill policy, not an unbounded Go map.
   e:=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
    if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE consistency_pg (id BIGINT,site VARCHAR,source_id BIGINT,row_hash VARCHAR)");e!=nil{return e}
    digest,e:=readConsistencySource(ctx,source,kind,left,right,pacer,func(rows []Row)error{
     if e:=checkFree(s.Root);e!=nil{return e}
     tx,e:=db.BeginTx(ctx,nil);if e!=nil{return e};defer tx.Rollback()
     stmt,e:=tx.PrepareContext(ctx,"INSERT INTO consistency_pg VALUES (?,?,?,?)");if e!=nil{return e}
     for _,row:=range rows{if _,e=stmt.ExecContext(ctx,row.ID,row.Site,row.SourceID,row.RowHash);e!=nil{stmt.Close();return e}}
     if e=stmt.Close();e!=nil{return e};return tx.Commit()
    })
    if e!=nil{return e};d.SourceDigest=digest
    base:=s.projectedRelation(m,kind,left,right,false,1,0,"site,source_id,row_hash,created_at")
    local:=fmt.Sprintf("(SELECT site,source_id,row_hash FROM %s WHERE created_at >= %d AND created_at < %d)",base,left,right)
    return compareConsistencyDay(ctx,db,local,&d)
   })
   if e!=nil{return consistencyReport{},fmt.Errorf("consistency %s %s: %w",d.Date,kind,e)}
   out.Days=append(out.Days,d);done++
   all=all&&d.matches()
   if save!=nil{if e:=save(out);e!=nil{return consistencyReport{},e}}
  }
  if all{out.MatchedDays++}
 }
 reportQueryPhase(ctx,"consistency",total,total)
 out.AllMatched=out.MatchedDays==out.TotalDays;out.FinishedAt=time.Now().Unix()
 if save!=nil{if e:=save(out);e!=nil{return consistencyReport{},e}}
 return out,nil
}
func(s *Server) startDataConsistencyAudit(w http.ResponseWriter,r *http.Request){
 if s.opt.Mode!="mirror"{fail(w,409,"DEMO_HAS_NO_PG_SYNC");return}
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
 var body struct{
  FromDate string `json:"from_date"`
  ToDate string `json:"to_date"`
  QuietConfirmed bool `json:"quiet_confirmed"`
  ResumeID string `json:"resume_id,omitempty"`
 }
 if decode(w,r,&body)!=nil||!body.QuietConfirmed{fail(w,400,"INVALID_QUERY_JOB");return}
 from,e1:=time.ParseInLocation(time.DateOnly,body.FromDate,tz)
 to,e2:=time.ParseInLocation(time.DateOnly,body.ToDate,tz)
 if e1!=nil||e2!=nil||from.Format(time.DateOnly)!=body.FromDate||to.Format(time.DateOnly)!=body.ToDate||!validBulkRange(from.Unix(),to.Unix())||to.Unix()>todayStart(time.Now()){fail(w,400,"INVALID_BULK_DATE_RANGE");return}
 m:=s.store.Current();st:=s.syncer.Status()
 if m.ID==""||!st.Paused||st.Running||m.Bulk!=nil||st.PGMaintenanceHold{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 key:=fmt.Sprintf("consistency:%s:%d:%d",m.ID,from.Unix(),to.Unix())
 job,e:=s.jobs.Start(s.jobContext,key,"data-consistency",m.ID,2*time.Hour,func(ctx context.Context)(json.RawMessage,error){
  s.syncer.mu.Lock()
  if !s.syncer.status.Paused||s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.syncer.activationPending||s.store.Current().ID!=m.ID||s.store.Current().Bulk!=nil{s.syncer.mu.Unlock();return nil,errBulkBusy}
  s.syncer.status.Running=true;s.syncer.identityChecking=true
  cfg,source:=s.syncer.cfg,s.syncer.Source
  s.syncer.mu.Unlock()
  defer func(){s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.identityChecking=false;s.syncer.mu.Unlock()}()
  pacer,e:=limits.New(int64(cfg.IOBytesPerSecond),int64(cfg.IOOpsPerSecond));if e!=nil{return nil,e}
  identity,e:=source.Identity();if e!=nil{return nil,e}
  checkpoint,e:=s.store.beginConsistencyCheckpoint(m,identity,source.IncludeText,body.FromDate,body.ToDate,body.ResumeID)
  if e!=nil{return nil,e}
  save:=func(report consistencyReport)error{
   checkpoint.Report=report
   checkpoint.Updated=time.Now().Unix()
   return s.store.saveConsistencyCheckpoint(checkpoint)
  }
  out,e:=s.store.auditDataConsistencyResume(ctx,m,source,from.Unix(),to.Unix(),pacer,&checkpoint.Report,save);if e!=nil{return nil,e}
  return json.Marshal(out)
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,job)
}

func readConsistencySource(ctx context.Context,source bulkSource,kind string,left,right int64,pacer *limits.Limiter,emit func([]Row)error)(string,error){
 scale:=specs[kind].Scale;cursor:=Cursor{Stamp:left*scale};upper:=right*scale
 hash:=sha256.New()
 for {
  if e:=ctx.Err();e!=nil{return "",e}
  p,e:=source.Pull(ctx,kind,"created",cursor,upper,2000);if e!=nil{return "",e}
  if len(p.Positions)!=len(p.Rows){return "",errors.New("source positions unavailable")}
  if p.Exhausted{if p.Next!=(Cursor{Stamp:upper}){return "",errConsistencyChanged}}else if len(p.Rows)==0||p.Next.Stamp<cursor.Stamp||p.Next.Stamp==cursor.Stamp&&p.Next.ID<=cursor.ID||p.Next.Stamp>=upper{return "",errConsistencyChanged}
  if pacer!=nil{if e=paceCatchupSource(ctx,pacer,p.Bytes);e!=nil{return "",e}}
  prev:=cursor
  for i,row:=range p.Rows{
   pos:=p.Positions[i]
   if row.CreatedAt<left||row.CreatedAt>=right||row.ID!=pos.ID||pos.Stamp<left*scale||pos.Stamp>=upper||row.SourceID<=0||row.Site==""||len(row.RowHash)!=64||pos.Stamp<prev.Stamp||pos.Stamp==prev.Stamp&&pos.ID<=prev.ID{return "",errConsistencyChanged}
   raw,e:=json.Marshal([]any{pos.Stamp,row.ID,row.Site,row.SourceID,row.RowHash});if e!=nil{return "",e}
   hash.Write(raw);hash.Write([]byte{'\n'});prev=pos
  }
  if !p.Exhausted&&p.Next!=prev{return "",errConsistencyChanged}
  if len(p.Rows)>0{if e=emit(p.Rows);e!=nil{return "",e}}
  if p.Exhausted{break};cursor=p.Next
 }
 return hex.EncodeToString(hash.Sum(nil)),nil
}
