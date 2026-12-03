package dashboard

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// scriptedUpstream 按模板名返回预设结果，覆盖 v2 多维分析查询逻辑。
type scriptedUpstream struct {
	results  map[string]upstream.SQLResult
	channels []upstream.ChannelRow // ChannelList 返回值（官方 REST）
	calls    []string              // 记录调用顺序（含 from/to 无法区分，故 KPI 双查用 seq 区分）
	seq      map[string]int
	kpiSeq   []upstream.SQLResult // kpi_summary 依次返回（当期、上期）
}

func (s *scriptedUpstream) SQLExec(_ context.Context, name string, _ map[string]any) (upstream.SQLResult, error) {
	s.calls = append(s.calls, name)
	if name == "dashboard.kpi_summary" && len(s.kpiSeq) > 0 {
		i := s.seq[name]
		if i >= len(s.kpiSeq) {
			i = len(s.kpiSeq) - 1
		}
		s.seq[name]++
		return s.kpiSeq[i], nil
	}
	if r, ok := s.results[name]; ok {
		return r, nil
	}
	return upstream.SQLResult{}, nil
}
func (s *scriptedUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (s *scriptedUpstream) LogBatchInsert(context.Context, []upstream.LogRow) (int, int, error) {
	return 0, 0, nil
}
func (s *scriptedUpstream) DisableChannel(context.Context, int) error { return nil }
func (s *scriptedUpstream) EnableChannel(context.Context, int) error  { return nil }
func (s *scriptedUpstream) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	return s.channels, nil
}

func TestParseRange(t *testing.T) {
	const now = 1781568000 + 3600 // 当天 0 点 + 1h
	tests := []struct {
		key      string
		wantFrom int64
		wantTo   int64
	}{
		{"today", 1781568000, now},
		{"7d", now - 7*86400, now},
		{"30d", now - 30*86400, now},
		{"", 1781568000, now},      // 缺省回退 today
		{"bogus", 1781568000, now}, // 未知回退 today
	}
	for _, tt := range tests {
		got := parseRange(tt.key, now)
		if got.From != tt.wantFrom || got.To != tt.wantTo {
			t.Errorf("parseRange(%q): got [%d,%d), want [%d,%d)", tt.key, got.From, got.To, tt.wantFrom, tt.wantTo)
		}
	}
}

func TestTimeRangePrev(t *testing.T) {
	r := timeRange{From: 1000, To: 1700} // span 700
	p := r.prev()
	if p.From != 300 || p.To != 1000 {
		t.Errorf("prev: got [%d,%d), want [300,1000)", p.From, p.To)
	}
}

func TestPctDelta(t *testing.T) {
	tests := []struct {
		cur, prev, want float64
	}{
		{120, 100, 20},
		{80, 100, -20},
		{100, 100, 0},
		{5, 0, 100}, // prev=0 且 cur>0
		{0, 0, 0},   // 都为 0
	}
	for _, tt := range tests {
		if got := pctDelta(tt.cur, tt.prev); got != tt.want {
			t.Errorf("pctDelta(%v,%v)=%v want %v", tt.cur, tt.prev, got, tt.want)
		}
	}
}

func TestKPI_DeltaAndSuccessRate(t *testing.T) {
	cols := []string{"calls", "quota", "prompt_tokens", "completion_tokens", "errors"}
	up := &scriptedUpstream{
		seq: map[string]int{},
		kpiSeq: []upstream.SQLResult{
			{Columns: cols, Rows: [][]any{{int64(900), int64(1000000), int64(600), int64(400), int64(100)}}}, // 当期
			{Columns: cols, Rows: [][]any{{int64(450), int64(500000), int64(300), int64(200), int64(50)}}},   // 上期
		},
	}
	r := timeRange{From: 1000, To: 1700}
	res, err := KPI(context.Background(), up, r, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 900 || res.Errors != 100 {
		t.Errorf("cur calls/errors = %d/%d", res.Calls, res.Errors)
	}
	if res.Tokens != 1000 {
		t.Errorf("tokens = %d want 1000", res.Tokens)
	}
	if res.QuotaUSD != 1000000.0/quotaPerUnit {
		t.Errorf("quota_usd = %v", res.QuotaUSD)
	}
	// 成功率 = 900/(900+100) = 0.9
	if res.SuccessRate != 0.9 {
		t.Errorf("success_rate = %v want 0.9", res.SuccessRate)
	}
	// 环比 calls: (900-450)/450 = 100%
	if res.Delta["calls"] != 100 {
		t.Errorf("delta.calls = %v want 100", res.Delta["calls"])
	}
}

func TestRank_FillsChannelNames(t *testing.T) {
	up := &scriptedUpstream{
		seq: map[string]int{},
		results: map[string]upstream.SQLResult{
			"dashboard.rank_by_channel": {
				Columns: []string{"dim_id", "dim_name", "calls", "quota", "tokens", "errors"},
				Rows: [][]any{
					{int64(15), "", int64(500), int64(200000), int64(1000), int64(5)},
					{int64(22), "", int64(300), int64(100000), int64(600), int64(2)},
				},
			},
		},
		channels: []upstream.ChannelRow{
			{ID: 15, Name: "OpenAI 主力", Type: 1, Status: 1},
			{ID: 22, Name: "Claude 主力", Type: 1, Status: 1},
		},
	}
	rows, dim, err := Rank(context.Background(), up, "channel", timeRange{From: 1000, To: 1700}, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if dim != "channel" {
		t.Errorf("dim = %q", dim)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].DimID != "15" || rows[0].DimName != "OpenAI 主力" {
		t.Errorf("row0 = %+v want id=15 name=OpenAI 主力", rows[0])
	}
	if rows[0].QuotaUSD != 200000.0/quotaPerUnit {
		t.Errorf("row0 quota_usd = %v", rows[0].QuotaUSD)
	}
}

func TestRank_ModelDimNoNameFill(t *testing.T) {
	up := &scriptedUpstream{
		seq: map[string]int{},
		results: map[string]upstream.SQLResult{
			"dashboard.rank_by_model": {
				Columns: []string{"dim_id", "dim_name", "calls", "quota", "tokens", "errors"},
				Rows: [][]any{
					{"gpt-5.5", "gpt-5.5", int64(400), int64(300000), int64(1300), int64(6)},
				},
			},
		},
	}
	rows, dim, err := Rank(context.Background(), up, "model", timeRange{From: 1000, To: 1700}, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if dim != "model" || len(rows) != 1 || rows[0].DimID != "gpt-5.5" || rows[0].DimName != "gpt-5.5" {
		t.Errorf("model rank = %+v", rows)
	}
}

func TestRank_UnknownDimFallsBackChannel(t *testing.T) {
	up := &scriptedUpstream{seq: map[string]int{}, results: map[string]upstream.SQLResult{}}
	_, dim, err := Rank(context.Background(), up, "bogus", timeRange{From: 1, To: 2}, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if dim != "channel" {
		t.Errorf("unknown dim should fall back to channel, got %q", dim)
	}
}

func (s *scriptedUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }

func (s *scriptedUpstream) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}

func (s *scriptedUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (s *scriptedUpstream) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (s *scriptedUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }
func (s *scriptedUpstream) LogList(context.Context, upstream.LogFilter, int, int) ([]upstream.LogRow, int64, error) {
	return nil, 0, nil
}
func (s *scriptedUpstream) LogStat(context.Context, upstream.LogFilter) (upstream.LogStatData, error) {
	return upstream.LogStatData{}, nil
}
func (s *scriptedUpstream) CurrencyConfig(context.Context) (upstream.CurrencyConfig, error) {
	return upstream.CurrencyConfig{}, nil
}

func (s *scriptedUpstream) TokenList(context.Context, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}

func (s *scriptedUpstream) TokenSearch(context.Context, upstream.TokenFilter, int, int) ([]upstream.TokenRow, int64, error) {
	return nil, 0, nil
}
func (s *scriptedUpstream) TokenGetByID(context.Context, int64) (upstream.TokenRow, error) {
	return upstream.TokenRow{}, nil
}
func (s *scriptedUpstream) TokenUpdateQuota(context.Context, upstream.TokenRow, int64) error {
	return nil
}

// UserList/UserSearch 是 Upstream 接口新增方法（userbalance 用），本 fake 不涉及，返回空。
func (s *scriptedUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}

func (s *scriptedUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
