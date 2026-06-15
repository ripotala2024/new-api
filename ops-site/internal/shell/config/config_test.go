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
	t.Setenv("OPS_FEATURES", "channel,report")
	cfg, err := Load(writeYAML(t, yaml))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AdminUser != "ops" || cfg.AdminPassword != "pw" {
		t.Fatalf("admin creds = %q/%q", cfg.AdminUser, cfg.AdminPassword)
	}
	if len(cfg.Features) != 2 || cfg.Features[0] != "channel" {
		t.Fatalf("features = %v", cfg.Features)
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

func TestLoad_FailsWhenSKEnvMissing(t *testing.T) {
	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
	os.Unsetenv("OPS_SK_CN")
	if _, err := Load(writeYAML(t, yaml)); err == nil {
		t.Fatal("expected error when sk_env unset")
	}
}
