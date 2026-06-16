package portal

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPortalConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "portal.yaml")
	yaml := "sites:\n  - { name: A站, url: https://a.internal }\n  - { name: B站, url: https://b.internal }\n"
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	sites, err := loadPortalConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 2 {
		t.Fatalf("want 2 sites, got %d", len(sites))
	}
	if sites[0].Name != "A站" || sites[0].URL != "https://a.internal" {
		t.Errorf("site[0]=%+v", sites[0])
	}
}

func TestLoadPortalConfigMissingFileDegrades(t *testing.T) {
	sites, err := loadPortalConfig(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatalf("missing file should not error, got %v", err)
	}
	if len(sites) != 0 {
		t.Errorf("want empty list, got %d", len(sites))
	}
}
