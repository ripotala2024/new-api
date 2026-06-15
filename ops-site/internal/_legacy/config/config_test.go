package config

import (
	"os"
	"testing"
)

func TestLoad_Defaults(t *testing.T) {
	os.Clearenv()
	os.Setenv("OPS_SITE_SECRET_KEY", "test-secret-key-32-bytes-long!!")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.Mode != "prod" {
		t.Errorf("expected Mode=prod, got %s", cfg.Mode)
	}
	if cfg.Port != 3001 {
		t.Errorf("expected Port=3001, got %d", cfg.Port)
	}
}

func TestLoad_InvalidMode(t *testing.T) {
	os.Clearenv()
	os.Setenv("OPS_SITE_MODE", "staging")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for invalid MODE, got nil")
	}
}

func TestLoad_ProdRequiresSecretKey(t *testing.T) {
	os.Clearenv()
	os.Setenv("OPS_SITE_MODE", "prod")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for missing SECRET_KEY in prod, got nil")
	}
}

func TestLoad_BasePathDefault(t *testing.T) {
	os.Clearenv()
	os.Setenv("OPS_SITE_SECRET_KEY", "test-secret-key-32-bytes-long!!")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.BasePath != "/ops" {
		t.Errorf("default BasePath want /ops, got %q", cfg.BasePath)
	}
}

func TestLoad_BasePathOverride(t *testing.T) {
	cases := map[string]string{
		"/ops/":      "/ops",
		"/":          "",
		"admin":      "/admin",
		"/admin/ops": "/admin/ops",
	}
	for in, want := range cases {
		os.Clearenv()
		os.Setenv("OPS_SITE_SECRET_KEY", "test-secret-key-32-bytes-long!!")
		os.Setenv("OPS_SITE_BASE_PATH", in)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load(%q) failed: %v", in, err)
		}
		if cfg.BasePath != want {
			t.Errorf("OPS_SITE_BASE_PATH=%q → BasePath=%q, want %q", in, cfg.BasePath, want)
		}
	}
}

func TestNormalizeBasePath(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"/", ""},
		{"//", ""},
		{"  ", ""},
		{"/ops", "/ops"},
		{"ops", "/ops"},
		{"/ops/", "/ops"},
		{"/ops//", "/ops"},
		{" /ops ", "/ops"},
		{"/admin/ops", "/admin/ops"},
	}
	for _, c := range cases {
		got := normalizeBasePath(c.in)
		if got != c.want {
			t.Errorf("normalizeBasePath(%q)=%q, want %q", c.in, got, c.want)
		}
	}
}
