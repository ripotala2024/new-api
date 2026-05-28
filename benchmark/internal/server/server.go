package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/QuantumNous/new-api/benchmark/internal/worker"
)

type Server struct {
	cfg      *config.Config
	st       *store.Store
	rec      *recorder.Recorder
	agg      *metrics.Aggregator
	sched    *worker.Scheduler
	library  *prompts.Library
	corpus   *prompts.Corpus
	clients  map[string]*client.Client
	runID    string
	cfgPath  string
	mu       sync.Mutex
	uiAssets http.Handler
}

type Options struct {
	Cfg      *config.Config
	Store    *store.Store
	Rec      *recorder.Recorder
	Agg      *metrics.Aggregator
	Sched    *worker.Scheduler
	Library  *prompts.Library
	Corpus   *prompts.Corpus
	Clients  map[string]*client.Client
	RunID    string
	CfgPath  string
	UIAssets http.Handler
}

func New(o Options) *Server {
	return &Server{
		cfg: o.Cfg, st: o.Store, rec: o.Rec, agg: o.Agg, sched: o.Sched,
		library: o.Library, corpus: o.Corpus, clients: o.Clients, runID: o.RunID,
		cfgPath:  o.CfgPath,
		uiAssets: o.UIAssets,
	}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.health)
	mux.HandleFunc("/api/config", s.getConfig)
	mux.HandleFunc("/api/groups", s.groups)
	mux.HandleFunc("/api/groups/start", s.startGroup)
	mux.HandleFunc("/api/groups/stop", s.stopGroup)
	mux.HandleFunc("/api/groups/start-all", s.startAllGroups)
	mux.HandleFunc("/api/groups/stop-all", s.stopAllGroups)
	mux.HandleFunc("/api/models/", s.patchModel)
	mux.HandleFunc("/api/metrics", s.metricsHandler)
	mux.HandleFunc("/api/timeseries", s.timeseries)
	mux.HandleFunc("/api/recent", s.recent)
	if s.uiAssets != nil {
		mux.Handle("/", s.uiAssets)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, code int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "run_id": s.runID, "now": time.Now().UnixMilli()})
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	type modelView struct {
		Name               string   `json:"name"`
		Workers            int      `json:"workers"`
		QPS                float64  `json:"qps"`
		Stream             bool     `json:"stream"`
		PromptTargetTokens int      `json:"prompt_target_tokens"`
		MaxTokens          int      `json:"max_tokens"`
		Temperature        float64  `json:"temperature"`
		Categories         []string `json:"categories"`
	}
	mv := []modelView{}
	if s.cfg != nil {
		for _, m := range s.cfg.Models {
			mv = append(mv, modelView{m.Name, m.Workers, m.QPS, m.Stream, m.PromptTargetTokens, m.MaxTokens, m.Temperature, m.Categories})
		}
	}
	writeJSON(w, 200, map[string]any{"models": mv, "run_id": s.runID, "readonly": s.cfg == nil})
}

func (s *Server) groups(w http.ResponseWriter, r *http.Request) {
	if s.sched == nil {
		writeJSON(w, 200, []any{})
		return
	}
	writeJSON(w, 200, s.sched.Info())
}

type groupReq struct {
	Model string `json:"model"`
}

func (s *Server) startGroup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	if s.sched == nil {
		writeErr(w, 403, "readonly mode")
		return
	}
	var req groupReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	m, err := s.findModel(req.Model)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	c, ok := s.clients[m.Name]
	if !ok {
		writeErr(w, 500, "client missing")
		return
	}
	s.sched.Start(context.Background(), *m, c)
	writeJSON(w, 200, map[string]any{"ok": true, "model": m.Name})
}

func (s *Server) stopGroup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	if s.sched == nil {
		writeErr(w, 403, "readonly mode")
		return
	}
	var req groupReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	stopped := s.sched.Stop(req.Model)
	writeJSON(w, 200, map[string]any{"ok": true, "stopped": stopped, "model": req.Model})
}

func (s *Server) startAllGroups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	if s.sched == nil {
		writeErr(w, 403, "readonly mode")
		return
	}
	if s.cfg == nil {
		writeJSON(w, 200, map[string]any{"ok": true, "started": []string{}})
		return
	}
	started := make([]string, 0, len(s.cfg.Models))
	skipped := make([]map[string]any, 0)
	for i := range s.cfg.Models {
		m := s.cfg.Models[i]
		c, ok := s.clients[m.Name]
		if !ok {
			skipped = append(skipped, map[string]any{"model": m.Name, "reason": "client missing"})
			continue
		}
		// 调度生命周期独立于 HTTP 请求；用 r.Context() 会在 handler return 时被 cancel，
		// 导致刚起的 worker 立刻收到 context.Canceled。与 startGroup 保持一致。
		s.sched.Start(context.Background(), m, c)
		started = append(started, m.Name)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "started": started, "skipped": skipped})
}

func (s *Server) stopAllGroups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	if s.sched == nil {
		writeErr(w, 403, "readonly mode")
		return
	}
	stopped := s.sched.StopAll()
	writeJSON(w, 200, map[string]any{"ok": true, "stopped": stopped})
}

func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request) {
	if s.agg == nil {
		writeJSON(w, 200, map[string]any{"models": map[string]any{}, "recorder_queue": 0, "recorder_drops": 0})
		return
	}
	snap := s.agg.Snapshot()
	writeJSON(w, 200, map[string]any{
		"models":         snap,
		"recorder_queue": s.rec.QueueLen(),
		"recorder_drops": s.rec.DropTotal(),
	})
}

func (s *Server) timeseries(w http.ResponseWriter, r *http.Request) {
	model := r.URL.Query().Get("model")
	if model == "" {
		writeErr(w, 400, "model required")
		return
	}
	if s.cfg != nil {
		if _, err := s.findModel(model); err != nil {
			writeErr(w, 404, "unknown model")
			return
		}
	}
	if s.agg == nil {
		writeJSON(w, 200, map[string]any{"model": model, "points": []any{}})
		return
	}
	pts := s.agg.Timeseries(model, time.Now().Add(-5*time.Minute).Unix())
	writeJSON(w, 200, map[string]any{"model": model, "points": pts})
}

func (s *Server) recent(w http.ResponseWriter, r *http.Request) {
	model := r.URL.Query().Get("model")
	rs, err := s.st.Recent(50, model)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"requests": rs})
}

func (s *Server) findModel(name string) (*config.Model, error) {
	for i := range s.cfg.Models {
		if s.cfg.Models[i].Name == name {
			return &s.cfg.Models[i], nil
		}
	}
	return nil, errors.New("model not found")
}

func (s *Server) patchModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/models/")
	if name == "" || strings.Contains(name, "/") {
		writeErr(w, http.StatusNotFound, "model not found")
		return
	}
	if s.cfg == nil {
		writeErr(w, http.StatusForbidden, "readonly mode")
		return
	}

	var req struct {
		Workers int     `json:"workers"`
		QPS     float64 `json:"qps"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Workers < 1 {
		writeErr(w, http.StatusBadRequest, "workers must be >= 1")
		return
	}
	if req.QPS < 0 {
		writeErr(w, http.StatusBadRequest, "qps must be >= 0")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Models {
		if s.cfg.Models[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "model not found")
		return
	}

	// 1) 准备目标 cfg 副本用于持久化（写盘失败时内存零成本回滚）
	staged := *s.cfg
	stagedModels := make([]config.Model, len(s.cfg.Models))
	copy(stagedModels, s.cfg.Models)
	stagedModels[idx].Workers = req.Workers
	stagedModels[idx].QPS = req.QPS
	staged.Models = stagedModels

	// 2) 写盘
	if err := config.Persist(s.cfgPath, &staged); err != nil {
		writeErr(w, http.StatusInternalServerError, "persist config: "+err.Error())
		return
	}

	// 3) 改内存
	s.cfg.Models[idx].Workers = req.Workers
	s.cfg.Models[idx].QPS = req.QPS

	// 4) 在跑则重启
	restarted := false
	for _, g := range s.sched.Info() {
		if g.Model == name {
			restarted = true
			break
		}
	}
	if restarted {
		s.sched.Stop(name)
		c, ok := s.clients[name]
		if !ok {
			writeErr(w, http.StatusInternalServerError, "restart group: client missing")
			return
		}
		s.sched.Start(context.Background(), s.cfg.Models[idx], c)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"model":     name,
		"workers":   req.Workers,
		"qps":       req.QPS,
		"restarted": restarted,
	})
}
