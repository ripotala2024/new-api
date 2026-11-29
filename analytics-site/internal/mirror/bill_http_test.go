package mirror

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestCreateBillAcceptsConfirmedPreviewJob(t *testing.T) {
	root := t.TempDir()
	snapshotID := "mirror-20261129"
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, tz).Unix()
	manifest := Manifest{
		Manifest: snapshot.Manifest{
			ID: snapshotID,
			SchemaVersion: 1,
			RuleVersion: RuleVersion,
			Timezone: "Asia/Shanghai",
		},
		Sequence:      1,
		DataAsOf:      time.Now().Unix(),
		GeneratedAt:   time.Now().Unix(),
		CoverageStart: start,
		Progress:      map[string]Progress{},
	}
	store := &Store{
		Root:     root,
		MemoryMB: 128,
		budget:   EngineBudget{MemoryMB: 128, Threads: 1, SpillMB: 256},
		active:   manifest,
		versions: map[string]Manifest{snapshotID: manifest},
		verified: map[string]bool{snapshotID: true},
		gate:     make(chan struct{}, 1),
	}
	billService, err := NewAnalyticsBillService(store)
	if err != nil {
		t.Fatal(err)
	}
	defer billService.Close()

	s := &Server{
		opt: Options{Currency: Currency{QuotaPerUnit: 500000, Rate: 6.9, Symbol: "¥"}},
		rate:        6.9,
		store:       store,
		jobs:        NewQueryJobs(),
		billService: billService,
	}

	scope := AnalyticsBillScope{
		SnapshotID: snapshotID,
		StartDate:  "2026-11-01",
		EndDate:    "2026-11-01",
		Currency:   s.currency(),
	}
	scopeHash, err := analyticsBillScopeHash(scope)
	if err != nil {
		t.Fatal(err)
	}
	previewResult, err := json.Marshal(AnalyticsBillPreflight{
		SnapshotID: snapshotID,
		ScopeHash:  scopeHash,
		Currency:   scope.Currency,
	})
	if err != nil {
		t.Fatal(err)
	}
	previewJob, err := s.jobs.Start(
		context.Background(),
		"bill-preview:"+scopeHash,
		"bill-preview",
		snapshotID,
		time.Minute,
		func(context.Context) (json.RawMessage, error) { return previewResult, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		current, ok := s.jobs.Get(previewJob.ID, true)
		if ok && current.State == "success" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	current, ok := s.jobs.Get(previewJob.ID, true)
	if !ok || current.State != "success" {
		t.Fatalf("preview job did not finish successfully: %#v", current)
	}

	payload, err := json.Marshal(analyticsBillHTTPRequest{
		SnapshotID: snapshotID, ScopeHash: scopeHash, PreviewJobID: previewJob.ID,
		StartDate: "2026-11-01", EndDate: "2026-11-01", Confirm: true, PreviewConfirmed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(string(payload))
	req := httptest.NewRequest(http.MethodPost, "/api/analytics/v1/bills", body)
	res := httptest.NewRecorder()

	s.createBill(res, req)
	if res.Code != http.StatusAccepted && res.Code != http.StatusOK {
		t.Fatalf("confirmed preview was rejected: status=%d body=%s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "BILL_PREFLIGHT_STALE") {
		t.Fatalf("confirmed preview unexpectedly became stale: %s", res.Body.String())
	}

	// The accepted bill runs in a background worker that keeps writing under
	// root, including after it records a terminal state. Close only cancels the
	// worker, so wait for it to exit before TempDir cleanup removes root.
	var created struct {
		Job AnalyticsBillJob `json:"job"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Job.ID == "" {
		t.Fatalf("create response has no bill job: %s", res.Body.String())
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		billService.mu.Lock()
		_, running := billService.running[created.Job.ID]
		billService.mu.Unlock()
		job, _ := billService.Jobs.Get(created.Job.ID)
		if !running && isAnalyticsBillTerminal(job.State) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bill export worker did not exit: running=%v job=%#v", running, job)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
