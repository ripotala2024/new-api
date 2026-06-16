package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/client"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
)

type capturingSubmitter struct {
	mu sync.Mutex
	rs []store.Request
}

func (c *capturingSubmitter) Submit(r store.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rs = append(c.rs, r)
}
func (c *capturingSubmitter) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.rs)
}

func mustLoadFixtures(t *testing.T) (*prompts.Library, *prompts.Corpus) {
	t.Helper()
	dir := filepath.Join("..", "prompts", "testdata")
	lib, err := prompts.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := prompts.LoadCorpus(filepath.Join(dir, "chunks.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return lib, corpus
}

func TestScheduler_StartStop_RunsAndStops(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": "ok"}}},
			"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 50, "total_tokens": 150},
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer srv.Close()

	lib, corpus := mustLoadFixtures(t)
	rec := &capturingSubmitter{}
	sch := NewScheduler("run-x", lib, corpus, rec)
	c := client.New(client.Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	m := config.Model{
		Name: "fake", Workers: 2, QPS: 0,
		BaseURL: srv.URL, PromptTargetTokens: 1500, MaxTokens: 100, Temperature: 0.5,
		Categories: []string{"article"},
	}
	ctx := context.Background()
	sch.Start(ctx, m, c)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && rec.Len() < 5 {
		time.Sleep(20 * time.Millisecond)
	}
	if rec.Len() < 5 {
		t.Fatalf("only %d records after 2s", rec.Len())
	}

	sch.Stop("fake")
	beforeStop := rec.Len()
	time.Sleep(200 * time.Millisecond)
	if rec.Len() > beforeStop+1 {
		t.Errorf("workers continued after stop: %d -> %d", beforeStop, rec.Len())
	}
}
