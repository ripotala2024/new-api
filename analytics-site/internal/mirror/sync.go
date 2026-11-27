package mirror

import(
	"context"
	"errors"
	"path/filepath"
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
}
func NewSyncer(store *Store,source Source,cfg config.Config,historyDays int)*Syncer{
	s:=&Syncer{Store:store,Source:source,cfg:cfg,HistoryDays:historyDays,trigger:make(chan struct{},1)};s.loadRuns();return s
}
func (s *Syncer) Status()SyncStatus{s.mu.Lock();defer s.mu.Unlock();return s.status}
func (s *Syncer) Config()config.Config{s.mu.Lock();defer s.mu.Unlock();return s.cfg}
func (s *Syncer) SetConfig(c config.Config)error{if err:=c.Validate();err!=nil{return err};s.mu.Lock();s.cfg=c;s.mu.Unlock();return nil}
func (s *Syncer) Pause(p bool){s.mu.Lock();s.status.Paused=p;s.mu.Unlock()}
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
		if err==nil&&m.DataAsOf<time.Now().Unix()-int64(cfg.SyncIntervalSeconds*2){
			t:=time.NewTimer(2*time.Second);select{case <-ctx.Done():t.Stop();return;case <-t.C:s.Trigger()}
		}
	}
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
	for _,kind:=range kinds{
		spec:=specs[kind];p:=progress[kind];upper:=cutoff*spec.Scale
		if p.New.Stamp==0{p.New=Cursor{Stamp:old.CoverageStart*spec.Scale}}
		page,e:=s.Source.Pull(ctx,kind,"created",p.New,upper,500);if e!=nil{return old,e}
		batches[kind]=append(batches[kind],page.Rows...);p.New=page.Next;p.AsOf=p.New.Stamp/spec.Scale;total+=len(page.Rows)
		// Keep a frozen repair cursor until every page in the correction range
		// is read. For tasks use updated_at to capture old task state changes.
		mode:="created";scale:=spec.Scale
		if kind=="task"{mode="updated";scale=1}
		if page.Exhausted{
			if p.RepairEnd==0{start:=cutoff-int64(cfg.CorrectionSeconds);if start<old.CoverageStart{start=old.CoverageStart};p.Repair=Cursor{Stamp:start*scale};p.RepairEnd=cutoff*scale}
			repair,e:=s.Source.Pull(ctx,kind,mode,p.Repair,p.RepairEnd,250);if e!=nil{return old,e}
			batches[kind]=append(batches[kind],repair.Rows...);total+=len(repair.Rows);p.Repair=repair.Next
			if repair.Exhausted{p.RepairEnd=0}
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
