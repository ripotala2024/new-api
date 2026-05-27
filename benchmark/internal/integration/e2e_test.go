package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/benchmark/internal/server"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/QuantumNous/new-api/benchmark/internal/worker"
)

// 启动 mock OpenAI -> mock benchmark 服务 -> 通过 HTTP API 触发 start，
// 等待 metrics/recent 出数据 -> stop -> 校验数据库写入。
func TestEndToEnd_StartStopAndRecord(t *testing.T) {
	if testing.Short() {
		t.Skip("skip e2e in -short")
	}

	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "ok"}}},
			"usage":   map[string]any{"prompt_tokens": 1234, "completion_tokens": 567, "total_tokens": 1801},
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer mock.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "bench.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertRun(store.Run{ID: "e2e", StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}

	libDir, _ := filepath.Abs(filepath.Join("..", "..", "prompts"))
	lib, err := prompts.LoadDir(libDir)
	if err != nil {
		t.Fatal(err)
	}
	corpusPath, _ := filepath.Abs(filepath.Join("..", "..", "corpus", "chunks.txt"))
	corpus, err := prompts.LoadCorpus(corpusPath)
	if err != nil {
		t.Fatal(err)
	}

	agg := metrics.NewAggregator(time.Now)
	rec := recorder.New(recorder.Options{Store: st, Agg: agg, BatchSize: 5, FlushEvery: 50 * time.Millisecond, QueueSize: 256})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go rec.Run(ctx)

	cfg := &config.Config{
		Models: []config.Model{{
			Name: "fake", Workers: 2, QPS: 0,
			BaseURL: mock.URL, MaxTokens: 100, PromptTargetTokens: 1500, Temperature: 0.5,
			Categories: []string{"article", "qa"},
		}},
		Storage: config.Storage{SQLitePath: filepath.Join(dir, "bench.sqlite"), RetainDays: 7},
	}
	clients := map[string]*client.Client{
		"fake": client.New(client.Config{BaseURL: mock.URL, APIKey: "k", Timeout: 5 * time.Second}),
	}
	sched := worker.NewScheduler("e2e", lib, corpus, rec)
	srv := server.New(server.Options{
		Cfg: cfg, Store: st, Rec: rec, Agg: agg, Sched: sched,
		Library: lib, Corpus: corpus, Clients: clients, RunID: "e2e",
	})
	mux := srv.Routes()

	// 触发 start
	rr := postJSON(mux, "/api/groups/start", `{"model":"fake"}`)
	if rr.Code != 200 {
		t.Fatalf("start = %d body=%s", rr.Code, rr.Body.String())
	}

	// 等到至少 5 条记录
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if int(calls.Load()) >= 5 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// stop
	rr = postJSON(mux, "/api/groups/stop", `{"model":"fake"}`)
	if rr.Code != 200 {
		t.Fatalf("stop = %d", rr.Code)
	}
	// 给 recorder 排空 + IO flush
	time.Sleep(300 * time.Millisecond)

	// 校验 metrics
	rr = get(mux, "/api/metrics")
	var mResp struct {
		Models map[string]struct {
			Total       int64 `json:"total"`
			Success     int64 `json:"success"`
			TotalTokens int64 `json:"total_tokens"`
		} `json:"models"`
	}
	json.Unmarshal(rr.Body.Bytes(), &mResp)
	m := mResp.Models["fake"]
	if m.Total < 5 || m.Success < 5 {
		t.Errorf("metrics fake: %+v", m)
	}
	if m.TotalTokens < int64(5*1801) {
		t.Errorf("token sum too small: %d", m.TotalTokens)
	}

	// 校验 recent
	rr = get(mux, "/api/recent?model=fake")
	var rResp struct {
		Requests []map[string]interface{} `json:"requests"`
	}
	json.Unmarshal(rr.Body.Bytes(), &rResp)
	if len(rResp.Requests) < 5 {
		t.Errorf("recent len = %d", len(rResp.Requests))
	}

	// 校验 timeseries 至少有一个点
	rr = get(mux, "/api/timeseries?model=fake")
	var tsResp struct {
		Points []map[string]interface{} `json:"points"`
	}
	json.Unmarshal(rr.Body.Bytes(), &tsResp)
	if len(tsResp.Points) == 0 {
		t.Errorf("timeseries empty")
	}

	// 不该有意外 drop
	if rec.DropTotal() > 0 {
		t.Errorf("recorder dropped %d", rec.DropTotal())
	}
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	r.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}
func get(h http.Handler, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

// 防止被 IDE 误标 unused
var _ = os.Getenv
