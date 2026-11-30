package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testAnalyticsBillScope() AnalyticsBillScope {
	return AnalyticsBillScope{
		SnapshotID: "mirror-20261128",
		StartDate:  "2026-11-01",
		UserID:     1,
		EndDate:    "2026-11-30",
		Currency:   Currency{QuotaPerUnit: 500000, Rate: 6.9, Symbol: "¥"},
	}
}

func TestAnalyticsBillScopeValidationBoundaries(t *testing.T) {
	valid := testAnalyticsBillScope()
 unscoped:=valid;unscoped.UserID=0
 require.ErrorIs(t,validateAnalyticsBillScope(unscoped),ErrAnalyticsBillSubjectRequired)
 unscoped.Group="default"
 require.ErrorIs(t,validateAnalyticsBillScope(unscoped),ErrAnalyticsBillSubjectRequired)
 unscoped.TokenID=2
 require.NoError(t,validateAnalyticsBillScope(unscoped))
 channelOnly:=valid;channelOnly.UserID=0;channelOnly.ChannelID=42
 require.NoError(t,validateAnalyticsBillScope(channelOnly))
 firstHash,e:=analyticsBillScopeHash(channelOnly);require.NoError(t,e)
 channelOnly.ChannelID=43
 secondHash,e:=analyticsBillScopeHash(channelOnly);require.NoError(t,e);require.NotEqual(t,firstHash,secondHash)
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
		{"too long", func() AnalyticsBillScope { v := valid; v.StartDate, v.EndDate = "2025-01-01", "2026-01-02"; return v }()},
		{"negative user", func() AnalyticsBillScope { v := valid; v.UserID = -1; return v }()},
		{"negative channel", func() AnalyticsBillScope { v := valid; v.ChannelID = -1; return v }()},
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


func TestAnalyticsBillPeriodInclusiveEnd(t *testing.T) {
	start, end, err := analyticsBillPeriod("2026-11-01", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if start.Format("2006-01-02") != "2026-11-01" || end.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("unexpected period: %s..%s", start.Format(time.DateOnly), end.Format(time.DateOnly))
	}
	if _, _, err := analyticsBillPeriod("2026-12-01", "2026-11-30"); !errors.Is(err, ErrAnalyticsBillInvalid) {
		t.Fatalf("expected invalid reverse period, got %v", err)
	}
}

func TestAnalyticsBillFileWriterDigestAndBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detail.csv")
	writer, err := newAnalyticsBillFileWriter(path, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("!")); err == nil {
		t.Fatal("expected disk budget error")
	}
	if err := writer.file.Close(); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path)

	writer, err = newAnalyticsBillFileWriter(path, 32)
	if err != nil {
		t.Fatal(err)
	}
	const body = "hello"
	if _, err := writer.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	bytes, digest, err := writer.finish()
	if err != nil {
		t.Fatal(err)
	}
	if bytes != int64(len(body)) || digest != digestBytes([]byte(body)) {
		t.Fatalf("unexpected artifact metadata bytes=%d digest=%s", bytes, digest)
	}
}


func TestRecoverAnalyticsBillJobsCancelsInterruptedExports(t *testing.T) {
	root := t.TempDir()
	path := analyticsBillMetadataPath(root)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	journal := `{"version":1,"jobs":[` +
		`{"id":"bill-done","condition_hash":"done","state":"succeeded","phase":"published","preview_confirmed":true},` +
		`{"id":"bill-queued","condition_hash":"queued","state":"pending","phase":"queued","preview_confirmed":true},` +
		`{"id":"bill-running","condition_hash":"running","state":"running","phase":"generating","preview_confirmed":true}` +
		`]}`
	require.NoError(t, os.WriteFile(path, []byte(journal), 0o600))
	staging := analyticsBillStagingDir(root, "bill-running")
	require.NoError(t, os.MkdirAll(staging, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(staging, "2026-11-01.csv"), []byte("partial"), 0o600))

	store, err := NewAnalyticsBillJobStore(root)
	require.NoError(t, err)
	require.NoError(t, recoverAnalyticsBillJobs(store))

	for _, id := range []string{"bill-queued", "bill-running"} {
		got, ok := store.Get(id)
		require.True(t, ok, id)
		assert.Equal(t, analyticsBillStateCanceled, got.State, id)
		assert.NotZero(t, got.FinishedAt, id)
	}
	done, ok := store.Get("bill-done")
	require.True(t, ok)
	assert.Equal(t, analyticsBillStateSucceeded, done.State)
	assert.NoDirExists(t, staging)
}

func TestAnalyticsBillServiceCloseCancelsRunningExport(t *testing.T) {
	scope := testAnalyticsBillScope()
	manifest := Manifest{
		Manifest:      snapshot.Manifest{ID: scope.SnapshotID, SchemaVersion: 1, RuleVersion: RuleVersion, Timezone: "Asia/Shanghai"},
		CoverageStart: time.Date(2026, 11, 1, 0, 0, 0, 0, tz).Unix(),
		DataAsOf:      time.Date(2026, 12, 1, 0, 0, 0, 0, tz).Unix(),
	}
	// The only engine slot is taken, so the export blocks in its first read
	// until shutdown cancels it.
	gate := make(chan struct{}, 1)
	gate <- struct{}{}
	store := &Store{
		Root:     t.TempDir(),
		MemoryMB: 128,
		budget:   EngineBudget{MemoryMB: 128, Threads: 1, SpillMB: 256},
		active:   manifest,
		versions: map[string]Manifest{scope.SnapshotID: manifest},
		verified: map[string]bool{scope.SnapshotID: true},
		gate:     gate,
	}
	service, err := NewAnalyticsBillService(store)
	require.NoError(t, err)
	job, _, err := service.CreateOrReuse(scope)
	require.NoError(t, err)
	require.NoError(t, service.Start(context.Background(), job.ID))
	require.Eventually(t, func() bool {
		current, _ := service.Jobs.Get(job.ID)
		return current.State == analyticsBillStateRunning
	}, 5*time.Second, 5*time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, service.Close(ctx))

	got, ok := service.Jobs.Get(job.ID)
	require.True(t, ok)
	assert.Equal(t, analyticsBillStateCanceled, got.State, "an export interrupted by shutdown must be recorded as canceled")
	assert.NoDirExists(t, analyticsBillStagingDir(store.Root, job.ID))
}


func TestAnalyticsBillConfirmationRequiresExplicitIncompleteAck(t *testing.T) {
	scope := testAnalyticsBillScope()
	preflight := AnalyticsBillPreflight{Incomplete: true}
	if err := validateAnalyticsBillConfirmation(scope, preflight, false); !errors.Is(err, errAnalyticsBillConfirmationRequired) {
		t.Fatalf("expected confirmation error, got %v", err)
	}
	if err := validateAnalyticsBillConfirmation(scope, preflight, true); err != nil {
		t.Fatalf("confirmed incomplete period rejected: %v", err)
	}
	future := scope
	future.StartDate, future.EndDate = "2099-01-01", "2099-01-31"
	if err := validateAnalyticsBillConfirmation(future, AnalyticsBillPreflight{}, true); !errors.Is(err, errAnalyticsBillFuturePeriod) {
		t.Fatalf("expected future period error, got %v", err)
	}
}

func TestAnalyticsBillScopeHashIgnoresExecutionAcknowledgements(t *testing.T) {
	preview := testAnalyticsBillScope()
	confirmed := preview
	confirmed.AllowIncomplete = true
	confirmed.PreviewConfirmed = true

	previewHash, err := analyticsBillScopeHash(preview)
	if err != nil {
		t.Fatal(err)
	}
	confirmedHash, err := analyticsBillScopeHash(confirmed)
	if err != nil {
		t.Fatal(err)
	}
	if previewHash != confirmedHash {
		t.Fatalf("execution acknowledgements changed the business scope hash: preview=%s confirmed=%s", previewHash, confirmedHash)
	}
}

func TestAnalyticsBillJobStoreKeepsLegacyBillsDownloadable(t *testing.T) {
	root := t.TempDir()
	path := analyticsBillMetadataPath(root)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	journal := `{"version":1,"jobs":[` +
		`{"id":"bill-legacy","condition_hash":"legacy","state":"succeeded"},` +
		`{"id":"bill-unconfirmed","condition_hash":"unconfirmed","state":"succeeded","preview_confirmed":false}` +
		`]}`
	require.NoError(t, os.WriteFile(path, []byte(journal), 0o600))

	store, err := NewAnalyticsBillJobStore(root)
	require.NoError(t, err)

	legacy, ok := store.Get("bill-legacy")
	require.True(t, ok)
	assert.True(t, legacy.PreviewConfirmed, "a bill recorded before preview confirmation existed must stay downloadable")

	unconfirmed, ok := store.Get("bill-unconfirmed")
	require.True(t, ok)
	assert.False(t, unconfirmed.PreviewConfirmed, "an explicit false must not be upgraded")
}
