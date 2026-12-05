package mirror

import (
	"context"
	"errors"
	"sync"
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

// recoverAnalyticsBillJobs cancels exports that were still queued or running
// when the previous process stopped without recording an outcome, for example
// after a forced kill. Interrupted bills are not resumed; generating them again
// requires a new preview and confirmation.
func recoverAnalyticsBillJobs(jobs *AnalyticsBillJobStore) error {
	for _, job := range jobs.List() {
		if job.State == analyticsBillStatePending || job.State == analyticsBillStateRunning {
			if err := jobs.Finish(job.ID, analyticsBillStateCanceled, analyticsBillStateCanceled, "bill export was interrupted by a service restart", nil); err != nil {
				return err
			}
			job.State=analyticsBillStateCanceled
		}
		// Clean only a known terminal job's private staging directory. Keep
		// published files (including uncertain post-rename output) untouched.
		if job.State==analyticsBillStateCanceled||job.State==analyticsBillStateFailed{
			if err:=removeBillStaging(jobs.root,job.ID);err!=nil{return err}
		}
	}
	return nil
}

func (s *AnalyticsBillService) CreateOrReuse(scope AnalyticsBillScope) (AnalyticsBillJob, bool, error) {
	return s.Jobs.CreateOrReuse(scope)
}

// Start detaches the worker from the request context. An HTTP client disconnect
// must not cancel a durable export. The context argument remains for API
// compatibility and is intentionally ignored.
func (s *AnalyticsBillService) Start(_ context.Context, jobID string) error {
	job, ok := s.Jobs.Get(jobID)
	if !ok {
		return ErrAnalyticsBillNotFound
	}
	if job.State != analyticsBillStatePending && job.State != analyticsBillStateRunning {
		return ErrAnalyticsBillInvalid
	}
	s.mu.Lock()
	// Close cancels under the same lock, so no worker is added once Close waits.
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return errAnalyticsBillServiceClosed
	}
	if _, exists := s.running[jobID]; exists {
		s.mu.Unlock()
		return nil
	}
	releaseSnapshot:=s.Runner.store.beginGCScope(job.Scope.SnapshotID)
	runCtx, cancel := context.WithCancel(s.ctx)
	s.running[jobID] = cancel
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		defer releaseSnapshot()
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.running, jobID)
			s.mu.Unlock()
		}()
		_ = s.Runner.Run(runCtx, jobID)
	}()
	return nil
}

func (s *AnalyticsBillService) Cancel(jobID string) error {
	job, ok := s.Jobs.Get(jobID)
	if !ok {
		return ErrAnalyticsBillNotFound
	}
	switch job.State {
	case analyticsBillStatePending:
		return s.Jobs.Update(jobID, func(current *AnalyticsBillJob) error {
			if current.State != analyticsBillStatePending {
				return ErrAnalyticsBillInvalid
			}
			current.State, current.Phase = analyticsBillStateCanceled, "canceled"
			return nil
		})
	case analyticsBillStateRunning:
		s.mu.Lock()
		cancel := s.running[jobID]
		s.mu.Unlock()
		if cancel == nil {
			return errors.New("bill export worker is not running")
		}
		cancel()
		return nil
	default:
		return ErrAnalyticsBillInvalid
	}
}

// Close cancels in-flight exports during a server shutdown and waits for their
// workers to record the cancellation and exit. If ctx ends first, the export
// stays recorded as running and startup recovery cancels it.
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
