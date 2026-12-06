package mirror

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"sync"
	"time"
)

var errAnalyticsBillServiceClosed = errors.New("bill export service is shutting down")

type AnalyticsBillService struct {
	Jobs   *AnalyticsBillJobStore
	Runner *AnalyticsBillRunner

	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	running map[string]context.CancelFunc
	workers sync.WaitGroup
}

func NewAnalyticsBillService(store *Store) (*AnalyticsBillService, error) {
	if store == nil {
		return nil, ErrAnalyticsBillInvalid
	}
	jobs, err := NewAnalyticsBillJobStore(store.Root)
	if err != nil {
		return nil, err
	}
	if err := recoverAnalyticsBillJobs(jobs); err != nil {
		return nil, err
	}
	runner, err := NewAnalyticsBillRunner(store, jobs)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &AnalyticsBillService{
		Jobs: jobs, Runner: runner, ctx: ctx, cancel: cancel,
		running: map[string]context.CancelFunc{},
	}, nil
}

// Recover only explicitly versioned and confirmed jobs. Old or explicitly
// canceled jobs retain the previous cancellation behavior.
func recoverAnalyticsBillJobs(jobs *AnalyticsBillJobStore) error {
 now:=time.Now().Unix()
 recovering:=0
 for _,job:=range jobs.List(){
  if job.State==analyticsBillStatePending||job.State==analyticsBillStateRunning{
   // A complete publication receipt is a different operation from
   // resuming generation. Do not expire it at the calculation deadline.
   publication:=billPublicationPending(job)
   if !publication&&billResumable(job)&&!job.CancelRequested{
    exists,e:=realExportDir(filepath.Join(jobs.root,"exports","bills",job.ID))
    if e!=nil{return e}
    publication=exists
   }
   if publication{
    recovering++
    if recovering>1{return errBillResumeCheckpoint}
    if e:=jobs.Update(job.ID,func(j *AnalyticsBillJob)error{
     j.State,j.Phase,j.Error=analyticsBillStateRunning,"publication_pending",billPublicationRetryRequired
     return nil
    });e!=nil{return e}
    continue
   }
   if billResumable(job)&&!job.CancelRequested&&job.Restarts>=0&&job.Restarts<maxBillResumeRestarts&&job.CreatedAt>0&&job.CreatedAt<=now&&now-job.CreatedAt<int64(billResumeWindow/time.Second){
    recovering++
    if recovering>1{return errBillResumeCheckpoint}
    if e:=jobs.Update(job.ID,func(j *AnalyticsBillJob)error{
     j.State,j.Phase,j.Error=analyticsBillStateRunning,"recovering",""
     j.Restarts++
     j.Rows,j.Quota,j.CurrentDate=0,0,""
     j.FinishedAt=0
     return nil
    });e!=nil{return e}
    continue
   }
   if e:=jobs.Finish(job.ID,analyticsBillStateCanceled,analyticsBillStateCanceled,"bill export was interrupted by a service restart",nil);e!=nil{return e}
   job.State=analyticsBillStateCanceled
  }
  // Never delete published or uncertain post-rename artifacts.
  if job.State==analyticsBillStateCanceled||job.State==analyticsBillStateFailed{
   if e:=removeBillStaging(jobs.root,job.ID);e!=nil{return e}
  }
  if job.State==analyticsBillStateSucceeded&&billResumable(job){
   if e:=cleanupPublishedBillCheckpoint(jobs.root,job.ID);e!=nil{return e}
  }
 }
 return nil
}

func (s *AnalyticsBillService) CreateOrReuse(scope AnalyticsBillScope) (AnalyticsBillJob, bool, error) {
 return s.Jobs.CreateOrReuse(scope)
}
func(s *AnalyticsBillService)CreateOrReusePinned(scope AnalyticsBillScope,m Manifest)(AnalyticsBillJob,bool,error){
 return s.Jobs.CreateOrReusePinned(scope,m)
}

// Startup only: register the original snapshot's GC scope before HTTP
// admission and GC start, after the normal resource governor is configured.
func(s *AnalyticsBillService)ResumeInterrupted(ctx context.Context,allow bool)error{
 for _,job:=range s.Jobs.List(){
  if billPublicationPending(job){
   // No source data is read, even if the original snapshot has expired.
   // On a pending root switch leave this receipt in its own data root.
   if allow{if e:=s.RecoverPublication(job.ID);e!=nil{return e}}
   continue
  }
  if job.State!=analyticsBillStateRunning||job.Phase!="recovering"||!billResumable(job){continue}
  if !allow{
   if e:=s.Jobs.Finish(job.ID,analyticsBillStateFailed,"failed","RESTORE_RESTART_REQUIRED",nil);e!=nil{return e}
   if e:=removeBillStaging(s.Jobs.root,job.ID);e!=nil{return e}
   continue
  }
  if e:=ctx.Err();e!=nil{return e}
  if e:=s.Start(ctx,job.ID);e!=nil{return e}
 }
 return nil
}

// Start detaches the worker from the request context. An HTTP client disconnect
// must not cancel a durable export. The context argument remains for API
// compatibility and is intentionally ignored.
func (s *AnalyticsBillService) Start(_ context.Context, jobID string) error {
 return s.startWorker(jobID,false)
}
func(s *AnalyticsBillService) RecoverPublication(id string)error{
 return s.startWorker(id,true)
}
func(s *AnalyticsBillService) startWorker(jobID string,publicationOnly bool)error{
 s.mu.Lock()
 job, ok := s.Jobs.Get(jobID)
	if !ok {
  s.mu.Unlock()
		return ErrAnalyticsBillNotFound
	}
	if job.CancelRequested||job.State != analyticsBillStatePending && job.State != analyticsBillStateRunning {
  s.mu.Unlock()
		return ErrAnalyticsBillInvalid
	}
	// Close cancels under the same lock, so no worker is added once Close waits.
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return errAnalyticsBillServiceClosed
	}
 if publicationOnly&&!billPublicationPending(job){
  s.mu.Unlock()
  return ErrAnalyticsBillInvalid
 }
	if _, exists := s.running[jobID]; exists {
		s.mu.Unlock()
  if publicationOnly{return ErrAnalyticsBillBusy}
		return nil
	}
 if len(s.running)>0{s.mu.Unlock();return ErrAnalyticsBillBusy}
 releaseSnapshot:=func(){}
 var runCtx context.Context
 var cancel context.CancelFunc
 if publicationOnly{
  runCtx,cancel=context.WithTimeout(s.ctx,billPublicationRecoveryTimeout)
 }else{
  releaseSnapshot=s.Runner.store.beginGCScope(job.Scope.SnapshotID)
  if billResumable(job){runCtx,cancel=context.WithDeadline(s.ctx,time.Unix(job.CreatedAt,0).Add(billResumeWindow))}else{runCtx,cancel=context.WithCancel(s.ctx)}
 }
	s.running[jobID] = cancel
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		defer func() {
   releaseSnapshot()
			cancel()
			s.mu.Lock()
			delete(s.running, jobID)
			s.mu.Unlock()
		}()
  var err error
  if publicationOnly{
   err=s.Runner.RecoverPublication(runCtx,jobID)
  }else{
   err=s.Runner.Run(runCtx,jobID)
   // One immediate receipt-only reconciliation if a transient publish
   // error occurred. Do not retry the scan or reset its time budget.
   if current,ok:=s.Jobs.Get(jobID);err!=nil&&ok&&billPublicationPending(current)&&s.ctx.Err()==nil{
    retryCtx,stop:=context.WithTimeout(s.ctx,billPublicationRecoveryTimeout)
    err=s.Runner.RecoverPublication(retryCtx,jobID)
    stop()
   }
  }
  if err!=nil{
   log.Printf("analytics bill %s worker: %v",jobID,err)
   if current,ok:=s.Jobs.Get(jobID);ok&&billPublicationPending(current){
    if e:=s.Jobs.Update(jobID,func(j *AnalyticsBillJob)error{
     if !billPublicationPending(*j){return ErrAnalyticsBillInvalid}
     j.Phase,j.Error="publication_pending",billPublicationRetryRequired
     return nil
    });e!=nil{log.Printf("analytics bill %s publication recovery journal: %v",jobID,e)}
   }
  }
	}()
	return nil
}

func (s *AnalyticsBillService) Cancel(jobID string) error {
 s.mu.Lock()
 defer s.mu.Unlock()
 job,ok:=s.Jobs.Get(jobID)
 if !ok{return ErrAnalyticsBillNotFound}
 if job.State!=analyticsBillStatePending&&job.State!=analyticsBillStateRunning{return ErrAnalyticsBillInvalid}
 cancel:=s.running[jobID]
 if cancel==nil{
  if billPublicationPending(job)||job.Phase=="publishing"||job.Phase=="publication_pending"{return ErrAnalyticsBillInvalid}
  if e:=s.Jobs.Update(jobID,func(j *AnalyticsBillJob)error{
   if j.State!=analyticsBillStatePending&&j.State!=analyticsBillStateRunning{return ErrAnalyticsBillInvalid}
   if j.Phase=="publishing"||j.Phase=="publication_pending"{return ErrAnalyticsBillInvalid}
   j.CancelRequested=true
   j.State,j.Phase=analyticsBillStateCanceled,"canceled"
   return nil
  });e!=nil{return e}
  return removeBillStaging(s.Jobs.root,jobID)
 }
 // Cancellation and the transition to publishing use the same job-store
 // mutex. Once publishing is durable, cancel cannot undo an atomic rename.
 if e:=s.Jobs.Update(jobID,func(j *AnalyticsBillJob)error{
  if isAnalyticsBillTerminal(j.State)||j.Phase=="publishing"||j.Phase=="publication_pending"{return ErrAnalyticsBillInvalid}
  j.CancelRequested=true
  j.Phase="canceling"
  return nil
 });e!=nil{return e}
 cancel()
 return nil
}

// The HTTP restart fence prevents concurrent admissions. A durable
// publishing receipt with no worker is safe to reconcile on next startup.
func(s *AnalyticsBillService) blocksRestart()bool{
 if s==nil{return false}
 s.mu.Lock()
 defer s.mu.Unlock()
 if len(s.running)>0{return true}
 for _,j:=range s.Jobs.List(){
  if j.State!=analyticsBillStatePending&&j.State!=analyticsBillStateRunning{continue}
  if !billPublicationPending(j){return true}
 }
 return false
}

// Close cancels in-flight exports during a server shutdown and waits for their
// workers to record the cancellation and exit. If ctx ends first, the export
// stays recorded as running; recoverable jobs retain committed days.
func (s *AnalyticsBillService) Close(ctx context.Context) error {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
