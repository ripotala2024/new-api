package mirror

// Retained only as the isolated benchmark/parity oracle, never the production query path.
import("context";"database/sql";"errors";"fmt")
func(s *Store) referenceRankingWindow(ctx context.Context,db *sql.DB,m Manifest,q Query)error{
 p,e:=plan(commonFilters(q,false));if e!=nil{return e}
 reportQueryPhase(ctx,"prepare",0,0)
 input,_,_:=s.rankInput(m,q)
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_base AS "+input);e!=nil{return fmt.Errorf("ranking prepare: %w",e)}
 reportQueryPhase(ctx,"requests",0,0)
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_state AS SELECT request_key,bool_or(has_success) AS success_by_end FROM ranking_base GROUP BY request_key");e!=nil{return e}
 // Reuse the trusted filter builder; these constant fields only satisfy its
 // already-resolved time/type guards. Actual windows were applied to input.
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_filtered AS SELECT * FROM (SELECT *,? AS created_at,2 AS type FROM ranking_base) WHERE "+p.Predicate,append([]any{q.Start},p.Args...)...);e!=nil{return e}
 _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_window AS SELECT f.*,s.success_by_end,sum(f.local_errors) OVER(PARTITION BY f.request_key) AS error_attempts FROM ranking_filtered f JOIN ranking_state s USING(request_key)")
 return e
}
const metricsSQL="CAST(coalesce(sum(quota),0) AS BIGINT) AS quota,coalesce(sum(original_quota),0) AS original_quota,CAST(coalesce(sum(prompt_tokens),0) AS BIGINT) AS prompt_tokens,CAST(coalesce(sum(completion_tokens),0) AS BIGINT) AS completion_tokens,CAST(coalesce(sum(cache_tokens),0) AS BIGINT) AS cache_tokens,CAST(coalesce(sum(cache_creation_tokens),0) AS BIGINT) AS cache_creation_tokens,count(DISTINCT request_key) AS request_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND NOT success_by_end) AS error_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND success_by_end) AS retry_success_request_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND NOT success_by_end) AS retry_failed_request_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND NOT success_by_end AND error_attempts=1) AS single_failure_request_count,CAST(coalesce(sum(local_errors) FILTER(WHERE NOT missing AND success_by_end),0) AS BIGINT) AS retry_success_count,CAST(coalesce(sum(local_errors) FILTER(WHERE NOT missing AND NOT success_by_end),0) AS BIGINT) AS retry_failed_count,CAST(coalesce(sum(local_errors) FILTER(WHERE missing),0) AS BIGINT) AS direct_error_count,CAST(coalesce(sum(local_errors),0) AS BIGINT) AS error_attempt_count,CAST(coalesce(sum(local_errors) FILTER(WHERE missing),0) AS BIGINT) AS missing_id_error_count,coalesce(sum(use_time_sum)/nullif(sum(use_time_count),0),0) AS avg_use_time"
func referenceRankFromWindow(ctx context.Context,db *sql.DB,dim string,limit,offset int,tokenID int64)(RankPage,error){
 keys,ok:=groupKeys[dim];if !ok||limit<1||limit>200||offset<0||offset>100000{return RankPage{},errors.New("invalid ranking page")}
 where:="";args:=[]any{};if dim=="token-model"{if tokenID<=0{return RankPage{},errors.New("token id required")};where=" WHERE token_id=?";args=append(args,tokenID)}
 query:="SELECT *,count(*) OVER() AS total_rows FROM (SELECT "+keys+","+metricsSQL+","+cacheUsageSums("")+" FROM ranking_window"+where+" GROUP BY "+keys+") ORDER BY quota DESC,"+keys+" LIMIT ? OFFSET ?"
 rows,e:=selectRecords(ctx,db,query,limit,append(args,limit,offset)...);if e!=nil{return RankPage{},e}
 result:=RankPage{Items:rows};if len(rows)>0{result.Total=intValue(rows[0]["total_rows"])}
 for _,r:=range rows{delete(r,"total_rows");n:=floatValue(r["request_count"]);r["error_rate"]=float64(0);if n>0{r["error_rate"]=floatValue(r["error_count"])/n};applyCacheRates(r)}
 return result,nil
}

func(s *Store) referenceRankBundle(ctx context.Context,m Manifest,q Query,limit int)(out map[string]RankPage,err error){
 out=map[string]RankPage{}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  if e:=s.referenceRankingWindow(ctx,db,m,q);e!=nil{return e}
  for _,dim:=range dimensions{r,e:=referenceRankFromWindow(ctx,db,dim,limit,0,0);if e!=nil{return e};out[dim]=r}
  return nil
 });return out,err
}
