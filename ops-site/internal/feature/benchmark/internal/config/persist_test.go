package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersist_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	cfg := &Config{
		HTTP: HTTP{Addr: ":8765"},
		Defaults: Defaults{
			BaseURL: "https://x", Timeout: 300 * time.Second, Stream: true,
			PromptTargetTokens: 8000, MaxTokens: 8000, Temperature: 0.7,
			Categories: []string{"qa"},
		},
		Models: []Model{
			{Name: "m1", Workers: 4, QPS: 2.0},
			{Name: "m2", Workers: 8, QPS: 16.0},
		},
		Storage: Storage{SQLitePath: "/x/b.sqlite", RetainDays: 7},
	}
	if err := Persist(path, cfg); err != nil {
		t.Fatalf("persist: %v", err)
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-test")
	got, err := Load(path, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Models[0].Workers != 4 || got.Models[1].Workers != 8 {
		t.Errorf("workers mismatch: %+v", got.Models)
	}
	if got.Models[1].QPS != 16.0 {
		t.Errorf("qps mismatch: %v", got.Models[1].QPS)
	}
}

func TestPersist_Atomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	cfg := &Config{Models: []Model{{Name: "m", Workers: 1}}}
	if err := Persist(path, cfg); err != nil {
		t.Fatalf("persist: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Errorf("residual tmp file: %s", e.Name())
		}
	}
}

func TestPersist_ShapePreserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	cfg := &Config{Models: []Model{
		{Name: "a", Workers: 1}, {Name: "b", Workers: 2},
	}}
	if err := Persist(path, cfg); err != nil {
		t.Fatalf("persist: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !bytes.Contains(raw, []byte("\n\n    - name: b")) {
		t.Errorf("expected blank line before second model block, got:\n%s", raw)
	}
}
