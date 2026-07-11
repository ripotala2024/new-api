package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"testing"
)

func TestHandler_CurrentNoUpstream(t *testing.T) {
	h := NewHandler(NewStore(newTestDB(t)), nil, 3600, nil)
	rr := httptest.NewRecorder()
	h.Current(rr, httptest.NewRequest(http.MethodGet, "/api/current", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503 without upstream, got %d", rr.Code)
	}
}

func TestHandler_CurrentLive(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "a", Type: 1, Status: 1, BaseURL: "u", Models: "m"},
			{ID: 2, Name: "b", Type: 1, Status: 2, BaseURL: "u", Models: "m"},
		},
		errRows: [][]any{{1, int64(3)}},
	}
	h := NewHandler(NewStore(newTestDB(t)), fu, 3600, func() int64 { return 9 })
	rr := httptest.NewRecorder()
	h.Current(rr, httptest.NewRequest(http.MethodGet, "/api/current", nil))
	if rr.Code != 200 {
		t.Fatalf("code %d", rr.Code)
	}
	var snap HealthSnapshot
	_ = json.Unmarshal(rr.Body.Bytes(), &snap)
	if snap.Enabled != 1 || snap.ManuallyDisabled != 1 || snap.TotalErrors != 3 {
		t.Fatalf("live aggregate wrong: %+v", snap)
	}
}

func TestHandler_LatestNoContent(t *testing.T) {
	h := NewHandler(NewStore(newTestDB(t)), nil, 3600, nil)
	rr := httptest.NewRecorder()
	h.Latest(rr, httptest.NewRequest(http.MethodGet, "/api/latest", nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("want 204 when empty, got %d", rr.Code)
	}
}

func TestHandler_Trend(t *testing.T) {
	store := NewStore(newTestDB(t))
	ctx := context.Background()
	for _, ts := range []int64{100, 200} {
		_, _ = store.InsertSnapshot(ctx, HealthSnapshot{TS: ts, Total: 1, TotalErrors: ts})
	}
	h := NewHandler(store, nil, 3600, nil)
	rr := httptest.NewRecorder()
	h.Trend(rr, httptest.NewRequest(http.MethodGet, "/api/trend?limit=50", nil))
	if rr.Code != 200 {
		t.Fatalf("code %d", rr.Code)
	}
	var resp struct {
		Snapshots []HealthSnapshot `json:"snapshots"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if len(resp.Snapshots) != 2 || resp.Snapshots[0].TS != 100 {
		t.Fatalf("trend wrong: %+v", resp.Snapshots)
	}
}
