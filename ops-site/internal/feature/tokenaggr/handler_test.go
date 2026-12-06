package tokenaggr

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tokenPage struct {
	rows  []upstream.TokenRow
	total int64
	err   error
}

type fakeUp struct {
	listCalled   bool
	searchCalled bool
	gotFilter    upstream.TokenFilter
	gotPage      int
	gotPageSize  int
	listCalls    []int
	searchCalls  []int
	listPages    map[int]tokenPage
	searchPages  map[int]tokenPage
	rows         []upstream.TokenRow
	total        int64
	err          error
	currency     upstream.CurrencyConfig
	currencyErr  error
	quotaResult  upstream.TokenQuotaResult
	quotaErr     error
	quotaCalls   int
	quotaID      int64
	quotaDelta   int64
}

func (f *fakeUp) TokenList(_ context.Context, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	f.listCalled, f.gotPage, f.gotPageSize = true, page, pageSize
	f.listCalls = append(f.listCalls, page)
	if result, ok := f.listPages[page]; ok {
		return result.rows, result.total, result.err
	}
	return f.rows, f.total, f.err
}
func (f *fakeUp) TokenSearch(_ context.Context, flt upstream.TokenFilter, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	f.searchCalled, f.gotFilter, f.gotPage, f.gotPageSize = true, flt, page, pageSize
	f.searchCalls = append(f.searchCalls, page)
	if result, ok := f.searchPages[page]; ok {
		return result.rows, result.total, result.err
	}
	return f.rows, f.total, f.err
}
func (f *fakeUp) TokenGetByID(_ context.Context, id int64) (upstream.TokenRow, error) {
	for _, row := range f.rows {
		if row.ID == id {
			return row, nil
		}
	}
	return upstream.TokenRow{}, &upstream.UpstreamError{Code: "not_found", Msg: "token not found"}
}
func (f *fakeUp) AdjustTokenQuota(_ context.Context, tokenID, delta int64) (upstream.TokenQuotaResult, error) {
	f.quotaCalls++
	f.quotaID, f.quotaDelta = tokenID, delta
	return f.quotaResult, f.quotaErr
}

// UserList/UserSearch 是 Upstream 接口新增方法（userbalance 用），本 fake 不涉及，返回空。
func (f *fakeUp) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}

func (f *fakeUp) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return f.currency, f.currencyErr
}

// 其余接口方法空实现以满足 upstream.Upstream。
func (f *fakeUp) ChannelList(context.Context) ([]upstream.ChannelRow, error) { return nil, nil }
func (f *fakeUp) DisableChannel(context.Context, int) error                  { return nil }
func (f *fakeUp) EnableChannel(context.Context, int) error                   { return nil }
func (f *fakeUp) DeleteLogs(context.Context, int64) (int64, error)           { return 0, nil }
func (f *fakeUp) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
func (f *fakeUp) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUp) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeUp) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUp) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUp) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeUp) SQLExec(context.Context, string, map[string]any) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUp) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}

func TestQueryNoFilterUsesList(t *testing.T) {
	fu := &fakeUp{rows: []upstream.TokenRow{{ID: 1, Status: 1, Name: "t1"}}, total: 5}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/query?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, fu.listCalled)
	assert.False(t, fu.searchCalled)
	var res QueryResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, int64(5), res.Total)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "启用", res.Items[0].StatusName)
}

func TestQueryWithFilterUsesSearch(t *testing.T) {
	fu := &fakeUp{}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet,
		"/f/tokenaggr/api/query?station=cn&keyword=k&username=u&group=g&status=2&p=3&page_size=50", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, fu.searchCalled)
	assert.False(t, fu.listCalled)
	assert.Equal(t, "k", fu.gotFilter.Keyword)
	assert.Equal(t, "u", fu.gotFilter.Username)
	assert.Equal(t, "g", fu.gotFilter.Group)
	assert.Equal(t, 2, fu.gotFilter.Status)
	assert.Equal(t, 3, fu.gotPage)
	assert.Equal(t, 50, fu.gotPageSize)
}

func TestQueryPagingBounds(t *testing.T) {
	fu := &fakeUp{}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/query?station=cn&p=0&page_size=999", nil)
	rec := httptest.NewRecorder()
	h.Query(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 1, fu.gotPage)
	assert.Equal(t, maxPageSize, fu.gotPageSize)
}

func TestCurrencyProxies(t *testing.T) {
	fu := &fakeUp{currency: upstream.CurrencyConfig{QuotaPerUnit: 500000, USDExchangeRate: 6.9}}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/currency?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Currency(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var cfg upstream.CurrencyConfig
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
	assert.Equal(t, float64(500000), cfg.QuotaPerUnit)
}

func TestInvalidStationReturns502NotPanic(t *testing.T) {
	h := New(func(string) upstream.Upstream { return nil }, nil)
	for _, p := range []string{
		"/f/tokenaggr/api/query?station=bad",
		"/f/tokenaggr/api/currency?station=bad",
		"/f/tokenaggr/api/export?station=bad",
	} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		switch {
		case strings.Contains(p, "currency"):
			h.Currency(rec, req)
		case strings.Contains(p, "export"):
			h.Export(rec, req)
		default:
			h.Query(rec, req)
		}
		require.Equal(t, http.StatusBadGateway, rec.Code)
		assert.Contains(t, rec.Body.String(), "invalid_station")
	}
}

func TestExportFetchesAllPagesAndEscapesCSV(t *testing.T) {
	firstPage := make([]upstream.TokenRow, maxPageSize)
	for i := range firstPage {
		firstPage[i].ID = int64(i + 1)
	}
	firstPage[0] = upstream.TokenRow{
		ID:                  1,
		Name:                "a,one",
		Key:                 "sk-a********",
		Status:              1,
		Username:            "user",
		Group:               "default",
		RemainQuota:         12,
		UsedQuota:           34,
		UnlimitedQuota:      true,
		ExpiredTime:         -1,
		CreatedTime:         1700000000,
		AccessedTime:        1700000001,
		RPMLimit:            60,
		ModelLimitsEnabled:  true,
		ModelLimits:         `{"models":["a","b"]}`,
		AllowIps:            "1.1.1.1,2.2.2.2",
		Remark:              "line1\nline2",
		DeptName:            "研发",
		Groups:              `["default","vip"]`,
		SmartRouteEnabled:   true,
		CrossGroupRetry:     true,
		ChannelRouteEnabled: true,
		ChannelRouteID:      7,
		DeptID:              8,
	}
	fu := &fakeUp{listPages: map[int]tokenPage{
		1: {rows: firstPage, total: 101},
		2: {rows: []upstream.TokenRow{{ID: 101}}, total: 101},
	}}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/export?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Export(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/csv")
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
	records := readCSVResponse(t, rec)
	require.Len(t, records, 102)
	assert.Equal(t, tokenCSVHeader, records[0])
	assert.Equal(t, []int{1, 2}, fu.listCalls)
	assert.False(t, fu.searchCalled)
	assert.Equal(t, "a,one", records[1][1])
	assert.Equal(t, "sk-a********", records[1][2])
	assert.Equal(t, "启用", records[1][4])
	assert.Equal(t, "永不过期", records[1][10])
	assert.Equal(t, "2023-11-14T22:13:20Z", records[1][11])
	assert.Equal(t, "line1\nline2", records[1][17])
	assert.Equal(t, `{"models":["a","b"]}`, records[1][15])
	assert.Equal(t, `["default","vip"]`, records[1][19])
	assert.Equal(t, "true", records[1][20])
	assert.Equal(t, "7", records[1][23])
}

func TestExportWithFilterUsesSearchAndIgnoresPaging(t *testing.T) {
	fu := &fakeUp{searchPages: map[int]tokenPage{
		1: {rows: []upstream.TokenRow{{ID: 1}}, total: 1},
	}}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet,
		"/f/tokenaggr/api/export?station=cn&keyword=k&username=u&group=g&status=2&p=7&page_size=20", nil)
	rec := httptest.NewRecorder()
	h.Export(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.True(t, fu.searchCalled)
	assert.False(t, fu.listCalled)
	assert.Equal(t, []int{1}, fu.searchCalls)
	assert.Equal(t, maxPageSize, fu.gotPageSize)
	assert.Equal(t, upstream.TokenFilter{Keyword: "k", Username: "u", Group: "g", Status: 2}, fu.gotFilter)
}

func TestExportEmptyWritesHeader(t *testing.T) {
	fu := &fakeUp{listPages: map[int]tokenPage{1: {total: 0}}}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/export?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Export(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	records := readCSVResponse(t, rec)
	require.Len(t, records, 1)
	assert.Equal(t, tokenCSVHeader, records[0])
	assert.Equal(t, []int{1}, fu.listCalls)
}

func TestExportFailureDoesNotWritePartialCSV(t *testing.T) {
	firstPage := make([]upstream.TokenRow, maxPageSize)
	for i := range firstPage {
		firstPage[i].ID = int64(i + 1)
	}
	fu := &fakeUp{listPages: map[int]tokenPage{
		1: {rows: firstPage, total: 101},
		2: {total: 101, err: &upstream.UpstreamError{Code: "upstream_down", Msg: "upstream unavailable"}},
	}}
	h := New(func(string) upstream.Upstream { return fu }, nil)
	req := httptest.NewRequest(http.MethodGet, "/f/tokenaggr/api/export?station=cn", nil)
	rec := httptest.NewRecorder()
	h.Export(rec, req)

	require.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Contains(t, rec.Body.String(), "upstream unavailable")
	assert.NotContains(t, rec.Body.String(), "tokenaggr_export.csv")
	assert.Empty(t, rec.Header().Get("Content-Disposition"))
	assert.NotEqual(t, []byte{0xEF, 0xBB, 0xBF}, rec.Body.Bytes()[:min(3, rec.Body.Len())])
}

func readCSVResponse(t *testing.T, rec *httptest.ResponseRecorder) [][]string {
	t.Helper()
	body := rec.Body.Bytes()
	require.GreaterOrEqual(t, len(body), 3)
	require.Equal(t, []byte{0xEF, 0xBB, 0xBF}, body[:3])
	records, err := csv.NewReader(bytes.NewReader(body[3:])).ReadAll()
	require.NoError(t, err)
	return records
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}


func TestQuotaDeltaUsesSourceReceiptForResponseAndAudit(t *testing.T) {
	fu := &fakeUp{
		rows: []upstream.TokenRow{{ID: 101, Name: "test-token", Username: "test-user", RemainQuota: 500000}},
		currency: upstream.CurrencyConfig{QuotaPerUnit: 500000},
		quotaResult: upstream.TokenQuotaResult{Before: 490000, After: 740000, Delta: 250000},
	}
	var audit map[string]any
	h := New(func(string) upstream.Upstream { return fu }, func(feature, detail string, _ *http.Request) {
		require.Equal(t, "tokenaggr", feature)
		require.NoError(t, json.Unmarshal([]byte(detail), &audit))
	})
	req := httptest.NewRequest(http.MethodPost, "/f/tokenaggr/api/quota-delta?station=cn",
		strings.NewReader(`{"token_id":101,"delta_amount":0.5,"direction":"increase"}`))
	rec := httptest.NewRecorder()
	h.QuotaDelta(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var result QuotaDeltaResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	assert.Equal(t, int64(101), fu.quotaID)
	assert.Equal(t, int64(250000), fu.quotaDelta)
	assert.Equal(t, 1, fu.quotaCalls)
	assert.Equal(t, int64(490000), result.BeforeQuota)
	assert.Equal(t, int64(740000), result.AfterQuota)
	assert.Equal(t, float64(490000), audit["before_quota"])
	assert.Equal(t, float64(740000), audit["after_quota"])
	assert.Equal(t, float64(250000), audit["delta_quota"])
}

func TestQuotaDeltaUnconfirmedDoesNotAuditSuccessOrRetry(t *testing.T) {
	fu := &fakeUp{
		rows: []upstream.TokenRow{{ID: 101, RemainQuota: 500000}},
		currency: upstream.CurrencyConfig{QuotaPerUnit: 500000},
		quotaErr: &upstream.UpstreamError{Station: "cn", Code: "quota_outcome_unconfirmed", Msg: "verify before retry"},
	}
	audits := 0
	h := New(func(string) upstream.Upstream { return fu }, func(string, string, *http.Request) { audits++ })
	req := httptest.NewRequest(http.MethodPost, "/f/tokenaggr/api/quota-delta?station=cn",
		strings.NewReader(`{"token_id":101,"delta_amount":0.5,"direction":"decrease"}`))
	rec := httptest.NewRecorder()
	h.QuotaDelta(rec, req)
	require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "quota_outcome_unconfirmed")
	assert.Equal(t, int64(-250000), fu.quotaDelta)
	assert.Equal(t, 1, fu.quotaCalls)
	assert.Zero(t, audits)
}

func TestQuotaDeltaRejectsZeroRoundedAndOversizedAmounts(t *testing.T) {
	for _, body := range []string{
		`{"token_id":101,"delta_amount":0.0000001,"direction":"increase"}`,
		`{"token_id":101,"delta_amount":1e30,"direction":"increase"}`,
		`{"token_id":101,"delta_amount":2,"direction":"decrease"}`,
		`{"token_id":0,"delta_amount":1,"direction":"increase"}`,
	} {
		fu := &fakeUp{
			rows: []upstream.TokenRow{{ID: 101, RemainQuota: 500000}},
			currency: upstream.CurrencyConfig{QuotaPerUnit: 500000},
		}
		h := New(func(string) upstream.Upstream { return fu }, nil)
		rec := httptest.NewRecorder()
		h.QuotaDelta(rec, httptest.NewRequest(http.MethodPost, "/f/tokenaggr/api/quota-delta?station=cn", strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Zero(t, fu.quotaCalls)
	}
}
