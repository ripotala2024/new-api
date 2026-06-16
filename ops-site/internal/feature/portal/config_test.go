package portal

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPortalConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "portal.yaml")
	raw := "sites:\n  - { id: 1, name: A站, url: https://a.internal }\n  - { id: 2, name: B站, url: https://b.internal }\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	sites, err := loadPortalConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 2 {
		t.Fatalf("want 2 sites, got %d", len(sites))
	}
	if sites[0].Name != "A站" || sites[0].URL != "https://a.internal" || sites[0].ID != 1 {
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

func TestSavePortalConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portal.yaml")
	want := []SiteRow{
		{ID: 1, Name: "A站", URL: "https://a.internal"},
		{ID: 2, Name: "B站", URL: "https://b.internal"},
	}
	if err := savePortalConfig(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := loadPortalConfig(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("roundtrip mismatch: got=%+v", got)
	}
}

func TestAssignMissingIDs(t *testing.T) {
	sites := []SiteRow{{ID: 3, Name: "X"}, {ID: 0, Name: "Y"}, {ID: 0, Name: "Z"}}
	assignMissingIDs(sites)
	if sites[1].ID != 4 || sites[2].ID != 5 {
		t.Errorf("got %+v", sites)
	}
}
