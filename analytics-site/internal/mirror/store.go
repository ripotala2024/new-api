package mirror

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
	"github.com/QuantumNous/new-api/analytics-site/internal/limits"
)

const columns="id,site,source_id,created_at,submit_time,updated_at,user_id,username,token_id,token_name,group_name,model_name,channel_id,channel_name,type,quota,prompt_tokens,completion_tokens,use_time,frt_ms,is_stream,stream_error,ip,request_id,upstream_request_id,login_method,mj_id,task_id,platform,status,action,cache_tokens,cache_creation_tokens,original_quota,status_code,detail,row_hash,revision"
const schema="id BIGINT,site VARCHAR,source_id BIGINT,created_at BIGINT,submit_time BIGINT,updated_at BIGINT,user_id BIGINT,username VARCHAR,token_id BIGINT,token_name VARCHAR,group_name VARCHAR,model_name VARCHAR,channel_id BIGINT,channel_name VARCHAR,type INTEGER,quota BIGINT,prompt_tokens BIGINT,completion_tokens BIGINT,use_time DOUBLE,frt_ms DOUBLE,is_stream BOOLEAN,stream_error BOOLEAN,ip VARCHAR,request_id VARCHAR,upstream_request_id VARCHAR,login_method VARCHAR,mj_id VARCHAR,task_id VARCHAR,platform VARCHAR,status VARCHAR,action VARCHAR,cache_tokens BIGINT,cache_creation_tokens BIGINT,original_quota DOUBLE,status_code INTEGER,detail VARCHAR,row_hash VARCHAR,revision BIGINT"

type Manifest struct{
	snapshot.Manifest
	Sequence int64 `json:"sequence"`
	DataAsOf int64 `json:"data_as_of"`
	GeneratedAt int64 `json:"generated_at"`
	CoverageStart int64 `json:"coverage_start"`
	Progress map[string]Progress `json:"progress"`
	Bulk *BulkCheckpoint `json:"bulk_checkpoint,omitempty"`
 RestoreFloorSequence int64 `json:"restore_floor_sequence,omitempty"`
 RestoreTrustedUntil int64 `json:"restore_trusted_until,omitempty"`
 RestoreTrustedFrom int64 `json:"restore_trusted_from,omitempty"`
}

// Store owns one Go writer and serialized DuckDB heavy jobs. Active and recently
// issued snapshot IDs remain valid in memory; no automatic file deletion in beta.
type Store struct{
	Root string
 // WorkRoot is normally Root; isolated benchmarks may put scratch elsewhere.
 WorkRoot string
 MemoryMB int // initial/offline build budget; normal runtime uses Budget()
	budgetMu sync.RWMutex
	budget EngineBudget
 // Reserved read-only customer lane. Assigned once before the service starts.
 reservedMemoryMB int
 reservedSpillMB int
 resourceManaged bool // immutable after managed service startup
 recovery *memoryRecovery
 resourceLane string
 governor *resourceGovernor // shared across managed stores; immutable after startup
 readCancel context.CancelCauseFunc // protected by engineMu
 jobMemory memoryObservation
	mu sync.RWMutex
	gcLeases gcLeaseBook
	active Manifest
	versions map[string]Manifest
	verified map[string]bool
	gate chan struct{}
 exportGateOnce sync.Once
 exportGate chan struct{}
	waiting atomic.Int64
	engineMu sync.Mutex
	engine EngineMetrics
 // Process-local immutable rank-stage files; access only while gate is held.
 rankStage map[string]rankStageEntry
 overviewIndex *overviewRequestIndex
 rankPrefix *rankPrefixCache
}
func NewStore(root string,memory int,coverageStart int64)(*Store,error){
	root,err:=filepath.Abs(root);if err!=nil{return nil,err}
	if err=os.MkdirAll(root,0700);err!=nil{return nil,err}
	s:=&Store{Root:root,MemoryMB:memory,budget:EngineBudget{MemoryMB:memory,Threads:1,SpillMB:256},versions:map[string]Manifest{},verified:map[string]bool{},gate:make(chan struct{},1)}
	s.active=Manifest{CoverageStart:coverageStart,Progress:map[string]Progress{}}
	if _,err=os.Stat(filepath.Join(root,"CURRENT"));err==nil{
		m,e:=snapshot.Load(root);if e!=nil{return nil,e}
		raw,e:=os.ReadFile(filepath.Join(root,"manifests",m.ID+".json"));if e!=nil{return nil,e}
		var full Manifest;if e=json.Unmarshal(raw,&full);e!=nil{return nil,e}
		if full.RuleVersion!=RuleVersion||full.Sequence<=0||full.Progress==nil{return nil,errors.New("not an analytics mirror snapshot")}
		if full.Bulk!=nil&&!validBulkCheckpoint(full.Bulk){return nil,errors.New("invalid durable bulk checkpoint")}
		full.Manifest=m;s.active=full;s.versions[full.ID]=full;s.verified[full.ID]=true
  parent:=full.Parent
  // Follow only committed ancestry, not directory globs (which can include orphans).
  for len(s.versions)<8&&parent!=""{
   if !strings.HasPrefix(parent,"mirror-")||len(parent)!=26{break}
   if _,ok:=s.versions[parent];ok{break}
   b,e:=os.ReadFile(filepath.Join(root,"manifests",parent+".json"));if e!=nil{break}
   var prior Manifest;if json.Unmarshal(b,&prior)!=nil||prior.ID!=parent||prior.RuleVersion!=RuleVersion||prior.Sequence<full.RestoreFloorSequence{break}
   s.versions[parent]=prior;parent=prior.Parent
  }
	}else if !errors.Is(err,os.ErrNotExist){return nil,err}
	return s,nil
}
func(s *Store) Current()Manifest{s.mu.RLock();defer s.mu.RUnlock();return s.active}
func(s *Store) Version(id string)(Manifest,error){
 s.mu.RLock()
 if id==""||id=="latest"{m:=s.active;s.mu.RUnlock();return m,nil}
 m,ok:=s.versions[id];verified:=s.verified[id];floor:=s.active.RestoreFloorSequence;s.mu.RUnlock()
 if !ok||m.Sequence<floor{return Manifest{},errors.New("SNAPSHOT_EXPIRED")}
 if verified{return m,nil}
 base,e:=snapshot.LoadID(s.Root,id);if e!=nil{return Manifest{},errors.New("historical snapshot verification failed")}
 m.Manifest=base
 s.mu.Lock();if _,ok=s.versions[id];ok{s.versions[id]=m;s.verified[id]=true};s.mu.Unlock()
 return m,nil
}
func(s *Store) acquire(ctx context.Context)error{
	s.waiting.Add(1);defer s.waiting.Add(-1)
 if s.stableResources(){s.recovery.waiters.Add(1);defer s.recovery.waiters.Add(-1)}
 if s.governor!=nil{
  if e:=s.governor.acquire(ctx,s.gate,taskFromContext(ctx,resourceControl));e!=nil{return e}
  if e:=ctx.Err();e!=nil{s.release();return e};return nil
 }
	if e:=ctx.Err();e!=nil{return e}
	select{
	case s.gate<-struct{}{}:
		// Cancellation may race with an available slot; never hand a
		// canceled warm a new engine connection.
		if e:=ctx.Err();e!=nil{s.release();return e}
		return nil
	case <-ctx.Done():return ctx.Err()
	}
}
// Count scans are low-priority engine slices. Never join the normal waiter
// queue: let already waiting reads/writes take the next available slot.
func(s *Store) acquireCountSlice(ctx context.Context)error{
 if s.governor!=nil{
  if e:=s.governor.acquire(ctx,s.gate,taskFromContext(ctx,resourceCount));e!=nil{return e}
  if e:=ctx.Err();e!=nil{s.release();return e};return nil
 }
 ticker:=time.NewTicker(10*time.Millisecond);defer ticker.Stop()
 for{
  if e:=ctx.Err();e!=nil{return e}
  if s.waiterCount()==0{
   select{
   case s.gate<-struct{}{}:
    if e:=ctx.Err();e!=nil{s.release();return e}
    // A foreground admission may have raced the nonblocking send.
    if s.waiterCount()==0{return nil}
    s.release()
   default:
   }
  }
  select{case <-ctx.Done():return ctx.Err();case <-ticker.C:}
 }
}
func(s *Store) release(){<-s.gate;if s.governor!=nil{s.governor.signal()}}
func(s *Store) tryAcquireIdle()bool{
 if s.governor!=nil{return s.governor.tryIdle(s.gate)}
 select{case s.gate<-struct{}{}:return true;default:return false}
}
func(s *Store) db(ctx context.Context)(*sql.DB,error){
	return s.dbBudget(ctx,s.Budget())
}
func(s *Store) dbWithLimits(ctx context.Context,threads,spillMB int)(*sql.DB,error){
	return s.openDB(ctx,EngineBudget{MemoryMB:s.MemoryMB,Threads:threads,SpillMB:spillMB})
}
func(s *Store) dbBudget(ctx context.Context,b EngineBudget)(*sql.DB,error){
	if e:=s.validateBudget(b,resourceSample());e!=nil{return nil,e}
	return s.openDB(ctx,b)
}
func(s *Store) workRoot()string{if s.WorkRoot!=""{return s.WorkRoot};return s.Root}
func(s *Store) openDB(ctx context.Context,b EngineBudget)(*sql.DB,error){
 spillMB,err:=effectiveSpillWithReserve(s.workRoot(),b.SpillMB,s.reservedSpillMB);if err!=nil{return nil,err}
	db,err:=sql.Open("duckdb","");if err!=nil{return nil,err};db.SetMaxOpenConns(1);db.SetMaxIdleConns(1)
	spill:=filepath.Join(s.workRoot(),"spill");if err=os.MkdirAll(spill,0700);err!=nil{db.Close();return nil,err}
	for _,q:=range []string{fmt.Sprintf("SET threads=%d",b.Threads),fmt.Sprintf("SET memory_limit='%dMB'",b.MemoryMB),"SET preserve_insertion_order=false","SET temp_directory="+quote(spill),fmt.Sprintf("SET max_temp_directory_size='%dMB'",spillMB),"SET autoinstall_known_extensions=false","SET autoload_known_extensions=false"}{
		if _,err=db.ExecContext(ctx,q);err!=nil{db.Close();return nil,err}
	}
 if s.recovery!=nil&&s.recovery.strategy!=strategyPerformance{
  applied:=map[string]bool{}
  for _,setting:=range []struct{key,value string}{
   {"allocator_background_threads","true"},
   {"allocator_flush_threshold","'32MiB'"},
   {"allocator_bulk_deallocation_flush_threshold","'64MiB'"},
  }{
   _,e:=db.ExecContext(ctx,"SET "+setting.key+"="+setting.value)
   if ctx.Err()!=nil{db.Close();return nil,ctx.Err()}
   applied[setting.key]=e==nil
  }
  s.engineMu.Lock();s.engine.AllocatorOptions=applied;s.engineMu.Unlock()
 }
	return db,nil
}
func(s *Store) Read(ctx context.Context,fn func(*sql.DB)error)error{
 return s.readWithAdmission(ctx,s.acquire,0,func(_ context.Context,db *sql.DB)error{return fn(db)})
}
// ReadContext makes pressure cancellation visible to the SQL caller.
func(s *Store) ReadContext(ctx context.Context,fn func(context.Context,*sql.DB)error)error{
 return s.readWithAdmission(ctx,s.acquire,0,fn)
}
const logCountSliceTimeout=8*time.Second
func(s *Store) readCountSlice(ctx context.Context,fn func(context.Context,*sql.DB)error)error{
 return s.readWithAdmission(ctx,s.acquireCountSlice,logCountSliceTimeout,fn)
}
func(s *Store) readWithAdmission(ctx context.Context,admit func(context.Context)error,slice time.Duration,fn func(context.Context,*sql.DB)error)(err error){
 ctx=withResourceTask(ctx,s.readTask(ctx,slice>0))
 reportQueryPhase(ctx,"engine_wait",0,0)
 if err=admit(ctx);err!=nil{return fmt.Errorf("engine gate: %w",err)};defer s.release()
 if slice>0{
  var cancel context.CancelFunc
  ctx,cancel=context.WithTimeout(ctx,slice);defer cancel()
  // Inspect the slice context, not the inner pressure context which is
  // canceled during cleanup even after an unrelated query failure.
  sliceCtx:=ctx
  defer func(){if err!=nil&&err!=errResourcePressure&&sliceCtx.Err()!=nil{err=sliceCtx.Err()}}()
 }
 reportQueryPhase(ctx,"engine",0,0)
 b:=s.Budget()
 if s.resourceManaged{
  var sample ResourceSample
  sample,err=s.awaitResourceAdmission(ctx);if err!=nil{return err}
  strategy:=strategyBalanced;if s.recovery!=nil{strategy=s.recovery.strategy}
  if opts,ok:=ctx.Value(rankReadKey{}).(rankReadOptions);ok&&strategy==strategyStable&&s.resourceLane=="admin"{
   b,err=rankingReadBudget(b,sample,opts.warm)
  }else{b,err=strategyReadBudget(strategy,b,sample)}
  if err!=nil{return err}
 }
 task:="read"
 if _,ok:=ctx.Value(exportReadKey{}).(bool);ok{b.Threads=1;task="export"}
 b,releaseLease,err:=s.leaseEngine(ctx,b,true);if err!=nil{return err};defer releaseLease()
 start:=s.startEngineJob(task)
 s.setActiveBudget(b)
 var cancelRead context.CancelCauseFunc
 if s.stableResources(){
  ctx,cancelRead=context.WithCancelCause(ctx)
  s.engineMu.Lock();s.readCancel=cancelRead;s.engineMu.Unlock()
 }
 var db *sql.DB
 defer func(){
  s.engineMu.Lock();s.readCancel=nil;s.engineMu.Unlock()
  s.finishEngineJob(ctx,db,start,err)
  if cancelRead!=nil{cancelRead(nil)}
 }()
 db,err=s.dbBudget(ctx,b);if err!=nil{
  if context.Cause(ctx)==errResourcePressure{return errResourcePressure};return err
 }
 err=fn(ctx,db)
 if context.Cause(ctx)==errResourcePressure{return errResourcePressure}
 return err
}
func pathKindDay(path string)(string,string,bool){
	parts:=strings.Split(filepath.ToSlash(path),"/")
	if len(parts)!=5||parts[0]!="immutable"||(!kindValid(parts[2])&&parts[2]!="rank-state"&&parts[2]!="overview-state")||filepath.Ext(parts[4])!=".parquet"{return "","",false}
	if _,err:=time.Parse("2006-01-02",parts[3]);err!=nil{return "","",false}
	return parts[2],parts[3],true
}
func (s *Store) relation(m Manifest,kind string,start,end int64,all bool)string{return s.relationShard(m,kind,start,end,all,1,0)}
func (s *Store) relationShard(m Manifest,kind string,start,end int64,all bool,parts,bucket int)string{return s.projectedRelation(m,kind,start,end,all,parts,bucket,columns)}
// Projection before the overlay merge allows DuckDB to avoid loading detail,
// UA and other wide columns irrelevant to statistics. Never filter mutable
// fields before selecting the latest revision of an event.
func (s *Store) projectedRelation(m Manifest,kind string,start,end int64,all bool,parts,bucket int,projection string)string{
 return s.projectedIdentityRelation(m,kind,start,end,all,parts,bucket,projection,"TRUE")
}
// identityPredicate is built internally from trusted typed event identities,
// never from mutable filter values or an arbitrary client SQL fragment.
func (s *Store) projectedIdentityRelation(m Manifest,kind string,start,end int64,all bool,parts,bucket int,projection,identityPredicate string)string{
 paths:=[]string{}
	for _,f:=range m.Files{
		k,d,ok:=pathKindDay(f.Path)
		if !ok||k!=kind{continue}
		if !all&&(d<day(start)||d>day(end-1)){continue}
		paths=append(paths,quote(filepath.Join(s.Root,f.Path)))
	}
	if len(paths)==0{return "(SELECT "+projection+" FROM ("+emptyRelation()+"))"}
	// Date and category pruning precede the overlay merge. Source event date
	// must be stable for this beta; historical moved-day detection remains a gate.
	return "(SELECT "+projection+" FROM read_parquet(["+strings.Join(paths,",")+"]) WHERE "+bucketPredicate("site,source_id",parts,bucket)+" AND ("+identityPredicate+") QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY revision DESC,id DESC)=1)"
}
func(s *Store) priorHashes(m Manifest,kind,d string)string{
 paths:=[]string{}
 for _,f:=range m.Files{k,day,ok:=pathKindDay(f.Path);if ok&&k==kind&&day==d{paths=append(paths,quote(filepath.Join(s.Root,f.Path)))}}
 if len(paths)==0{return "(SELECT site,source_id,row_hash FROM ("+emptyRelation()+"))"}
 return "(SELECT p.site,p.source_id,p.row_hash FROM read_parquet(["+strings.Join(paths,",")+"]) p INNER JOIN normalized i USING(site,source_id) QUALIFY row_number() OVER(PARTITION BY p.site,p.source_id ORDER BY p.revision DESC,p.id DESC)=1)"
}
func emptyRelation()string{
	parts:=[]string{}
	for _,f:=range strings.Split(schema,","){p:=strings.Fields(f);parts=append(parts,"CAST(NULL AS "+p[1]+") AS "+p[0])}
	return "SELECT "+strings.Join(parts,",")+" WHERE FALSE"
}
func rowArgs(r Row,seq int64)[]any{return []any{r.ID,r.Site,r.SourceID,r.CreatedAt,r.SubmitTime,r.UpdatedAt,r.UserID,r.Username,r.TokenID,r.TokenName,r.GroupName,r.ModelName,r.ChannelID,r.ChannelName,r.Type,r.Quota,r.PromptTokens,r.CompletionTokens,r.UseTime,r.FrtMS,r.IsStream,r.StreamError,r.IP,r.RequestID,r.UpstreamRequestID,r.LoginMethod,r.MjID,r.TaskID,r.Platform,r.Status,r.Action,r.CacheTokens,r.CacheCreationTokens,r.OriginalQuota,r.StatusCode,r.Detail,r.RowHash,seq}}
func copyProgress(p map[string]Progress)map[string]Progress{out:=map[string]Progress{};for k,v:=range p{out[k]=v};return out}

// Apply writes only changed rows to immutable per-category/day Parquet fragments.
// It publishes source progress and files together. Unchanged days are reused.
// Compaction occurs when a touched day has >=12 fragments. No physical deletion
// of old snapshot files; the free-space guard is enforced before work.
func(s *Store) Apply(ctx context.Context,batches map[string][]Row,progress map[string]Progress,asOf int64,pacer *limits.Limiter)(Manifest,error){
	return s.applyWithCoverage(ctx,batches,progress,asOf,pacer,nil)
}

// Only a completed bulk scan may explicitly change the coverage start. It is
// committed atomically with the source watermarks in the extended manifest.
func dropIncoming(ctx context.Context,db *sql.DB)error{
 for _,name:=range []string{"normalized","incoming"}{if _,e:=db.ExecContext(ctx,"DROP TABLE "+name);e!=nil{return e}}
 return nil
}
type applyOptions struct{Budget EngineBudget; Checkpoint *BulkCheckpoint; DeferRank bool; RebuildDay string; Timing *bulkPageTiming; AdaptiveCatchup *CatchupTuning; OnAdmitted func(EngineBudget)}
func(s *Store) applyWithCoverage(ctx context.Context,batches map[string][]Row,progress map[string]Progress,asOf int64,pacer *limits.Limiter,coverageStart *int64,options ...applyOptions)(result Manifest,err error){
 task:=resourceSync;if len(options)>0{task=resourceMaintenance}
 ctx=withResourceTask(ctx,taskFromContext(ctx,task))
 gateStarted:=time.Now()
 if err=s.acquire(ctx);err!=nil{return Manifest{},err};defer s.release()
 if len(options)>0{recordBulkDuration(options[0].Timing,"gate",gateStarted)}
 return s.applyWithCoverageHeld(ctx,batches,progress,asOf,pacer,coverageStart,options...)
}
// Ordinary stable-mode sync owns the same gate across source buffering and
// publication; other callers acquire it through applyWithCoverage.
func(s *Store) applyWithCoverageHeld(ctx context.Context,batches map[string][]Row,progress map[string]Progress,asOf int64,pacer *limits.Limiter,coverageStart *int64,options ...applyOptions)(result Manifest,err error){
 opt:=applyOptions{Budget:s.Budget()};if len(options)>0{opt=options[0]}
 if s.resourceManaged{
  sample,e:=s.awaitResourceAdmission(ctx);if e!=nil{return s.Current(),e}
  if memoryPressureLevel(sample)>=4{return s.Current(),errResourcePressure}
  strategy:=strategyBalanced;if s.recovery!=nil{strategy=s.recovery.strategy}
  // Explicit maintenance requests retain their validated budgets but obey
  // the same pressure admission; ordinary sync takes the smaller cap.
  if opt.AdaptiveCatchup!=nil&&s.stableResources(){
   opt.Budget,err=s.recovery.catchup.admit(time.Now(),*opt.AdaptiveCatchup,opt.Budget,sample);if err!=nil{return s.Current(),err}
  }else if len(options)==0{opt.Budget,err=strategyReadBudget(strategy,opt.Budget,sample);if err!=nil{return s.Current(),err}}
 }
 task:=resourceSync;if len(options)>0{task=resourceMaintenance}
 ctx=withResourceTask(ctx,taskFromContext(ctx,task))
 var releaseLease func()
 opt.Budget,releaseLease,err=s.leaseEngine(ctx,opt.Budget,len(options)==0);if err!=nil{return s.Current(),err};defer releaseLease()
	start:=s.startEngineJob("write")
	s.setActiveBudget(opt.Budget)
	var db *sql.DB
	defer func(){started:=time.Now();s.finishEngineJob(ctx,db,start,err);recordBulkDuration(opt.Timing,"cleanup",started)}()
	prior:=s.Current()
	coverage:=prior.CoverageStart
	if coverageStart!=nil{coverage=*coverageStart}
	seq:=time.Now().UnixNano();if seq<=prior.Sequence{seq=prior.Sequence+1}
	id:=newID(seq)
	candidate:=Manifest{Manifest:snapshot.Manifest{ID:id,Parent:prior.ID,SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai",Files:append([]snapshot.File(nil),prior.Files...)},Sequence:seq,DataAsOf:asOf,GeneratedAt:time.Now().Unix(),CoverageStart:coverage,Progress:copyProgress(progress),Bulk:cloneBulkCheckpoint(opt.Checkpoint),RestoreFloorSequence:prior.RestoreFloorSequence,RestoreTrustedUntil:prior.RestoreTrustedUntil,RestoreTrustedFrom:prior.RestoreTrustedFrom}
	phaseStarted:=time.Now()
	db,err=s.dbBudget(ctx,opt.Budget);if err!=nil{return prior,err}
 if opt.OnAdmitted!=nil{opt.OnAdmitted(opt.Budget)}
 recordBulkDuration(opt.Timing,"engine",phaseStarted)
	// Create candidate directories lazily when a Parquet file is actually
	// written. Metadata-only progress commits still publish their manifest.
	for _,kind:=range kinds{
		byDay:=map[string][]Row{}
		latest:=map[string]Row{}
		for _,r:=range batches[kind]{
   // Task updated_at repair can see old submissions. Do not silently revive
   // partitions deliberately excluded from a restored lower boundary.
   // An explicit historical import may still extend coverage intentionally.
   if prior.RestoreTrustedFrom>0&&(opt.Checkpoint==nil||opt.Checkpoint.Catchup)&&r.CreatedAt<prior.CoverageStart{continue}
   latest[fmt.Sprintf("%d:%s:%d",len(r.Site),r.Site,r.SourceID)]=r
  }
		for _,r:=range latest{byDay[day(r.CreatedAt)]=append(byDay[day(r.CreatedAt)],r)}
		days:=[]string{};for d:=range byDay{days=append(days,d)};sort.Strings(days)
		for _,d:=range days{
   if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
			// Input is bounded by PG page caps. Reserve estimated staging work;
			// native DuckDB reads/writes are measured separately, not hard capped here.
			if pacer!=nil{
    paceStarted:=time.Now()
				var estimated int64
				for _,r:=range byDay[d]{estimated+=int64(len(r.Detail)+512)}
				for estimated>0{
					part:=estimated;if part>64*1024{part=64*1024}
					if err=pacer.Wait(ctx,part,1);err!=nil{return prior,err}
					estimated-=part
				}
    recordBulkDuration(opt.Timing,"stage_pace",paceStarted)
			}
			phaseStarted=time.Now()
			if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE incoming ("+schema+")");err!=nil{return prior,err}
   if opt.Checkpoint!=nil{
    if err=appendHistoricalRows(ctx,db,byDay[d],seq);err!=nil{return prior,err}
   }else{
			tx,e:=db.BeginTx(ctx,nil);if e!=nil{return prior,e}
			stmt,e:=tx.PrepareContext(ctx,"INSERT INTO incoming VALUES ("+strings.TrimSuffix(strings.Repeat("?,",38),",")+")")
			if e!=nil{tx.Rollback();return prior,e}
			for _,r:=range byDay[d]{if _,e=stmt.ExecContext(ctx,rowArgs(r,seq)...);e!=nil{stmt.Close();tx.Rollback();return prior,e}}
			stmt.Close();if e=tx.Commit();e!=nil{return prior,e}
   }
   recordBulkDuration(opt.Timing,"stage",phaseStarted)
   if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
   phaseStarted=time.Now()
			// Multiple correction/new pages can repeat an identity; last source id
			// is a deterministic tie-break; conflicting source versions remain audit risk.
			if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE normalized AS SELECT * FROM incoming QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY id DESC)=1");err!=nil{return prior,err}
			dt,_:=time.ParseInLocation("2006-01-02",d,tz)
			old:=s.relation(prior,kind,dt.Unix(),dt.AddDate(0,0,1).Unix(),false)
			// Restrict the prior scan to the bounded incoming identities BEFORE
			// revision selection. Only identity/hash metadata participates.
			oldHashes:=s.priorHashes(prior,kind,d)
			changed:="SELECT i.* FROM normalized i LEFT JOIN "+oldHashes+" p USING(site,source_id) WHERE p.row_hash IS NULL OR i.row_hash<>p.row_hash"
			var n int64
			materialized:=opt.Checkpoint!=nil&&!opt.Checkpoint.Catchup
   if materialized{
    if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE candidate_rows AS "+changed);err!=nil{return prior,fmt.Errorf("%s %s identity/hash comparison: %w",kind,d,err)}
    if err=db.QueryRowContext(ctx,"SELECT count(*) FROM candidate_rows").Scan(&n);err!=nil{return prior,err}
   }else{
    if err=db.QueryRowContext(ctx,"SELECT count(*) FROM ("+changed+")").Scan(&n);err!=nil{return prior,fmt.Errorf("%s %s identity/hash comparison: %w",kind,d,err)}
   }
   if n==0{
    if materialized{if _,err=db.ExecContext(ctx,"DROP TABLE candidate_rows");err!=nil{return prior,err}}
    if err=dropIncoming(ctx,db);err!=nil{return prior,err}
    recordBulkDuration(opt.Timing,"compare",phaseStarted)
    continue
   }
			fragments:=0;var physical int64;for _,f:=range candidate.Files{k,day,ok:=pathKindDay(f.Path);if ok&&k==kind&&day==d{fragments++;physical+=f.Rows}}
			q:=changed
			// Never force whole-day wide compaction during historical import.
			// Online compaction is bounded; large days retain exact overlays.
			if !materialized&&!opt.DeferRank&&fragments>=12&&physical+n<=20000{
				q="SELECT "+columns+" FROM (SELECT p.* FROM "+old+" p UNION ALL "+changed+") QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY revision DESC,id DESC)=1"
				kept:=[]snapshot.File{};for _,f:=range candidate.Files{k,dd,ok:=pathKindDay(f.Path);if !(ok&&k==kind&&dd==d){kept=append(kept,f)}};candidate.Files=kept
			}
			if !materialized{if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE candidate_rows AS "+q);err!=nil{return prior,fmt.Errorf("%s %s stage/compact: %w",kind,d,err)}}
			if err=dropIncoming(ctx,db);err!=nil{return prior,err}
			if !materialized{if err=db.QueryRowContext(ctx,"SELECT count(*) FROM candidate_rows").Scan(&n);err!=nil{return prior,err}}
   recordBulkDuration(opt.Timing,"compare",phaseStarted)
   if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
   phaseStarted=time.Now()
			rel:=filepath.Join("immutable",id,kind,d,"rows.parquet")
			path:=filepath.Join(s.Root,rel);if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return prior,err}
			if _,err=db.ExecContext(ctx,"COPY (SELECT * FROM candidate_rows ORDER BY created_at,id) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD, ROW_GROUP_SIZE 16384)");err!=nil{return prior,fmt.Errorf("%s %s Parquet write: %w",kind,d,err)}
   recordBulkDuration(opt.Timing,"parquet",phaseStarted)
   if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
   phaseStarted=time.Now()
			if err=verifyParquet(ctx,db,"candidate_rows",path,columns,"site,source_id",n);err!=nil{return prior,fmt.Errorf("%s %s Parquet readback: %w",kind,d,err)}
			if _,err=db.ExecContext(ctx,"DROP TABLE candidate_rows");err!=nil{return prior,err}
			hash,e:=snapshot.Digest(path);if e!=nil{return prior,e};candidate.Files=append(candidate.Files,snapshot.File{Path:rel,SHA256:hash,Rows:n})
   recordBulkDuration(opt.Timing,"verify",phaseStarted)
			if kind=="common"{
				if opt.DeferRank{removeRankDay(&candidate,d);removeOverviewDay(&candidate,d)}else{
     if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
     if err=s.buildDayState(ctx,db,&candidate,d);err!=nil{return prior,err}
     if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
     if err=s.buildOverviewDay(ctx,db,&candidate,d);err!=nil{return prior,err}
    }
			}
		}
	}
	if opt.RebuildDay!=""{
  if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
  if !hasCurrentDerivedDay(candidate,"rank-state",opt.RebuildDay){if err=s.buildDayState(ctx,db,&candidate,opt.RebuildDay);err!=nil{return prior,err}}
  if err=s.checkWritePressure(ctx);err!=nil{return prior,err}
  if !hasCurrentDerivedDay(candidate,"overview-state",opt.RebuildDay){if err=s.buildOverviewDay(ctx,db,&candidate,opt.RebuildDay);err!=nil{return prior,err}}
 }
	if err=ctx.Err();err!=nil{return prior,err}
	// Empty first import has an explicit typed empty partition, so source
	// coverage and watermarks can still be committed.
	if len(candidate.Files)==0{
		rel:=filepath.Join("immutable",id,"common",day(candidate.CoverageStart),"rows.parquet");path:=filepath.Join(s.Root,rel)
		if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return prior,err}
		if _,err=db.ExecContext(ctx,"COPY ("+emptyRelation()+") TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)");err!=nil{return prior,err}
		hash,e:=snapshot.Digest(path);if e!=nil{return prior,e};candidate.Files=append(candidate.Files,snapshot.File{Path:rel,SHA256:hash,Rows:0})
	}
	// Publication extension encodes progress in the very same manifest file.
	phaseStarted=time.Now()
	extra,err:=json.Marshal(candidate);if err!=nil{return prior,err}
	if err=snapshot.PublishExtended(s.Root,prior.Manifest,candidate.Manifest,extra);err!=nil{
  // fsync can fail after CURRENT was renamed. Reconcile the durable pointer
  // instead of continuing with a stale in-memory writer state.
  actual,e:=snapshot.Load(s.Root);if e!=nil||actual.ID!=candidate.ID{return prior,err}
 }
	recordBulkDuration(opt.Timing,"publish",phaseStarted)
	s.mu.Lock();s.active=candidate;s.versions[candidate.ID]=candidate;s.verified[candidate.ID]=true
	// Keep at most eight in-memory query versions; files are retained on disk.
	for len(s.versions)>8{oldest:="";var seq int64
		for k,v:=range s.versions{if k!=candidate.ID&&(oldest==""||v.Sequence<seq){oldest=k;seq=v.Sequence}}
		if oldest==""{break};delete(s.versions,oldest);delete(s.verified,oldest)
	};s.mu.Unlock()
	return candidate,nil
}
