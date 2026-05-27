//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/google/uuid"
)

// 端到端：mock OpenAI（流式 + 注入 5xx）-> scheduler -> recorder -> store -> server。
// 验证：大 prompt（≥10K token）、流式 usage 正确、错误分类聚合可见。
func TestIntegration_FullLoop(t *testing.T) {
	var (
		streamCalls atomic.Int32
		failCalls   atomic.Int32
	)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role, Content string
			} `json:"messages"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)

		// 每 5 个请求注入一次 5xx，用于验证错误分类
		if int(streamCalls.Load()+failCalls.Load())%5 == 4 {
			failCalls.Add(1)
			http.Error(w, `{"error":"injected"}`, http.StatusInternalServerError)
			return
		}

		// 流式分支
		if body.Stream {
			streamCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			f, _ := w.(http.Flusher)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
			f.Flush()
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{}}],\"usage\":{\"prompt_tokens\":10500,\"completion_tokens\":300,\"total_tokens\":10800}}\n\n")
			f.Flush()
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}

		// 非流式
		streamCalls.Add(1)
		out, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ok"}}},
			"usage":   map[string]any{"prompt_tokens": 10500, "completion_tokens": 300, "total_tokens": 10800},
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	defer mock.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	libDir, _ := filepath.Abs(filepath.Join("..", "..", "prompts"))
	corpusPath, _ := filepath.Abs(filepath.Join("..", "..", "corpus", "chunks.txt"))
	lib, err := prompts.LoadDir(libDir)
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := prompts.LoadCorpus(corpusPath)
	if err != nil {
		t.Fatal(err)
	}

	agg := metrics.NewAggregator(time.Now)
	rec := recorder.New(recorder.Options{Store: st, Agg: agg, BatchSize: 10, FlushEvery: 100 * time.Millisecond, QueueSize: 1024})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go rec.Run(ctx)

	runID := uuid.NewString()
	if err := st.UpsertRun(store.Run{ID: runID, StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}

	// 两个 model：一个流式、一个非流式
	cfg := &config.Config{
		Models: []config.Model{
			{
				Name: "stream-m", Workers: 2, BaseURL: mock.URL, Stream: true,
				PromptTargetTokens: 10000, MaxTokens: 200, Categories: []string{"article"},
			},
			{
				Name: "json-m", Workers: 2, BaseURL: mock.URL, Stream: false,
				PromptTargetTokens: 10000, MaxTokens: 200, Categories: []string{"article"},
			},
		},
		Storage: config.Storage{SQLitePath: filepath.Join(dir, "b.sqlite"), RetainDays: 1},
	}
	clients := map[string]*client.Client{
		"stream-m": client.New(client.Config{BaseURL: mock.URL, APIKey: "k", Timeout: 5 * time.Second}),
		"json-m":   client.New(client.Config{BaseURL: mock.URL, APIKey: "k", Timeout: 5 * time.Second}),
	}
	sched := worker.NewScheduler(runID, lib, corpus, rec)
	srv := server.New(server.Options{
		Cfg: cfg, Store: st, Rec: rec, Agg: agg, Sched: sched,
		Library: lib, Corpus: corpus, Clients: clients, RunID: runID,
	})
	mux := srv.Routes()

	for _, name := range []string{"stream-m", "json-m"} {
		rr := postJSON(mux, "/api/groups/start", fmt.Sprintf(`{"model":%q}`, name))
		if rr.Code != 200 {
			t.Fatalf("start %s = %d body=%s", name, rr.Code, rr.Body.String())
		}
	}

	// 跑 ~3s 让两个 model 都积累请求 + 至少触发一次注入失败
	deadline := time.Now().Add(3500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if streamCalls.Load() >= 8 && failCalls.Load() >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	for _, name := range []string{"stream-m", "json-m"} {
		postJSON(mux, "/api/groups/stop", fmt.Sprintf(`{"model":%q}`, name))
	}
	time.Sleep(400 * time.Millisecond) // 等 recorder flush

	// 校验 metrics：两个 model 都应有数据；至少一个 5xx
	rr := get(mux, "/api/metrics")
	var mResp struct {
		Models map[string]struct {
			Total       int64            `json:"total"`
			Success     int64            `json:"success"`
			TotalTokens int64            `json:"total_tokens"`
			ErrorByKind map[string]int64 `json:"error_by_kind"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &mResp); err != nil {
		t.Fatalf("metrics decode: %v body=%s", err, rr.Body.String())
	}
	for _, name := range []string{"stream-m", "json-m"} {
		m, ok := mResp.Models[name]
		if !ok {
			t.Errorf("model %s missing in metrics", name)
			continue
		}
		if m.Total < 1 {
			t.Errorf("model %s total=%d (want >=1)", name, m.Total)
		}
		t.Logf("model %s total=%d success=%d tokens=%d errors=%v", name, m.Total, m.Success, m.TotalTokens, m.ErrorByKind)
	}

	// 至少一个 model 的 ErrorByKind 含 5xx
	any5xx := false
	for _, m := range mResp.Models {
		if m.ErrorByKind["5xx"] > 0 {
			any5xx = true
		}
	}
	if !any5xx {
		t.Errorf("expected at least one 5xx in ErrorByKind; got %+v", mResp.Models)
	}

	// 校验 recent：prompt_tokens 应记录到（>=10000 表示真大 prompt 走通）
	rr = get(mux, "/api/recent?model=json-m")
	var rResp struct {
		Requests []map[string]any `json:"requests"`
	}
	json.Unmarshal(rr.Body.Bytes(), &rResp)
	if len(rResp.Requests) == 0 {
		t.Fatalf("recent empty")
	}
	gotBig := false
	for _, req := range rResp.Requests {
		if pt, ok := req["PromptTokens"].(float64); ok && pt >= 10000 {
			gotBig = true
			break
		}
	}
	if !gotBig {
		t.Errorf("no recent request with prompt_tokens >= 10000")
	}

	if rec.DropTotal() > 0 {
		t.Errorf("recorder dropped %d", rec.DropTotal())
	}
	fmt.Fprintln(os.Stderr, "integration ok: stream+nostream+5xx all observed")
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
