package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeYAML(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stations.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad_ResolvesSKFromEnv(t *testing.T) {
	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
	t.Setenv("OPS_SK_CN", "sk-cn-secret")
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
	cfg, err := Load(writeYAML(t, yaml))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AdminUser != "ops" || cfg.AdminPassword != "pw" {
		t.Fatalf("admin creds = %q/%q", cfg.AdminUser, cfg.AdminPassword)
	}
	if cfg.Stations[0].SK != "sk-cn-secret" {
		t.Fatalf("sk not resolved: %q", cfg.Stations[0].SK)
	}
	if cfg.DefaultStation != "cn" {
		t.Fatalf("default = %q", cfg.DefaultStation)
	}
}

func TestLoad_FailsWhenSessionKeyTooShort(t *testing.T) {
	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
	t.Setenv("OPS_SK_CN", "sk")
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "tooshort")
	if _, err := Load(writeYAML(t, yaml)); err == nil {
		t.Fatal("expected error for short session key")
	}
}

func TestLoad_SkipsSeedWhenSKEnvMissing(t *testing.T) {
	// 放宽后：缺 SK 的种子条目被跳过（DB 为唯一真源），Load 不再报错，站点列表为空。
	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
	os.Unsetenv("OPS_SK_CN")
	cfg, err := Load(writeYAML(t, yaml))
	if err != nil {
		t.Fatalf("Load should not error when seed SK missing: %v", err)
	}
	if len(cfg.Stations) != 0 {
		t.Fatalf("expected no stations, got %d", len(cfg.Stations))
	}
}

func TestLoad_SucceedsWhenYAMLMissing(t *testing.T) {
	// 放宽后：stations.yaml 缺失时不报错，站点全部来自 DB。
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
	cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.yaml"))
	if err != nil {
		t.Fatalf("Load should not error when yaml missing: %v", err)
	}
	if len(cfg.Stations) != 0 {
		t.Fatalf("expected no stations, got %d", len(cfg.Stations))
	}
}
