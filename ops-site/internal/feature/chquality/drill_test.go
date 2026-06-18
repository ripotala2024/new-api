package chquality

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/logdegrade"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"

	_ "github.com/glebarez/go-sqlite"
)

func logdegradeTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range logdegrade.Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func seedEvent(t *testing.T, db *sql.DB, channelID int64, action, ruleName string, actual int64) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO degrade_event(rule_id, rule_name, channel_id, action, threshold, actual_value, created_at)
		 VALUES(?,?,?,?,?,?,?)`,
		1, ruleName, channelID, action, 10, actual, testNow()); err != nil {
		t.Fatalf("seed event: %v", err)
	}
}

func TestChannelEventsReadsLogdegrade(t *testing.T) {
	db := logdegradeTestDB(t)
	seedEvent(t, db, 42, "disable", "429限速", 429)
	h := newTestHandler(nil, db, nil, testNow)

	req := httptest.NewRequest("GET", "/api/channel/42/events", nil)
	req.SetPathValue("id", "42")
	rec := httptest.NewRecorder()
	h.ChannelEvents(rec, req)

	if !strings.Contains(rec.Body.String(), "429") {
		t.Fatalf("应返回该渠道事件: %s", rec.Body.String())
	}
}

func TestChannelTrendReadsDashboard(t *testing.T) {
	db := dashboardTestDB(t)
	seedDaily(t, db, todayStart(), []dailyRow{{7, 1000, 50}})
	h := newTestHandler(db, nil, nil, testNow)

	req := httptest.NewRequest("GET", "/api/channel/7/trend?range=today", nil)
	req.SetPathValue("id", "7")
	rec := httptest.NewRecorder()
	h.ChannelTrend(rec, req)

	var pts []TrendPoint
	if err := json.NewDecoder(rec.Body).Decode(&pts); err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 || pts[0].Errors != 50 || pts[0].ErrorRate <= 0 {
		t.Fatalf("趋势点错误: %+v", pts)
	}
}

func TestChannelLogsQueriesUpstream(t *testing.T) {
	up := &fakeUp{res: upstream.SQLResult{
		Columns: []string{"id", "created_at", "user_id", "username", "channel_id", "channel_name", "model_name", "content", "other"},
		Rows: [][]any{
			{int64(1), testNow(), int64(0), "", int64(5), "ch5", "gpt-4", "boom", `{"status_code":429}`},
		},
	}}
	h := newTestHandler(nil, nil, up, testNow)

	req := httptest.NewRequest("GET", "/api/channel/5/logs?n=10", nil)
	req.SetPathValue("id", "5")
	rec := httptest.NewRecorder()
	h.ChannelLogs(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "gpt-4") || !strings.Contains(rec.Body.String(), "429") {
		t.Fatalf("日志应含模型与状态码: %s", rec.Body.String())
	}
}

func TestPathIDInvalidReturns400(t *testing.T) {
	h := newTestHandler(nil, nil, nil, testNow)
	req := httptest.NewRequest("GET", "/api/channel/abc/events", nil)
	req.SetPathValue("id", "abc")
	rec := httptest.NewRecorder()
	h.ChannelEvents(rec, req)
	if rec.Code != 400 {
		t.Fatalf("非法 id 应 400, 得 %d", rec.Code)
	}
}
