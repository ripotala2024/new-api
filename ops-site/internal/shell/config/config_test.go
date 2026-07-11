package config

import "testing"

func setBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
}

func TestLoad_ReadsGlobalsFromEnv(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("OPS_SITE_MODE", "dev")
	t.Setenv("OPS_SITE_PORT", "3099")
	t.Setenv("OPS_DINGTALK_WEBHOOK", "https://oapi.example/robot")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AdminUser != "ops" || cfg.AdminPassword != "pw" {
		t.Fatalf("admin creds = %q/%q", cfg.AdminUser, cfg.AdminPassword)
	}
	if cfg.Mode != "dev" || cfg.Port != "3099" {
		t.Fatalf("mode/port = %q/%q", cfg.Mode, cfg.Port)
	}
	if cfg.DingTalkURL != "https://oapi.example/robot" {
		t.Fatalf("dingtalk url = %q", cfg.DingTalkURL)
	}
}

func TestLoad_DefaultsModeAndPort(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("OPS_SITE_MODE", "")
	t.Setenv("OPS_SITE_PORT", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Mode != "prod" || cfg.Port != "3002" {
		t.Fatalf("expected prod/3002, got %q/%q", cfg.Mode, cfg.Port)
	}
}

func TestLoad_FailsWhenAdminCredsMissing(t *testing.T) {
	t.Setenv("OPS_ADMIN_USER", "")
	t.Setenv("OPS_ADMIN_PASSWORD", "")
	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when admin creds missing")
	}
}

func TestLoad_FailsWhenSessionKeyTooShort(t *testing.T) {
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
	t.Setenv("OPS_SESSION_KEY", "tooshort")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for short session key")
	}
}
