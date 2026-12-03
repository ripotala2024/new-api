package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "strings"
 "time"

 "github.com/jackc/pgx/v5"
)

// The optional source probe is deliberately bounded. Absence of a matching
// physical PG row is not proof of deletion (an archive may have a new ID).
const selfIdentityProbeLimit = 10000
const selfIdentityProbeBatch = 256

type selfIdentityRef struct {
 ID, SourceID, CreatedAt int64
 Site string
 Type int
}

type selfIdentityDay struct {
 Date string `json:"date"`
 Covered bool `json:"covered"`
 Rows int64 `json:"rows"`
 Unknown int64 `json:"unknown"`
 PGChecked int64 `json:"pg_checked"`
 PGMatched int64 `json:"pg_matched"`
}

type selfIdentityReport struct {
 SnapshotID string `json:"snapshot_id"`
 FromDate string `json:"from_date"`
 ToDate string `json:"to_date"`
 Covered bool `json:"covered"`
 IdentityComplete bool `json:"identity_complete"`
 CutoverReady bool `json:"cutover_ready"`
 CheckPG bool `json:"check_pg"`
 ProbeLimit int `json:"probe_limit"`
 Rows int64 `json:"rows"`
 Unknown int64 `json:"unknown"`
 PGChecked int64 `json:"pg_checked"`
 PGMatched int64 `json:"pg_matched"`
 Days []selfIdentityDay `json:"days"`
}

type selfIdentityChecker func(context.Context, []selfIdentityRef) (int, error)

// Scan latest fact revisions, not the number of physical files or rank groups.
// A known NULL/empty/raw request ID is not an unknown identity. Other users'
// rows matter because the legacy success lookup is global across the window.
func (s *Store) auditSelfIdentity(ctx context.Context, m Manifest, from, to int64, probe selfIdentityChecker) (out selfIdentityReport, err error) {
 if m.ID == "" || m.Bulk != nil || !validBulkRange(from,to) || todayStart(time.Unix(from,0)) != from || todayStart(time.Unix(to,0)) != to {
  return out, errors.New("invalid identity audit window")
 }
 out = selfIdentityReport{SnapshotID:m.ID, FromDate:day(from), ToDate:day(to), Covered:m.CoverageStart>0 && from>=m.CoverageStart && to<=m.DataAsOf, CheckPG:probe!=nil, Days:[]selfIdentityDay{}}
 if probe!=nil { out.ProbeLimit=selfIdentityProbeLimit }
 physical:=map[string]int64{}
 for _,f:=range m.Files {
  k,d,ok:=pathKindDay(f.Path)
  if ok && k=="common" && d>=day(from) && d<=day(to-1) {physical[d]+=f.Rows}
 }
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  totalDays:=int((to-from)/86400)
  for i,left:=0,from;left<to;i,left=i+1,left+86400 {
   if e:=ctx.Err();e!=nil{return e}
   reportQueryPhase(ctx,"self_identity",i,totalDays)
   right:=left+86400
   d:=selfIdentityDay{Date:day(left),Covered:m.CoverageStart>0 && left>=m.CoverageStart && right<=m.DataAsOf}
   if physical[d.Date]>0 {
    parts:=segmentCount(physical[d.Date],32768)
    for bucket:=0;bucket<parts;bucket++ {
     if e:=ctx.Err();e!=nil{return e}
     base:=s.projectedRelation(m,"common",left,right,false,parts,bucket,"id,site,source_id,created_at,type,detail")
     where:=fmt.Sprintf(" WHERE type IN(2,5) AND created_at >= %d AND created_at < %d",left,right)
     var n,unknown int64
     if e:=db.QueryRowContext(ctx,"SELECT count(*),count(*) FILTER(WHERE NOT ("+legacyKnownExpr+")) FROM "+base+where).Scan(&n,&unknown);e!=nil{return e}
     d.Rows+=n;d.Unknown+=unknown
     remaining:=int64(out.ProbeLimit)-out.PGChecked-d.PGChecked
     if probe==nil || unknown==0 || remaining<=0 {continue}
     if remaining>unknown {remaining=unknown}
     stmt:=fmt.Sprintf("SELECT id,source_id,created_at,site,type FROM %s%s AND NOT (%s) LIMIT %d",base,where,legacyKnownExpr,remaining)
     checked,matched,e:=checkUnknownSelfIdentities(ctx,db,stmt,probe)
     if e!=nil{return e}
     d.PGChecked+=checked;d.PGMatched+=matched
    }
   }
   out.Days=append(out.Days,d)
   out.Rows+=d.Rows;out.Unknown+=d.Unknown;out.PGChecked+=d.PGChecked;out.PGMatched+=d.PGMatched
  }
  reportQueryPhase(ctx,"self_identity",totalDays,totalDays)
  return nil
 })
 if err!=nil{return selfIdentityReport{},err}
 out.IdentityComplete=out.Covered && out.Unknown==0
 // This checks provenance and declared coverage only, not PG parity,
 // source retention/deletion, cross-site authorization or cutover readiness.
 return out,nil
}

func checkUnknownSelfIdentities(ctx context.Context, db *sql.DB, stmt string, probe selfIdentityChecker)(checked,matched int64,err error){
 rows,e:=db.QueryContext(ctx,stmt);if e!=nil{return 0,0,e};defer rows.Close()
 batch:=make([]selfIdentityRef,0,selfIdentityProbeBatch)
 flush:=func()error{
  if len(batch)==0{return nil}
  n,e:=probe(ctx,batch);if e!=nil{return e}
  if n<0||n>len(batch){return errors.New("invalid source probe count")}
  checked+=int64(len(batch));matched+=int64(n);batch=batch[:0];return nil
 }
 for rows.Next(){
  var ref selfIdentityRef
  if e=rows.Scan(&ref.ID,&ref.SourceID,&ref.CreatedAt,&ref.Site,&ref.Type);e!=nil{return 0,0,e}
  batch=append(batch,ref)
  if len(batch)==selfIdentityProbeBatch{if e=flush();e!=nil{return 0,0,e}}
 }
 if e=rows.Err();e!=nil{return 0,0,e}
 if e=flush();e!=nil{return 0,0,e}
 return checked,matched,nil
}

// Query only the existing physical primary keys and narrow identity metadata;
// never fetch request IDs or log content. Source.connect enforces read-only
// sessions, statement/lock timeouts and a bounded connection timeout.
func (s Source) probeSelfIdentities(ctx context.Context, conn *pgx.Conn, refs []selfIdentityRef)(int,error){
 ids:=make([]int64,0,len(refs))
 for _,r:=range refs{ids=append(ids,r.ID)}
 rows,e:=conn.Query(ctx,"SELECT id,coalesce(source_id,0),created_at,coalesce(site,''),type FROM public.logs WHERE id=ANY($1::bigint[])",ids)
 if e!=nil{return 0,errors.New("source identity probe failed")}
 defer rows.Close()
 found:=map[int64]selfIdentityRef{}
 for rows.Next(){
  var r selfIdentityRef
  if e=rows.Scan(&r.ID,&r.SourceID,&r.CreatedAt,&r.Site,&r.Type);e!=nil{return 0,errors.New("source identity probe decode failed")}
  r.Site=strings.TrimSpace(r.Site)
  if r.SourceID==0{r.SourceID=r.ID;if r.Site==""{r.Site=s.LocalSite}}
  found[r.ID]=r
 }
 if rows.Err()!=nil{return 0,errors.New("source identity probe read failed")}
 matched:=0
 for _,r:=range refs{if got,ok:=found[r.ID];ok&&got==r{matched++}}
 return matched,nil
}

func (s *Server) startSelfIdentityAudit(w http.ResponseWriter,r *http.Request){
 if s.opt.Mode!="mirror"{fail(w,409,"DEMO_HAS_NO_PG_SYNC");return}
 var body struct{
  FromDate string `json:"from_date"`
  ToDate string `json:"to_date"`
  CheckPG bool `json:"check_pg"`
 }
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 from,e1:=time.ParseInLocation("2006-01-02",body.FromDate,tz)
 to,e2:=time.ParseInLocation("2006-01-02",body.ToDate,tz)
 if e1!=nil||e2!=nil||from.Format("2006-01-02")!=body.FromDate||to.Format("2006-01-02")!=body.ToDate||!validBulkRange(from.Unix(),to.Unix()){
  fail(w,400,"INVALID_BULK_DATE_RANGE");return
 }
 m:=s.store.Current();st:=s.syncer.Status()
 if m.ID==""{fail(w,409,"SNAPSHOT_NOT_READY");return}
 if !st.Paused||st.Running||m.Bulk!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 key:=fmt.Sprintf("self-identity:%s:%d:%d:%t",m.ID,from.Unix(),to.Unix(),body.CheckPG)
 job,e:=s.jobs.StartWaiting(s.jobContext,key,"self-identity",m.ID,10*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  // Reserve the existing maintenance flag; normal sync, bulk import and
  // resume cannot race a long audit. Recheck after waiting in the queue.
  s.syncer.mu.Lock()
  if !s.syncer.status.Paused||s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.store.Current().ID!=m.ID||s.store.Current().Bulk!=nil{
   s.syncer.mu.Unlock();return nil,errBulkBusy
  }
  s.syncer.status.Running=true;s.syncer.identityChecking=true;s.syncer.mu.Unlock()
  defer func(){s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.identityChecking=false;s.syncer.mu.Unlock()}()
  var probe selfIdentityChecker
  var conn *pgx.Conn
  if body.CheckPG{
   source:=s.syncer.Source
   if err:=source.Validate();err!=nil{return nil,err}
   defer func(){if conn!=nil{_ = conn.Close(context.Background())}}()
   probe=func(work context.Context,refs []selfIdentityRef)(int,error){
    if conn==nil{var err error;conn,err=source.connect(work);if err!=nil{return 0,err}}
    return source.probeSelfIdentities(work,conn,refs)
   }
  }
  result,err:=s.store.auditSelfIdentity(ctx,m,from.Unix(),to.Unix(),probe)
  if err!=nil{return nil,err}
  return json.Marshal(result)
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return}
 writeJSON(w,202,job)
}
