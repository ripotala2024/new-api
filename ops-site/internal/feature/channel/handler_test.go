package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 实现 upstream.Upstream，记录调用并返回预置数据。
type fakeUpstream struct {
	channels   []upstream.ChannelRow
	errLogs    []upstream.LogRow // ErrorLogList 返回的错误日志（后端按 channel_id 计数）
	disableErr error
	errLogErr  error // 非 nil 时 ErrorLogList 返回该错误（模拟上游失败）

	// SQL 聚合（dashboard.rank_by_channel）返回值。sqlErr 非 nil 时模拟 sql-exec 禁用/失败，触发 REST 降级。
	sqlRes upstream.SQLResult
	sqlErr error

	// 记录 ErrorLogList 最近一次入参，供断言窗口/上限。
	logChannelID int
	logStartSec  int64
	logLimit     int
}

func (f *fakeUpstream) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	if f.sqlErr != nil {
		return upstream.SQLResult{}, f.sqlErr
	}
	return f.sqlRes, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeUpstream) DisableChannel(ctx context.Context, id int) error { return f.disableErr }
func (f *fakeUpstream) EnableChannel(ctx context.Context, id int) error  { return f.disableErr }
func (f *fakeUpstream) ChannelList(ctx context.Context) ([]upstream.ChannelRow, error) {
	return f.channels, nil
}
func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }
func (f *fakeUpstream) ErrorLogList(_ context.Context, channelID int, startSec int64, limit int) ([]upstream.LogRow, error) {
	f.logChannelID, f.logStartSec, f.logLimit = channelID, startSec, limit
	if f.errLogErr != nil {
		return nil, f.errLogErr
	}
	return f.errLogs, nil
}

// 补齐 Upstream 接口的其他方法（channel feature 用不到，空实现）
func (f *fakeUpstream) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}
func (f *fakeUpstream) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (f *fakeUpstream) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}
func (f *fakeUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }

// TestListAggregatesCountsViaSQL 验证成功数/错误数/错误率走 SQL 聚合模板
// dashboard.rank_by_channel（出参 dim_id/dim_name/calls/quota/tokens/errors）：
// channel 1 有 970 成功 + 30 错误（错误率 3.0%）、channel 2 有 200 成功 + 0 错误（0%）。
func TestListAggregatesCountsViaSQL(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt-5.5", Group: "default,vip"},
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "claude", Group: "default"},
		},
		sqlRes: upstream.SQLResult{
			Columns: []string{"dim_id", "dim_name", "calls", "quota", "tokens", "errors"},
			Rows: [][]any{
				{int64(1), "", int64(970), int64(0), int64(0), int64(30)},
				{int64(2), "", int64(200), int64(0), int64(0), int64(0)},
			},
		},
	}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=cn&window=3h", nil)
	rec := httptest.NewRecorder()
	h.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s", rec.Code, rec.Body.String())
	}
	var views []ChannelView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("want 2 views, got %d", len(views))
	}
	// channel 1：970 成功 + 30 错误 → 错误率 30/1000 = 3.0%
	if views[0].SuccessCount != 970 || views[0].ErrorCount != 30 {
		t.Errorf("channel 1 counts = %d/%d, want 970/30", views[0].SuccessCount, views[0].ErrorCount)
	}
	if views[0].ErrorRate != 3.0 {
		t.Errorf("channel 1 error_rate = %v, want 3.0", views[0].ErrorRate)
	}
	// channel 2：200 成功 + 0 错误 → 错误率 0%
	if views[1].SuccessCount != 200 || views[1].ErrorCount != 0 {
		t.Errorf("channel 2 counts = %d/%d, want 200/0", views[1].SuccessCount, views[1].ErrorCount)
	}
	if views[1].ErrorRate != 0 {
		t.Errorf("channel 2 error_rate = %v, want 0", views[1].ErrorRate)
	}
	// SQL 可用时不应触发降级头。
	if got := rec.Header().Get("X-Ops-Degraded"); got != "" {
		t.Errorf("X-Ops-Degraded = %q, want 空（SQL 可用）", got)
	}
	// 分组应从上游透传，供前端分组下拉筛选。
	if views[0].Group != "default,vip" || views[1].Group != "default" {
		t.Errorf("group 透传错误: %q / %q", views[0].Group, views[1].Group)
	}
}

// TestListDegradesToRESTWhenSQLUnavailable 验证：SQL 聚合不可用（sql-exec 禁用/失败）时，
// 降级到 REST 错误日志计数——错误数仍准确，成功数/错误率标记为 -1（未知），并带降级头。
func TestListDegradesToRESTWhenSQLUnavailable(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt-5.5"},
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "claude"},
		},
		sqlErr:  &upstream.UpstreamError{Station: "cn", Code: "403", Msg: "sql-exec 禁用"},
		errLogs: []upstream.LogRow{{ID: 1, ChannelID: 1}, {ID: 2, ChannelID: 1}, {ID: 3, ChannelID: 1}, {ID: 4, ChannelID: 2}},
	}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=cn&window=3h", nil)
	rec := httptest.NewRecorder()
	h.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("SQL 不可用不该让整页失败：code = %d, body = %s", rec.Code, rec.Body.String())
	}
	var views []ChannelView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("want 2 views, got %d", len(views))
	}
	// 降级路径错误数仍准（REST 计数）：channel 1=3，channel 2=1。
	if views[0].ErrorCount != 3 || views[1].ErrorCount != 1 {
		t.Errorf("降级 error_count = %d/%d, want 3/1", views[0].ErrorCount, views[1].ErrorCount)
	}
	// 成功数/错误率不可知 → -1。
	if views[0].SuccessCount != -1 || views[0].ErrorRate != -1 {
		t.Errorf("降级 channel 1 success/rate = %d/%v, want -1/-1", views[0].SuccessCount, views[0].ErrorRate)
	}
	// 降级头应为 success_count（SQL 失败主标记）。
	if got := rec.Header().Get("X-Ops-Degraded"); got != "success_count" {
		t.Errorf("X-Ops-Degraded = %q, want success_count", got)
	}
	// 降级路径应实际走 REST 错误日志：channelID=0（全站）、秒级 startSec>0、limit=errLogLimit。
	if fu.logChannelID != 0 || fu.logStartSec <= 0 || fu.logLimit != errLogLimit {
		t.Errorf("ErrorLogList 入参错误: cid=%d start=%d limit=%d", fu.logChannelID, fu.logStartSec, fu.logLimit)
	}
}

// TestListDegradesTwiceWhenBothFail 验证：SQL 与 REST 均失败时，页面仍返回（错误数为 0），
// 且降级头升级为 error_count（REST 也拉取失败的最终标记）。
func TestListDegradesTwiceWhenBothFail(t *testing.T) {
	fu := &fakeUpstream{
		channels:  []upstream.ChannelRow{{ID: 1, Name: "cn-gpt", Type: 1, Status: 1}},
		sqlErr:    &upstream.UpstreamError{Station: "cn", Code: "403", Msg: "sql-exec 禁用"},
		errLogErr: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"},
	}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=cn&window=3h", nil)
	rec := httptest.NewRecorder()
	h.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("双降级也不该整页失败：code = %d", rec.Code)
	}
	var views []ChannelView
	if err := json.Unmarshal(rec.Body.Bytes(), &views); err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].ErrorCount != 0 {
		t.Fatalf("双降级 error_count 应为 0, views=%+v", views)
	}
	if got := rec.Header().Get("X-Ops-Degraded"); got != "error_count" {
		t.Errorf("X-Ops-Degraded = %q, want error_count（REST 也失败）", got)
	}
}

// TestErrorRate 验证错误率百分比计算与边界：分母 0 归 0、保留一位小数。
func TestErrorRate(t *testing.T) {
	cases := []struct {
		name            string
		success, errors int64
		want            float64
	}{
		{"零流量归零", 0, 0, 0},
		{"全成功", 100, 0, 0},
		{"全失败", 0, 5, 100},
		{"半开", 50, 50, 50},
		{"三成", 970, 30, 3.0},
		{"一位小数四舍五入", 9967, 33, 0.3}, // 33/10000=0.33→0.3
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := errorRate(c.success, c.errors); got != c.want {
				t.Errorf("errorRate(%d,%d) = %v, want %v", c.success, c.errors, got, c.want)
			}
		})
	}
}

func TestDisableEnableChannel(t *testing.T) {
	fu := &fakeUpstream{}
	h := New(func(string) upstream.Upstream { return fu })

	// 禁用
	req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=cn", strings.NewReader(`{"id":7}`))
	rec := httptest.NewRecorder()
	h.Disable(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable code = %d, body=%s", rec.Code, rec.Body.String())
	}

	// 恢复（= 人工降级恢复入口）
	req2 := httptest.NewRequest(http.MethodPost, "/f/channel/api/enable?station=cn", strings.NewReader(`{"id":7}`))
	rec2 := httptest.NewRecorder()
	h.Enable(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("enable code = %d", rec2.Code)
	}
}

func TestDisableUpstreamErrorPropagates(t *testing.T) {
	fu := &fakeUpstream{disableErr: &upstream.UpstreamError{Station: "cn", Code: "401", Msg: "SK 失效"}}
	h := New(func(string) upstream.Upstream { return fu })
	req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=cn", strings.NewReader(`{"id":7}`))
	rec := httptest.NewRecorder()
	h.Disable(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("code = %d, want 502", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "SK 失效") {
		t.Errorf("body should surface upstream msg, got %s", rec.Body.String())
	}
}

// TestListUnknownStationReturns502 回归：station 未命中注册表时工厂回 nil，
// List 必须写 502 invalid_station 而非对 nil 上游解引用 panic（对齐 logaggr/tokenaggr）。
func TestListUnknownStationReturns502(t *testing.T) {
	// 工厂对任意 station 返回 nil，模拟未知/未配置站点。
	h := New(func(string) upstream.Upstream { return nil })
	req := httptest.NewRequest(http.MethodGet, "/f/channel/api/list?station=ghost&window=3h", nil)
	rec := httptest.NewRecorder()

	h.List(rec, req) // 修复前此处 panic

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal body: %v, raw=%s", err, rec.Body.String())
	}
	if body["code"] != "invalid_station" || body["station"] != "ghost" {
		t.Errorf("body = %v, want code=invalid_station station=ghost", body)
	}
}

// TestDisableUnknownStationReturns502 回归：禁用/启用路径同样在工厂回 nil 时返 502 不 panic。
func TestDisableUnknownStationReturns502(t *testing.T) {
	h := New(func(string) upstream.Upstream { return nil })
	req := httptest.NewRequest(http.MethodPost, "/f/channel/api/disable?station=ghost", strings.NewReader(`{"id":7}`))
	rec := httptest.NewRecorder()

	h.Disable(rec, req) // 修复前此处 panic

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid_station") {
		t.Errorf("body should carry invalid_station, got %s", rec.Body.String())
	}
}

func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeUpstream) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}

func (f *fakeUpstream) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}

func (f *fakeUpstream) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}

// UserList/UserSearch 是 Upstream 接口新增方法（userbalance 用），本 fake 不涉及，返回空。
func (f *fakeUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}

func (f *fakeUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
