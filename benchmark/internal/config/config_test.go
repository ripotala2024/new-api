package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_EmbeddedDefault_AppliesToFourModels(t *testing.T) {
	t.Setenv("BENCHMARK_API_KEY", "sk-shared")
	cfg, err := Load("", "")
	if err != nil {
		t.Fatalf("load default: %v", err)
	}
	if cfg.HTTP.Addr != ":8765" {
		t.Errorf("http.addr = %q", cfg.HTTP.Addr)
	}
	want := []string{"glm-5.1", "kimi-k2.6", "deepseek-v4-pro", "MiniMax-M2.5"}
	if len(cfg.Models) != len(want) {
		t.Fatalf("models len = %d, want %d", len(cfg.Models), len(want))
	}
	for i, n := range want {
		if cfg.Models[i].Name != n {
			t.Errorf("models[%d].name = %q, want %q", i, cfg.Models[i].Name, n)
		}
		if cfg.Models[i].APIKey != "sk-shared" {
			t.Errorf("models[%d].apikey = %q, want sk-shared", i, cfg.Models[i].APIKey)
		}
		if cfg.Models[i].PromptTargetTokens != 8000 {
			t.Errorf("models[%d].prompt_target_tokens = %d", i, cfg.Models[i].PromptTargetTokens)
		}
	}
}

func TestLoad_OverrideViaFile(t *testing.T) {
	dir := t.TempDir()
	yaml := `
http:
  addr: ":9000"
defaults:
  base_url: "http://x/v1"
  timeout: "60s"
  prompt_target_tokens: 5000
  max_tokens: 1000
  categories: ["article"]
models:
  - name: "only-one"
    workers: 2
    qps: 1
storage:
  sqlite_path: "./b.sqlite"
`
	cfgPath := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-shared")
	cfg, err := Load(cfgPath, "")
	if err != nil {
		t.Fatalf("load override: %v", err)
	}
	if cfg.HTTP.Addr != ":9000" {
		t.Errorf("addr = %q", cfg.HTTP.Addr)
	}
	if len(cfg.Models) != 1 || cfg.Models[0].Name != "only-one" {
		t.Errorf("override failed: %+v", cfg.Models)
	}
	if cfg.Models[0].APIKey != "sk-shared" {
		t.Errorf("apikey = %q", cfg.Models[0].APIKey)
	}
}

func TestLoad_MissingAPIKey_Fails(t *testing.T) {
	os.Unsetenv("BENCHMARK_API_KEY")
	if _, err := Load("", ""); err == nil {
		t.Fatal("expected error when BENCHMARK_API_KEY unset")
	}
}
