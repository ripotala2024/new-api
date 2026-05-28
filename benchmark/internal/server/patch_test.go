package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// newPatchTestServer 构造一个最小可用的 *Server：含真实 store/recorder/agg/scheduler
// 以及一份持久化在 tempdir 的 config.yaml。
func newPatchTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()

	cfgPath := filepath.Join(dir, "c.yaml")
	cfg := &config.Config{
		HTTP: config.HTTP{Addr: ":0"},
		Models: []config.Model{{
			Name: "fake", Workers: 4, QPS: 2.0,
			MaxTokens: 100, PromptTargetTokens: 1500, Temperature: 0.5,
			Categories: []string{"article"}, BaseURL: "http://x",
		}},
		Storage: config.Storage{SQLitePath: filepath.Join(dir, "b.sqlite")},
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-x")
	if err := config.Persist(cfgPath, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}

	st, err := store.Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_ = st.UpsertRun(store.Run{ID: "run-x", StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"})

	agg := metrics.NewAggregator(time.Now)
	rec := recorder.New(recorder.Options{
		Store: st, Agg: agg,
		BatchSize: 10, FlushEvery: 50 * time.Millisecond, QueueSize: 100,
	})

	libDir := filepath.Join("..", "prompts", "testdata")
	lib, err := prompts.LoadDir(libDir)
	if err != nil {
		t.Fatalf("library: %v", err)
	}
	corpus, err := prompts.LoadCorpus(filepath.Join(libDir, "chunks.txt"))
	if err != nil {
		t.Fatalf("corpus: %v", err)
	}

	sch := worker.NewScheduler("run-x", lib, corpus, rec)
	clients := map[string]*client.Client{
		"fake": client.New(client.Config{BaseURL: "http://x", APIKey: "sk-x"}),
	}

	srv := New(Options{
		Cfg: cfg, Store: st, Rec: rec, Agg: agg, Sched: sch,
		Library: lib, Corpus: corpus, Clients: clients, RunID: "run-x",
		CfgPath: cfgPath,
	})
	return srv, cfgPath
}

func doPatch(t *testing.T, srv *Server, name, body string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPatch, "/api/models/"+name, strings.NewReader(body))
	srv.Routes().ServeHTTP(rr, r)
	return rr
}

func TestPatchModel_OK(t *testing.T) {
	srv, cfgPath := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":8,"qps":16}`)
	if rr.Code != 200 {
		body, _ := io.ReadAll(rr.Body)
		t.Fatalf("code=%d body=%s", rr.Code, body)
	}
	var resp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp["restarted"] != false {
		t.Errorf("restarted should be false (not running), got %v", resp["restarted"])
	}
	if srv.cfg.Models[0].Workers != 8 {
		t.Errorf("memory not updated: %+v", srv.cfg.Models[0])
	}
	got, err := config.Load(cfgPath, "")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Models[0].Workers != 8 || got.Models[0].QPS != 16 {
		t.Errorf("yaml not persisted: %+v", got.Models[0])
	}
}

func TestPatchModel_NotFound(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "missing", `{"workers":4,"qps":2}`)
	if rr.Code != 404 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_InvalidWorkers(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":0,"qps":2}`)
	if rr.Code != 400 {
		t.Errorf("code=%d", rr.Code)
	}
	if srv.cfg.Models[0].Workers != 4 {
		t.Error("memory mutated on invalid input")
	}
}

func TestPatchModel_InvalidQPS(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":4,"qps":-1}`)
	if rr.Code != 400 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_QPSZeroAllowed(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":4,"qps":0}`)
	if rr.Code != 200 {
		t.Errorf("code=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestPatchModel_InvalidJSON(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{`)
	if rr.Code != 400 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_MethodNotAllowed(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/models/fake", nil)
	srv.Routes().ServeHTTP(rr, r)
	if rr.Code != 405 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_EmptyName(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPatch, "/api/models/", bytes.NewReader([]byte(`{"workers":1,"qps":0}`)))
	srv.Routes().ServeHTTP(rr, r)
	if rr.Code != 404 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_Readonly(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	srv.cfg = nil
	rr := doPatch(t, srv, "fake", `{"workers":4,"qps":2}`)
	if rr.Code != 403 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_RestartWhenRunning(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	srv.sched.Start(context.Background(), srv.cfg.Models[0], srv.clients["fake"])
	t.Cleanup(func() { srv.sched.StopAll() })

	if got := srv.sched.Info(); len(got) != 1 || got[0].Workers != 4 {
		t.Fatalf("pre-condition: %+v", got)
	}
	rr := doPatch(t, srv, "fake", `{"workers":8,"qps":16}`)
	if rr.Code != 200 {
		t.Fatalf("code=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp["restarted"] != true {
		t.Errorf("restarted should be true, got %v", resp["restarted"])
	}
	got := srv.sched.Info()
	if len(got) != 1 || got[0].Workers != 8 {
		t.Errorf("group not restarted with new workers: %+v", got)
	}
}

func TestPatchModel_PersistFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; skip")
	}
	srv, _ := newPatchTestServer(t)
	// 路径父目录不存在且无法创建 → Persist 写 .tmp 必失败
	srv.cfgPath = filepath.Join(t.TempDir(), "definitely", "missing", "dir", "c.yaml")
	rr := doPatch(t, srv, "fake", `{"workers":8,"qps":16}`)
	if rr.Code != 500 {
		t.Errorf("code=%d body=%s", rr.Code, rr.Body.String())
	}
	if srv.cfg.Models[0].Workers != 4 {
		t.Errorf("memory mutated despite persist failure: %+v", srv.cfg.Models[0])
	}
}

// 回归：start-all 必须用调度根 ctx，不能用 r.Context()。
// 之前误传 r.Context() 导致 handler return 后 worker 立刻收到 context.Canceled，
// 在 UI 上表现为 4 张卡同时"运行中" + 全失败 UNKNOWN 8。
func TestStartAllGroups_OutlivesRequest(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	t.Cleanup(func() { srv.sched.StopAll() })

	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/groups/start-all", nil)
	srv.Routes().ServeHTTP(rr, r)

	if rr.Code != 200 {
		t.Fatalf("start-all code=%d body=%s", rr.Code, rr.Body.String())
	}

	// handler 已返回 → 如果用了 r.Context()，此时调度 ctx 已 cancel。
	// 给一点时间让 cancel 传播到 worker（如果发生的话）。
	time.Sleep(50 * time.Millisecond)

	got := srv.sched.Info()
	if len(got) != 1 {
		t.Fatalf("expected 1 group still running, got %d: %+v", len(got), got)
	}
	if got[0].Workers != 4 {
		t.Errorf("workers=%d, want 4 (group should not be torn down)", got[0].Workers)
	}
}
