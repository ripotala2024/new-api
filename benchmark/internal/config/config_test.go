package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_MergesDefaultsAndPerModel(t *testing.T) {
	dir := t.TempDir()
	yaml := `
http:
  addr: ":9000"
defaults:
  base_url: "http://x/v1"
  timeout: "60s"
  stream: false
  prompt_target_tokens: 8000
  max_tokens: 4000
  temperature: 0.5
  categories: ["article"]
models:
  - name: gpt-4o-mini
    workers: 2
    qps: 1.5
  - name: claude
    workers: 1
    qps: 0
    stream: true
    prompt_target_tokens: 12000
storage:
  sqlite_path: "./bench.sqlite"
  retain_days: 3
`
	cfgPath := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-default")
	t.Setenv("BENCHMARK_API_KEY_GPT_4O_MINI", "sk-mini")

	cfg, err := Load(cfgPath, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Addr != ":9000" {
		t.Errorf("http.addr = %q", cfg.HTTP.Addr)
	}
	if len(cfg.Models) != 2 {
		t.Fatalf("models len = %d", len(cfg.Models))
	}
	m0 := cfg.Models[0]
	if m0.Name != "gpt-4o-mini" || m0.Workers != 2 || m0.QPS != 1.5 {
		t.Errorf("model0 unexpected: %+v", m0)
	}
	if m0.Stream || m0.PromptTargetTokens != 8000 || m0.MaxTokens != 4000 {
		t.Errorf("model0 defaults not merged: %+v", m0)
	}
	if m0.APIKey != "sk-mini" {
		t.Errorf("model0 api key = %q, want sk-mini", m0.APIKey)
	}
	m1 := cfg.Models[1]
	if !m1.Stream || m1.PromptTargetTokens != 12000 {
		t.Errorf("model1 override failed: %+v", m1)
	}
	if m1.APIKey != "sk-default" {
		t.Errorf("model1 api key = %q, want sk-default", m1.APIKey)
	}
}

func TestLoad_MissingAPIKey_Fails(t *testing.T) {
	dir := t.TempDir()
	yaml := `
defaults:
  base_url: "http://x/v1"
  prompt_target_tokens: 5000
  max_tokens: 1000
  categories: ["article"]
models:
  - name: m1
    workers: 1
storage:
  sqlite_path: "./b.sqlite"
`
	cfgPath := filepath.Join(dir, "c.yaml")
	_ = os.WriteFile(cfgPath, []byte(yaml), 0o600)
	os.Unsetenv("BENCHMARK_API_KEY")
	if _, err := Load(cfgPath, ""); err == nil {
		t.Fatal("expected error for missing api key")
	}
}
