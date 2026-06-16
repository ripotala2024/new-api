package config

import (
	"os"
	"path/filepath"
	"testing"
)

const cfgYAML = `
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

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad_AppliesSharedAPIKey(t *testing.T) {
	t.Setenv("BENCHMARK_API_KEY", "sk-shared")
	cfg, err := Load(writeCfg(t, cfgYAML), "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Addr != ":9000" {
		t.Errorf("addr = %q", cfg.HTTP.Addr)
	}
	if len(cfg.Models) != 1 || cfg.Models[0].Name != "only-one" {
		t.Errorf("models = %+v", cfg.Models)
	}
	if cfg.Models[0].APIKey != "sk-shared" {
		t.Errorf("apikey = %q", cfg.Models[0].APIKey)
	}
}

func TestLoad_MissingAPIKey_Fails(t *testing.T) {
	os.Unsetenv("BENCHMARK_API_KEY")
	if _, err := Load(writeCfg(t, cfgYAML), ""); err == nil {
		t.Fatal("expected error when BENCHMARK_API_KEY unset")
	}
}

func TestLoad_PathRequired(t *testing.T) {
	t.Setenv("BENCHMARK_API_KEY", "sk-shared")
	if _, err := Load("", ""); err == nil {
		t.Fatal("expected error when config path empty")
	}
}

func TestLoad_PathMissing_Fails(t *testing.T) {
	t.Setenv("BENCHMARK_API_KEY", "sk-shared")
	if _, err := Load("/no/such/file.yaml", ""); err == nil {
		t.Fatal("expected error when config file missing")
	}
}
