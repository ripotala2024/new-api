package mirror

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testAnalyticsBillScope() AnalyticsBillScope {
	return AnalyticsBillScope{
		SnapshotID: "mirror-20261128",
		StartDate:  "2026-11-01",
		EndDate:    "2026-11-30",
		Currency:   Currency{QuotaPerUnit: 500000, Rate: 6.9, Symbol: "¥"},
	}
}

func TestAnalyticsBillScopeValidationBoundaries(t *testing.T) {
	valid := testAnalyticsBillScope()
	if err := validateAnalyticsBillScope(valid); err != nil {
		t.Fatalf("valid scope rejected: %v", err)
	}

	tests := []struct {
		name  string
		scope AnalyticsBillScope
	}{
		{"missing snapshot", AnalyticsBillScope{StartDate: valid.StartDate, EndDate: valid.EndDate, Currency: valid.Currency}},
		{"bad start date", func() AnalyticsBillScope { v := valid; v.StartDate = "2026-02-30"; return v }()},
		{"bad end date", func() AnalyticsBillScope { v := valid; v.EndDate = "2026-11-31"; return v }()},
		{"end before start", func() AnalyticsBillScope { v := valid; v.StartDate, v.EndDate = "2026-12-01", "2026-11-30"; return v }()},
		{"too long", func() AnalyticsBillScope { v := valid; v.StartDate, v.EndDate = "2026-01-01", "2027-01-01"; return v }()},
		{"negative user", func() AnalyticsBillScope { v := valid; v.UserID = -1; return v }()},
		{"negative token", func() AnalyticsBillScope { v := valid; v.TokenID = -1; return v }()},
		{"invalid currency", func() AnalyticsBillScope { v := valid; v.Currency.Rate = 0; return v }()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateAnalyticsBillScope(tt.scope); !errors.Is(err, ErrAnalyticsBillInvalid) {
				t.Fatalf("expected ErrAnalyticsBillInvalid, got %v", err)
			}
		})
	}
}

func TestAnalyticsBillJobStoreReuseAndBusy(t *testing.T) {
	store, err := NewAnalyticsBillJobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := testAnalyticsBillScope()
	first, reused, err := store.CreateOrReuse(scope)
	if err != nil || reused {
		t.Fatalf("first create = %#v reused=%v err=%v", first, reused, err)
	}
	second, reused, err := store.CreateOrReuse(scope)
	if err != nil || !reused || second.ID != first.ID {
		t.Fatalf("pending reuse = %#v reused=%v err=%v", second, reused, err)
	}

	other := scope
	other.StartDate = "2026-10-01"
	other.EndDate = "2026-10-31"
	if _, _, err := store.CreateOrReuse(other); !errors.Is(err, ErrAnalyticsBillBusy) {
		t.Fatalf("different active scope should be busy, got %v", err)
	}

	if err := store.Finish(first.ID, analyticsBillStateSucceeded, "published", "", []AnalyticsBillArtifact{{ID: "manifest", Name: "manifest.json"}}); err != nil {
		t.Fatal(err)
	}
	third, reused, err := store.CreateOrReuse(scope)
	if err != nil || !reused || third.ID != first.ID {
		t.Fatalf("succeeded reuse = %#v reused=%v err=%v", third, reused, err)
	}
}

func TestAnalyticsBillJobStoreAtomicRecovery(t *testing.T) {
	root := t.TempDir()
	store, err := NewAnalyticsBillJobStore(root)
	if err != nil {
		t.Fatal(err)
	}
	scope := testAnalyticsBillScope()
	job, _, err := store.CreateOrReuse(scope)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProgress(job.ID, "extracting", 7, 1234, "2026-11-01"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "bill-exports", "jobs.json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("journal not persisted: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(root, "bill-exports", ".jobs-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary journal files leaked: %v", matches)
	}

	reloaded, err := NewAnalyticsBillJobStore(root)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.Get(job.ID)
	if !ok {
		t.Fatal("job missing after reload")
	}
	if got.State != analyticsBillStateRunning || got.Phase != "extracting" || got.Rows != 7 || got.Quota != 1234 || got.CurrentDate != "2026-11-01" {
		t.Fatalf("reloaded job mismatch: %#v", got)
	}
}
