package mirror

import(
	"context"
	"errors"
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
	LastStarted int64 `json:"last_started"`
	LastFinished int64 `json:"last_finished"`
	LastError string `json:"last_error"`
	Rows int `json:"rows"`
	Inventory map[string]bool `json:"inventory"`
	Bulk BulkImportStatus `json:"bulk_import"`
}
type Syncer struct{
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
}
func NewSyncer(store *Store,source Source,cfg config.Config,historyDays int)*Syncer{
	s:=&Syncer{Store:store,Source:source,cfg:cfg,HistoryDays:historyDays,trigger:make(chan struct{},1)};s.loadRuns();return s
}
func (s *Syncer) Status()SyncStatus{s.mu.Lock();defer s.mu.Unlock();return s.status}
func (s *Syncer) Config()config.Config{s.mu.Lock();defer s.mu.Unlock();return s.cfg}
func (s *Syncer) SetConfig(c config.Config)error{if err:=c.Validate();err!=nil{return err};s.mu.Lock();s.cfg=c;s.mu.Unlock();return nil}
func (s *Syncer) Pause(p bool){s.mu.Lock();s.status.Paused=p;s.mu.Unlock()}
// Resume cannot release maintenance mode while a bulk job is active.
func (s *Syncer) Resume() bool {
	s.mu.Lock(); defer s.mu.Unlock()
	if s.bulkCancel != nil { return false }
	s.status.Paused = false
	return true
}
func (s *Syncer) Trigger(){select{case s.trigger<-struct{}{}:default:}}
func (s *Syncer) Run(ctx context.Context,onPublish func(Manifest)){
	s.Trigger()
	for{
		cfg:=s.Config();timer:=time.NewTimer(time.Duration(cfg.SyncIntervalSeconds)*time.Second)
		select{case <-ctx.Done():timer.Stop();return;case <-timer.C:case <-s.trigger:timer.Stop()}
		if s.Status().Paused{continue}
		job,cancel:=context.WithTimeout(ctx,time.Duration(cfg.SyncIntervalSeconds)*time.Second)
		m,err:=s.Once(job);cancel()
		if err==nil&&onPublish!=nil{onPublish(m)}
		// Catch-up remains bounded but does not wait 120s between small pages.
		if err==nil&&(m.DataAsOf<time.Now().Unix()-int64(cfg.SyncIntervalSeconds*2)||handoffPending(m)){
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
func(s *Syncer) Once(ctx context.Context)(m Manifest,err error){
	s.mu.Lock();if s.status.Running||s.status.Paused{s.mu.Unlock();return s.Store.Current(),errors.New("sync busy or paused")}
	s.status.Running=true;s.status.LastStarted=time.Now().Unix();cfg:=s.cfg;s.mu.Unlock()
	defer func(){
  s.mu.Lock();s.status.Running=false;s.status.LastFinished=time.Now().Unix()
  result:="success";if err!=nil{result="failed";s.status.LastError=scrub(err.Error())}else{s.status.LastError=""}
  rows:=s.status.Rows;if err!=nil{rows=0}
  s.runs=append(s.runs,RunRecord{Started:s.status.LastStarted,Finished:s.status.LastFinished,Rows:rows,SnapshotID:m.ID,Result:result,Error:s.status.LastError})
  if len(s.runs)>100{s.runs=s.runs[len(s.runs)-100:]}
  _=durableJSON(filepath.Join(s.Store.Root,"sync-runs.json"),s.runs)
  s.mu.Unlock()
 }()
	if err=s.Source.Validate();err!=nil{return s.Store.Current(),err}
	if err=checkFree(s.Store.Root);err!=nil{return s.Store.Current(),err}
	inv,e:=s.Source.Inventory(ctx);if e!=nil{return s.Store.Current(),e}
	s.mu.Lock();s.status.Inventory=inv;s.mu.Unlock()
	for _,k:=range append(append([]string{},kinds...),"channels","users"){if !inv[k]{return s.Store.Current(),errors.New("single PG source missing required relation or SELECT grant: "+k)}}
	old:=s.Store.Current();progress:=copyProgress(old.Progress)
	batches:=map[string][]Row{};cutoff:=time.Now().Unix()-2;asOf:=cutoff;total:=0
	batchSize:=catchupBatch(old.DataAsOf,cutoff)
	for _,kind:=range kinds{
		spec:=specs[kind];p:=progress[kind];upper:=cutoff*spec.Scale
		if p.New.Stamp==0{p.New=Cursor{Stamp:old.CoverageStart*spec.Scale}}
		page,e:=s.Source.Pull(ctx,kind,"created",p.New,upper,batchSize);if e!=nil{return old,e}
		batches[kind]=append(batches[kind],page.Rows...);p.New=page.Next;p.AsOf=p.New.Stamp/spec.Scale;total+=len(page.Rows)
		// Keep a frozen repair cursor until every page in the correction range
		// is read. For tasks use updated_at to capture old task state changes.
		mode:="created";scale:=spec.Scale
		if kind=="task"{mode="updated";scale=1}
		if page.Exhausted{
			if p.RepairEnd==0{
				start:=cutoff-int64(cfg.CorrectionSeconds)
				if p.HandoffFrom>0&&p.HandoffFrom<start{start=p.HandoffFrom}
				if start<old.CoverageStart{start=old.CoverageStart}
				p.Repair=Cursor{Stamp:start*scale};p.RepairEnd=cutoff*scale
			}
			repairBatch:=250;if p.HandoffFrom>0{repairBatch=batchSize;if repairBatch<1000{repairBatch=1000}}
			repair,e:=s.Source.Pull(ctx,kind,mode,p.Repair,p.RepairEnd,repairBatch);if e!=nil{return old,e}
			batches[kind]=append(batches[kind],repair.Rows...);total+=len(repair.Rows);p.Repair=repair.Next
			if repair.Exhausted{p.RepairEnd=0;p.HandoffFrom=0}
			// Low-frequency historical correction sweep, persisted per-table cursor.
			// No deletion inference from absent rows; only explicit row updates.
			if p.HistoryEnd==0&&cutoff-p.HistoryCheckedAt>=3600{
				start:=cutoff-int64(s.HistoryDays)*86400;if start<old.CoverageStart{start=old.CoverageStart}
				p.History=Cursor{Stamp:start*spec.Scale};p.HistoryEnd=(cutoff-int64(cfg.CorrectionSeconds))*spec.Scale
			}
			if p.HistoryEnd>p.History.Stamp{
				h,e:=s.Source.Pull(ctx,kind,"created",p.History,p.HistoryEnd,100);if e!=nil{return old,e}
				batches[kind]=append(batches[kind],h.Rows...);total+=len(h.Rows);p.History=h.Next
				if h.Exhausted{p.HistoryEnd=0;p.HistoryCheckedAt=cutoff}
			}else{p.HistoryEnd=0;p.HistoryCheckedAt=cutoff}
		}
		progress[kind]=p;if p.AsOf<asOf{asOf=p.AsOf}
	}
	pacer,e:=limits.New(int64(cfg.IOBytesPerSecond),int64(cfg.IOOpsPerSecond));if e!=nil{return old,e}
	m,e=s.Store.Apply(ctx,batches,progress,asOf,pacer);if e!=nil{return old,e}
	s.mu.Lock();s.status.Rows=total;s.mu.Unlock();return m,nil
}

const defaultBulkBatchSize = 5000
const maxBulkDays = 365

var errBulkBusy = errors.New("sync busy")
var errBulkRange = errors.New("invalid bulk import date range")
var errBulkBatch = errors.New("invalid bulk import batch size")
var errBulkPause = errors.New("pause ordinary sync first")
var errBulkJob = errors.New("bulk job not active or changed")

// One job per service process. Status is copied by value under Syncer.mu.
// Rate is the latest committed page's end-to-end throughput, not a row-count estimate.
type BulkImportStatus struct {
	ID string `json:"id"`
	State string `json:"state"`
	From int64 `json:"from"`
	To int64 `json:"to"`
	BatchSize int `json:"batch_size"`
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
func (s *Syncer) BulkImport(ctx context.Context, fromUnix, toUnix int64, batchSize int) (total int, err error) {
	return s.bulkImport(ctx, s.Source, fromUnix, toUnix, batchSize)
}

func (s *Syncer) bulkImport(ctx context.Context, source bulkSource, fromUnix, toUnix int64, batchSize int) (int, error) {
	job, _, err := s.reserveBulk(ctx, fromUnix, toUnix, batchSize, false)
	if err != nil { return 0, err }
	return s.runBulk(job, source, fromUnix, toUnix, batchSize)
}

// StartBulkImport reserves the writer before acknowledging the HTTP request.
// The parent context belongs to the service, not the browser connection.
func (s *Syncer) StartBulkImport(ctx context.Context, fromUnix, toUnix int64, batchSize int, onPublish func(Manifest)) (BulkImportStatus, error) {
	return s.startBulkImport(ctx, s.Source, fromUnix, toUnix, batchSize, onPublish)
}

func (s *Syncer) startBulkImport(ctx context.Context, source bulkSource, fromUnix, toUnix int64, batchSize int, onPublish func(Manifest)) (BulkImportStatus, error) {
	job, status, err := s.reserveBulk(ctx, fromUnix, toUnix, batchSize, true)
	if err != nil { return BulkImportStatus{}, err }
	go func() {
		_, err := s.runBulk(job, source, fromUnix, toUnix, batchSize)
		if err == nil && onPublish != nil { onPublish(s.Store.Current()) }
	}()
	return status, nil
}

func (s *Syncer) reserveBulk(ctx context.Context, fromUnix, toUnix int64, batchSize int, requirePaused bool) (context.Context, BulkImportStatus, error) {
	if !validBulkRange(fromUnix, toUnix) { return nil, BulkImportStatus{}, errBulkRange }
	if batchSize < 1 || batchSize > MaxBatchRows { return nil, BulkImportStatus{}, errBulkBatch }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Running { return nil, BulkImportStatus{}, errBulkBusy }
	if requirePaused && !s.status.Paused { return nil, BulkImportStatus{}, errBulkPause }
	if err := ctx.Err(); err != nil { return nil, BulkImportStatus{}, err }
	job, cancel := context.WithCancel(ctx)
	now := time.Now()
	s.status.Running = true
	s.status.LastStarted = now.Unix()
	s.status.LastError = ""
	s.status.Rows = 0
	s.status.Bulk = BulkImportStatus{ID: "bulk-" + strconv.FormatInt(now.UnixNano(), 10), State:"running", From:fromUnix, To:toUnix, BatchSize:batchSize, Started:now.Unix()}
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

func (s *Syncer) runBulk(ctx context.Context, source bulkSource, fromUnix, toUnix int64, batchSize int) (total int, err error) {
	// Do not certify future time or the normal two-second visibility buffer.
	certifiedEnd := toUnix
	if cutoff := s.Status().Bulk.Started - 2; certifiedEnd > cutoff { certifiedEnd = cutoff }
	defer func() {
		m := s.Store.Current()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.status.Running = false
		s.status.LastFinished = time.Now().Unix()
		s.status.Rows = total
		bulk := &s.status.Bulk
		bulk.Finished = s.status.LastFinished
		bulk.Rows = total
		bulk.Rate = 0
		result := "success"
		if err != nil {
			if ctx.Err() != nil {
				result = "stopped"
			} else {
				result = "failed"
				s.status.LastError = scrub(err.Error())
				bulk.Error = s.status.LastError
			}
		}
		bulk.State = result
		s.runs = append(s.runs, RunRecord{Started: s.status.LastStarted, Finished: s.status.LastFinished, Rows: total, SnapshotID: m.ID, Result: result, Error: s.status.LastError, Kind:"bulk", JobID:bulk.ID})
		if len(s.runs) > 100 { s.runs = s.runs[len(s.runs)-100:] }
		_ = durableJSON(filepath.Join(s.Store.Root, "sync-runs.json"), s.runs)
		s.bulkCancel()
		s.bulkCancel = nil
		close(s.bulkDone)
	}()

	if err = source.Validate(); err != nil {
		return total, err
	}
	inv, err := source.Inventory(ctx)
	if err != nil {
		return total, err
	}
	s.mu.Lock()
	s.status.Inventory = inv
	s.mu.Unlock()
	// channels/users are required lookup relations, not imported kinds.
	for _, kind := range append(append([]string{}, kinds...), "channels", "users") {
		if !inv[kind] {
			return total, errors.New("single PG source missing required relation or SELECT grant: " + kind)
		}
	}
	old := s.Store.Current()
	for index, kind := range kinds {
		scale := specs[kind].Scale
		cursor := Cursor{Stamp: fromUnix * scale}
		upper := toUnix * scale
		s.mu.Lock()
		s.status.Bulk.Kind = kind
		s.status.Bulk.CursorUnix = fromUnix
		s.mu.Unlock()
		for {
			pageStarted := time.Now()
			if err = ctx.Err(); err != nil {
				return total, err
			}
			if err = checkFree(s.Store.Root); err != nil {
				return total, err
			}
			page, e := source.Pull(ctx, kind, "created", cursor, upper, batchSize)
			if e != nil {
				return total, e
			}
			if !page.Exhausted && (len(page.Rows) == 0 || page.Next.Stamp < cursor.Stamp ||
				(page.Next.Stamp == cursor.Stamp && page.Next.ID <= cursor.ID) || page.Next.Stamp >= upper) {
				return total, errors.New("bulk source cursor did not advance")
			}
			if len(page.Rows) > 0 {
				// Preserve published coverage and normal watermarks until all kinds
				// finish. Apply commits one page, never an unbounded row buffer.
				if _, err = s.Store.Apply(ctx, map[string][]Row{kind: page.Rows}, old.Progress, old.DataAsOf, nil); err != nil {
					return total, err
				}
				total += len(page.Rows)
				s.mu.Lock()
				s.status.Rows = total
				s.status.Bulk.Rows = total
				s.status.Bulk.KindRows[index] += len(page.Rows)
				s.status.Bulk.Pages++
				seconds := time.Since(pageStarted).Seconds()
				if seconds < 0.001 { seconds = 0.001 }
				s.status.Bulk.Rate = float64(len(page.Rows)) / seconds
				s.status.Bulk.LastPageAt = time.Now().Unix()
				s.status.Bulk.CursorUnix = page.Next.Stamp / scale
				s.mu.Unlock()
			}
			if page.Exhausted {
				s.mu.Lock()
				s.status.Bulk.CompletedKinds = index + 1
				s.status.Bulk.CursorUnix = toUnix
				s.mu.Unlock()
				break
			}
			cursor = page.Next
		}
	}
	if err = ctx.Err(); err != nil {
		return total, err
	}
	if err = checkFree(s.Store.Root); err != nil {
		return total, err
	}
	s.mu.Lock()
	s.status.Bulk.Kind = ""
	s.mu.Unlock()
	progress, asOf, coverage := bulkCoverage(old, fromUnix, certifiedEnd)
	// Publish the completed coverage and cursors together, including an empty
	// source window. Failed scans keep their committed rows but not new watermarks.
	_, err = s.Store.applyWithCoverage(ctx, nil, progress, asOf, nil, &coverage)
	return total, err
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
