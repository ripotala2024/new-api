package mirror

import(
 "context"
 "database/sql"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sort"
)

var errOverviewIndexBudget=errors.New("overview request index exceeds scratch budget")
const overviewIndexMaxBytes int64=256*1024*1024
type overviewRequestIndex struct{
 key string
 root string
 file rankStageFile
 counts map[overviewRequestMetric]int64
}
type overviewRequestMetric struct{tag int;code int64}

// One exact membership row per request / metric. The tag distinguishes
// total, failed, and each original error code (including code zero).
const overviewMembershipSQL="SELECT DISTINCT request_key,tag,code FROM (SELECT request_key,0 AS tag,0 AS code FROM overview_window WHERE type IN(2,5) UNION ALL SELECT request_key,1 AS tag,0 AS code FROM overview_window WHERE type=5 UNION ALL SELECT request_key,2 AS tag,status_code AS code FROM overview_window WHERE type=5 AND status_code IS NOT NULL)"
func readOverviewMembershipCounts(ctx context.Context,db *sql.DB,relation string)(map[overviewRequestMetric]int64,error){
 rows,e:=db.QueryContext(ctx,"SELECT tag,code,count(*) FROM ("+relation+") GROUP BY tag,code");if e!=nil{return nil,e};defer rows.Close()
 counts:=map[overviewRequestMetric]int64{}
 for rows.Next(){
  var key overviewRequestMetric;var n int64
  if e=rows.Scan(&key.tag,&key.code,&n);e!=nil{return nil,e}
  if key.tag<0||key.tag>2||n<0||len(counts)>=10002{return nil,errOverviewIndexBudget}
  counts[key]=n
 }
 return counts,rows.Err()
}
func overviewMembershipResult(a,b map[overviewRequestMetric]int64)(Record,error){
 counts:=map[overviewRequestMetric]int64{}
 for _,part:=range []map[overviewRequestMetric]int64{a,b}{for k,n:=range part{total,ok:=overviewAdd(counts[k],n);if !ok{return nil,errOverviewIndexBudget};counts[k]=total}}
 out:=Record{"total":counts[overviewRequestMetric{tag:0}],"failed_count":counts[overviewRequestMetric{tag:1}]}
 codes:=[]Record{}
 for k,n:=range counts{if k.tag==2{codes=append(codes,Record{"code":k.code,"count":n})}}
 sort.Slice(codes,func(i,j int)bool{a,b:=intValue(codes[i]["count"]),intValue(codes[j]["count"]);if a==b{return intValue(codes[i]["code"])<intValue(codes[j]["code"])};return a>b})
 if len(codes)>5{codes=codes[:5]};out["error_codes"]=codes
 return out,nil
}
func(s *Store) clearOverviewIndex()error{
 if s.overviewIndex==nil{return nil}
 if e:=os.RemoveAll(s.overviewIndex.root);e!=nil{return e}
 s.overviewIndex=nil;return nil
}
func(i *overviewRequestIndex)valid()bool{
 if i==nil{return false}
 v,e:=os.Lstat(i.file.path)
 return e==nil&&v.Mode().IsRegular()&&v.Size()==i.file.size&&v.ModTime().Equal(i.file.modified)
}
func(s *Store) overviewRequestDelta(ctx context.Context,m Manifest,prefix,edge Query)(out Record,err error){
 // The gate protects a single process-local stable-prefix index.
 // Redis only holds small final metrics; membership keys stay on disk.
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  key:=(&ResultCache{prefix:"overview-request-index:"}).key(adminCacheQuery(m,prefix,overviewPrefixShape),"membership-v1")
  totalMB,e:=effectiveSpillWithReserve(s.workRoot(),s.Budget().SpillMB,s.reservedSpillMB);if e!=nil{return e}
  available:=int64(totalMB)*1000000
  for _,entry:=range s.rankStage{available-=entry.bytes}
  if s.rankPrefix!=nil{available-=s.rankPrefix.bytes}
  capBytes:=min(overviewIndexMaxBytes,available/4)
  if capBytes<=0||available-capBytes<128000000{return errOverviewIndexBudget}
  if _,e=db.ExecContext(ctx,fmt.Sprintf("SET max_temp_directory_size='%dMB'",(available-capBytes)/1000000));e!=nil{return e}
  if s.overviewIndex==nil||s.overviewIndex.key!=key||!s.overviewIndex.valid()||s.overviewIndex.file.size>capBytes{
   if e=s.clearOverviewIndex();e!=nil{return e}
   if e=checkFree(s.workRoot());e!=nil{return e}
   if e=s.prepareOverview(ctx,db,m,prefix);e!=nil{return e}
   root:=filepath.Join(s.workRoot(),"rank-work");if e=os.MkdirAll(root,0700);e!=nil{return e}
   dir,e:=os.MkdirTemp(root,"query-overview-");if e!=nil{return e}
   kept:=false;defer func(){if !kept{_ = os.RemoveAll(dir)}}()
   path:=filepath.Join(dir,"membership.parquet")
   if _,e=db.ExecContext(ctx,"COPY ("+overviewMembershipSQL+" ORDER BY request_key,tag,code) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD, ROW_GROUP_SIZE 16384)");e!=nil{return e}
   info,e:=os.Lstat(path);if e!=nil{return e}
   if !info.Mode().IsRegular()||info.Size()>capBytes{return errOverviewIndexBudget}
   counts,e:=readOverviewMembershipCounts(ctx,db,"SELECT request_key,tag,code FROM read_parquet("+quote(path)+")");if e!=nil{return e}
   if _,e=db.ExecContext(ctx,"DROP VIEW overview_window");e!=nil{return e}
   if _,e=db.ExecContext(ctx,"DROP TABLE overview_edges");e!=nil{return e}
   if e=ctx.Err();e!=nil{return e}
   s.overviewIndex=&overviewRequestIndex{key:key,root:dir,file:rankStageFile{path,info.Size(),info.ModTime()},counts:counts};kept=true
  }
  if e=s.prepareOverview(ctx,db,m,edge);e!=nil{return e}
  // Exact set union: count only edge membership not present in the prefix.
  // An old failed request becoming successful does not erase its historical
  // failed-count membership, matching the existing overview contract.
  reportQueryPhase(ctx,"requests",0,0)
  relation:="SELECT e.* FROM ("+overviewMembershipSQL+") e ANTI JOIN read_parquet("+quote(s.overviewIndex.file.path)+") h USING(request_key,tag,code)"
  extra,e:=readOverviewMembershipCounts(ctx,db,relation);if e!=nil{return e}
  out,e=overviewMembershipResult(s.overviewIndex.counts,extra);return e
 })
 return out,err
}
