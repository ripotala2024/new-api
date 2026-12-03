package mirror

import (
 "context"
 "database/sql"
 "strconv"
 "strings"
 "time"
)

// DuckDB is embedded and uses a short-lived connection per serialized store
// operation. Buffer manager samples are taken on that connection, before close,
// not by opening an unrelated database or waiting for the heavy-work gate.
type EngineMetrics struct {
 Version string `json:"version"`
 MemoryLimitMB int `json:"memory_limit_mb"`
 Threads int `json:"threads"`
 SpillLimitMB int `json:"spill_limit_mb"`
 Busy bool `json:"busy"`
 Waiting int64 `json:"waiting"`
 ActiveJob string `json:"active_job"`
 ActiveSince int64 `json:"active_since"`
 ActiveBudget EngineBudget `json:"active_budget"`
 SampleBudget EngineBudget `json:"sample_budget"`
 ReadJobs int64 `json:"read_jobs"`
 WriteJobs int64 `json:"write_jobs"`
 FailedJobs int64 `json:"failed_jobs"`
 LastJob string `json:"last_job"`
 LastJobOK bool `json:"last_job_ok"`
 LastJobMS int64 `json:"last_job_ms"`
 LastFinished int64 `json:"last_finished"`
 SampledAt int64 `json:"sampled_at"`
 SampleAttemptAt int64 `json:"sample_attempt_at"`
 SampleOK bool `json:"sample_ok"`
 MemoryBytes *int64 `json:"buffer_memory_bytes"`
 SpillBytes *int64 `json:"temporary_storage_bytes"`
 ObservedPeakBytes *int64 `json:"observed_peak_bytes"`
 FactFiles int `json:"fact_files"`
 FactPhysicalRows int64 `json:"fact_physical_rows"`
 RankStateFiles int `json:"rank_state_files"`
 RankStateRows int64 `json:"rank_state_rows"`
 OverviewStateFiles int `json:"overview_state_files"`
 OverviewStateRows int64 `json:"overview_state_rows"`
 LastRank *RankWorkMetrics `json:"last_rank,omitempty"`
 AllocatorOptions map[string]bool `json:"allocator_options,omitempty"`
}

func(s *Store) startEngineJob(kind string)time.Time{
 now:=time.Now()
 var observed memoryObservation
 if s.recovery!=nil{observed=observeMemory()}
 s.engineMu.Lock()
 s.jobMemory=observed
 s.engine.ActiveJob=kind
 s.engine.ActiveSince=now.Unix()
 s.engineMu.Unlock()
 return now
}

func(s *Store) finishEngineJob(ctx context.Context,db *sql.DB,start time.Time,jobErr error){
 finished:=time.Now()
 allowSample:=!s.stableResources()||memoryPressureLevel(resourceSample())<1
 s.engineMu.Lock()
 // At most one tiny metadata query every ten seconds on the existing
 // connection. A cancelled/failed operation must not trigger extra SQL.
 sample:=allowSample&&db!=nil&&jobErr==nil&&ctx.Err()==nil&&(s.engine.SampleAttemptAt==0||finished.Unix()-s.engine.SampleAttemptAt>=10)
 if sample{s.engine.SampleAttemptAt=finished.Unix();s.engine.SampleOK=false}
 s.engineMu.Unlock()
 if sample{
  sampleCtx,cancel:=context.WithTimeout(ctx,250*time.Millisecond)
  var version string
  var memory,spill int64
  e:=db.QueryRowContext(sampleCtx,"SELECT version(), CAST(coalesce(sum(memory_usage_bytes),0) AS BIGINT), CAST(coalesce(sum(temporary_storage_bytes),0) AS BIGINT) FROM duckdb_memory()").Scan(&version,&memory,&spill)
  cancel()
  if e==nil&&memory>=0&&spill>=0{
   s.engineMu.Lock()
   s.engine.Version=version
   s.engine.SampledAt=time.Now().Unix()
   s.engine.SampleOK=true
   s.engine.SampleBudget=s.engine.ActiveBudget
   s.engine.MemoryBytes=&memory
   s.engine.SpillBytes=&spill
   if s.engine.ObservedPeakBytes==nil||memory>*s.engine.ObservedPeakBytes{s.engine.ObservedPeakBytes=&memory}
   s.engineMu.Unlock()
  }
 }
 var closeOK *bool
 if db!=nil{ok:=db.Close()==nil;closeOK=&ok}
 if s.recovery!=nil{
  s.engineMu.Lock();kind,before:=s.engine.ActiveJob,s.jobMemory;s.engineMu.Unlock()
  s.recovery.finish(s.resourceLane,kind,start,before,observeMemory(),closeOK)
 }
 s.engineMu.Lock()
 defer s.engineMu.Unlock()
 if s.engine.ActiveJob=="write"{s.engine.WriteJobs++}else{s.engine.ReadJobs++}
 if jobErr!=nil{s.engine.FailedJobs++}
 s.engine.LastJob=s.engine.ActiveJob
 s.engine.LastJobOK=jobErr==nil
 s.engine.LastJobMS=finished.Sub(start).Milliseconds()
 s.engine.LastFinished=finished.Unix()
 s.engine.ActiveJob=""
 s.engine.ActiveSince=0
 s.engine.ActiveBudget=EngineBudget{}
}

func(s *Store) EngineStatus(m Manifest)EngineMetrics{
 s.engineMu.Lock();out:=s.engine;s.engineMu.Unlock()
 out.Busy=len(s.gate)>0
 out.Waiting=s.waiting.Load()
 budget:=s.Budget()
 out.MemoryLimitMB=budget.MemoryMB
 out.Threads=budget.Threads
 out.SpillLimitMB=budget.SpillMB
 // Use immutable manifest metadata only. No SQL or file traversal here.
 for _,f:=range m.Files{
  kind,_,ok:=pathKindDay(f.Path)
  if !ok{continue}
  if kind=="rank-state"{out.RankStateFiles++;out.RankStateRows+=f.Rows}else if kind=="overview-state"{out.OverviewStateFiles++;out.OverviewStateRows+=f.Rows}else{out.FactFiles++;out.FactPhysicalRows+=f.Rows}
 }
 return out
}

// Only whitelisted INFO fields are exported. All server metrics describe the
// whole Redis instance, except the selected logical DB's total keys. Nil means
// missing/unavailable (ACL denied, old server, etc.), never a fabricated zero.
type RedisInstanceInfo struct {
 SampledAt int64 `json:"sampled_at"`
 InfoOK bool `json:"info_ok"`
 Version string `json:"version"`
 UsedMemory *int64 `json:"used_memory_bytes"`
 RSS *int64 `json:"rss_bytes"`
 Peak *int64 `json:"peak_bytes"`
 MaxMemory *int64 `json:"maxmemory_bytes"`
 EvictionPolicy string `json:"eviction_policy"`
 ConnectedClients *int64 `json:"connected_clients"`
 BlockedClients *int64 `json:"blocked_clients"`
 OpsPerSec *int64 `json:"ops_per_sec"`
 UptimeSeconds *int64 `json:"uptime_seconds"`
 Hits *int64 `json:"keyspace_hits"`
 Misses *int64 `json:"keyspace_misses"`
 EvictedKeys *int64 `json:"evicted_keys"`
 ExpiredKeys *int64 `json:"expired_keys"`
 DBKeys *int64 `json:"db_keys"`
 DBExpires *int64 `json:"db_expires"`
}

type RedisDiagnostics struct {
 RedisInstanceInfo
 DB int `json:"db"`
 LastAttempt int64 `json:"last_attempt"`
 PoolLimit int `json:"pool_limit"`
 PoolTotal uint32 `json:"pool_total"`
 PoolIdle uint32 `json:"pool_idle"`
 PoolTimeouts uint32 `json:"pool_timeouts"`
 ResultTTLSeconds int `json:"result_ttl_seconds"`
}

func nonnegativeInt(raw string)*int64{
 n,e:=strconv.ParseInt(strings.TrimSpace(raw),10,64)
 if e!=nil||n<0{return nil}
 return &n
}

func parseRedisInfo(raw string,db int)RedisInstanceInfo{
 var out RedisInstanceInfo
 fields:=map[string]string{}
 haveKeyspace:=false
 for _,line:=range strings.Split(raw,"\n"){
  line=strings.TrimSpace(line)
  if line=="# Keyspace"{haveKeyspace=true}
  if k,v,ok:=strings.Cut(line,":");ok&&!strings.HasPrefix(k,"#"){fields[k]=v}
 }
 out.Version=boundedRedisLabel(fields["redis_version"])
 out.EvictionPolicy=boundedRedisLabel(fields["maxmemory_policy"])
 for k,p:=range map[string]**int64{
  "used_memory":&out.UsedMemory,"used_memory_rss":&out.RSS,"used_memory_peak":&out.Peak,"maxmemory":&out.MaxMemory,
  "connected_clients":&out.ConnectedClients,"blocked_clients":&out.BlockedClients,"instantaneous_ops_per_sec":&out.OpsPerSec,
  "uptime_in_seconds":&out.UptimeSeconds,"keyspace_hits":&out.Hits,"keyspace_misses":&out.Misses,"evicted_keys":&out.EvictedKeys,"expired_keys":&out.ExpiredKeys,
 }{*p=nonnegativeInt(fields[k])}
 if raw,ok:=fields["db"+strconv.Itoa(db)];ok{
  for _,part:=range strings.Split(raw,","){
   if k,v,found:=strings.Cut(part,"=");found{
    if k=="keys"{out.DBKeys=nonnegativeInt(v)}
    if k=="expires"{out.DBExpires=nonnegativeInt(v)}
   }
  }
 }else if haveKeyspace{
  zero:=int64(0);out.DBKeys=&zero;out.DBExpires=&zero
 }
 // Successful INFO does not imply all requested fields were provided.
 out.InfoOK=true
 return out
}
func boundedRedisLabel(v string)string{
 if len(v)>64{return ""}
 for _,r:=range v{if !(r>='a'&&r<='z'||r>='A'&&r<='Z'||r>='0'&&r<='9'||r=='-'||r=='.'||r=='_'){return ""}}
 return v
}

func(c *ResultCache) Diagnostics(ctx context.Context)RedisDiagnostics{
 now:=time.Now()
 c.infoMu.Lock()
 refresh:=c.infoAttempt.IsZero()||now.Sub(c.infoAttempt)>=10*time.Second
 if refresh{c.infoAttempt=now}
 c.infoMu.Unlock()
 // One attempt per ten seconds across all status callers, no KEYS/SCAN,
 // CONFIG or extra connection pool. ACL/timeout failure is non-fatal.
 if refresh{
  sampleCtx,cancel:=context.WithTimeout(ctx,500*time.Millisecond)
  raw,e:=c.client.Info(sampleCtx).Result()
  cancel()
  c.infoMu.Lock()
  if e==nil{c.info=parseRedisInfo(raw,c.client.Options().DB);c.info.SampledAt=time.Now().Unix()}else{c.info.InfoOK=false}
  c.infoMu.Unlock()
 }
 c.infoMu.Lock()
 out:=RedisDiagnostics{RedisInstanceInfo:c.info,LastAttempt:c.infoAttempt.Unix()}
 c.infoMu.Unlock()
 options:=c.client.Options()
 stats:=c.client.PoolStats()
 out.DB=options.DB;out.PoolLimit=options.PoolSize
 out.PoolTotal=stats.TotalConns;out.PoolIdle=stats.IdleConns;out.PoolTimeouts=stats.Timeouts
 out.ResultTTLSeconds=600
 return out
}
