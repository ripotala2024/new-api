package mirror

import (
 "context"
 "database/sql"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "time"
)

const rankTargetRows int64=200000
const rankStageChunkRows int64=800000
const rankCoarseBuckets=8
var errRankScratch=errors.New("ranking scratch disk budget exceeded")
var errRankCommit=errors.New("ranking partial commit failed")
type RankWorkMetrics struct{
 InputEstimate int64 `json:"input_estimate"`
 MemoryMB int `json:"memory_mb"`
 TargetRows int64 `json:"target_rows"`
 CoarseBuckets int `json:"coarse_buckets"`
 Profile string `json:"profile"`
 FailureStage string `json:"failure_stage,omitempty"`
 FailureCode string `json:"failure_code,omitempty"`
 Buckets int `json:"buckets"`
 Completed int `json:"completed"`
 SplitRetries int `json:"split_retries"`
 StagedBytes int64 `json:"staged_bytes"`
 ReusedStageBytes int64 `json:"reused_stage_bytes"`
 ReusedStageChunks int `json:"reused_stage_chunks"`
 ReusedPrefixBuckets int `json:"reused_prefix_buckets"`
 DeltaBuckets int `json:"delta_buckets"`
 DeltaFallbacks int `json:"delta_fallbacks"`
 StageMS int64 `json:"stage_ms"`
 AggregateMS int64 `json:"aggregate_ms"`
 ScratchLimitBytes int64 `json:"scratch_limit_bytes"`
 SpillLimitMB int `json:"spill_limit_mb"`
}
type rankInputChunk struct{sql string;rows int64;fingerprint string}

// Complete days are streamed from the pinned rank-state inventory. A partial
// or missing day is deduplicated by bounded source-identity shards before
// request bucketing (request IDs can change on corrections).
func(s *Store) rankChunks(m Manifest,q Query)(chunks []rankInputChunk,estimate int64){
 return s.rankChunksProfile(m,q,256,rankStageChunkRows,32768)
}
func(s *Store) rankChunksProfile(m Manifest,q Query,maxFiles int,chunkRows,edgeRows int64)(chunks []rankInputChunk,estimate int64){
 facts:=map[string]int64{};states:=map[string][]rankInputChunk{}
 for _,f:=range m.Files{
  k,d,ok:=pathKindDay(f.Path);if !ok||d<day(q.Start)||d>day(q.End-1){continue}
  if k=="common"{facts[d]+=f.Rows}else if k=="rank-state"{states[d]=append(states[d],rankInputChunk{sql:quote(filepath.Join(s.Root,f.Path)),rows:f.Rows,fingerprint:f.SHA256})}
 }
 dates:=[]string{};for d:=range facts{dates=append(dates,d)};sort.Strings(dates)
 paths:=[]string{};fingerprints:=[]string{};var count int64
 flush:=func(){if len(paths)==0{return};chunks=append(chunks,rankInputChunk{sql:"SELECT "+adminRankColumns+" FROM read_parquet(["+strings.Join(paths,",")+"],union_by_name=true)",rows:count,fingerprint:rankStageFingerprint(m,paths,fingerprints)});estimate+=count;paths=nil;fingerprints=nil;count=0}
 for _,d:=range dates{
  dt,e:=time.ParseInLocation("2006-01-02",d,tz);if e!=nil{continue}
  left,right:=dt.Unix(),dt.Unix()+86400
  if q.Start<=left&&q.End>=right&&hasCurrentDerivedDay(m,"rank-state",d){
   sort.Slice(states[d],func(i,j int)bool{return states[d][i].sql<states[d][j].sql})
   for _,p:=range states[d]{if len(paths)>=maxFiles||count+p.rows>chunkRows{flush()};paths=append(paths,p.sql);fingerprints=append(fingerprints,p.fingerprint);count+=p.rows}
   flush() // isolate each historical day for precise invalidation
   continue
  }
  if left<q.Start{left=q.Start};if right>q.End{right=q.End}
  parts:=segmentCount(facts[d],edgeRows)
  for b:=0;b<parts;b++{
   base:=s.projectedRelation(m,"common",left,right,false,parts,b,rankProjection+",detail")
   chunks=append(chunks,rankInputChunk{sql:"SELECT "+adminRankColumns+" FROM ("+adminRankStateSelect(base,fmt.Sprintf(" AND created_at >= %d AND created_at < %d",left,right),false)+")",rows:facts[d]/int64(parts)+1})
  }
  estimate+=facts[d]
 }
 flush()
 if len(chunks)==0{chunks=append(chunks,rankInputChunk{sql:"SELECT "+adminRankColumns+" FROM ("+adminRankStateSelect("("+emptyRelation()+")","",false)+")"})}
 return
}
func rankUnion(chunks []rankInputChunk)string{
 parts:=make([]string,len(chunks));for i,c:=range chunks{parts[i]=c.sql};return strings.Join(parts," UNION ALL ")
}
func rankPartial(dim string)string{return "rank_partial_"+strings.ReplaceAll(dim,"-","_")}
const rankCounts="request_count,error_count,retry_success_request_count,retry_failed_request_count,single_failure_request_count,retry_success_count,retry_failed_count,direct_error_count,error_attempt_count,missing_id_error_count"
const rankIntegers="quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,"+rankCounts
// One row per (dimension, exact request identity), followed by ordinary
// group aggregation. Avoid the many simultaneous COUNT(DISTINCT) hash sets.
// Request success and filtered error-attempt total were computed before any
// token-model drilldown, exactly like the previous window.
func rankBucketSQL(dim string,tokenID int64)string{return rankBucketScopedSQL(dim,rankScope{TokenID:tokenID})}
func rankBucketScopedSQL(dim string,scope rankScope)string{
 keys:=groupKeys[dim]
 where:=" WHERE rank_match"+scope.predicate(dim)
 perRequest:="SELECT "+keys+",b.request_key,"+
 "sum(quota) AS quota,sum(original_quota) AS original_quota,sum(prompt_tokens) AS prompt_tokens,sum(completion_tokens) AS completion_tokens,sum(cache_tokens) AS cache_tokens,sum(cache_creation_tokens) AS cache_creation_tokens,"+
 cacheUsageSums("")+","+
 "sum(use_time_sum) AS latency_sum,sum(use_time_count) AS latency_count,"+
 "sum(local_errors) AS errors_here,sum(local_errors) FILTER(WHERE NOT missing) AS identified_errors,sum(local_errors) FILTER(WHERE missing) AS missing_errors,"+
 "bool_or(r.success_by_end) AS success_by_end,max(r.error_attempts) AS error_attempts "+
 "FROM rank_base b JOIN rank_requests r USING(request_key)"+where+" GROUP BY "+keys+",b.request_key"
 return "SELECT "+keys+","+
 "CAST(coalesce(sum(quota),0) AS BIGINT) AS quota,coalesce(sum(original_quota),0) AS original_quota,"+
 "CAST(coalesce(sum(prompt_tokens),0) AS BIGINT) AS prompt_tokens,CAST(coalesce(sum(completion_tokens),0) AS BIGINT) AS completion_tokens,CAST(coalesce(sum(cache_tokens),0) AS BIGINT) AS cache_tokens,CAST(coalesce(sum(cache_creation_tokens),0) AS BIGINT) AS cache_creation_tokens,"+
 cacheUsageSums("")+","+
 "count(*) AS request_count,count(*) FILTER(WHERE errors_here>0 AND NOT success_by_end) AS error_count,"+
 "count(*) FILTER(WHERE errors_here>0 AND success_by_end) AS retry_success_request_count,count(*) FILTER(WHERE errors_here>0 AND NOT success_by_end) AS retry_failed_request_count,"+
 "count(*) FILTER(WHERE errors_here>0 AND NOT success_by_end AND error_attempts=1) AS single_failure_request_count,"+
 "CAST(coalesce(sum(identified_errors) FILTER(WHERE success_by_end),0) AS BIGINT) AS retry_success_count,CAST(coalesce(sum(identified_errors) FILTER(WHERE NOT success_by_end),0) AS BIGINT) AS retry_failed_count,"+
 "CAST(coalesce(sum(missing_errors),0) AS BIGINT) AS direct_error_count,CAST(coalesce(sum(errors_here),0) AS BIGINT) AS error_attempt_count,CAST(coalesce(sum(missing_errors),0) AS BIGINT) AS missing_id_error_count,"+
 "coalesce(sum(latency_sum),0) AS latency_sum,CAST(coalesce(sum(latency_count),0) AS BIGINT) AS latency_count FROM ("+perRequest+") GROUP BY "+keys
}
func rankMergeSQL(dim string)string{
 keys:=groupKeys[dim];parts:=[]string{}
 for _,k:=range strings.Split(rankIntegers,","){parts=append(parts,"CAST(coalesce(sum("+k+"),0) AS BIGINT) AS "+k)}
 // Keep old CSV column order. Original quota and latency are doubles;
 // request counts and integer billing fields stay exact.
 ordered:=[]string{parts[0],"coalesce(sum(original_quota),0) AS original_quota"}
 parts=append(ordered,parts[1:]...)
 parts=append(parts,"coalesce(sum(latency_sum)/nullif(sum(latency_count),0),0) AS avg_use_time",cacheUsageSums(""))
 return "SELECT "+keys+","+strings.Join(parts,",")+" FROM "+rankPartial(dim)+" GROUP BY "+keys+" HAVING sum(request_count)>0"
}
func(s *Store) buildRankResults(ctx context.Context,db *sql.DB,m Manifest,q Query,dims []string,tokenID int64,forceBuckets int)error{return s.buildRankScopedResults(ctx,db,m,q,dims,rankScope{TokenID:tokenID},forceBuckets)}
func(s *Store) buildRankScopedResults(ctx context.Context,db *sql.DB,m Manifest,q Query,dims []string,scope rankScope,forceBuckets int)(err error){
 if q.Category!="common"{return errors.New("common logs required")}
 for _,dim:=range dims{if _,ok:=groupKeys[dim];!ok||scope.validate(dim)!=nil{return errors.New("invalid ranking dimension or scope")}}
 p,e:=plan(commonFilters(q,false));if e!=nil{return e}
 // Filter literal is derived only from trusted logcontract SQL/typed args.
 pred,e:=bindOverviewPredicate(p.Predicate,p.Args);if e!=nil{return e}
 low,memory,targetRows,coarseLimit,maxFiles,chunkRows,edgeRows:=s.lowMemoryRankProfile(ctx)
 chunks,estimate:=s.rankChunksProfile(m,q,maxFiles,chunkRows,edgeRows)
 buckets:=segmentCount(estimate,targetRows)
 // Avoid a huge UNION of boundary shards in a constrained engine.
 if low&&len(chunks)>1&&buckets==1{buckets=2}
 if forceBuckets>0{if forceBuckets>maxValidationSegments||forceBuckets&(forceBuckets-1)!=0{return errors.New("invalid bucket count")};buckets=forceBuckets}
 profile:="shared";if low{profile="stable";if rankOptions(ctx).serial{profile="stable_serial"}}
 metrics:=&RankWorkMetrics{InputEstimate:estimate,Buckets:buckets,MemoryMB:memory,TargetRows:targetRows,Profile:profile}
 failureStage:="prepare"
 defer func(){
  if err!=nil{metrics.FailureStage=failureStage;metrics.FailureCode=queryError(err)}
  s.engineMu.Lock();value:=*metrics;s.engine.LastRank=&value;s.engineMu.Unlock()
 }()
 start:=time.Now()
 // Stage only large queries. Eight coarse partitions avoid high per-bucket
 // writer memory and repeated scans of the entire historical inventory.
 coarse:=min(buckets,coarseLimit);metrics.CoarseBuckets=coarse
 var paths,historyPaths,edgePaths [][]string
 var prefixCache *rankPrefixCache
 if buckets>1{
  failureStage="rank_partition"
  reportQueryPhase(ctx,"rank_partition",0,len(chunks))
  totalMB,e:=effectiveSpillWithReserve(s.workRoot(),s.Budget().SpillMB,s.reservedSpillMB);if e!=nil{return e}
  total:=int64(totalMB)*1000000
  if s.overviewIndex!=nil{
   if total-s.overviewIndex.file.size<256000000{if e=s.clearOverviewIndex();e!=nil{return e}}else{total-=s.overviewIndex.file.size;totalMB=int(total/1000000)}
  }
  // Reserve bounded space for prefix aggregate cache from the same
  // spill/staging allowance. Eligibility requires stable complete history.
  prefixKey:=""
  // Delta uses old/new candidates simultaneously and trades memory for
  // speed; use the exact ordinary bucket path for the stable strategy.
  if !low{prefixKey=rankDeltaPrefixKey(m,q,chunks,dims,scope,buckets)}
  prefixBudget:=int64(0)
  if prefixKey!=""&&total>=512000000{prefixBudget=min(int64(256*1024*1024),total/8)}
  if prefixBudget==0||s.rankPrefix==nil||s.rankPrefix.key!=prefixKey||s.rankPrefix.bytes>prefixBudget{
   if e=s.clearRankPrefix();e!=nil{return e}
  }
  if prefixBudget>0{
   if s.rankPrefix==nil{s.rankPrefix=&rankPrefixCache{key:prefixKey,entries:map[string]rankPrefixEntry{}}}
   s.rankPrefix.limit=prefixBudget;prefixCache=s.rankPrefix
   historyPaths=make([][]string,coarse);edgePaths=make([][]string,coarse)
  }
  // The entire scratch plus DuckDB spill uses the same requested budget.
  total-=prefixBudget
  totalMB=int(total/1000000)
  scratchLimit:=total*2/3;stageEngineMB:=totalMB-int(scratchLimit/1000000)
  metrics.ScratchLimitBytes=scratchLimit;metrics.SpillLimitMB=stageEngineMB
  if _,e=db.ExecContext(ctx,fmt.Sprintf("SET max_temp_directory_size='%dMB'",stageEngineMB));e!=nil{return e}
  rowGroup,flushRows,openFiles:=16384,8192,8
  if low{rowGroup,flushRows,openFiles=4096,4096,coarse}
  for _,sql:=range []string{fmt.Sprintf("SET partitioned_write_max_open_files=%d",openFiles),fmt.Sprintf("SET partitioned_write_flush_threshold=%d",flushRows)}{if _,e=db.ExecContext(ctx,sql);e!=nil{return e}}
  scratchRoot:=filepath.Join(s.workRoot(),"rank-work")
  if e=os.MkdirAll(scratchRoot,0700);e!=nil{return e}
  dir,e:=os.MkdirTemp(scratchRoot,"query-");if e!=nil{return e}
  defer os.RemoveAll(dir)
  paths=make([][]string,coarse)
  // The single store admission gate protects this process-local cache.
  // Cached files count against exactly the same staging budget as new files.
  // Evict unrelated/invalid chunks before building any new ones.
  if e=s.pruneRankStage(chunks,coarse,scratchLimit);e!=nil{return e}
  // A failed or canceled query must not retain a newly built cache set.
  defer func(){if err!=nil||ctx.Err()!=nil{s.clearRankStage()}}()
  for i,c:=range chunks{
   if e=ctx.Err();e!=nil{return e}
   if e=checkFree(s.workRoot());e!=nil{return e}
   reportQueryPhase(ctx,"rank_partition",i,len(chunks))
   key:=rankStageKey(c,coarse)
   if entry,ok:=s.rankStage[key];key!=""&&ok{
    metrics.StagedBytes+=entry.bytes
    metrics.ReusedStageBytes+=entry.bytes
    metrics.ReusedStageChunks++
    if metrics.StagedBytes>scratchLimit{return errRankScratch}
    for bucket,list:=range entry.paths{paths[bucket]=append(paths[bucket],list...);if prefixCache!=nil{historyPaths[bucket]=append(historyPaths[bucket],list...)}}
    continue
   }
   chunkDir:=filepath.Join(dir,fmt.Sprintf("chunk-%05d",i))
   cacheDir:=""
   if key!=""{
    // Use a separate scratch root so cleanup of the current query does not
    // remove a completed stable chunk. All roots have the startup cleanup prefix.
    if reuseRoot,createErr:=os.MkdirTemp(scratchRoot,"query-reuse-");createErr==nil{
     cacheDir=reuseRoot;chunkDir=filepath.Join(reuseRoot,"parts")
    }
   }
   if cacheDir!=""{
    // Until registration, the directory is an orphan and must be removed
    // on any SQL, validation, resource or cancellation failure.
    defer func(root string,k string){if entry,ok:=s.rankStage[k];!ok||entry.root!=root{_ = os.RemoveAll(root)}}(cacheDir,key)
   }
   stmt:=fmt.Sprintf("COPY (SELECT %s,CAST(hash(request_key) %% %d AS INTEGER) AS rank_bucket FROM (%s)) TO %s (FORMAT PARQUET, COMPRESSION ZSTD, PARTITION_BY (rank_bucket), ROW_GROUP_SIZE %d)",adminRankColumns,coarse,c.sql,quote(chunkDir),rowGroup)
   if _,e=db.ExecContext(ctx,stmt);e!=nil{return fmt.Errorf("rank partition chunk %d: %w",i,e)}
   entry,e:=readRankStage(cacheDir,chunkDir,coarse);if e!=nil{return e}
   if c.fingerprint!=""&&c.rows>0&&entry.bytes==0{return errors.New("rank stage produced no files for nonempty state")}
   metrics.StagedBytes+=entry.bytes
   if metrics.StagedBytes>scratchLimit{return errRankScratch}
   for bucket,list:=range entry.paths{paths[bucket]=append(paths[bucket],list...);if prefixCache!=nil{if c.fingerprint!=""{historyPaths[bucket]=append(historyPaths[bucket],list...)}else{edgePaths[bucket]=append(edgePaths[bucket],list...)}}}
   if cacheDir!=""{if s.rankStage==nil{s.rankStage=map[string]rankStageEntry{}};s.rankStage[key]=entry}
   _,free,known:=storageCapacity(s.workRoot())
   if !known||free<512*1024*1024+uint64(stageEngineMB)*1000000{return errRankScratch}
  }
  // Recover the unused portion of the shared budget for bucket aggregations.
  restMB:=int((total-metrics.StagedBytes)/1000000)
  if restMB<128{return errRankScratch}
  if _,e=db.ExecContext(ctx,fmt.Sprintf("SET max_temp_directory_size='%dMB'",restMB));e!=nil{return e}
  metrics.SpillLimitMB=restMB
 }
 metrics.StageMS=time.Since(start).Milliseconds()
 aggregateStart:=time.Now();defer func(){metrics.AggregateMS=time.Since(aggregateStart).Milliseconds()}()
 failureStage="rank_buckets"
 // Initialize compact per-dimension accumulators from an empty typed state.
 empty:="SELECT "+adminRankColumns+" FROM ("+adminRankStateSelect("("+emptyRelation()+")","",false)+")"
 if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE rank_base AS SELECT *,FALSE AS rank_match FROM ("+empty+")");e!=nil{return e}
 if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE rank_requests AS SELECT request_key,bool_or(has_success) AS success_by_end,sum(local_errors) AS error_attempts FROM rank_base GROUP BY request_key");e!=nil{return e}
 for _,dim:=range dims{
  if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE "+rankPartial(dim)+" AS "+rankBucketScopedSQL(dim,scope));e!=nil{return e}
 }
 clean:=func()error{
  for _,table:=range []string{"rank_requests","rank_base"}{if _,e:=db.ExecContext(ctx,"DROP TABLE IF EXISTS "+table);e!=nil{return e}}
  for _,dim:=range dims{for _,name:=range []string{"rank_candidate_","rank_old_delta_"}{if _,e:=db.ExecContext(ctx,"DROP TABLE IF EXISTS "+name+strings.ReplaceAll(dim,"-","_"));e!=nil{return e}}}
  if _,e:=db.ExecContext(ctx,"DROP TABLE IF EXISTS rank_delta_keys");e!=nil{return e}
  return nil
 }
 if e=clean();e!=nil{return e}
 var process func(int,int)error
 process=func(n,b int)error{
  if e:=ctx.Err();e!=nil{return e}
  reportQueryPhase(ctx,"rank_buckets",metrics.Completed,metrics.Buckets+metrics.SplitRetries)
  input:=rankUnion(chunks)
  if paths!=nil{
   list:=paths[b%coarse]
   if len(list)==0{metrics.Completed++;return nil}
   input="SELECT "+adminRankColumns+" FROM read_parquet(["+strings.Join(list,",")+"])"
  }
  run:=func()error{
   // Hash narrows partitions but the original request_key remains the join
   // and grouping key. One matched flag replaces the full filtered copy.
   inputSQL:="CREATE TEMP TABLE rank_base AS SELECT "+adminRankColumns+",("+pred+") AS rank_match FROM (SELECT *,"+strconv.FormatInt(q.Start,10)+" AS created_at,2 AS type FROM ("+input+") WHERE "+bucketPredicate("request_key",n,b)+")"
   if _,e:=db.ExecContext(ctx,inputSQL);e!=nil{return fmt.Errorf("bucket %d/%d input: %w",b,n,e)}
   if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE rank_requests AS SELECT request_key,bool_or(has_success) AS success_by_end,coalesce(sum(local_errors) FILTER(WHERE rank_match),0) AS error_attempts FROM rank_base GROUP BY request_key HAVING bool_or(rank_match)");e!=nil{return fmt.Errorf("bucket %d/%d request state: %w",b,n,e)}
   // Stable mode avoids holding five extra candidate tables at once.
   // All dimensions still commit atomically, so splitting a failed bucket
   // cannot double count a previously calculated dimension.
   if !low{
    for _,dim:=range dims{
     if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE rank_candidate_"+strings.ReplaceAll(dim,"-","_")+" AS "+rankBucketScopedSQL(dim,scope));e!=nil{return fmt.Errorf("bucket %d/%d %s: %w",b,n,dim,e)}
    }
   }
   tx,e:=db.BeginTx(ctx,nil);if e!=nil{return e}
   for _,dim:=range dims{
    input:="SELECT * FROM rank_candidate_"+strings.ReplaceAll(dim,"-","_")
    if low{input=rankBucketScopedSQL(dim,scope)}
    if _,e=tx.ExecContext(ctx,"INSERT INTO "+rankPartial(dim)+" "+input);e!=nil{
     if rollback:=tx.Rollback();rollback!=nil&&!errors.Is(rollback,sql.ErrTxDone){return fmt.Errorf("%w: bucket rollback failed",errRankCommit)}
     return fmt.Errorf("bucket %d/%d %s: %w",b,n,dim,e)
    }
   }
   if e=tx.Commit();e!=nil{return fmt.Errorf("%w: %v",errRankCommit,e)}
   return nil
  }
  var e error
  if prefixCache!=nil&&paths!=nil&&len(historyPaths[b%coarse])>0{
   hit,deltaErr:=s.runRankPrefixDelta(ctx,db,prefixCache,historyPaths[b%coarse],edgePaths[b%coarse],pred,q.Start,dims,scope,n,b)
   if deltaErr==nil{metrics.DeltaBuckets++;if hit{metrics.ReusedPrefixBuckets++};metrics.Completed++;return clean()}
   if ctx.Err()!=nil{return ctx.Err()}
   if errors.Is(deltaErr,errRankCommit){return deltaErr}
   metrics.DeltaFallbacks++
   if e=clean();e!=nil{return e}
  }
  e=run()
  if ctx.Err()!=nil{return ctx.Err()}
  cleanup:=clean()
  if cleanup!=nil{return cleanup}
  if e==nil{metrics.Completed++;return nil}
  if errors.Is(e,errRankCommit)||!resourceRetryable(e)||n>=maxValidationSegments{return e}
  metrics.SplitRetries++
  if e=process(n*2,b);e!=nil{return e};return process(n*2,b+n)
 }
 for b:=0;b<buckets;b++{if e=process(buckets,b);e!=nil{return e}}
 reportQueryPhase(ctx,"rank_merge",metrics.Completed,metrics.Buckets+metrics.SplitRetries)
 return nil
}
func rankResultPage(ctx context.Context,db *sql.DB,dim string,limit,offset int)(RankPage,error){
 keys,ok:=groupKeys[dim];if !ok||limit<1||limit>200||offset<0||offset>100000{return RankPage{},errors.New("invalid ranking page")}
 merged:=rankMergeSQL(dim)
 rows,e:=selectRecords(ctx,db,"SELECT *,count(*) OVER() AS total_rows FROM ("+merged+") ORDER BY quota DESC,"+keys+" LIMIT ? OFFSET ?",limit,limit,offset)
 if e!=nil{return RankPage{},e}
 result:=RankPage{Items:rows}
 if len(rows)>0{result.Total=intValue(rows[0]["total_rows"])}else if offset>0{if e=db.QueryRowContext(ctx,"SELECT count(*) FROM ("+merged+")").Scan(&result.Total);e!=nil{return RankPage{},e}}
 for _,r:=range rows{delete(r,"total_rows");n:=floatValue(r["request_count"]);r["error_rate"]=float64(0);if n>0{r["error_rate"]=floatValue(r["error_count"])/n};applyCacheRates(r)}
 return result,nil
}
func(s *Store) RankingBundle(ctx context.Context,m Manifest,q Query,limit int)(out map[string]RankPage,err error){
 return s.rankBundleBuckets(ctx,m,q,limit,0)
}
func(s *Store) rankBundleBuckets(ctx context.Context,m Manifest,q Query,limit,forced int)(out map[string]RankPage,err error){
 if limit<1||limit>200{return nil,errors.New("invalid ranking page")}
 return rankBundleFallback(ctx,s.stableResources(),func(ctx context.Context,dims []string,serial bool)(map[string]RankPage,error){
  result:=map[string]RankPage{}
  e:=s.readRanking(ctx,serial,func(ctx context.Context,db *sql.DB)error{
   if e:=s.buildRankResults(ctx,db,m,q,dims,0,forced);e!=nil{return e}
   for i,dim:=range dims{reportQueryPhase(ctx,"ranking",i,len(dims));r,e:=rankResultPage(ctx,db,dim,limit,0);if e!=nil{return fmt.Errorf("ranking %s: %w",dim,e)};result[dim]=r}
   return nil
  })
  if e!=nil{return nil,e}
  return result,nil
 })
}
func(s *Store) RankingPage(ctx context.Context,m Manifest,q Query,dim string,limit,offset int,tokenID int64)(RankPage,error){return s.RankingPageScoped(ctx,m,q,dim,limit,offset,rankScope{TokenID:tokenID})}
func(s *Store) RankingPageScoped(ctx context.Context,m Manifest,q Query,dim string,limit,offset int,scope rankScope)(out RankPage,err error){
 if _,ok:=groupKeys[dim];!ok||limit<1||limit>200||offset<0||offset>100000||scope.validate(dim)!=nil{return out,errors.New("invalid ranking page")}
 run:=func(serial bool)error{
  return s.readRanking(ctx,serial,func(ctx context.Context,db *sql.DB)error{
   if e:=s.buildRankScopedResults(ctx,db,m,q,[]string{dim},scope,0);e!=nil{return e}
   var e error;out,e=rankResultPage(ctx,db,dim,limit,offset);return e
  })
 }
 err=run(false)
 if shouldRetryRank(ctx,s.stableResources(),err){out=RankPage{};err=run(true)}
 if err!=nil{return RankPage{},err}
 return out,nil
}
