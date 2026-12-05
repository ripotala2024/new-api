package mirror

import (
 "context"
 "crypto/rand"
 "database/sql"
 "encoding/hex"
 "errors"
 "fmt"
 "net/http"
 "path/filepath"
 "sort"
 "strings"
 "sync"
 "time"
)

const errorUnknownCode="unknown"
const errorAttributionMaxCells=200000
const errorAttributionMaxDays=31

type errorCodeCount struct {
 Code string `json:"code"`
 Count int64 `json:"count"`
}
type errorCodeBucket struct {
 Stamp int64 `json:"stamp"`
 Code string `json:"code"`
 Count int64 `json:"count"`
}
type errorAttributionView struct {
 ID string `json:"id,omitempty"`
 State string `json:"state"`
 SnapshotID string `json:"snapshot_id,omitempty"`
 Start int64 `json:"start"`
 End int64 `json:"end"`
 BucketSeconds int64 `json:"bucket_seconds"`
 Total int64 `json:"total"`
 Unknown int64 `json:"unknown"`
 MissingFingerprint int64 `json:"missing_fingerprint"`
 Distribution []errorCodeCount `json:"distribution"`
 Buckets []errorCodeBucket `json:"buckets"`
 SlicesDone int `json:"slices_done"`
 SlicesTotal int `json:"slices_total"`
 FinishedAt int64 `json:"finished_at,omitempty"`
 Error string `json:"error,omitempty"`
}

type errorAttributionService struct{
 mu sync.Mutex
 view errorAttributionView
 cancel context.CancelFunc
 done chan struct{}
}

func newErrorAttributionService()*errorAttributionService{
 return &errorAttributionService{view:errorAttributionView{State:"idle",Distribution:[]errorCodeCount{},Buckets:[]errorCodeBucket{}}}
}

func errorAttributionBucket(span int64)int64{
 switch {
 case span<=2*3600:return 60
 case span<=86400:return 300
 case span<=3*86400:return 900
 case span<=7*86400:return 1800
 default:return 3600
 }
}

// Status code is an existing typed archive column. Prefer it when valid,
// falling back only to the explicitly normalized status_code= prefix.
// Missing/invalid codes stay visible as "unknown", never inferred as 503.
const errorAttributionFP="coalesce(TRY(json_extract_string(detail,'$._error_governance_fp_v1')),'')"
const errorAttributionCode="CASE WHEN status_code BETWEEN 100 AND 599 THEN CAST(status_code AS VARCHAR) ELSE coalesce(nullif(regexp_extract("+errorAttributionFP+",'^status_code=([1-5][0-9][0-9]),',1),''),'unknown') END"

// Restrict the overlay to identities that have a revision within the time
// window. The candidate discovery can push the timestamp predicate into
// ordered Parquet files. Select the latest revision BEFORE applying mutable
// type/code/fingerprint predicates, even when a correction moved the event
// within the same day. Neither path contacts PG or creates a second engine.
func(s *Store) errorAttributionRelation(m Manifest,d logDayRange,parts,bucket int)string{
 return s.errorAttributionRelationWithProjection(m,d,parts,bucket,"created_at,type,status_code,detail")
}
// Projection is exclusively composed from fixed server-side column names.
func(s *Store) errorAttributionRelationWithProjection(m Manifest,d logDayRange,parts,bucket int,projection string)string{
 paths:=[]string{}
 for _,f:=range m.Files{
  k,dd,ok:=pathKindDay(f.Path)
  if ok&&k=="common"&&dd>=day(d.start)&&dd<=day(d.end-1){paths=append(paths,quote(filepath.Join(s.Root,f.Path)))}
 }
 if len(paths)==0{return "(SELECT "+projection+" FROM ("+emptyRelation()+"))"}
 files:="read_parquet(["+strings.Join(paths,",")+"])"
 predicate:=bucketPredicate("site,source_id",parts,bucket)
 candidates:=fmt.Sprintf("SELECT DISTINCT site,source_id FROM %s WHERE %s AND created_at >= %d AND created_at < %d",files,predicate,d.start,d.end)
 columns:=strings.Split(projection,",");for i:=range columns{columns[i]="p."+columns[i]}
 return "(SELECT "+strings.Join(columns,",")+" FROM "+files+" p INNER JOIN ("+candidates+") k USING(site,source_id) QUALIFY row_number() OVER(PARTITION BY p.site,p.source_id ORDER BY p.revision DESC,p.id DESC)=1)"
}

type errorAttributionKey struct{ Stamp int64; Code string }
type errorAttributionSlice struct{
 total,missing int64
 buckets map[errorAttributionKey]int64
}

func(s *Store) scanErrorAttributionSlice(ctx context.Context,m Manifest,shard errorLocalShard,step int64)(out errorAttributionSlice,err error){
 out.buckets=map[errorAttributionKey]int64{}
 err=s.readCountSlice(ctx,func(work context.Context,db *sql.DB)error{
  d:=shard.Range
  base:=s.errorAttributionRelation(m,d,shard.Parts,shard.Bucket)
  // One aggregate scan; no per-fingerprint high-cardinality result set.
  q:="SELECT (created_at // ?) * ? AS stamp,"+errorAttributionCode+" AS code,count(*),count(*) FILTER (WHERE "+errorAttributionFP+"='') FROM "+base+" WHERE type=5 AND created_at>=? AND created_at<? GROUP BY stamp,code"
  rows,e:=db.QueryContext(work,q,step,step,d.start,d.end);if e!=nil{return e};defer rows.Close()
  for rows.Next(){
   var k errorAttributionKey;var n,missing int64
   if e=rows.Scan(&k.Stamp,&k.Code,&n,&missing);e!=nil{return e}
   out.total+=n;out.missing+=missing;out.buckets[k]+=n
  }
  return rows.Err()
 })
 return
}

func(s *Store) errorAttributionOverview(ctx context.Context,m Manifest,start,end int64,progress func(int,int))(errorAttributionView,error){
 step:=errorAttributionBucket(end-start)
 out:=errorAttributionView{State:"ready",SnapshotID:m.ID,Start:start,End:end,BucketSeconds:step,Distribution:[]errorCodeCount{},Buckets:[]errorCodeBucket{}}
 shards:=errorLocalShards(m,errorClusterView{Start:start,End:end})
 merged:=map[errorAttributionKey]int64{}
 if progress!=nil{progress(0,len(shards))}
 for i,shard:=range shards{
  if e:=ctx.Err();e!=nil{return out,e}
  slice,e:=s.scanErrorAttributionSlice(ctx,m,shard,step)
  if e!=nil{return out,e}
  out.Total+=slice.total;out.MissingFingerprint+=slice.missing
  for k,n:=range slice.buckets{
   if _,ok:=merged[k];!ok&&len(merged)>=errorAttributionMaxCells{return out,errors.New("ERROR_ATTRIBUTION_TOO_MANY_BUCKETS")}
   merged[k]+=n
  }
  if progress!=nil{progress(i+1,len(shards))}
 }
 counts:=map[string]int64{}
 for k,n:=range merged{
  counts[k.Code]+=n
  out.Buckets=append(out.Buckets,errorCodeBucket{Stamp:k.Stamp,Code:k.Code,Count:n})
 }
 out.Unknown=counts[errorUnknownCode]
 for code,n:=range counts{out.Distribution=append(out.Distribution,errorCodeCount{Code:code,Count:n})}
 sort.Slice(out.Distribution,func(i,j int)bool{a,b:=out.Distribution[i],out.Distribution[j];if a.Count!=b.Count{return a.Count>b.Count};return a.Code<b.Code})
 sort.Slice(out.Buckets,func(i,j int)bool{a,b:=out.Buckets[i],out.Buckets[j];if a.Stamp!=b.Stamp{return a.Stamp<b.Stamp};return a.Code<b.Code})
 out.SlicesDone=len(shards);out.SlicesTotal=len(shards);out.FinishedAt=time.Now().Unix()
 return out,nil
}

func(s *Server) errorAttributionStatus(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 a:=s.errorAttribution
 if a==nil||s.store==nil{writeJSON(w,200,map[string]any{"available":false});return}
 m:=s.store.Current()
 a.mu.Lock();view:=a.view;a.mu.Unlock()
 writeJSON(w,200,map[string]any{"available":true,"coverage_start":m.CoverageStart,"data_as_of":m.DataAsOf,"snapshot_id":m.ID,"view":view})
}

func(s *Server) startErrorAttribution(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 a:=s.errorAttribution
 if a==nil||s.store==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{Start int64 `json:"start"`;End int64 `json:"end"`}
 if decode(w,r,&body)!=nil||!validErrorWindow(body.Start,body.End){fail(w,400,"ERROR_GOVERNANCE_INVALID_WINDOW");return}
 // Pin before reading Current, independently of the cleanup catalog.
 release:=s.store.beginGCScope("")
 m:=s.store.Current()
 if m.ID==""||m.Bulk!=nil||body.Start<m.CoverageStart||body.End>m.DataAsOf{release();fail(w,409,"ERROR_CLUSTER_NOT_COVERED");return}
 a.mu.Lock();defer a.mu.Unlock()
 if a.cancel!=nil{
  if a.view.Start==body.Start&&a.view.End==body.End{release();writeJSON(w,202,a.view);return}
  release();fail(w,409,"ERROR_ATTRIBUTION_BUSY");return
 }
 if a.view.State=="ready"&&a.view.SnapshotID==m.ID&&a.view.Start==body.Start&&a.view.End==body.End{
  release();writeJSON(w,200,a.view);return
 }
 var nonce [16]byte
 if _,e:=rand.Read(nonce[:]);e!=nil{release();fail(w,500,"ERROR_ATTRIBUTION_FAILED");return}
 id:=hex.EncodeToString(nonce[:])
 a.view=errorAttributionView{ID:id,State:"running",SnapshotID:m.ID,Start:body.Start,End:body.End,BucketSeconds:errorAttributionBucket(body.End-body.Start),Distribution:[]errorCodeCount{},Buckets:[]errorCodeBucket{}}
 ctx,cancel:=context.WithTimeout(s.jobContext,10*time.Minute);a.cancel=cancel;a.done=make(chan struct{})
 go func(){
  defer release()
  result,e:=s.store.errorAttributionOverview(ctx,m,body.Start,body.End,func(done,total int){a.mu.Lock();a.view.SlicesDone=done;a.view.SlicesTotal=total;a.mu.Unlock()})
  a.mu.Lock();defer a.mu.Unlock()
  if e!=nil{
   a.view.State="failed";a.view.Error="ERROR_ATTRIBUTION_FAILED"
   if errors.Is(ctx.Err(),context.Canceled){a.view.State="canceled";a.view.Error=""}
   if strings.HasPrefix(e.Error(),"ERROR_"){a.view.Error=e.Error()}
  }else if ctx.Err()!=nil{a.view.State="canceled"}else{result.ID=id;a.view=result}
  a.cancel();a.cancel=nil;close(a.done)
 }()
 writeJSON(w,202,a.view)
}

func(s *Server) cancelErrorAttribution(w http.ResponseWriter,r *http.Request){
 if !s.errorGovernanceAuthenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 a:=s.errorAttribution;if a==nil{fail(w,409,"ERROR_GOVERNANCE_UNAVAILABLE");return}
 var body struct{ID string `json:"id"`}
 if decode(w,r,&body)!=nil{fail(w,400,"ERROR_GOVERNANCE_INVALID_WINDOW");return}
 a.mu.Lock();defer a.mu.Unlock()
 if a.cancel==nil||a.view.ID!=body.ID{fail(w,409,"ERROR_CLUSTER_JOB_CHANGED");return}
 a.cancel();writeJSON(w,200,map[string]bool{"ok":true})
}

func(s *Server) waitErrorAttribution(ctx context.Context)error{
 a:=s.errorAttribution;if a==nil{return nil}
 a.mu.Lock();done:=a.done;a.mu.Unlock()
 if done==nil{return nil}
 select{case <-done:return nil;case <-ctx.Done():return ctx.Err()}
}
