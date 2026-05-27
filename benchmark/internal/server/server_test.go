package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/QuantumNous/new-api/benchmark/internal/worker"
)

func TestServer_Endpoints(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "b.sqlite"))
	defer st.Close()
	st.UpsertRun(store.Run{ID: "run-x", StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"})
	agg := metrics.NewAggregator(time.Now)
	rec := recorder.New(recorder.Options{Store: st, Agg: agg, BatchSize: 10, FlushEvery: 50 * time.Millisecond, QueueSize: 100})
	cfg := &config.Config{
		Models: []config.Model{{Name: "fake", Workers: 1, MaxTokens: 100, PromptTargetTokens: 1500, Temperature: 0.5, Categories: []string{"article"}, BaseURL: "http://x"}},
	}
	libDir := filepath.Join("..", "prompts", "testdata")
	lib, _ := prompts.LoadDir(libDir)
	corpus, _ := prompts.LoadCorpus(filepath.Join(libDir, "chunks.txt"))
	sch := worker.NewScheduler("run-x", lib, corpus, rec)
	clients := map[string]*client.Client{"fake": client.New(client.Config{BaseURL: "http://x", APIKey: "k"})}
	srv := New(Options{Cfg: cfg, Store: st, Rec: rec, Agg: agg, Sched: sch, Library: lib, Corpus: corpus, Clients: clients, RunID: "run-x"})

	mux := srv.Routes()

	// /api/health
	rr := do(mux, "GET", "/api/health", nil)
	if rr.Code != 200 {
		t.Fatalf("health %d", rr.Code)
	}
	// /api/config
	rr = do(mux, "GET", "/api/config", nil)
	var cfgResp map[string]any
	json.Unmarshal(rr.Body.Bytes(), &cfgResp)
	if cfgResp["run_id"] != "run-x" {
		t.Errorf("config: %v", cfgResp)
	}
	// /api/groups (空)
	rr = do(mux, "GET", "/api/groups", nil)
	if rr.Code != 200 {
		t.Errorf("groups %d", rr.Code)
	}
	// /api/groups/start (找不到模型)
	rr = do(mux, "POST", "/api/groups/start", []byte(`{"model":"missing"}`))
	if rr.Code != 404 {
		t.Errorf("start missing %d", rr.Code)
	}
	// /api/metrics
	rr = do(mux, "GET", "/api/metrics", nil)
	if rr.Code != 200 {
		t.Errorf("metrics %d body=%s", rr.Code, rr.Body.String())
	}
	// /api/timeseries 缺 model
	rr = do(mux, "GET", "/api/timeseries", nil)
	if rr.Code != 400 {
		t.Errorf("ts no model %d", rr.Code)
	}
	// /api/timeseries 未知 model → 404（ISSUE-002）
	rr = do(mux, "GET", "/api/timeseries?model=does-not-exist", nil)
	if rr.Code != 404 {
		t.Errorf("ts unknown model %d body=%s", rr.Code, rr.Body.String())
	}
	// /api/timeseries 已知 model → 200
	rr = do(mux, "GET", "/api/timeseries?model=fake", nil)
	if rr.Code != 200 {
		t.Errorf("ts known model %d body=%s", rr.Code, rr.Body.String())
	}
	// /api/recent
	rr = do(mux, "GET", "/api/recent", nil)
	if rr.Code != 200 {
		t.Errorf("recent %d", rr.Code)
	}
}

func do(h http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	var r *http.Request
	if body != nil {
		r = httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}
