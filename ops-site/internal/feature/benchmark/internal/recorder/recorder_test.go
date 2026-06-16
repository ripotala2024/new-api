package recorder

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"
)

type fakeAgg struct {
	mu  sync.Mutex
	got []store.Request
}

func (f *fakeAgg) Observe(r store.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, r)
}

func TestRecorder_BatchAndFlush(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertRun(store.Run{ID: "r", StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	agg := &fakeAgg{}
	r := New(Options{Store: st, Agg: agg, BatchSize: 5, FlushEvery: 50 * time.Millisecond, QueueSize: 100})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	for i := 0; i < 12; i++ {
		r.Submit(store.Request{RunID: "r", Model: "m", Success: true, CreatedAt: time.Now().UnixMilli()})
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done

	got, _ := st.Recent(100, "")
	if len(got) != 12 {
		t.Errorf("store len = %d", len(got))
	}
	if len(agg.got) != 12 {
		t.Errorf("agg len = %d", len(agg.got))
	}
}

func TestRecorder_DropOnFullQueue(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "b.sqlite"))
	defer st.Close()
	st.UpsertRun(store.Run{ID: "r", StartedAt: 1, ConfigJSON: "{}"})

	r := New(Options{Store: st, BatchSize: 1000, FlushEvery: time.Hour, QueueSize: 4})
	for i := 0; i < 10; i++ {
		r.Submit(store.Request{RunID: "r", Model: "m"})
	}
	if r.DropTotal() < 5 {
		t.Errorf("expected drops, got %d", r.DropTotal())
	}
}
