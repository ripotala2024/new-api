package mirror

import (
 "context"
 "database/sql"
)

type rankReadKey struct{}
type rankWarmKey struct{}
type rankReadOptions struct{serial bool; warm bool}

func rankOptions(ctx context.Context)rankReadOptions{
 v,_:=ctx.Value(rankReadKey{}).(rankReadOptions);return v
}
func isRankWarm(ctx context.Context)bool{
 v,_:=ctx.Value(rankWarmKey{}).(bool);return v||rankOptions(ctx).warm
}

// Allow one bounded foreground ranking engine to use otherwise idle headroom.
// This is not a container RSS guarantee, and does not affect the customer
// lane, ordinary sync/read, prewarm, or administrator's configured ceiling.
func rankingReadBudget(configured EngineBudget,r ResourceSample,warm bool)(EngineBudget,error){
 b,e:=strategyReadBudget(strategyStable,configured,r)
 if e!=nil||warm{return b,e}
 ratio,known,healthy:=catchupHealth(r)
 if !known||!healthy||ratio==nil{return b,nil}
 cap:=288
 if *ratio<.30{cap=320}
 b.MemoryMB=max(b.MemoryMB,min(configured.MemoryMB,cap))
 return b,nil
}
func(s *Store) readRanking(ctx context.Context,serial bool,fn func(context.Context,*sql.DB)error)error{
 opts:=rankReadOptions{serial:serial,warm:isRankWarm(ctx)}
 return s.ReadContext(context.WithValue(ctx,rankReadKey{},opts),fn)
}
func(s *Store) lowMemoryRankProfile(ctx context.Context)(enabled bool, memory int, target int64, coarse,files int,chunkRows,edgeRows int64){
 s.engineMu.Lock();memory=s.engine.ActiveBudget.MemoryMB;s.engineMu.Unlock()
 if memory<=0{memory=s.Budget().MemoryMB}
 enabled=s.stableResources()
 target,coarse,files,chunkRows,edgeRows=rankTargetRows,rankCoarseBuckets,256,rankStageChunkRows,32768
 if !enabled{
  if s.resourceManaged&&memory>0&&memory<400{target=max(int64(50000),rankTargetRows*int64(memory)/400)}
  return
 }
 // Smaller starting buckets avoid costly repeated OOM split retries. The
 // exact request identity still spans all dates and all filters.
 target=50000
 if memory<=256{target=32768}
 if memory<=192{target=16384}
 if rankOptions(ctx).serial{target=max(int64(4096),target/2)}
 coarse,files,chunkRows,edgeRows=4,64,200000,16384
 if memory<=192||rankOptions(ctx).serial{coarse,files,chunkRows,edgeRows=2,32,100000,8192}
 return
}
func shouldRetryRank(ctx context.Context,stable bool,err error)bool{
 return stable&&ctx.Err()==nil&&!isRankWarm(ctx)&&err!=nil&&queryError(err)=="QUERY_MEMORY_LIMIT"
}

// Keep the five-dimensional bundle atomic to the caller/cache. Retry only
// resource failures, never partial results, spill errors, or cancellation.
// Independent connections release each dimension's accumulated state.
func rankBundleFallback(ctx context.Context,enabled bool,run func(context.Context,[]string,bool)(map[string]RankPage,error))(map[string]RankPage,error){
 out,e:=run(ctx,dimensions,false)
 if e==nil{return out,nil}
 if !shouldRetryRank(ctx,enabled,e){return nil,e}
 reportQueryPhase(ctx,"rank_serial",0,len(dimensions))
 complete:=make(map[string]RankPage,len(dimensions))
 for i,dim:=range dimensions{
  if e=ctx.Err();e!=nil{return nil,e}
  reportQueryPhase(ctx,"rank_serial",i,len(dimensions))
  one,err:=run(ctx,[]string{dim},true)
  if err!=nil{return nil,err}
  page,ok:=one[dim];if !ok{return nil,errRankCommit}
  complete[dim]=page
 }
 return complete,nil
}
