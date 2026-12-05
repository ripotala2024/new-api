package mirror

import(
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/config"
	"github.com/QuantumNous/new-api/analytics-site/internal/limits"
)

type SyncStatus struct{
	Running bool `json:"running"`
	Paused bool `json:"paused"`
 PGMaintenanceHold bool `json:"pg_maintenance_hold,omitempty"`
 Intent SyncIntentStatus `json:"intent"`
 CatchupTuning *CatchupTuning `json:"catchup_tuning,omitempty"`
	LastStarted int64 `json:"last_started"`
	LastFinished int64 `json:"last_finished"`
	LastError string `json:"last_error"`
	Rows int `json:"rows"`
	Inventory map[string]bool `json:"inventory"`
	Bulk BulkImportStatus `json:"bulk_import"`
	Checkpoint *BulkCheckpoint `json:"bulk_checkpoint,omitempty"`
	ObservedAt int64 `json:"observed_at"`
	SnapshotID string `json:"snapshot_id"`
}
type Syncer struct{
 pgMaintenanceKeepPaused bool
 intentPath,intentIdentity,intentActivation string
	Store *Store
	Source Source
	mu sync.Mutex
	cfg config.Config
	status SyncStatus
	runs []RunRecord
	HistoryDays int
	trigger chan struct{}
	bulkCancel context.CancelFunc
	bulkDone chan struct{}
	bulkBudget EngineBudget
	bulkCheckpoint *BulkCheckpoint
 derivedRebuilding bool
 identityChecking bool
 activationPending bool
 beforeSync func()
}
func NewSyncer(store *Store,source Source,cfg config.Config,historyDays int)*Syncer{
	s:=&Syncer{Store:store,Source:source,cfg:cfg,HistoryDays:historyDays,trigger:make(chan struct{},1)};s.loadRuns()
	if cfg.Validate()==nil{s.cfg=cfg.WithDefaults();store.setBudget(configBudget(s.cfg))}
	if cp:=store.Current().Bulk;cp!=nil&&validBulkCheckpoint(cp){
		s.status.Paused=true
		s.status.Rows=cp.Rows
		s.status.LastStarted=cp.Started
		s.status.Bulk=checkpointStatus(cp,"interrupted")
	}
	return s
}
func (s *Syncer) Status() SyncStatus {
 s.mu.Lock()
 defer s.mu.Unlock()
 m:=s.Store.Current()
 out:=s.status
 if out.CatchupTuning!=nil{
  if out.CatchupTuning.Scope=="quick"&&(!out.Running||!out.Bulk.Catchup)||out.CatchupTuning.Scope=="ordinary"&&(out.Paused||!out.Running&&catchupLag(m,time.Now().Unix())<3600){out.CatchupTuning=nil}
 }
 out.Checkpoint=cloneBulkCheckpoint(m.Bulk)
 out.ObservedAt=time.Now().Unix()
 out.SnapshotID=m.ID
 // CURRENT is committed before the worker updates its telemetry. Reconcile
 // the committed counters for this job only; never resurrect another job,
 // overwrite stopping/terminal state, or replace rank/publish telemetry.
 cp:=out.Checkpoint
 st:=&out.Bulk
 if cp!=nil && cp.ID==st.ID && (st.State=="running"||st.State=="stopping") &&
  (cp.Pages>st.Pages||cp.Rows>st.Rows||cp.KindIndex>st.CompletedKinds&&(!cp.Catchup||cp.KindIndex<len(kinds)||cp.TaskRepairDone)) {
  durable:=checkpointStatus(cp,st.State)
  st.Rows,st.Pages,st.KindRows,st.CompletedKinds=durable.Rows,durable.Pages,durable.KindRows,durable.CompletedKinds
  out.Rows=durable.Rows
  if st.Phase!="rank"&&st.Phase!="publish" {
   st.Kind,st.Phase,st.CursorUnix=durable.Kind,durable.Phase,durable.CursorUnix
   st.TaskRepairDone=durable.TaskRepairDone
  }
  if cp.Pages>s.status.Bulk.Pages {
   st.LastPageAt=m.GeneratedAt
   // A publication timestamp is not a measured batch duration.
   st.Rate=0;st.LastBatchRows=0;st.LastBatchBytes=0;st.LastBatchStop="";st.LastBatchTiming=nil
  }
 }
 return out
}
func (s *Syncer) Config()config.Config{s.mu.Lock();defer s.mu.Unlock();return s.cfg}
func (s *Syncer) SetConfig(c config.Config)error{if err:=c.Validate();err!=nil{return err};s.mu.Lock();defer s.mu.Unlock();s.cfg=c.WithDefaults();s.Store.setBudget(configBudget(s.cfg));return nil}
// Settings writes serialize with writer admission. Existing read connections
// retain their old budget; newly opened connections use the saved budget.
func (s *Syncer) SaveConfig(c config.Config)error{
 c=c.WithDefaults();if e:=c.Validate();e!=nil{return e}
 sample:=resourceSample()
  if e:=validateOrdinaryBudget(configBudget(c),sample);e!=nil{return e}
  if e:=s.Store.validateBudget(configBudget(c),sample);e!=nil{return e}
 s.mu.Lock();defer s.mu.Unlock()
 if s.status.Running{return errBulkBusy}
 if e:=durableJSON(filepath.Join(s.Store.Root,"settings.json"),c);e!=nil{return fmt.Errorf("persist settings: %w",e)}
 s.cfg=c;s.Store.setBudget(configBudget(c));return nil
}
func (s *Syncer) Pause(p bool){s.mu.Lock();if p||!s.status.PGMaintenanceHold{s.status.Paused=p};s.mu.Unlock()}
// A running auto-resuming catchup owns the pause state. Refuse conflicting
// operator requests rather than acknowledging a pause we cannot honor.
func(s *Syncer) RequestPause()bool{return s.requestPause()==nil}
func(s *Syncer) requestPause()error{
 s.mu.Lock();defer s.mu.Unlock()
 if s.bulkCancel!=nil&&s.status.Bulk.Catchup&&s.status.Bulk.AutoResume{return errCatchupAutoResume}
 if s.status.PGMaintenanceHold{s.pgMaintenanceKeepPaused=true}
 e:=s.setSyncIntentLocked(false,"operator_pause")
 if s.Store!=nil&&s.Store.stableResources(){s.Store.recovery.catchup.reset();s.status.CatchupTuning=nil}
 return e
}
// Resume cannot release maintenance mode while a bulk job is active.
func (s *Syncer) Resume() bool {return s.requestResume()==nil}
func (s *Syncer) requestResume()error {
 s.mu.Lock(); defer s.mu.Unlock()
 if s.bulkCancel != nil || s.derivedRebuilding || s.identityChecking || s.activationPending || s.status.PGMaintenanceHold { return errBulkBusy }
 if cp:=s.Store.Current().Bulk;cp!=nil&&cp.Catchup{return errBulkBusy}
 return s.setSyncIntentLocked(true,"operator_resume")
}
func (s *Syncer) Trigger(){select{case s.trigger<-struct{}{}:default:}}
func (s *Syncer) Run(ctx context.Context,onPublish func(Manifest)){
	s.Trigger()
	for{
		cfg:=s.Config();timer:=time.NewTimer(time.Duration(cfg.SyncIntervalSeconds)*time.Second)
		select{case <-ctx.Done():timer.Stop();return;case <-timer.C:case <-s.trigger:timer.Stop()}
		if s.Status().Paused{continue}
  cfg=s.Config() // a hot-update trigger must use the new timeout as well
		job,cancel:=context.WithTimeout(ctx,time.Duration(cfg.SyncIntervalSeconds)*time.Second)
		m,err:=s.Once(job);cancel()
		if err==nil&&onPublish!=nil{onPublish(m)}
		// Catch-up remains bounded but does not wait 120s between small pages.
		if err==nil&&(m.DataAsOf<time.Now().Unix()-int64(cfg.SyncIntervalSeconds*2)||handoffPending(m)||taskRepairPending(m)){
			t:=time.NewTimer(2*time.Second);select{case <-ctx.Done():t.Stop();return;case <-t.C:s.Trigger()}
		}
	}
}
// The row cap adapts to backlog, but Source.Pull's byte cap and the normal
// application pacing budget remain unchanged.
func catchupBatch(asOf, now int64) int {
	if asOf<=0 { return 500 }
	lag:=now-asOf
	if lag>=6*3600 { return 5000 }
	if lag>=3600 { return 1000 }
	return 500
}
func handoffPending(m Manifest) bool {
	for _,p:=range m.Progress { if p.HandoffFrom>0 { return true } }
	return false
}
// The task repair cursor is an updated_at cursor, never a submit_time
// watermark. Rewind the last second if needed, preserving an unfinished
// repair or source handoff, and retain the ordinary correction overlap.
func taskRepairStart(p Progress,coverage,proposed int64)int64{
 start:=proposed
 if p.Repair.Stamp>0{
  if p.Repair.Stamp<start{start=p.Repair.Stamp}
 }else if p.HandoffFrom==0&&coverage>0&&coverage<start{
  // Old snapshots without any task repair provenance need a conservative,
  // bounded scan from the existing coverage floor, not today's cutoff.
  start=coverage
 }
 if p.HandoffFrom>0&&p.HandoffFrom<start{start=p.HandoffFrom}
 if start<coverage{start=coverage}
 return start
}
func taskRepairPending(m Manifest)bool{
 p:=m.Progress["task"]
 return p.RepairEnd>0&&p.Repair.Stamp<p.RepairEnd||
  m.DataAsOf>m.CoverageStart&&p.Repair.Stamp<m.DataAsOf
}
func(s *Syncer) Once(ctx context.Context)(Manifest,error){
 return s.once(ctx,s.Source,time.Now)
}
// The same implementation is exercised with a bounded synthetic source in
// tests. Only the real source and clock are selected by the public entry.
func(s *Syncer) once(ctx context.Context,source bulkSource,now func()time.Time)(m Manifest,err error){
 ctx=withResourceTask(ctx,resourceSync)
	s.mu.Lock();if s.status.Running||s.status.Paused||s.status.PGMaintenanceHold{s.mu.Unlock();return s.Store.Current(),errors.New("sync busy or paused")}
	s.status.Running=true;s.status.LastStarted=time.Now().Unix();cfg:=s.cfg;before:=s.beforeSync;s.status.CatchupTuning=nil;s.mu.Unlock()
 if before!=nil{before()}
	defer func(){
  s.mu.Lock();s.status.Running=false;s.status.LastFinished=time.Now().Unix()
  result:="success";if err!=nil{result="failed";s.status.LastError=scrub(err.Error());if s.Store.stableResources(){s.Store.recovery.catchup.reset()}}else{s.status.LastError=""}
  rows:=s.status.Rows;if err!=nil{rows=0}
  s.runs=append(s.runs,RunRecord{Started:s.status.LastStarted,Finished:s.status.LastFinished,Rows:rows,SnapshotID:m.ID,Result:result,Error:s.status.LastError})
  if len(s.runs)>100{s.runs=s.runs[len(s.runs)-100:]}
  _=durableJSON(filepath.Join(s.Store.Root,"sync-runs.json"),s.runs)
  s.mu.Unlock()
 }()
	if err=source.Validate();err!=nil{return s.Store.Current(),err}
	if err=checkFree(s.Store.Root);err!=nil{return s.Store.Current(),err}
	inv,e:=source.Inventory(ctx);if e!=nil{return s.Store.Current(),e}
	s.mu.Lock();s.status.Inventory=inv;s.mu.Unlock()
	for _,k:=range append(append([]string{},kinds...),"channels","users"){if !inv[k]{return s.Store.Current(),errors.New("single PG source missing required relation or SELECT grant: "+k)}}
	old:=s.Store.Current();progress:=copyProgress(old.Progress)
	batches:=map[string][]Row{};cutoff:=now().Unix()-2;asOf:=cutoff;total:=0
 level:=0
 batchSize:=catchupBatch(old.DataAsOf,cutoff)
 var tuning CatchupTuning
 if s.Store.stableResources(){
  if err=s.Store.acquire(ctx);err!=nil{return old,err};defer s.Store.release()
  sample,e:=s.Store.awaitResourceAdmission(ctx);level=memoryPressureLevel(sample)
  var observed memoryObservation
  tuning,observed=s.planCatchup("ordinary","ordinary","scan",catchupLag(old,cutoff),batchSize,s.Store.Budget(),sample)
  if e!=nil{return old,e}
  defer func(){s.finishCatchup(tuning,observed,err)}()
  batchSize=tuning.BatchRows
  // Bound raw bytes as well as rows; a round can buffer several kinds.
  ctx=context.WithValue(ctx,sourceBatchMBKey{},defaultSourceBatchMB)
 }else{
  if s.Store.resourceManaged{
   level=memoryPressureLevel(resourceSample());if level>=4{return old,errResourcePressure}
   ctx=context.WithValue(ctx,sourceBatchMBKey{},defaultSourceBatchMB)
  }
  batchSize=adaptiveSyncBatch(batchSize,level)
 }
 // Do not collect further pages while existing anonymous memory is already
 // high; the uncommitted batch/cursor is discarded and retried next round.
 checkPressure:=func()error{
  if e:=ctx.Err();e!=nil{return e}
  if s.Store.stableResources(){
   sample:=resourceSample()
   rows,e:=s.Store.recovery.catchup.restrictRows(time.Now(),tuning,batchSize,sample)
   if e!=nil{return e}
   if rows<batchSize{
    batchSize=rows;tuning.BatchRows=rows;tuning.Tier=0;tuning.Reason="pressure_downshift"
    tuning.MemoryMB=min(tuning.MemoryMB,256);if memoryPressureLevel(sample)>=1{tuning.MemoryMB=min(tuning.MemoryMB,192)}
    tuning.UpdatedAt=time.Now().Unix();s.setCatchupTuning(tuning)
   }
  }else if s.Store.resourceManaged{
   level=max(level,memoryPressureLevel(resourceSample()))
   if level>=4{return errResourcePressure}
   batchSize=adaptiveSyncBatch(batchSize,level)
  }
  return nil
 }
 for _,kind:=range kinds{
  if e:=checkPressure();e!=nil{return old,e}
		spec:=specs[kind];p:=progress[kind];upper:=cutoff*spec.Scale
		if p.New.Stamp==0{p.New=Cursor{Stamp:old.CoverageStart*spec.Scale}}
		page,e:=source.Pull(ctx,kind,"created",p.New,upper,batchSize);if e!=nil{return old,e}
		p=observeCreatedPage(p,page,spec.Scale)
		batches[kind]=append(batches[kind],page.Rows...);p.New=page.Next;p.AsOf=p.New.Stamp/spec.Scale;total+=len(page.Rows)
		// Keep a frozen repair cursor until every page in the correction range
		// is read. For tasks use updated_at to capture old task state changes.
		mode:="created";scale:=spec.Scale
		if kind=="task"{mode="updated";scale=1}
  // Once we have a covered interval, old task updates must make
  // progress even if the task submit-time stream never exhausts.
  // Retain the existing initial-import and other-category behavior.
  repairDue:=page.Exhausted||kind=="task"&&(old.DataAsOf>old.CoverageStart||p.RepairEnd>0||p.HandoffFrom>0)
  if repairDue{
			if p.RepairEnd==0{
				start:=cutoff-int64(cfg.CorrectionSeconds)
				if p.HandoffFrom>0&&p.HandoffFrom<start{start=p.HandoffFrom}
				if kind=="task"{start=taskRepairStart(p,old.CoverageStart,start)}
				if start<old.CoverageStart{start=old.CoverageStart}
				p.Repair=Cursor{Stamp:start*scale};p.RepairEnd=cutoff*scale
			}
			repairBatch:=250;if p.HandoffFrom>0||(kind=="task"&&cutoff-p.Repair.Stamp>3600){repairBatch=batchSize;if repairBatch<1000{repairBatch=1000}}
			if e:=checkPressure();e!=nil{return old,e}
   repairLimit:=adaptiveSyncBatch(repairBatch,level)
   if s.Store.stableResources(){repairLimit=min(repairLimit,batchSize)}
   repair,e:=source.Pull(ctx,kind,mode,p.Repair,p.RepairEnd,repairLimit);if e!=nil{return old,e}
			batches[kind]=append(batches[kind],repair.Rows...);total+=len(repair.Rows);p.Repair=repair.Next
			if repair.Exhausted{p.RepairEnd=0;p.HandoffFrom=0}
  }
  if page.Exhausted{
			// Low-frequency historical correction sweep, persisted per-table cursor.
			// No deletion inference from absent rows; only explicit row updates.
			if p.HistoryEnd==0&&cutoff-p.HistoryCheckedAt>=3600{
				start:=cutoff-int64(s.HistoryDays)*86400;if start<old.CoverageStart{start=old.CoverageStart}
				p.History=Cursor{Stamp:start*spec.Scale};p.HistoryEnd=(cutoff-int64(cfg.CorrectionSeconds))*spec.Scale
			}
			if p.HistoryEnd>p.History.Stamp{
				if e:=checkPressure();e!=nil{return old,e}
    h,e:=source.Pull(ctx,kind,"created",p.History,p.HistoryEnd,100);if e!=nil{return old,e}
				batches[kind]=append(batches[kind],h.Rows...);total+=len(h.Rows);p.History=h.Next
				if h.Exhausted{p.HistoryEnd=0;p.HistoryCheckedAt=cutoff}
			}else{p.HistoryEnd=0;p.HistoryCheckedAt=cutoff}
		}
		progress[kind]=p;if p.AsOf<asOf{asOf=p.AsOf}
	}
	pacer,e:=limits.New(int64(cfg.IOBytesPerSecond),int64(cfg.IOOpsPerSecond));if e!=nil{return old,e}
 if e:=checkPressure();e!=nil{return old,e}
 if s.Store.stableResources(){m,e=s.Store.applyWithCoverageHeld(ctx,batches,progress,asOf,pacer,nil,s.tuneApply(applyOptions{Budget:s.Store.Budget()},tuning))}else{m,e=s.Store.Apply(ctx,batches,progress,asOf,pacer)}
 if e!=nil{return old,e}
	s.mu.Lock();s.status.Rows=total;s.mu.Unlock();return m,nil
}

const defaultBulkBatchSize = 5000
const maxBulkDays = 365

var errBulkBusy = errors.New("sync busy")
var errBulkRange = errors.New("invalid bulk import date range")
var errBulkBatch = errors.New("invalid bulk import batch size")
var errBulkSourceTimeout = errors.New("invalid bulk source timeout")
var errBulkSourceBatchBudget = errors.New("invalid or unsafe historical source batch byte budget")
var errBulkPause = errors.New("pause ordinary sync first")
var errBulkJob = errors.New("bulk job not active or changed")
var errBulkCheckpoint = errors.New("bulk checkpoint missing, invalid or changed")

// One job per service process. Status is copied by value under Syncer.mu.
// Rate is the latest committed page's end-to-end throughput, not a row-count estimate.
type BulkImportStatus struct {
	ID string `json:"id"`
	State string `json:"state"`
	From int64 `json:"from"`
	To int64 `json:"to"`
	BatchSize int `json:"batch_size"`
	EffectiveBatch int `json:"effective_batch_size"`
	Budget EngineBudget `json:"budget"`
	Retries int `json:"retries"`
 SourceRetries int `json:"source_retries"`
 SourceTimeoutSeconds int `json:"source_timeout_seconds"`
 SourceBatchMB int `json:"source_batch_mb"`
 LastBatchRows int `json:"last_batch_rows,omitempty"`
 LastBatchBytes int `json:"last_batch_bytes,omitempty"`
 LastBatchStop string `json:"last_batch_stop,omitempty"`
 LastBatchTiming *bulkPageTiming `json:"last_batch_timing,omitempty"`
 RecentBatchTiming *bulkTimingSummary `json:"recent_batch_timing,omitempty"`
 RankRebuildMS int64 `json:"rank_rebuild_ms"`
 RankLastDayMS int64 `json:"rank_last_day_ms"`
 RankRebuiltDays int `json:"rank_rebuilt_days"`
 RankDayStartedAt int64 `json:"rank_day_started_at,omitempty"`
 FinalPublishMS int64 `json:"final_publish_ms"`
 SourceRetryReason string `json:"source_retry_reason,omitempty"`
	Phase string `json:"phase"`
	RankDay string `json:"rank_day,omitempty"`
	RankDaysRemaining int `json:"rank_days_remaining"`
	Started int64 `json:"started"`
	Finished int64 `json:"finished"`
	Kind string `json:"kind"`
	CompletedKinds int `json:"completed_kinds"`
	KindRows [4]int `json:"kind_rows"`
	Rows int `json:"rows"`
	Pages int `json:"pages"`
	CursorUnix int64 `json:"cursor_unix"`
	Rate float64 `json:"rows_per_second"`
	LastPageAt int64 `json:"last_page_at"`
	Error string `json:"error,omitempty"`
 Catchup bool `json:"catchup,omitempty"`
 IOBytesPerSecond int64 `json:"io_bytes_per_second,omitempty"`
 AutoResume bool `json:"auto_resume,omitempty"`
 TaskRepairFrom int64 `json:"task_repair_from,omitempty"`
 TaskRepairDone bool `json:"task_repair_done,omitempty"`
}

// A checkpoint is committed INSIDE the same immutable manifest as its
// applied data. There is no sidecar cursor that can get ahead of CURRENT.
type BulkCheckpoint struct{
 ID string `json:"id"`
 From int64 `json:"from"`
 To int64 `json:"to"`
 CertifiedEnd int64 `json:"certified_end"`
 Started int64 `json:"started"`
 KindIndex int `json:"kind_index"`
 Cursor Cursor `json:"cursor"`
 Rows int `json:"rows"`
 Pages int `json:"pages"`
 KindRows [4]int `json:"kind_rows"`
 LastCreatedPositions [4]Cursor `json:"last_created_positions,omitempty"`
 SourceTimeoutSeconds int `json:"source_timeout_seconds,omitempty"`
 SourceBatchMB int `json:"source_batch_mb,omitempty"`
 BatchSize int `json:"batch_size"`
 Budget EngineBudget `json:"budget"`
 Catchup bool `json:"catchup,omitempty"`
 IOBytesPerSecond int64 `json:"io_bytes_per_second,omitempty"`
 IOOpsPerSecond int64 `json:"io_ops_per_second,omitempty"`
 AutoResume bool `json:"auto_resume,omitempty"`
 // Independent updated_at phase. All fields zero denotes a pre-upgrade
 // checkpoint; resuming one initializes the missing phase before publish.
 TaskRepairFrom int64 `json:"task_repair_from,omitempty"`
 TaskRepairCursor Cursor `json:"task_repair_cursor,omitempty"`
 TaskRepairDone bool `json:"task_repair_done,omitempty"`
}
func cloneBulkCheckpoint(cp *BulkCheckpoint)*BulkCheckpoint{if cp==nil{return nil};v:=*cp;return &v}
func validBulkCheckpoint(cp *BulkCheckpoint)bool{
 if cp==nil||cp.ID==""||!validBulkRange(cp.From,cp.To)||cp.CertifiedEnd>cp.To||cp.KindIndex<0||cp.KindIndex>len(kinds)||cp.Rows<0||cp.Pages<0||cp.BatchSize<1||cp.BatchSize>MaxBatchRows{return false}
 if cp.SourceTimeoutSeconds!=0&&!validBulkSourceTimeout(cp.SourceTimeoutSeconds){return false}
 if cp.SourceBatchMB!=0&&!validSourceBatchMB(cp.SourceBatchMB){return false}
 if cp.Catchup&&bulkSourceBatchMB(cp.SourceBatchMB)!=defaultSourceBatchMB{return false}
 if cp.Catchup{if !validCatchupRate(cp.IOBytesPerSecond)||cp.IOOpsPerSecond<0||cp.IOOpsPerSecond>100000||cp.CertifiedEnd!=cp.To{return false}}else if cp.IOBytesPerSecond!=0||cp.IOOpsPerSecond!=0||cp.AutoResume{return false}
 if cp.TaskRepairFrom==0{
  if cp.TaskRepairCursor!=(Cursor{})||cp.TaskRepairDone{return false}
 }else{
  if !cp.Catchup||cp.TaskRepairFrom<0||cp.TaskRepairFrom>cp.From||cp.TaskRepairCursor.Stamp<cp.TaskRepairFrom||cp.TaskRepairCursor.Stamp>cp.CertifiedEnd||cp.TaskRepairCursor.ID<0{return false}
  if cp.TaskRepairDone{
   if cp.KindIndex!=len(kinds)||cp.TaskRepairCursor!=(Cursor{Stamp:cp.CertifiedEnd}){return false}
  }else{
   if cp.TaskRepairCursor.Stamp>=cp.CertifiedEnd{return false}
   if cp.KindIndex<len(kinds)&&cp.TaskRepairCursor!=(Cursor{Stamp:cp.TaskRepairFrom}){return false}
  }
 }
 sum:=0;for _,n:=range cp.KindRows{if n<0{return false};sum+=n};if sum!=cp.Rows{return false}
 if cp.KindIndex==len(kinds){return cp.Cursor==(Cursor{})}
 scale:=specs[kinds[cp.KindIndex]].Scale
 return cp.Cursor.Stamp>=cp.From*scale&&cp.Cursor.Stamp<=cp.To*scale&&cp.Cursor.ID>=0
}
func checkpointStatus(cp *BulkCheckpoint,state string)BulkImportStatus{
 st:=BulkImportStatus{ID:cp.ID,State:state,From:cp.From,To:cp.To,Started:cp.Started,BatchSize:cp.BatchSize,EffectiveBatch:cp.BatchSize,SourceTimeoutSeconds:bulkSourceTimeout(cp.SourceTimeoutSeconds),SourceBatchMB:bulkSourceBatchMB(cp.SourceBatchMB),Budget:cp.Budget,Rows:cp.Rows,Pages:cp.Pages,KindRows:cp.KindRows,CompletedKinds:cp.KindIndex,Phase:"scan",Catchup:cp.Catchup,IOBytesPerSecond:cp.IOBytesPerSecond,AutoResume:cp.AutoResume,TaskRepairFrom:cp.TaskRepairFrom,TaskRepairDone:cp.TaskRepairDone}
 if cp.KindIndex<len(kinds){st.Kind=kinds[cp.KindIndex];st.CursorUnix=cp.Cursor.Stamp/specs[st.Kind].Scale}else if cp.Catchup&&!cp.TaskRepairDone{
  st.Phase="task_repair";st.Kind="task";st.CompletedKinds=len(kinds)-1;st.CursorUnix=cp.TaskRepairCursor.Stamp
  if st.CursorUnix==0{st.CursorUnix=cp.From}
 }else{st.Phase="rank";st.CursorUnix=cp.To}
 return st
}
type bulkRunOptions struct{
 Budget *EngineBudget
 SourceTimeoutSeconds int
 SourceBatchMB int
 ResumeID string
 Catchup bool
 ExpectedSnapshot string
 IOBytesPerSecond int64
 AutoResume bool
 // Internal, non-failing admission notification. Never supplied by HTTP
 // clients, and invoked only after the writer has been reserved.
 onReserved func()
}
// Protect the millisecond drawing cursor as well as the Unix-second range.
func validBulkRange(fromUnix, toUnix int64) bool {
	const maxSourceUnix = (1<<63 - 1) / 1000
	return fromUnix >= -maxSourceUnix && toUnix <= maxSourceUnix &&
		fromUnix < toUnix && toUnix-fromUnix <= maxBulkDays*86400
}

type bulkSource interface {
	Validate() error
	Inventory(context.Context) (map[string]bool, error)
	Pull(context.Context, string, string, Cursor, int64, int) (Page, error)
}

// BulkImport is an explicitly requested maintenance scan over [fromUnix,toUnix).
// It may run while scheduled sync is paused. Only one writer job may run at once.
// Rows counts successfully applied source rows, including unchanged replays.
func (s *Syncer) BulkImport(ctx context.Context, fromUnix, toUnix int64, batchSize int, options ...bulkRunOptions) (total int, err error) {
	return s.bulkImport(ctx, s.Source, fromUnix, toUnix, batchSize, options...)
}

func (s *Syncer) bulkImport(ctx context.Context, source bulkSource, fromUnix, toUnix int64, batchSize int, options ...bulkRunOptions) (int, error) {
	job, _, err := s.reserveBulk(ctx, fromUnix, toUnix, batchSize, false, options...)
	if err != nil { return 0, err }
	return s.runBulk(job, source, fromUnix, toUnix, batchSize)
}

// StartBulkImport reserves the writer before acknowledging the HTTP request.
// The parent context belongs to the service, not the browser connection.
func (s *Syncer) StartBulkImport(ctx context.Context, fromUnix, toUnix int64, batchSize int, onPublish func(Manifest),options ...bulkRunOptions) (BulkImportStatus, error) {
	return s.startBulkImport(ctx, s.Source, fromUnix, toUnix, batchSize, onPublish,options...)
}

func (s *Syncer) startBulkImport(ctx context.Context, source bulkSource, fromUnix, toUnix int64, batchSize int, onPublish func(Manifest),options ...bulkRunOptions) (BulkImportStatus, error) {
	job, status, err := s.reserveBulk(ctx, fromUnix, toUnix, batchSize, true,options...)
	if err != nil { return BulkImportStatus{}, err }
	go func() {
		_, err := s.runBulk(job, source, fromUnix, toUnix, batchSize)
		if err == nil && onPublish != nil { onPublish(s.Store.Current()) }
  if err==nil&&status.Catchup&&status.AutoResume&&!s.Status().Paused{s.Trigger()}
	}()
	return status, nil
}

// Reserve first, notify second, execute last. The notification runs outside
// Syncer.mu, after all validation and the atomic writer reservation, but
// before either the synchronous scan or the async worker can start.
func (s *Syncer) reserveBulk(ctx context.Context, fromUnix, toUnix int64, batchSize int, requirePaused bool,options ...bulkRunOptions) (context.Context, BulkImportStatus, error) {
 job,status,err:=s.reserveBulkState(ctx,fromUnix,toUnix,batchSize,requirePaused,options...)
 if err!=nil{return nil,BulkImportStatus{},err}
 if len(options)>0&&options[0].onReserved!=nil{options[0].onReserved()}
 return job,status,nil
}

func (s *Syncer) reserveBulkState(ctx context.Context, fromUnix, toUnix int64, batchSize int, requirePaused bool,options ...bulkRunOptions) (context.Context, BulkImportStatus, error) {
	if !validBulkRange(fromUnix, toUnix) { return nil, BulkImportStatus{}, errBulkRange }
	if batchSize < 1 || batchSize > MaxBatchRows { return nil, BulkImportStatus{}, errBulkBatch }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Running || s.activationPending || s.status.PGMaintenanceHold { return nil, BulkImportStatus{}, errBulkBusy }
	if requirePaused && !s.status.Paused { return nil, BulkImportStatus{}, errBulkPause }
	if err := ctx.Err(); err != nil { return nil, BulkImportStatus{}, err }
	opt:=bulkRunOptions{};if len(options)>0{opt=options[0]}
 current:=s.Store.Current()
 if opt.ExpectedSnapshot!=""&&current.ID!=opt.ExpectedSnapshot{return nil,BulkImportStatus{},errBulkCheckpoint}
 if current.Bulk!=nil&&current.Bulk.Catchup&&!opt.Catchup{return nil,BulkImportStatus{},errBulkCheckpoint}
 if opt.Catchup{
  if !requirePaused||!validCatchupRate(opt.IOBytesPerSecond)||current.ID==""||current.DataAsOf<=0||fromUnix>current.DataAsOf||toUnix>time.Now().Unix()-2{return nil,BulkImportStatus{},errBulkRange}
  if current.Bulk!=nil&&opt.ResumeID==""{return nil,BulkImportStatus{},errBulkCheckpoint}
 }
	budget:=s.Store.maintenanceBudget()
 // The checkpoint records an authorized ceiling, not a transient boost.
 if opt.Catchup&&s.Store.stableResources(){budget.MemoryMB=min(s.Store.Budget().MemoryMB,320);budget.Threads=1}
 if opt.Budget!=nil{budget=*opt.Budget}
	if e:=s.Store.validateBudget(budget,resourceSample());e!=nil{return nil,BulkImportStatus{},e}
	if _,e:=effectiveSpillWithReserve(s.Store.Root,budget.SpillMB,s.Store.reservedSpillMB);e!=nil{return nil,BulkImportStatus{},e}
	now := time.Now()
	id:="bulk-"+strconv.FormatInt(now.UnixNano(),10)
	cutoff:=toUnix;if safe:=now.Unix()-2;cutoff>safe{cutoff=safe}
	cp:=&BulkCheckpoint{ID:id,From:fromUnix,To:toUnix,CertifiedEnd:cutoff,Started:now.Unix(),Cursor:Cursor{Stamp:fromUnix*specs[kinds[0]].Scale},BatchSize:batchSize,Budget:budget}
	if opt.ResumeID!=""{
		old:=current.Bulk
		if !validBulkCheckpoint(old)||old.ID!=opt.ResumeID||old.From!=fromUnix||old.To!=toUnix||old.Catchup!=opt.Catchup{return nil,BulkImportStatus{},errBulkCheckpoint}
		cp=cloneBulkCheckpoint(old);cp.ID=id;cp.BatchSize=batchSize;cp.Budget=budget
	}
 if opt.SourceTimeoutSeconds!=0{if !validBulkSourceTimeout(opt.SourceTimeoutSeconds){return nil,BulkImportStatus{},errBulkSourceTimeout};cp.SourceTimeoutSeconds=opt.SourceTimeoutSeconds}
 cp.SourceTimeoutSeconds=bulkSourceTimeout(cp.SourceTimeoutSeconds)
 if opt.SourceBatchMB!=0{cp.SourceBatchMB=opt.SourceBatchMB}
 cp.SourceBatchMB=bulkSourceBatchMB(cp.SourceBatchMB)
 if !sourceBatchBudgetAllowed(cp.SourceBatchMB,budget)||opt.Catchup&&cp.SourceBatchMB!=defaultSourceBatchMB{return nil,BulkImportStatus{},errBulkSourceBatchBudget}
 if opt.Catchup{
  cp.Catchup=true;cp.IOBytesPerSecond=opt.IOBytesPerSecond;cp.IOOpsPerSecond=int64(s.cfg.IOOpsPerSecond);cp.AutoResume=opt.AutoResume
  if cp.TaskRepairFrom==0{
   start:=taskRepairStart(current.Progress["task"],current.CoverageStart,fromUnix)
   if start<=0||start>fromUnix||start>=cp.CertifiedEnd{return nil,BulkImportStatus{},errBulkCheckpoint}
   cp.TaskRepairFrom=start;cp.TaskRepairCursor=Cursor{Stamp:start}
  }
  if !validBulkCheckpoint(cp){return nil,BulkImportStatus{},errBulkCheckpoint}
 }
 // A managed historical writer must fence ordinary sync durably before
 // acknowledging admission, even if the legacy endpoint omitted pause.
 if s.intentPath!=""{if e:=s.setSyncIntentLocked(false,"bulk_import");e!=nil{return nil,BulkImportStatus{},e}}
	job, cancel := context.WithCancel(ctx)
	s.status.Running = true
	s.status.LastStarted = now.Unix()
	s.status.LastError = ""
	s.status.Rows = cp.Rows
	s.bulkBudget=budget;s.bulkCheckpoint=cp
	s.status.Bulk=checkpointStatus(cp,"running")
 s.status.CatchupTuning=nil
 if s.Store.stableResources(){s.Store.recovery.catchup.reset();s.status.Bulk.EffectiveBatch=min(batchSize,1000)}
	s.status.Bulk.Started=now.Unix()
	s.bulkCancel = cancel
	s.bulkDone = make(chan struct{})
	return job, s.status.Bulk, nil
}

// StopBulkImport is idempotent for the active job and never cancels a newer job
// on behalf of a stale UI. The writer remains reserved until runBulk exits.
func (s *Syncer) StopBulkImport(id string) (BulkImportStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || s.status.Bulk.ID != id || s.bulkCancel == nil { return s.status.Bulk, errBulkJob }
	s.status.Bulk.State = "stopping"
	s.bulkCancel()
	return s.status.Bulk, nil
}

func (s *Syncer) WaitBulk(ctx context.Context) error {
	s.mu.Lock()
	done := s.bulkDone
	s.mu.Unlock()
	if done == nil { return nil }
	select { case <-done: return nil; case <-ctx.Done(): return ctx.Err() }
}

func finishBulkState(status *SyncStatus,cp *BulkCheckpoint,result string,stopRequested bool){
 bulk:=&status.Bulk
 bulk.State=result
 if result!="success"{return}
 bulk.Phase="done";bulk.RankDaysRemaining=0
 if cp.Catchup{
  bulk.AutoResume=cp.AutoResume&&!stopRequested
  status.Paused=!bulk.AutoResume
 }
}

func (s *Syncer) runBulk(ctx context.Context, source bulkSource, fromUnix, toUnix int64, batchSize int) (total int, err error) {
 s.mu.Lock();cp:=cloneBulkCheckpoint(s.bulkCheckpoint);budget:=s.bulkBudget;s.mu.Unlock()
 // Authorized catch-up is a maintenance task; ordinary sync keeps priority.
 ctx=withResourceTask(ctx,resourceMaintenance)
 total=cp.Rows
 recentTimings:=make([]bulkPageTiming,0,20)
 defer func(){
  m:=s.Store.Current()
  s.mu.Lock();defer s.mu.Unlock()
  s.status.Running=false;s.status.LastFinished=time.Now().Unix();s.status.Rows=total
  bulk:=&s.status.Bulk;bulk.Finished=s.status.LastFinished;bulk.Rows=total;bulk.Rate=0
  result:="success"
  if err!=nil{if ctx.Err()!=nil{result="stopped"}else{result="failed";s.status.LastError=scrub(err.Error());bulk.Error=s.status.LastError}}
  // Capture the stop state before overwriting it with the terminal result.
  // CURRENT may already be durably published when cancellation arrives.
  // Such a job is successful as data work, but must not restart ordinary sync.
  stopRequested:=bulk.State=="stopping"||ctx.Err()!=nil
  finishBulkState(&s.status,cp,result,stopRequested)
  if s.Store.stableResources(){s.Store.recovery.catchup.reset();s.status.CatchupTuning=nil}
  if result=="success"&&cp.Catchup&&bulk.AutoResume{
   if e:=s.setSyncIntentLocked(true,"catchup_completed");e!=nil{bulk.AutoResume=false;s.status.LastError=e.Error()}
  }
  s.runs=append(s.runs,RunRecord{Started:s.status.LastStarted,Finished:s.status.LastFinished,Rows:total,SnapshotID:m.ID,Result:result,Error:s.status.LastError,Kind:"bulk",JobID:bulk.ID})
  if len(s.runs)>100{s.runs=s.runs[len(s.runs)-100:]}
  _=durableJSON(filepath.Join(s.Store.Root,"sync-runs.json"),s.runs)
  s.bulkCancel();s.bulkCancel=nil;s.bulkCheckpoint=nil;close(s.bulkDone)
 }()
 var pacer *limits.Limiter
 if cp.Catchup{pacer,err=limits.New(cp.IOBytesPerSecond,cp.IOOpsPerSecond);if err!=nil{return total,err}}
 if err=source.Validate();err!=nil{return total,err}
 inv,e:=source.Inventory(ctx);if e!=nil{return total,e}
 s.mu.Lock();s.status.Inventory=inv;s.mu.Unlock()
 for _,kind:=range append(append([]string{},kinds...),"channels","users"){if !inv[kind]{return total,errors.New("single PG source missing required relation or SELECT grant: "+kind)}}
 old:=s.Store.Current()
 lag:=catchupLag(old,cp.CertifiedEnd)
 effective,retryLimit:=batchSize,batchSize
 pullCtx:=context.WithValue(ctx,sourceTimeoutKey{},bulkSourceTimeout(cp.SourceTimeoutSeconds))
 pullCtx=context.WithValue(pullCtx,sourceBatchMBKey{},defaultSourceBatchMB)
 if !cp.Catchup{pullCtx=context.WithValue(pullCtx,sourceBatchMBKey{},bulkSourceBatchMB(cp.SourceBatchMB))}
 for cp.KindIndex<len(kinds)||cp.Catchup&&!cp.TaskRepairDone{
  index:=cp.KindIndex
  repairing:=index==len(kinds)
  mode,phase:="created","scan"
  cursor:=cp.Cursor
  var kind string
  var scale,upper int64
  if repairing{
   index=len(kinds)-1;kind="task";scale=1;upper=cp.CertifiedEnd
   mode,phase="updated","task_repair";cursor=cp.TaskRepairCursor
  }else{
   kind=kinds[index];scale=specs[kind].Scale;upper=toUnix*scale
  }
  s.mu.Lock();s.status.Bulk.Kind=kind;s.status.Bulk.Phase=phase;s.status.Bulk.CursorUnix=cursor.Stamp/scale;s.mu.Unlock()
  if err=ctx.Err();err!=nil{return total,err}
  if err=checkFree(s.Store.Root);err!=nil{return total,err}
  retries,sourceRetries:=0,0
   for{
    retry,attemptErr:=func()(retry bool,attemptErr error){
     // Stable mode covers source decoding and DuckDB publication with
     // the same slot, but yields between pages and during retry backoff.
     release:=func(){}
     gateStarted:=time.Now()
     var tuning CatchupTuning
     adaptive:=cp.Catchup&&s.Store.stableResources()
     if s.Store.stableResources(){
      if e:=s.Store.acquire(ctx);e!=nil{return false,e}
      release=s.Store.release
      defer func(){release()}()
      sample,e:=s.Store.awaitResourceAdmission(ctx)
      if adaptive{
       var observed memoryObservation
       tuning,observed=s.planCatchup("quick:"+cp.ID,"quick",phase,lag,retryLimit,budget,sample)
       if e!=nil{return false,e}
       defer func(){if !retry{s.finishCatchup(tuning,observed,attemptErr)}}()
       effective=tuning.BatchRows
      }else{
       if e!=nil{return false,e}
       effective=min(effective,1000)
       if memoryPressureLevel(sample)>=1{effective=min(effective,500)}
      }
     }else if s.Store.resourceManaged{
      level:=memoryPressureLevel(resourceSample())
      if level>=4{return false,errResourcePressure}
      effective=adaptiveSyncBatch(effective,level)
     }
     gateWait:=time.Since(gateStarted)
     releaseAttempt:=func(){release();release=func(){}}
     started:=time.Now()
    s.mu.Lock();s.status.Bulk.Phase=phase;s.status.Bulk.SourceRetryReason="";s.status.Bulk.EffectiveBatch=effective;s.mu.Unlock()
    page,e:=source.Pull(pullCtx,kind,mode,cursor,upper,effective)
    timing:=&bulkPageTiming{PGReadMS:time.Since(started).Milliseconds()}
    if e!=nil{
     // No failed read page has committed anything. Retry the same cursor
     // and cutoff, independently of DuckDB resource retry counters.
     if ctx.Err()!=nil{return false,ctx.Err()}
     if !retryableSourceRead(e)||sourceRetries>=4{return false,fmt.Errorf("%s source page (limit %d, PG timeout %ds, %d retries): %w",kind,effective,bulkSourceTimeout(cp.SourceTimeoutSeconds),sourceRetries,e)}
     sourceRetries++;if effective>1{effective=(effective+1)/2}
     if adaptive{
      retryLimit=min(retryLimit,effective);s.Store.recovery.catchup.reset()
      tuning.Tier=0;tuning.BatchRows=effective;tuning.MemoryMB=min(tuning.MemoryMB,256);tuning.Admitted=false;tuning.Reason="batch_failed";tuning.UpdatedAt=time.Now().Unix();s.setCatchupTuning(tuning)
     }
     s.mu.Lock();st:=&s.status.Bulk;st.SourceRetries++;st.EffectiveBatch=effective;st.Phase="source_retry";st.SourceRetryReason=e.Error();st.Rate=0;s.mu.Unlock()
     releaseAttempt()
     timer:=time.NewTimer(time.Duration(1<<(sourceRetries-1))*time.Second)
     select{case <-ctx.Done():timer.Stop();return false,ctx.Err();case <-timer.C:}
     return true,nil
    }
   if pacer!=nil{paceStarted:=time.Now();if e=paceCatchupSource(ctx,pacer,page.Bytes);e!=nil{return false,e};recordBulkDuration(timing,"source_pace",paceStarted)}
   if !page.Exhausted&&(len(page.Rows)==0||page.Next.Stamp<cursor.Stamp||(page.Next.Stamp==cursor.Stamp&&page.Next.ID<=cursor.ID)||page.Next.Stamp>=upper){return false,errors.New("bulk source cursor did not advance")}
   if page.Exhausted&&page.Next!=(Cursor{Stamp:upper}){return false,errors.New("source page did not exhaust its frozen cutoff")}
   next:=cloneBulkCheckpoint(cp)
   if len(page.Rows)>0{next.Rows+=len(page.Rows);next.KindRows[index]+=len(page.Rows);next.Pages++}
   if repairing{
    next.TaskRepairCursor=page.Next;next.TaskRepairDone=page.Exhausted
   }else{
    next.Cursor=page.Next
    if len(page.Positions)>0{next.LastCreatedPositions[index]=page.Positions[len(page.Positions)-1]}
    if page.Exhausted{
     next.KindIndex++
     if next.KindIndex<len(kinds){next.Cursor=Cursor{Stamp:fromUnix*specs[kinds[next.KindIndex]].Scale}}else{next.Cursor=Cursor{}}
    }
   }
   if !validBulkCheckpoint(next){return false,errors.New("invalid next bulk checkpoint")}
   // Even an empty exhausted page commits its category cursor. Never advance
   // the normal watermarks until the final rank-state publication succeeds.
   options:=applyOptions{Budget:budget,Checkpoint:next,DeferRank:true,Timing:timing}
   if adaptive{options=s.tuneApply(options,tuning)}
   batches:=map[string][]Row{kind:page.Rows}
   if s.Store.stableResources(){
    recordBulkDuration(timing,"gate",time.Now().Add(-gateWait))
    _,e=s.Store.applyWithCoverageHeld(ctx,batches,old.Progress,old.DataAsOf,pacer,nil,options)
   }else{
    _,e=s.Store.applyWithCoverage(ctx,batches,old.Progress,old.DataAsOf,pacer,nil,options)
   }
   if e!=nil{
    if (!resourceRetryable(e)&&!errors.Is(e,errResourcePressure))||effective<=1||retries>=5||ctx.Err()!=nil{return false,fmt.Errorf("%s batch %d (limit %d): %w",kind,cp.Pages+1,effective,e)}
    effective=(effective+1)/2;retries++
    if adaptive{
      retryLimit=min(retryLimit,effective);s.Store.recovery.catchup.reset()
      tuning.Tier=0;tuning.BatchRows=effective;tuning.MemoryMB=min(tuning.MemoryMB,256);tuning.Admitted=false;tuning.Reason="batch_failed";tuning.UpdatedAt=time.Now().Unix();s.setCatchupTuning(tuning)
     }
    s.mu.Lock();s.status.Bulk.Retries++;s.status.Bulk.EffectiveBatch=effective;s.status.Bulk.Phase="retry";s.mu.Unlock()
    page.Rows=nil;page.Positions=nil;batches=nil
    releaseAttempt()
    timer:=time.NewTimer(time.Duration(retries)*200*time.Millisecond)
    select{case <-ctx.Done():timer.Stop();return false,ctx.Err();case <-timer.C:}
    return true,nil
   }
   cp=next;total=cp.Rows
   elapsed:=time.Since(started)
   timing.finalize(elapsed)
   seconds:=elapsed.Seconds();if seconds<.001{seconds=.001}
   s.mu.Lock();st:=&s.status.Bulk
   s.status.Rows=total;st.Rows=total;st.Pages=cp.Pages;st.KindRows=cp.KindRows;st.CompletedKinds=cp.KindIndex
   st.EffectiveBatch=effective;st.Phase=phase;st.CursorUnix=page.Next.Stamp/scale
   st.TaskRepairDone=cp.TaskRepairDone
   if cp.Catchup&&cp.KindIndex==len(kinds)&&!cp.TaskRepairDone{st.CompletedKinds=len(kinds)-1;st.Kind="task";st.Phase="task_repair";st.CursorUnix=cp.TaskRepairCursor.Stamp}
   if len(page.Rows)>0{
     if len(recentTimings)==20{copy(recentTimings,recentTimings[1:]);recentTimings=recentTimings[:19]}
     recentTimings=append(recentTimings,*timing)
     st.Rate=float64(len(page.Rows))/seconds;st.LastPageAt=time.Now().Unix();st.LastBatchRows=len(page.Rows);st.LastBatchBytes=page.Bytes;st.LastBatchStop=page.StopReason;st.LastBatchTiming=timing
     st.RecentBatchTiming=summarizeBulkTimings(recentTimings)
    }
   s.mu.Unlock()
     return false,nil
    }()
    if attemptErr!=nil{return total,attemptErr}
    if !retry{break}
   }
 }
 // Rebuild each missing day ONCE after source scanning. While a day is dirty,
 // exact rank queries fall back to facts; no stale preaggregation is exposed.
 // Each completed day is committed independently, so resume skips it.
 for{
  if err=ctx.Err();err!=nil{return total,err}
  days:=missingDerivedDays(s.Store.Current(),fromUnix,toUnix)
  s.mu.Lock();s.status.Bulk.Kind="";s.status.Bulk.Phase="rank";s.status.Bulk.RankDaysRemaining=len(days);s.status.Bulk.Rate=0
  if len(days)>0{s.status.Bulk.RankDay=days[0];s.status.Bulk.RankDayStartedAt=time.Now().Unix()}else{s.status.Bulk.RankDay="";s.status.Bulk.RankDayStartedAt=0}
  s.mu.Unlock()
  if len(days)==0{break}
  dayStarted:=time.Now()
  _,err=s.applyCatchupStage(ctx,cp,lag,"rank",nil,old.Progress,old.DataAsOf,nil,nil,applyOptions{Budget:budget,Checkpoint:cp,DeferRank:true,RebuildDay:days[0]})
  dayMS:=time.Since(dayStarted).Milliseconds()
  s.mu.Lock();s.status.Bulk.RankRebuildMS+=dayMS;s.status.Bulk.RankLastDayMS=dayMS;s.status.Bulk.RankDayStartedAt=0;if err==nil{s.status.Bulk.RankRebuiltDays++};s.mu.Unlock()
  if err!=nil{return total,fmt.Errorf("finalize derived day %s: %w",days[0],err)}
 }
 if err=checkFree(s.Store.Root);err!=nil{return total,err}
 s.mu.Lock();s.status.Bulk.Phase="publish";s.mu.Unlock()
 progress,asOf,coverage:=bulkCoverage(old,fromUnix,cp.CertifiedEnd)
 // Only the completed created-time stream changes empty-tail evidence.
 for i,kind:=range kinds{
  p:=progress[kind];scale:=specs[kind].Scale;last:=cp.LastCreatedPositions[i]
  if last.Stamp>0&&last.Stamp<cp.CertifiedEnd*scale&&last.Stamp/scale>p.LastCreatedAt{p.LastCreatedAt=last.Stamp/scale}
  if p.New.ID==0&&p.New.Stamp==cp.CertifiedEnd*scale{
   if last.Stamp>0&&last.Stamp<p.New.Stamp{p.EmptyTail=last}else if cp.KindRows[i]==0{
    tail:=Cursor{Stamp:fromUnix*scale}
    if prev:=old.Progress[kind];prev.EmptyTail.Stamp>0&&prev.EmptyTail.Stamp<=tail.Stamp&&prev.New.Stamp>=tail.Stamp{tail=prev.EmptyTail}
    p.EmptyTail=tail
   }else{p.EmptyTail=Cursor{}} // old resumed checkpoints lack provenance
  }
  progress[kind]=p
 }
 if cp.Catchup{
  if !cp.TaskRepairDone||cp.TaskRepairCursor!=(Cursor{Stamp:cp.CertifiedEnd}){return total,errors.New("task updated_at phase not complete")}
  // Only the final publication certifies task update progress. Changes to
  // older submitted tasks already landed in their original day partitions.
  p:=progress["task"];p.Repair=cp.TaskRepairCursor;p.RepairEnd=0;p.HandoffFrom=0;progress["task"]=p
 }
 publishStarted:=time.Now()
 _,err=s.applyCatchupStage(ctx,cp,lag,"publish",nil,progress,asOf,nil,&coverage,applyOptions{Budget:budget})
 s.mu.Lock();s.status.Bulk.FinalPublishMS=time.Since(publishStarted).Milliseconds();s.mu.Unlock()
 return total,err
}

// A manifest represents one contiguous covered interval, not arbitrary islands.
// Never skip a gap in the existing per-kind cursor, or regress an existing one.
func bulkCoverage(old Manifest, fromUnix, toUnix int64) (map[string]Progress, int64, int64) {
	progress := copyProgress(old.Progress)
	coverage, asOf := old.CoverageStart, old.DataAsOf
	if toUnix <= fromUnix {
		return progress, asOf, coverage
	}
	if asOf == 0 && len(progress) == 0 {
		// No certified interval yet (including retry after partial bulk failure).
		// The explicitly supplied dates define the initial covered interval.
		for _, kind := range kinds {
			progress[kind] = Progress{New: Cursor{Stamp: toUnix * specs[kind].Scale}, AsOf: toUnix}
		}
		return progress, toUnix, fromUnix
	}
	if fromUnix < coverage && toUnix >= coverage {
		coverage = fromUnix
	}
	minAsOf := toUnix
	for _, kind := range kinds {
		p := progress[kind]
		scale := specs[kind].Scale
		stamp := p.New.Stamp
		if stamp == 0 {
			stamp = old.CoverageStart * scale
		}
		if fromUnix*scale <= stamp && toUnix*scale > stamp {
			p.New = Cursor{Stamp: toUnix * scale}
			p.AsOf = toUnix
            p.EmptyTail=Cursor{}
			progress[kind] = p
		}
		if p.AsOf < minAsOf {
			minAsOf = p.AsOf
		}
	}
	if minAsOf > asOf {
		asOf = minAsOf
	}
	return progress, asOf, coverage
}
