package maintenance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// fakeUpstream 记录 SQLExec / DeleteLogs 调用次数与参数。
type fakeUpstream struct {
	calls         int
	lastName      string
	lastParams    map[string]any
	err           error
	deleteCalls   int
	lastDeleteSec int64
}

func (f *fakeUpstream) SQLExec(_ context.Context, name string, params map[string]any) (upstream.SQLResult, error) {
	f.calls++
	f.lastName = name
	f.lastParams = params
	if f.err != nil {
		return upstream.SQLResult{}, f.err
	}
	return upstream.SQLResult{Columns: []string{"rows_affected"}, Rows: [][]any{{int64(123)}}}, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeUpstream) DisableChannel(context.Context, int) error { return nil }
func (f *fakeUpstream) EnableChannel(context.Context, int) error  { return nil }
func (f *fakeUpstream) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}
func (f *fakeUpstream) DeleteLogs(_ context.Context, targetSec int64) (int64, error) {
	f.deleteCalls++
	f.lastDeleteSec = targetSec
	if f.err != nil {
		return 0, f.err
	}
	return 123, nil
}

func newHandler(fu *fakeUpstream) *Handler {
	return New(func(string) upstream.Upstream { return fu }, "cn")
}

// TestPurgeLogsRequiresConfirm：无 confirm=PURGE → 400，且零上游调用（铁律：守门在调用前）。
func TestPurgeLogsRequiresConfirm(t *testing.T) {
	fu := &fakeUpstream{}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.PurgeLogs(rec, httptest.NewRequest(http.MethodPost, "/api/purge-logs?station=cn&days=30", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d, want 400", rec.Code)
	}
	if fu.deleteCalls != 0 {
		t.Errorf("upstream called %d times, want 0 (守门必须在调用前拦截)", fu.deleteCalls)
	}
}

// TestPurgeLogs：confirm=PURGE&days=30 → 走官方 DeleteLogs，target_timestamp 为秒级 now-30d。
func TestPurgeLogs(t *testing.T) {
	fu := &fakeUpstream{}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.PurgeLogs(rec, httptest.NewRequest(http.MethodPost, "/api/purge-logs?station=cn&days=30&confirm=PURGE", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if fu.deleteCalls != 1 {
		t.Fatalf("DeleteLogs called %d times, want 1", fu.deleteCalls)
	}
	cut := fu.lastDeleteSec
	want := time.Now().AddDate(0, 0, -30).Unix()
	if cut < want-120 || cut > want+120 {
		t.Errorf("target_timestamp=%d not within 30d-ago seconds (~%d)", cut, want)
	}
	// 铁律：必须是秒级，毫秒级会大约 1000 倍
	if cut > time.Now().Unix()*100 {
		t.Fatalf("target_timestamp=%d looks like millis — 会误删全部日志！必须秒级", cut)
	}
}

// TestPurgeQuota：confirm=PURGE&days=90 → 模板 maintenance.purge_old_quota_data，参数 cutoff 秒级。
func TestPurgeQuota(t *testing.T) {
	fu := &fakeUpstream{}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.PurgeQuota(rec, httptest.NewRequest(http.MethodPost, "/api/purge-quota?station=cn&days=90&confirm=PURGE", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if fu.lastName != "maintenance.purge_old_quota_data" {
		t.Errorf("template=%q, want maintenance.purge_old_quota_data", fu.lastName)
	}
	cut, ok := fu.lastParams["cutoff"].(int)
	if !ok {
		t.Fatalf("cutoff type=%T, want int (秒级)", fu.lastParams["cutoff"])
	}
	want := int(time.Now().AddDate(0, 0, -90).Unix())
	if cut < want-120 || cut > want+120 {
		t.Errorf("cutoff=%d not within 90d-ago seconds (~%d)", cut, want)
	}
}

// TestPurgeRejectsBadDays：days 非正整数 → 400，零上游调用。
func TestPurgeRejectsBadDays(t *testing.T) {
	fu := &fakeUpstream{}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.PurgeLogs(rec, httptest.NewRequest(http.MethodPost, "/api/purge-logs?station=cn&days=0&confirm=PURGE", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d, want 400", rec.Code)
	}
	if fu.deleteCalls != 0 {
		t.Errorf("upstream called %d times, want 0", fu.deleteCalls)
	}
}

// TestPurgeUpstreamError：上游失败 → 502 归一。
func TestPurgeUpstreamError(t *testing.T) {
	fu := &fakeUpstream{err: &upstream.UpstreamError{Station: "cn", Code: "network", Msg: "timeout"}}
	h := newHandler(fu)
	rec := httptest.NewRecorder()
	h.PurgeLogs(rec, httptest.NewRequest(http.MethodPost, "/api/purge-logs?station=cn&days=30&confirm=PURGE", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code=%d, want 502", rec.Code)
	}
}

func (f *fakeUpstream) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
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
func (f *fakeUpstream) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (f *fakeUpstream) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}

// UserList/UserSearch 是 Upstream 接口新增方法（userbalance 用），本 fake 不涉及，返回空。
func (f *fakeUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}

func (f *fakeUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
