package dashboard

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

func TestAggregateChannelCounts(t *testing.T) {
	// 复用主站 dashboard.rank_by_channel：出参 dim_id/dim_name/calls/quota/tokens/errors。
	fake := &fakeChannelCounts{res: upstream.SQLResult{
		Columns: []string{"dim_id", "dim_name", "calls", "quota", "tokens", "errors"},
		Rows: [][]any{
			{int64(42), "", int64(1000), int64(0), int64(0), int64(50)},
			{int64(17), "", int64(200), int64(0), int64(0), int64(4)},
		},
	}}
	got, err := AggregateChannelCounts(context.Background(), fake, 1000, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 rows, got %d", len(got))
	}
	if got[0].ChannelID != 42 || got[0].Calls != 1000 || got[0].Errors != 50 {
		t.Fatalf("第一行解析错误: %+v", got[0])
	}
	if got[1].ChannelID != 17 || got[1].Calls != 200 || got[1].Errors != 4 {
		t.Fatalf("第二行解析错误: %+v", got[1])
	}
}

// fakeChannelCounts 只回应 rank_by_channel 模板。
type fakeChannelCounts struct {
	res upstream.SQLResult
	err error
}

func (f *fakeChannelCounts) SQLExec(_ context.Context, name string, _ map[string]any) (upstream.SQLResult, error) {
	if f.err != nil {
		return upstream.SQLResult{}, f.err
	}
	if name == channelCountsTemplate {
		return f.res, nil
	}
	return upstream.SQLResult{}, nil
}
func (f *fakeChannelCounts) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeChannelCounts) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeChannelCounts) DisableChannel(context.Context, int) error { return nil }
func (f *fakeChannelCounts) EnableChannel(context.Context, int) error  { return nil }
func (f *fakeChannelCounts) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}

func (f *fakeChannelCounts) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }

func (f *fakeChannelCounts) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}

func (f *fakeChannelCounts) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeChannelCounts) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeChannelCounts) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (f *fakeChannelCounts) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeChannelCounts) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (f *fakeChannelCounts) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}
func (f *fakeChannelCounts) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeChannelCounts) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeChannelCounts) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (f *fakeChannelCounts) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}
func (f *fakeChannelCounts) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeChannelCounts) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
