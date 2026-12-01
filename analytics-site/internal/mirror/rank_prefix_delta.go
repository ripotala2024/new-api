package mirror

import(
 "context"
 "crypto/sha256"
 "database/sql"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "time"
)
var errRankPrefixBudget=errors.New("rank prefix cache budget exceeded")
type rankPrefixEntry struct{
 root string
 files map[string]rankStageFile
 bytes int64
}
type rankPrefixCache struct{
 key string
 entries map[string]rankPrefixEntry
 bytes,limit int64
}
// Require all historical input to be immutable full-day derived states.
// The trailing partial day is the only nonfingerprinted input admitted.
// Historical missing-state fallback and partial leading days use the old path.
func rankDeltaPrefixKey(m Manifest,q Query,chunks []rankInputChunk,dims []string,scope rankScope,buckets int)string{
 midnight:=todayStart(time.Unix(q.End,0))
 if q.Start!=todayStart(time.Unix(q.Start,0))||q.Start>=midnight||q.End<=midnight{return ""}
 facts,valid:=map[string]bool{},map[string]bool{}
 left,right:=day(q.Start),day(midnight)
 for _,f:=range m.Files{
  k,d,ok:=pathKindDay(f.Path);if !ok||d<left||d>=right{continue}
  if k=="common"{facts[d]=true}else if k=="rank-state"{current:=currentDerivedFile(k,f.Path);if old,seen:=valid[d];seen{valid[d]=old&&current}else{valid[d]=current}}
 }
 for d:=range facts{if !valid[d]{return ""}}
 stable:=[]string{}
 for _,c:=range chunks{if c.fingerprint!=""{stable=append(stable,c.fingerprint)}}
 if len(stable)==0{return ""}
 prefix:=q;prefix.End=midnight;prefix.Preset=""
 prefix=adminCacheQuery(m,prefix,bundleWarmShape)
 raw,e:=json.Marshal(struct{Query Query;Dims []string;Scope rankScope;Buckets int;Stable []string}{prefix,dims,scope,buckets,stable})
 if e!=nil{return ""}
 h:=sha256.Sum256(raw);return hex.EncodeToString(h[:])
}
func(s *Store) clearRankPrefix()error{
 if s.rankPrefix==nil{return nil}
 for _,entry:=range s.rankPrefix.entries{if e:=os.RemoveAll(entry.root);e!=nil{return e}}
 s.rankPrefix=nil;return nil
}
func(e rankPrefixEntry)valid(dims []string)bool{
 for _,dim:=range dims{
  f,ok:=e.files[dim];if !ok{return false}
  v,err:=os.Lstat(f.path)
  if err!=nil||!v.Mode().IsRegular()||v.Size()!=f.size||!v.ModTime().Equal(f.modified){return false}
 }
 return true
}
func rankDeltaInput(paths []string)string{
 if len(paths)==0{return "SELECT "+adminRankColumns+" FROM ("+adminRankStateSelect("("+emptyRelation()+")","",false)+")"}
 return "SELECT "+adminRankColumns+" FROM read_parquet(["+strings.Join(paths,",")+"])"
}
func rankDeltaCandidate(dim string)string{return "rank_candidate_"+strings.ReplaceAll(dim,"-","_")}
func rankDeltaOld(dim string)string{return "rank_old_delta_"+strings.ReplaceAll(dim,"-","_")}
func rankDeltaPrepare(ctx context.Context,db *sql.DB,input,pred string,start int64,dims []string,scope rankScope,n,b int,affected bool)error{
 where:=bucketPredicate("request_key",n,b)
 if affected{where+=" AND request_key IN (SELECT request_key FROM rank_delta_keys)"}
 stmt:="CREATE TEMP TABLE rank_base AS SELECT "+adminRankColumns+",("+pred+") AS rank_match FROM (SELECT *,"+strconv.FormatInt(start,10)+" AS created_at,2 AS type FROM ("+input+") WHERE "+where+")"
 if _,e:=db.ExecContext(ctx,stmt);e!=nil{return e}
 if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE rank_requests AS SELECT request_key,bool_or(has_success) AS success_by_end,coalesce(sum(local_errors) FILTER(WHERE rank_match),0) AS error_attempts FROM rank_base GROUP BY request_key HAVING bool_or(rank_match)");e!=nil{return e}
 for _,dim:=range dims{if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE "+rankDeltaCandidate(dim)+" AS "+rankBucketScopedSQL(dim,scope));e!=nil{return e}}
 return nil
}
func rankDeltaDrop(ctx context.Context,db *sql.DB,dims []string)error{
 for _,table:=range []string{"rank_base","rank_requests"}{if _,e:=db.ExecContext(ctx,"DROP TABLE IF EXISTS "+table);e!=nil{return e}}
 for _,dim:=range dims{if _,e:=db.ExecContext(ctx,"DROP TABLE IF EXISTS "+rankDeltaCandidate(dim));e!=nil{return e}}
 return nil
}
func(s *Store) cacheRankPrefixBucket(ctx context.Context,db *sql.DB,c *rankPrefixCache,key string,dims []string)(entry rankPrefixEntry,err error){
 root:=filepath.Join(s.workRoot(),"rank-work")
 if e:=checkFree(s.workRoot());e!=nil{return entry,e}
 if e:=os.MkdirAll(root,0700);e!=nil{return entry,e}
 dir,e:=os.MkdirTemp(root,"query-rank-prefix-");if e!=nil{return entry,e}
 keep:=false;defer func(){if !keep{_ = os.RemoveAll(dir)}}()
 entry=rankPrefixEntry{root:dir,files:map[string]rankStageFile{}}
 for _,dim:=range dims{
  path:=filepath.Join(dir,dim+".parquet")
  if _,e=db.ExecContext(ctx,"COPY (SELECT * FROM "+rankDeltaCandidate(dim)+") TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)");e!=nil{return entry,e}
  info,e:=os.Lstat(path);if e!=nil{return entry,e}
  if !info.Mode().IsRegular()||info.Size()>c.limit-c.bytes-entry.bytes{return entry,errRankPrefixBudget}
  entry.files[dim]=rankStageFile{path,info.Size(),info.ModTime()};entry.bytes+=info.Size()
 }
 if e=ctx.Err();e!=nil{return entry,e}
 c.entries[key]=entry;c.bytes+=entry.bytes;keep=true
 return entry,nil
}
func rankDeltaNegative()string{
 fields:=strings.Split(rankIntegers+",original_quota,latency_sum,latency_count,"+cacheUsageColumns,",")
 out:=[]string{}
 for _,k:=range fields{out=append(out,"-"+k+" AS "+k)}
 return strings.Join(out,",")
}
// Baseline + combined affected requests - historical affected requests.
// Every occurrence of an affected request (including nonmatching rows that
// decide its retry outcome) is retained. The old and new contributions are
// calculated by the exact same ranking SQL, not by summing daily Top-N.
func(s *Store) runRankPrefixDelta(ctx context.Context,db *sql.DB,c *rankPrefixCache,history,edge []string,pred string,start int64,dims []string,scope rankScope,n,b int)(bool,error){
 key:=fmt.Sprintf("%d/%d",n,b)
 historySQL,edgeSQL:=rankDeltaInput(history),rankDeltaInput(edge)
 entry,hit:=c.entries[key]
 if hit&&!entry.valid(dims){
  if e:=os.RemoveAll(entry.root);e!=nil{return false,e}
  c.bytes-=entry.bytes;delete(c.entries,key);hit=false
 }
 if !hit{
  if c.bytes>=c.limit{return false,errRankPrefixBudget}
  if e:=rankDeltaPrepare(ctx,db,historySQL,pred,start,dims,scope,n,b,false);e!=nil{return false,e}
  var e error
  entry,e=s.cacheRankPrefixBucket(ctx,db,c,key,dims);if e!=nil{return false,e}
  if e=rankDeltaDrop(ctx,db,dims);e!=nil{return false,e}
 }
 if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE rank_delta_keys AS SELECT DISTINCT request_key FROM ("+edgeSQL+") WHERE "+bucketPredicate("request_key",n,b));e!=nil{return hit,e}
 var affected int64
 if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM rank_delta_keys").Scan(&affected);e!=nil{return hit,e}
 if affected>0{
  if e:=rankDeltaPrepare(ctx,db,historySQL,pred,start,dims,scope,n,b,true);e!=nil{return hit,e}
  for _,dim:=range dims{if _,e:=db.ExecContext(ctx,"ALTER TABLE "+rankDeltaCandidate(dim)+" RENAME TO "+rankDeltaOld(dim));e!=nil{return hit,e}}
  if e:=rankDeltaDrop(ctx,db,dims);e!=nil{return hit,e}
  if e:=rankDeltaPrepare(ctx,db,historySQL+" UNION ALL "+edgeSQL,pred,start,dims,scope,n,b,true);e!=nil{return hit,e}
 }
 tx,e:=db.BeginTx(ctx,nil);if e!=nil{return hit,e}
 defer tx.Rollback()
 for _,dim:=range dims{
  stmt:="INSERT INTO "+rankPartial(dim)+" SELECT * FROM read_parquet("+quote(entry.files[dim].path)+")"
  if affected>0{stmt+=" UNION ALL SELECT * REPLACE ("+rankDeltaNegative()+") FROM "+rankDeltaOld(dim)+" UNION ALL SELECT * FROM "+rankDeltaCandidate(dim)}
  if _,e=tx.ExecContext(ctx,stmt);e!=nil{return hit,e}
 }
 if e=tx.Commit();e!=nil{return hit,fmt.Errorf("%w: %v",errRankCommit,e)}
 return hit,nil
}
