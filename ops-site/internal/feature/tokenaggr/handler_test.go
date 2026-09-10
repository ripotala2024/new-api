package tokenaggr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUp struct {
	listCalled   bool
	searchCalled bool
	gotFilter    upstream.TokenFilter
	gotPage      int
	gotPageSize  int
	rows         []upstream.TokenRow
	total        int64
	err          error
	currency     upstream.CurrencyConfig
	currencyErr  error
}

func (f *fakeUp) TokenList(_ context.Context, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	f.listCalled, f.gotPage, f.gotPageSize = true, page, pageSize
	return f.rows, f.total, f.err
}
func (f *fakeUp) TokenSearch(_ context.Context, flt upstream.TokenFilter, page, pageSize int) ([]upstream.TokenRow, int64, error) {
	f.searchCalled, f.gotFilter, f.gotPage, f.gotPageSize = true, flt, page, pageSize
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
func (f *fakeUp) TokenUpdateQuota(_ context.Context, row upstream.TokenRow, newQuota int64) error {
	return f.err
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
	for _, p := range []string{"/f/tokenaggr/api/query?station=bad", "/f/tokenaggr/api/currency?station=bad"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		if strings.Contains(p, "currency") {
			h.Currency(rec, req)
		} else {
			h.Query(rec, req)
		}
		require.Equal(t, http.StatusBadGateway, rec.Code)
		assert.Contains(t, rec.Body.String(), "invalid_station")
	}
}
