package worker

import (
	"context"
	"sync"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/client"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/prompts"
	"golang.org/x/time/rate"
)

type Scheduler struct {
	runID    string
	library  *prompts.Library
	corpus   *prompts.Corpus
	recorder Submitter

	mu     sync.Mutex
	groups map[string]*group // model -> group
}

type group struct {
	model    config.Model
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	workers  []*Worker
}

func NewScheduler(runID string, lib *prompts.Library, corpus *prompts.Corpus, rec Submitter) *Scheduler {
	return &Scheduler{
		runID: runID, library: lib, corpus: corpus, recorder: rec,
		groups: map[string]*group{},
	}
}

func (s *Scheduler) Start(ctx context.Context, m config.Model, c *client.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.groups[m.Name]; exists {
		return
	}
	gctx, cancel := context.WithCancel(ctx)
	g := &group{model: m, cancel: cancel}
	var lim *rate.Limiter
	if m.QPS > 0 {
		burst := int(m.QPS)
		if burst < 1 {
			burst = 1
		}
		lim = rate.NewLimiter(rate.Limit(m.QPS), burst)
	}
	for i := 0; i < m.Workers; i++ {
		w := New(i, Options{
			RunID: s.runID, Model: m, Client: c, Library: s.library, Corpus: s.corpus,
			Recorder: s.recorder, Limiter: lim,
		})
		g.workers = append(g.workers, w)
		g.wg.Add(1)
		go func(w *Worker) {
			defer g.wg.Done()
			w.Run(gctx)
		}(w)
	}
	s.groups[m.Name] = g
}

func (s *Scheduler) Stop(name string) bool {
	s.mu.Lock()
	g, ok := s.groups[name]
	if !ok {
		s.mu.Unlock()
		return false
	}
	delete(s.groups, name)
	s.mu.Unlock()
	g.cancel()
	g.wg.Wait()
	return true
}

func (s *Scheduler) StopAll() []string {
	s.mu.Lock()
	all := make([]*group, 0, len(s.groups))
	names := make([]string, 0, len(s.groups))
	for name, g := range s.groups {
		all = append(all, g)
		names = append(names, name)
	}
	s.groups = map[string]*group{}
	s.mu.Unlock()
	for _, g := range all {
		g.cancel()
	}
	for _, g := range all {
		g.wg.Wait()
	}
	return names
}

type GroupInfo struct {
	Model    string  `json:"model"`
	Workers  int     `json:"workers"`
	QPS      float64 `json:"qps"`
	Inflight int32   `json:"inflight"`
}

func (s *Scheduler) Info() []GroupInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]GroupInfo, 0, len(s.groups))
	for _, g := range s.groups {
		var inflight int32
		for _, w := range g.workers {
			inflight += w.Inflight()
		}
		out = append(out, GroupInfo{Model: g.model.Name, Workers: g.model.Workers, QPS: g.model.QPS, Inflight: inflight})
	}
	return out
}
