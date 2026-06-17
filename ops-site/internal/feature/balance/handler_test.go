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
	h := NewHandler(s, func(_ context.Context, _, _ string, _ int64) (float64, error) { return 42, nil })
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
	h := NewHandler(s, func(_ context.Context, _, _ string, _ int64) (float64, error) { return 12.5, nil })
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

// TestHandler_ListMasksBaseURL 安全回归：List 响应只回打码 host，不含明文内网域名。
func TestHandler_ListMasksBaseURL(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	if _, err := s.CreateTarget(ctx, Target{
		Name: "内网站", BaseURL: "https://secret-host.internal.corp", SK: "sk",
		Threshold: 1, Enabled: true, UserID: 3, ContactType: "微信", Contact: "张三", InvoiceType: "在线",
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(s, func(_ context.Context, _, _ string, _ int64) (float64, error) { return 0, nil })
	mux := newTestHandlerMux(h)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/targets", nil))
	body := rr.Body.String()
	if strings.Contains(body, "secret-host") {
		t.Fatalf("List 泄露明文内网 host: %s", body)
	}
	if !strings.Contains(body, "base_url_masked") || !strings.Contains(body, "***.corp") {
		t.Fatalf("List 未返回打码 host: %s", body)
	}
	if strings.Contains(body, "internal") {
		t.Fatalf("List 泄露二级域名: %s", body)
	}
	// 联系字段应回显
	if !strings.Contains(body, "张三") || !strings.Contains(body, `"user_id":3`) {
		t.Fatalf("List 缺联系/用户字段: %s", body)
	}
}

// TestHandler_TestConnFillsFromStore 验证 test-connection 带 id 时空字段从库补全。
func TestHandler_TestConnFillsFromStore(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	id, _ := s.CreateTarget(ctx, Target{Name: "站", BaseURL: "https://x", SK: "stored-sk", UserID: 11, Enabled: true})

	var gotSK string
	var gotUID int64
	h := NewHandler(s, func(_ context.Context, _, sk string, uid int64) (float64, error) {
		gotSK, gotUID = sk, uid
		return 5, nil
	})
	mux := newTestHandlerMux(h)
	rr := httptest.NewRecorder()
	// 只传 id，base_url/sk/user_id 留空，应从库补全
	mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/test-connection",
		strings.NewReader(`{"id":`+itoa(id)+`}`)))
	if rr.Code != 200 {
		t.Fatalf("code %d body %s", rr.Code, rr.Body.String())
	}
	if gotSK != "stored-sk" || gotUID != 11 {
		t.Fatalf("空字段未从库补全: sk=%q uid=%d", gotSK, gotUID)
	}
}
