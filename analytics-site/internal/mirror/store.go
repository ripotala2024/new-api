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
}

// Store owns one Go writer and serialized DuckDB heavy jobs. Active and recently
// issued snapshot IDs remain valid in memory; no automatic file deletion in beta.
type Store struct{
	Root string
	MemoryMB int
	mu sync.RWMutex
	active Manifest
	versions map[string]Manifest
	verified map[string]bool
	gate chan struct{}
	waiting atomic.Int64
	engineMu sync.Mutex
	engine EngineMetrics
}
func NewStore(root string,memory int,coverageStart int64)(*Store,error){
	root,err:=filepath.Abs(root);if err!=nil{return nil,err}
	if err=os.MkdirAll(root,0700);err!=nil{return nil,err}
	s:=&Store{Root:root,MemoryMB:memory,versions:map[string]Manifest{},verified:map[string]bool{},gate:make(chan struct{},1)}
	s.active=Manifest{CoverageStart:coverageStart,Progress:map[string]Progress{}}
	if _,err=os.Stat(filepath.Join(root,"CURRENT"));err==nil{
		m,e:=snapshot.Load(root);if e!=nil{return nil,e}
		raw,e:=os.ReadFile(filepath.Join(root,"manifests",m.ID+".json"));if e!=nil{return nil,e}
		var full Manifest;if e=json.Unmarshal(raw,&full);e!=nil{return nil,e}
		if full.RuleVersion!=RuleVersion||full.Sequence<=0||full.Progress==nil{return nil,errors.New("not an analytics mirror snapshot")}
		full.Manifest=m;s.active=full;s.versions[full.ID]=full;s.verified[full.ID]=true
  parent:=full.Parent
  // Follow only committed ancestry, not directory globs (which can include orphans).
  for len(s.versions)<8&&parent!=""{
   if !strings.HasPrefix(parent,"mirror-")||len(parent)!=26{break}
   if _,ok:=s.versions[parent];ok{break}
   b,e:=os.ReadFile(filepath.Join(root,"manifests",parent+".json"));if e!=nil{break}
   var prior Manifest;if json.Unmarshal(b,&prior)!=nil||prior.ID!=parent||prior.RuleVersion!=RuleVersion{break}
   s.versions[parent]=prior;parent=prior.Parent
  }
	}else if !errors.Is(err,os.ErrNotExist){return nil,err}
	return s,nil
}
func(s *Store) Current()Manifest{s.mu.RLock();defer s.mu.RUnlock();return s.active}
func(s *Store) Version(id string)(Manifest,error){
 s.mu.RLock()
 if id==""||id=="latest"{m:=s.active;s.mu.RUnlock();return m,nil}
 m,ok:=s.versions[id];verified:=s.verified[id];s.mu.RUnlock()
 if !ok{return Manifest{},errors.New("SNAPSHOT_EXPIRED")}
 if verified{return m,nil}
 base,e:=snapshot.LoadID(s.Root,id);if e!=nil{return Manifest{},errors.New("historical snapshot verification failed")}
 m.Manifest=base
 s.mu.Lock();if _,ok=s.versions[id];ok{s.versions[id]=m;s.verified[id]=true};s.mu.Unlock()
 return m,nil
}
func(s *Store) acquire(ctx context.Context)error{
	s.waiting.Add(1);defer s.waiting.Add(-1)
	select{case s.gate<-struct{}{}:return nil;case <-ctx.Done():return ctx.Err()}
}
func(s *Store) release(){<-s.gate}
func(s *Store) db(ctx context.Context)(*sql.DB,error){
	return s.dbWithLimits(ctx,1,256)
}
func(s *Store) dbWithLimits(ctx context.Context,threads,spillMB int)(*sql.DB,error){
	db,err:=sql.Open("duckdb","");if err!=nil{return nil,err};db.SetMaxOpenConns(1);db.SetMaxIdleConns(1)
	spill:=filepath.Join(s.Root,"spill");if err=os.MkdirAll(spill,0700);err!=nil{db.Close();return nil,err}
	for _,q:=range []string{fmt.Sprintf("SET threads=%d",threads),fmt.Sprintf("SET memory_limit='%dMB'",s.MemoryMB),"SET temp_directory="+quote(spill),fmt.Sprintf("SET max_temp_directory_size='%dMB'",spillMB),"SET autoinstall_known_extensions=false","SET autoload_known_extensions=false"}{
		if _,err=db.ExecContext(ctx,q);err!=nil{db.Close();return nil,err}
	}
	return db,nil
}
func(s *Store) Read(ctx context.Context,fn func(*sql.DB)error)(err error){
	if err=s.acquire(ctx);err!=nil{return err};defer s.release()
	start:=s.startEngineJob("read")
	var db *sql.DB
	defer func(){s.finishEngineJob(ctx,db,start,err)}()
	db,err=s.db(ctx);if err!=nil{return err}
	return fn(db)
}
func pathKindDay(path string)(string,string,bool){
	parts:=strings.Split(filepath.ToSlash(path),"/")
	if len(parts)!=5||parts[0]!="immutable"||(!kindValid(parts[2])&&parts[2]!="rank-state")||filepath.Ext(parts[4])!=".parquet"{return "","",false}
	if _,err:=time.Parse("2006-01-02",parts[3]);err!=nil{return "","",false}
	return parts[2],parts[3],true
}
func (s *Store) relation(m Manifest,kind string,start,end int64,all bool)string{
	paths:=[]string{}
	for _,f:=range m.Files{
		k,d,ok:=pathKindDay(f.Path)
		if !ok||k!=kind{continue}
		if !all&&(d<day(start)||d>day(end-1)){continue}
		paths=append(paths,quote(filepath.Join(s.Root,f.Path)))
	}
	if len(paths)==0{return "("+emptyRelation()+")"}
	// Date and category pruning precede the overlay merge. Source event date
	// must be stable for this beta; historical moved-day detection remains a gate.
	return "(SELECT "+columns+" FROM read_parquet(["+strings.Join(paths,",")+"]) QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY revision DESC,id DESC)=1)"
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
func(s *Store) applyWithCoverage(ctx context.Context,batches map[string][]Row,progress map[string]Progress,asOf int64,pacer *limits.Limiter,coverageStart *int64)(result Manifest,err error){
	if err=s.acquire(ctx);err!=nil{return Manifest{},err};defer s.release()
	start:=s.startEngineJob("write")
	var db *sql.DB
	defer func(){s.finishEngineJob(ctx,db,start,err)}()
	prior:=s.Current()
	coverage:=prior.CoverageStart
	if coverageStart!=nil{coverage=*coverageStart}
	seq:=time.Now().UnixNano();if seq<=prior.Sequence{seq=prior.Sequence+1}
	id:=newID(seq)
	candidate:=Manifest{Manifest:snapshot.Manifest{ID:id,Parent:prior.ID,SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai",Files:append([]snapshot.File(nil),prior.Files...)},Sequence:seq,DataAsOf:asOf,GeneratedAt:time.Now().Unix(),CoverageStart:coverage,Progress:copyProgress(progress)}
	db,err=s.db(ctx);if err!=nil{return prior,err}
	// Single candidate directory; orphan versions are never discovered by glob.
	dir:=filepath.Join(s.Root,"immutable",id)
	if err=os.MkdirAll(dir,0700);err!=nil{return prior,err}
	for _,kind:=range kinds{
		byDay:=map[string][]Row{}
		latest:=map[string]Row{}
		for _,r:=range batches[kind]{latest[fmt.Sprintf("%d:%s:%d",len(r.Site),r.Site,r.SourceID)]=r}
		for _,r:=range latest{byDay[day(r.CreatedAt)]=append(byDay[day(r.CreatedAt)],r)}
		days:=[]string{};for d:=range byDay{days=append(days,d)};sort.Strings(days)
		for _,d:=range days{
			// Input is bounded by PG page caps. Reserve estimated staging work;
			// native DuckDB reads/writes are measured separately, not hard capped here.
			if pacer!=nil{
				var estimated int64
				for _,r:=range byDay[d]{estimated+=int64(len(r.Detail)+512)}
				for estimated>0{
					part:=estimated;if part>64*1024{part=64*1024}
					if err=pacer.Wait(ctx,part,1);err!=nil{return prior,err}
					estimated-=part
				}
			}
			if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE incoming ("+schema+")");err!=nil{return prior,err}
			tx,e:=db.BeginTx(ctx,nil);if e!=nil{return prior,e}
			stmt,e:=tx.PrepareContext(ctx,"INSERT INTO incoming VALUES ("+strings.TrimSuffix(strings.Repeat("?,",38),",")+")")
			if e!=nil{tx.Rollback();return prior,e}
			for _,r:=range byDay[d]{if _,e=stmt.ExecContext(ctx,rowArgs(r,seq)...);e!=nil{stmt.Close();tx.Rollback();return prior,e}}
			stmt.Close();if e=tx.Commit();e!=nil{return prior,e}
			// Multiple correction/new pages can repeat an identity; last source id
			// is a deterministic tie-break; conflicting source versions remain audit risk.
			if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE normalized AS SELECT * FROM incoming QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY id DESC)=1");err!=nil{return prior,err}
			dt,_:=time.ParseInLocation("2006-01-02",d,tz)
			old:=s.relation(prior,kind,dt.Unix(),dt.AddDate(0,0,1).Unix(),false)
			changed:="SELECT i.* FROM normalized i LEFT JOIN "+old+" p USING(site,source_id) WHERE p.row_hash IS NULL OR i.row_hash<>p.row_hash"
			var n int64
			if err=db.QueryRowContext(ctx,"SELECT count(*) FROM ("+changed+")").Scan(&n);err!=nil{return prior,err}
			if n==0{continue}
			fragments:=0;for _,f:=range candidate.Files{k,day,ok:=pathKindDay(f.Path);if ok&&k==kind&&day==d{fragments++}}
			q:=changed
			if fragments>=12{
				q="SELECT "+columns+" FROM (SELECT p.* FROM "+old+" p UNION ALL "+changed+") QUALIFY row_number() OVER(PARTITION BY site,source_id ORDER BY revision DESC,id DESC)=1"
				kept:=[]snapshot.File{};for _,f:=range candidate.Files{k,dd,ok:=pathKindDay(f.Path);if !(ok&&k==kind&&dd==d){kept=append(kept,f)}};candidate.Files=kept
			}
			if _,err=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE candidate_rows AS "+q);err!=nil{return prior,err}
			if err=db.QueryRowContext(ctx,"SELECT count(*) FROM candidate_rows").Scan(&n);err!=nil{return prior,err}
			rel:=filepath.Join("immutable",id,kind,d,"rows.parquet")
			path:=filepath.Join(s.Root,rel);if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return prior,err}
			if _,err=db.ExecContext(ctx,"COPY (SELECT * FROM candidate_rows ORDER BY created_at,id) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)");err!=nil{return prior,err}
			var diff int64
			left:="SELECT "+columns+" FROM candidate_rows";right:="SELECT "+columns+" FROM read_parquet("+quote(path)+")"
			if err=db.QueryRowContext(ctx,"SELECT count(*) FROM (("+left+" EXCEPT ALL "+right+") UNION ALL ("+right+" EXCEPT ALL "+left+"))").Scan(&diff);err!=nil||diff!=0{return prior,errors.New("staged Parquet field validation failed")}
			hash,e:=snapshot.Digest(path);if e!=nil{return prior,e};candidate.Files=append(candidate.Files,snapshot.File{Path:rel,SHA256:hash,Rows:n})
			if kind=="common"{if err=s.buildDayState(ctx,db,&candidate,d);err!=nil{return prior,err}}
		}
	}
	// Empty first import has an explicit typed empty partition, so source
	// coverage and watermarks can still be committed.
	if len(candidate.Files)==0{
		rel:=filepath.Join("immutable",id,"common",day(candidate.CoverageStart),"rows.parquet");path:=filepath.Join(s.Root,rel)
		if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return prior,err}
		if _,err=db.ExecContext(ctx,"COPY ("+emptyRelation()+") TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)");err!=nil{return prior,err}
		hash,e:=snapshot.Digest(path);if e!=nil{return prior,e};candidate.Files=append(candidate.Files,snapshot.File{Path:rel,SHA256:hash,Rows:0})
	}
	// Publication extension encodes progress in the very same manifest file.
	extra,err:=json.Marshal(candidate);if err!=nil{return prior,err}
	if err=snapshot.PublishExtended(s.Root,prior.Manifest,candidate.Manifest,extra);err!=nil{
  // fsync can fail after CURRENT was renamed. Reconcile the durable pointer
  // instead of continuing with a stale in-memory writer state.
  actual,e:=snapshot.Load(s.Root);if e!=nil||actual.ID!=candidate.ID{return prior,err}
 }
	s.mu.Lock();s.active=candidate;s.versions[candidate.ID]=candidate;s.verified[candidate.ID]=true
	// Keep at most eight in-memory query versions; files are retained on disk.
	for len(s.versions)>8{oldest:="";var seq int64
		for k,v:=range s.versions{if k!=candidate.ID&&(oldest==""||v.Sequence<seq){oldest=k;seq=v.Sequence}}
		if oldest==""{break};delete(s.versions,oldest);delete(s.verified,oldest)
	};s.mu.Unlock()
	return candidate,nil
}
