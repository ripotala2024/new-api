package chquality

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/dashboard"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"

	_ "github.com/glebarez/go-sqlite"
)

// testNow 固定"现在"=某日正午，避开时区/自然日边界。
func testNow() int64 { return 1718755200 + 12*3600 }

// todayStart 测试用当天 0 点（与 parseRange today 对齐：now-(now%86400)）。
func todayStart() int64 { return testNow() - (testNow() % 86400) }

// dashboardTestDB 打开内存库并建 dashboard 表。
func dashboardTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range dashboard.Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

type dailyRow struct {
	channelID, calls, errors int64
}

func seedDaily(t *testing.T, db *sql.DB, day int64, rows []dailyRow) {
	t.Helper()
	for _, r := range rows {
		if _, err := db.Exec(
			`INSERT INTO channel_daily(day, channel_id, calls, errors) VALUES(?,?,?,?)`,
			day, r.channelID, r.calls, r.errors); err != nil {
			t.Fatalf("seed daily: %v", err)
		}
	}
}

// newTestHandler 注入 dashboard/logdegrade 库 + 上游 + now，便于端点测试。
func newTestHandler(dashDB, ldDB *sql.DB, up upstream.Upstream, now func() int64) *Handler {
	return &Handler{
		dash: NewDashboardReader(dashDB),
		ev:   NewEventReader(ldDB),
		up:   up,
		now:  now,
	}
}

func TestRankUsesLocalAndSortsByRate(t *testing.T) {
	db := dashboardTestDB(t)
	// #42: 200/(1000+200)=0.167; #17: 10/(1010)=0.0099
	seedDaily(t, db, todayStart(), []dailyRow{{42, 1000, 200}, {17, 1000, 10}})
	h := newTestHandler(db, nil, nil, testNow)

	req := httptest.NewRequest("GET", "/api/rank?range=today", nil)
	rec := httptest.NewRecorder()
	h.Rank(rec, req)

	var resp rankResp
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.Source != "local" {
		t.Fatalf("应走本地, 得 %s", resp.Source)
	}
	if len(resp.Rows) != 2 || resp.Rows[0].ChannelID != 42 {
		t.Fatalf("应按错误率降序(#42 在前): %+v", resp.Rows)
	}
}

func TestKPIComputesRiskBuckets(t *testing.T) {
	db := dashboardTestDB(t)
	// #1 高风险(0.167), #2 健康(0.0099), #3 中间(0.05)
	seedDaily(t, db, todayStart(), []dailyRow{
		{1, 1000, 200}, {2, 1000, 10}, {3, 1000, 52},
	})
	h := newTestHandler(db, nil, nil, testNow)

	req := httptest.NewRequest("GET", "/api/kpi?range=today", nil)
	rec := httptest.NewRecorder()
	h.KPI(rec, req)

	var resp kpiResp
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.HighRisk != 1 || resp.Healthy != 1 {
		t.Fatalf("风险分桶错误: %+v", resp)
	}
	if resp.AvgErrorRate <= 0 {
		t.Fatalf("平均错误率应 >0: %+v", resp)
	}
}

// fakeUp 回源测试：rank_by_channel 模板返回固定计数；ErrorLogList 返回预置日志。
type fakeUp struct {
	res  upstream.SQLResult
	logs []upstream.LogRow
}

func (f *fakeUp) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	return f.res, nil
}
func (f *fakeUp) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeUp) DisableChannel(context.Context, int) error { return nil }
func (f *fakeUp) EnableChannel(context.Context, int) error  { return nil }
func (f *fakeUp) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}
func (f *fakeUp) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return f.logs, nil
}

func TestRankFallsBackToRemoteWhenOutOfRetention(t *testing.T) {
	up := &fakeUp{res: upstream.SQLResult{
		Columns: []string{"dim_id", "dim_name", "calls", "quota", "tokens", "errors"},
		Rows:    [][]any{{int64(9), "", int64(500), int64(0), int64(0), int64(100)}},
	}}
	h := newTestHandler(nil, nil, up, testNow)

	// 200 天前的窗口超出本地保留期 → remote。
	from := testNow() - 200*86400
	to := testNow() - 199*86400
	req := httptest.NewRequest("GET",
		"/api/rank?range=custom&from="+strconv.FormatInt(from, 10)+"&to="+strconv.FormatInt(to, 10), nil)
	rec := httptest.NewRecorder()
	h.Rank(rec, req)

	var resp rankResp
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.Source != "remote" {
		t.Fatalf("应回源, 得 %s", resp.Source)
	}
	if len(resp.Rows) != 1 || resp.Rows[0].ChannelID != 9 {
		t.Fatalf("回源行错误: %+v", resp.Rows)
	}
}

func (f *fakeUp) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }

func (f *fakeUp) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUp) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUp) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUp) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeUp) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}

func (f *fakeUp) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}

func (f *fakeUp) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (f *fakeUp) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}

// UserList/UserSearch 是 Upstream 接口新增方法（userbalance 用），本 fake 不涉及，返回空。
func (f *fakeUp) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}

func (f *fakeUp) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
