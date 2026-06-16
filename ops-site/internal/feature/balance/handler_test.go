package balance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func newTestHandlerMux(h *Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/targets", h.List)
	mux.HandleFunc("POST /api/targets", h.Create)
	mux.HandleFunc("PUT /api/targets/{id}", h.Update)
	mux.HandleFunc("DELETE /api/targets/{id}", h.Delete)
	mux.HandleFunc("GET /api/targets/{id}/trend", h.Trend)
	mux.HandleFunc("POST /api/test-connection", h.TestConn)
	return mux
}

func TestHandler_CRUDAndList(t *testing.T) {
	s := NewStore(newTestDB(t))
	h := NewHandler(s, func(_ context.Context, _, _ string) (float64, error) { return 42, nil })
	mux := newTestHandlerMux(h)

	// Create
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/targets",
		strings.NewReader(`{"name":"站A","base_url":"https://a","sk":"sk","threshold":100,"enabled":true}`)))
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

	// 塞一条成功 history 让 list 有余额/状态
	_ = s.InsertHistory(context.Background(), HistoryPoint{TargetID: created.ID, Balance: 80, OK: true, CheckedAt: nowSec()})

	// List
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/targets", nil))
	if rr.Code != 200 {
		t.Fatalf("list code %d", rr.Code)
	}
	var listResp struct {
		Targets []TargetView `json:"targets"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &listResp)
	if len(listResp.Targets) != 1 {
		t.Fatalf("want 1 target, got %d", len(listResp.Targets))
	}
	v := listResp.Targets[0]
	if v.Balance == nil || *v.Balance != 80 || v.State != "below" {
		t.Fatalf("list view mismatch: %+v", v)
	}

	// Update
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("PUT", "/api/targets/"+itoa(created.ID),
		strings.NewReader(`{"name":"站A2","base_url":"https://a","threshold":50,"enabled":false}`)))
	if rr.Code != 200 {
		t.Fatalf("update code %d body %s", rr.Code, rr.Body.String())
	}
	got, _ := s.GetTarget(context.Background(), created.ID)
	if got.Name != "站A2" || got.Threshold != 50 || got.Enabled || got.SK != "sk" { // 空 SK 不改
		t.Fatalf("update mismatch: %+v", got)
	}

	// Trend
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/targets/"+itoa(created.ID)+"/trend", nil))
	if rr.Code != 200 {
		t.Fatalf("trend code %d", rr.Code)
	}

	// Delete
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("DELETE", "/api/targets/"+itoa(created.ID), nil))
	if rr.Code != 200 {
		t.Fatalf("delete code %d", rr.Code)
	}
}

func TestHandler_TestConn(t *testing.T) {
	s := NewStore(newTestDB(t))
	h := NewHandler(s, func(_ context.Context, _, _ string) (float64, error) { return 12.5, nil })
	mux := newTestHandlerMux(h)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/test-connection",
		strings.NewReader(`{"base_url":"https://a","sk":"sk"}`)))
	if rr.Code != 200 {
		t.Fatalf("code %d", rr.Code)
	}
	var resp struct {
		OK      bool    `json:"ok"`
		Balance float64 `json:"balance"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if !resp.OK || resp.Balance != 12.5 {
		t.Fatalf("testconn resp: %+v", resp)
	}
}

func itoa(i int64) string {
	return strconv.FormatInt(i, 10)
}
