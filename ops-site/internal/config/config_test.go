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
