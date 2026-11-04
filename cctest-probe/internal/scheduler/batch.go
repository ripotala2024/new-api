package scheduler

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// BatchJob identifies a route/model without exposing its credentials or errors.
type BatchJob struct {
	TierID string `json:"tier_id"`
	Model  string `json:"model"`
	State  string `json:"state"`
}

type BatchStatus struct {
	ID         int64      `json:"id"`
	Recovering bool       `json:"recovering"`
	Running    bool       `json:"running"`
	Total      int        `json:"total"`
	Queued     int        `json:"queued"`
	Active     int        `json:"active"`
	Completed  int        `json:"completed"`
	Failed     int        `json:"failed"`
	Cancelled  int        `json:"cancelled"`
	StartedAt  int64      `json:"started_at"`
	FinishedAt int64      `json:"finished_at"`
	Jobs       []BatchJob `json:"jobs"`
}

// BatchStatus returns a detached snapshot, including the last completed batch.
func (s *Scheduler) BatchStatus() BatchStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recovering {
		return BatchStatus{Running: true, Recovering: true}
	}
	if !s.batchRunning && len(s.work) > 0 {
		status := BatchStatus{Running: true, Total: len(s.work)}
		for _, job := range s.work {
			status.Jobs = append(status.Jobs, job)
			if job.State == "running" {
				status.Active++
			} else {
				status.Queued++
			}
		}
		return status
	}
	out := s.batch
	out.Jobs = slices.Clone(out.Jobs)
	return out
}

// StartBatch reserves the whole batch before returning. Work belongs to the
// service lifecycle, never to the HTTP request which accepted it.
//
// scopeID 限定只测一个检测范围（看板上的一个分组 Tab）；空串表示全部范围。
// 运维点按钮时关心的通常是眼前这一组，而一轮全量是几十次真实付费检测。
func (s *Scheduler) StartBatch(depth, scopeID string) (BatchStatus, error) {
	jobs, err := s.prepareBatch(depth, scopeID)
	if err != nil {
		return s.BatchStatus(), err
	}
	s.mu.Lock()
	ctx := s.lifecycle
	s.mu.Unlock()
	status := s.BatchStatus()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runBatch(ctx, jobs, depth)
	}()
	return status, nil
}

func (s *Scheduler) prepareBatch(depth, scopeID string) ([]BatchJob, error) {
	if depth != store.DepthShallow && depth != store.DepthDeep {
		return nil, fmt.Errorf("未知检测深度 %q", depth)
	}
	cfg := s.live.Current().Cfg
	var jobs []BatchJob
	scopeFound := scopeID == ""
	for _, scope := range cfg.QualityScopes() {
		if scopeID != "" && scope.ID != scopeID {
			continue
		}
		scopeFound = true
		for _, model := range scope.TestModels(cfg.DefaultModels) {
			jobs = append(jobs, BatchJob{TierID: scope.ID, Model: model, State: "queued"})
		}
	}
	// 范围不存在要报错而不是静默退化成全量：退化一次就是几十次付费检测。
	// 与"范围内模型全被排除"分开报——运维的下一步动作不同。
	if !scopeFound {
		return nil, fmt.Errorf("未配置检测范围 %q", scopeID)
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("没有配置任何可检测的分组模型")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batchRunning || s.recovering || len(s.work) > 0 {
		return nil, ErrBatchRunning
	}
	if err := s.lifecycle.Err(); err != nil {
		return nil, err
	}
	s.batchRunning = true
	s.batch = BatchStatus{
		ID: s.batch.ID + 1, Running: true, Total: len(jobs), Queued: len(jobs),
		StartedAt: s.now(), Jobs: slices.Clone(jobs),
	}
	return jobs, nil
}

// runBatch feeds at most concurrency workers from a FIFO queue. Only workers
// holding the shared semaphore may submit a paid upstream check.
func (s *Scheduler) runBatch(ctx context.Context, jobs []BatchJob, depth string) []ComboResult {
	results := make([]ComboResult, len(jobs))
	queue := make(chan int, len(jobs))
	for i, job := range jobs {
		results[i] = ComboResult{TierID: job.TierID, Model: job.Model}
		queue <- i
	}
	close(queue)
	var workers sync.WaitGroup
	for range min(cap(s.sem), len(jobs)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range queue {
				if ctx.Err() != nil {
					return
				}
				select {
				case s.sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				if ctx.Err() != nil {
					<-s.sem
					return
				}
				job := jobs[i]
				s.mu.Lock()
				s.batch.Jobs[i].State = "running"
				s.batch.Queued--
				s.batch.Active++
				s.mu.Unlock()
				s.markTriggered(job.TierID, job.Model, depth)
				err := s.prober.RunOnce(ctx, job.TierID, job.Model, depth)
				<-s.sem
				s.mu.Lock()
				s.batch.Active--
				switch {
				case ctx.Err() != nil:
					s.batch.Jobs[i].State = "cancelled"
					s.batch.Cancelled++
					results[i].Error = ctx.Err().Error()
				case err != nil:
					s.batch.Jobs[i].State = "failed"
					s.batch.Completed++
					s.batch.Failed++
					results[i].Error = err.Error()
				default:
					s.batch.Jobs[i].State = "done"
					s.batch.Completed++
					results[i].OK = true
				}
				s.mu.Unlock()
			}
		}()
	}
	workers.Wait()
	s.mu.Lock()
	for i, job := range s.batch.Jobs {
		if job.State == "queued" {
			s.batch.Jobs[i].State = "cancelled"
			s.batch.Cancelled++
			results[i].Error = "服务停止，尚未提交检测"
		}
	}
	s.batch.Queued = 0
	s.batch.Running = false
	s.batch.FinishedAt = s.now()
	s.batchRunning = false
	s.mu.Unlock()
	return results
}
