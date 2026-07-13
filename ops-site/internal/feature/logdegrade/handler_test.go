package logdegrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMux(h *Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/rules", h.ListRules)
	mux.HandleFunc("POST /api/rules", h.CreateRule)
	mux.HandleFunc("PUT /api/rules/{id}", h.UpdateRule)
	mux.HandleFunc("DELETE /api/rules/{id}", h.DeleteRule)
	mux.HandleFunc("GET /api/events", h.ListEvents)
	mux.HandleFunc("POST /api/explain", h.Explain)
	return mux
}

func TestHandler_RuleCRUD(t *testing.T) {
	s := NewStore(newTestDB(t))
	h := NewHandler(s, nil, func() int64 { return 9000 })
	mux := newMux(h)

	// Create 合法
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/rules",
		strings.NewReader(`{"name":"R1","type":"window_fail_count","channel_id":42,"window_sec":600,"window_count":3,"action":"disable","enabled":true}`)))
	if rr.Code != 200 {
		t.Fatalf("create code %d body %s", rr.Code, rr.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.ID == 0 {
		t.Fatal("want id")
	}

	// Create 非法（window 缺 count）→ 400
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/rules",
		strings.NewReader(`{"name":"bad","type":"window_fail_count","window_sec":600,"action":"alert","enabled":true}`)))
	if rr.Code != 400 {
		t.Fatalf("want 400 for invalid rule, got %d", rr.Code)
	}

	// List 含 explain
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/rules", nil))
	var listResp struct {
		Rules []ruleView `json:"rules"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &listResp)
	if len(listResp.Rules) != 1 || listResp.Rules[0].Explain == "" {
		t.Fatalf("want 1 rule with explain, got %+v", listResp.Rules)
	}

	// Update
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("PUT", "/api/rules/"+strconv.FormatInt(created.ID, 10),
		strings.NewReader(`{"name":"R1b","type":"window_fail_count","channel_id":42,"window_sec":300,"window_count":2,"action":"alert","enabled":false}`)))
	if rr.Code != 200 {
		t.Fatalf("update code %d body %s", rr.Code, rr.Body.String())
	}
	got, _ := s.GetRule(context.Background(), created.ID)
	if got.Name != "R1b" || got.WindowSec != 300 || got.Enabled {
		t.Fatalf("update mismatch: %+v", got)
	}

	// Delete
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("DELETE", "/api/rules/"+strconv.FormatInt(created.ID, 10), nil))
	if rr.Code != 200 {
		t.Fatalf("delete code %d", rr.Code)
	}
}

func TestHandler_ExplainDryRun(t *testing.T) {
	s := NewStore(newTestDB(t))
	// dry-run fetch 返回渠道42的3条失败日志
	fetch := func(_ context.Context, _, _ int64) ([]ErrorLog, error) {
		return []ErrorLog{
			{ID: 1, CreatedAt: 8900, ChannelID: 42},
			{ID: 2, CreatedAt: 8950, ChannelID: 42},
			{ID: 3, CreatedAt: 8990, ChannelID: 42},
		}, nil
	}
	h := NewHandler(s, fetch, func() int64 { return 9000 })
	mux := newMux(h)

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/explain",
		strings.NewReader(`{"name":"R","type":"window_fail_count","channel_id":42,"window_sec":600,"window_count":3,"action":"disable","enabled":true}`)))
	if rr.Code != 200 {
		t.Fatalf("explain code %d", rr.Code)
	}
	var resp struct {
		Explain string `json:"explain"`
		Valid   bool   `json:"valid"`
		DryRun  struct {
			SampledLogs int     `json:"sampled_logs"`
			HitChannels []int64 `json:"hit_channels"`
			WouldHit    bool    `json:"would_hit"`
		} `json:"dry_run"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !resp.Valid || resp.Explain == "" {
		t.Fatalf("want valid+explain, got %+v", resp)
	}
	if !resp.DryRun.WouldHit || len(resp.DryRun.HitChannels) != 1 || resp.DryRun.HitChannels[0] != 42 {
		t.Fatalf("dry-run mismatch: %+v", resp.DryRun)
	}
}

func TestCreateRuleFailureRate(t *testing.T) {
	db := newLogdegradeTestDB(t)
	h := NewHandler(NewStore(db), nil, func() int64 { return 1000 })

	body := `{"name":"FR","type":"failure_rate","window_sec":300,"min_samples":20,"fail_rate_pct":30,"channel_ids":[12,15],"station_id":"cn","action":"disable","enabled":true,"recover_enabled":true,"recover_windows":2}`
	req := httptest.NewRequest(http.MethodPost, "/api/rules", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.CreateRule(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	rules, err := NewStore(db).ListAllRules(context.Background())
	require.NoError(t, err)
	require.Len(t, rules, 1)
	assert.Equal(t, "12,15", rules[0].ChannelIDs)
	assert.Equal(t, 3000, rules[0].FailRateBp) // 30% → 3000bp
	assert.True(t, rules[0].RecoverEnabled)
}

func TestCreateRuleFailureRate_RejectsEmptyWhitelist(t *testing.T) {
	db := newLogdegradeTestDB(t)
	h := NewHandler(NewStore(db), nil, func() int64 { return 1000 })
	body := `{"name":"FR","type":"failure_rate","window_sec":300,"min_samples":20,"fail_rate_pct":30,"channel_ids":[],"station_id":"cn","action":"disable","enabled":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/rules", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.CreateRule(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCreateRuleFailureRate_RoundingPrecision(t *testing.T) {
	// Test that fail_rate_pct is converted to basis points using rounding,
	// not truncation. 29.99% should yield 2999 bp, not 2998 bp.
	db := newLogdegradeTestDB(t)
	h := NewHandler(NewStore(db), nil, func() int64 { return 1000 })

	body := `{"name":"FR_ROUNDING","type":"failure_rate","window_sec":300,"min_samples":20,"fail_rate_pct":29.99,"channel_ids":[12],"station_id":"cn","action":"disable","enabled":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/rules", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.CreateRule(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "failed to create rule: %s", rec.Body.String())

	rules, err := NewStore(db).ListAllRules(context.Background())
	require.NoError(t, err)
	require.Len(t, rules, 1)
	assert.Equal(t, 2999, rules[0].FailRateBp, "29.99%% should round to 2999 bp, not truncate to 2998 bp")
}

func TestHandler_ExplainInvalid(t *testing.T) {
	s := NewStore(newTestDB(t))
	h := NewHandler(s, nil, func() int64 { return 9000 })
	mux := newMux(h)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/explain",
		strings.NewReader(`{"name":"","type":"window_fail_count","window_sec":0,"action":"alert"}`)))
	var resp struct {
		Valid           bool   `json:"valid"`
		ValidationError string `json:"validation_error"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp.Valid || resp.ValidationError == "" {
		t.Fatalf("want invalid with error, got %+v", resp)
	}
}
