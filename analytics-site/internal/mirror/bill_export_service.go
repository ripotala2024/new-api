package mirror

import (
	"context"
	"errors"
	"sync"
)

type AnalyticsBillService struct {
	Jobs   *AnalyticsBillJobStore
	Runner *AnalyticsBillRunner

	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	running map[string]context.CancelFunc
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

func recoverAnalyticsBillJobs(jobs *AnalyticsBillJobStore) error {
	for _, job := range jobs.List() {
		if job.State != analyticsBillStateRunning {
			continue
		}
		if err := jobs.Update(job.ID, func(current *AnalyticsBillJob) error {
			current.State = analyticsBillStatePending
			current.Phase = "recovered"
			current.Error = ""
			return nil
		}); err != nil {
			return err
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
	if _, exists := s.running[jobID]; exists {
		s.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(s.ctx)
	s.running[jobID] = cancel
	s.mu.Unlock()
	go func() {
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

// Close stops workers during a server shutdown. In-flight jobs are marked
// canceled by the runner after their context observes cancellation.
func (s *AnalyticsBillService) Close() {
	s.cancel()
}
