package mirror

import (
	"context"
	"errors"
	"sync"
)

type AnalyticsBillService struct {
	Jobs   *AnalyticsBillJobStore
	Runner *AnalyticsBillRunner

	mu      sync.Mutex
	running map[string]struct{}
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
	return &AnalyticsBillService{Jobs: jobs, Runner: runner, running: map[string]struct{}{}}, nil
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

func (s *AnalyticsBillService) Start(ctx context.Context, jobID string) error {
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
	s.running[jobID] = struct{}{}
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.running, jobID)
			s.mu.Unlock()
		}()
		_ = s.Runner.Run(ctx, jobID)
	}()
	return nil
}

func (s *AnalyticsBillService) Cancel(jobID string) error {
	return s.Jobs.Update(jobID, func(job *AnalyticsBillJob) error {
		switch job.State {
		case analyticsBillStatePending:
			job.State, job.Phase = analyticsBillStateCanceled, "canceled"
			return nil
		case analyticsBillStateRunning:
			return errors.New("running bill export cancellation requires context cancellation")
		default:
			return ErrAnalyticsBillInvalid
		}
	})
}
