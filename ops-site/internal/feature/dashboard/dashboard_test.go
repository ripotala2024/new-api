package dashboard

import (
	"context"
	"database/sql"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"

	_ "github.com/glebarez/go-sqlite"
)

// ---- fakes & helpers ----

type fakeUpstream struct {
	channels []upstream.ChannelRow
	errRows  [][]any
	sqlErr   error
}

func (f *fakeUpstream) SQLExec(_ context.Context, name string, _ map[string]any) (upstream.SQLResult, error) {
	if f.sqlErr != nil {
		return upstream.SQLResult{}, f.sqlErr
	}
	switch name {
	case "report.error_count_by_channel":
		return upstream.SQLResult{Columns: []string{"channel_id", "error_count"}, Rows: f.errRows}, nil
	}
	return upstream.SQLResult{}, nil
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
	if f.sqlErr != nil {
		return nil, f.sqlErr
	}
	return f.channels, nil
}
func (f *fakeUpstream) DeleteLogs(context.Context, int64) (int64, error) { return 0, nil }
func (f *fakeUpstream) ErrorLogList(context.Context, int, int64, int) ([]upstream.LogRow, error) {
	return nil, nil
}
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
func (f *fakeUpstream) UserList(context.Context, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) UserSearch(context.Context, upstream.UserFilter, int, int) ([]upstream.UserRow, int64, error) {
	return nil, 0, nil
}
func (f *fakeUpstream) GetSqlExecStatus(context.Context) (upstream.SqlExecStatus, error) {
	return upstream.SqlExecStatus{}, nil
}
func (f *fakeUpstream) SetSqlExecEnabled(context.Context, bool) error     { return nil }
func (f *fakeUpstream) SetSqlExecWhitelist(context.Context, string) error { return nil }

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// ---- Aggregate ----

func TestAggregate_CountsStatusAndErrors(t *testing.T) {
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{
			{ID: 1, Name: "cn-gpt", Type: 1, Status: 1, BaseURL: "https://a", Models: "gpt"},   // enabled
			{ID: 2, Name: "cn-claude", Type: 14, Status: 2, BaseURL: "https://b", Models: "c"}, // manual disabled
			{ID: 3, Name: "cn-x", Type: 1, Status: 3, BaseURL: "https://c", Models: "x"},       // auto disabled
			{ID: 4, Name: "cn-y", Type: 1, Status: 1, BaseURL: "https://d", Models: "y"},       // enabled
		},
		errRows: [][]any{{1, int64(42)}, {3, int64(7)}},
	}
	snap, err := Aggregate(context.Background(), fu, 10800, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Total != 4 || snap.Enabled != 2 || snap.ManuallyDisabled != 1 || snap.AutoDisabled != 1 {
		t.Fatalf("status counts wrong: %+v", snap)
	}
	if snap.TotalErrors != 49 {
		t.Fatalf("total errors = %d, want 49", snap.TotalErrors)
	}
	if len(snap.TopErrors) != 2 || snap.TopErrors[0].ChannelID != 1 || snap.TopErrors[0].Name != "cn-gpt" {
		t.Fatalf("top errors wrong (must be desc by errors, named): %+v", snap.TopErrors)
	}
	if snap.WindowSec != 10800 || snap.TS != 1000 {
		t.Fatalf("window/ts not propagated: %+v", snap)
	}
}

func TestAggregate_UpstreamError(t *testing.T) {
	fu := &fakeUpstream{sqlErr: context.DeadlineExceeded}
	if _, err := Aggregate(context.Background(), fu, 3600, 1); err == nil {
		t.Fatal("want error when upstream fails")
	}
}

// ---- Store ----

func TestStore_InsertAndLatest(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	for i, ts := range []int64{100, 200, 300} {
		_, err := s.InsertSnapshot(ctx, HealthSnapshot{
			TS: ts, Total: 10, Enabled: 8, TotalErrors: int64(i),
			TopErrors: []ChannelError{{ChannelID: 1, Name: "a", Errors: int64(i)}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	latest, err := s.LatestSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest.TS != 300 {
		t.Fatalf("latest ts = %d, want 300", latest.TS)
	}
	if len(latest.TopErrors) != 1 || latest.TopErrors[0].Name != "a" {
		t.Fatalf("detail_json roundtrip failed: %+v", latest.TopErrors)
	}
}

func TestStore_LatestEmpty(t *testing.T) {
	s := NewStore(newTestDB(t))
	_, err := s.LatestSnapshot(context.Background())
	if err != sql.ErrNoRows {
		t.Fatalf("want ErrNoRows on empty, got %v", err)
	}
}

func TestStore_ListAscending(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	for _, ts := range []int64{300, 100, 200} { // 乱序插入
		_, _ = s.InsertSnapshot(ctx, HealthSnapshot{TS: ts, Total: 1})
	}
	snaps, err := s.ListSnapshots(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 3 || snaps[0].TS != 100 || snaps[2].TS != 300 {
		t.Fatalf("want ascending by ts, got %+v", []int64{snaps[0].TS, snaps[1].TS, snaps[2].TS})
	}
}

func TestStore_Prune(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	for _, ts := range []int64{100, 200, 300} {
		_, _ = s.InsertSnapshot(ctx, HealthSnapshot{TS: ts, Total: 1})
	}
	n, err := s.PruneBefore(ctx, 250)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("pruned %d, want 2", n)
	}
	snaps, _ := s.ListSnapshots(ctx, 100)
	if len(snaps) != 1 || snaps[0].TS != 300 {
		t.Fatalf("after prune want only ts=300, got %+v", snaps)
	}
}

// ---- AggJob ----

func TestAggJob_RunOncePersists(t *testing.T) {
	store := NewStore(newTestDB(t))
	fu := &fakeUpstream{
		channels: []upstream.ChannelRow{{ID: 1, Name: "a", Type: 1, Status: 1, BaseURL: "u", Models: "m"}},
		errRows:  [][]any{{1, int64(5)}},
	}
	job := &AggJob{store: store, up: fu, windowSec: 3600, retainSec: 0, now: func() int64 { return 5000 }}
	if err := job.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	latest, err := store.LatestSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if latest.TS != 5000 || latest.TotalErrors != 5 || latest.Enabled != 1 {
		t.Fatalf("snapshot not persisted correctly: %+v", latest)
	}
}

func TestAggJob_UpstreamErrorSwallowed(t *testing.T) {
	store := NewStore(newTestDB(t))
	fu := &fakeUpstream{sqlErr: context.DeadlineExceeded}
	job := &AggJob{store: store, up: fu, windowSec: 3600, now: func() int64 { return 1 }}
	// 故障隔离：runOnce 不应返回错误（仅记日志），也不应落库。
	if err := job.runOnce(context.Background()); err != nil {
		t.Fatalf("runOnce should swallow upstream error, got %v", err)
	}
	if _, err := store.LatestSnapshot(context.Background()); err != sql.ErrNoRows {
		t.Fatal("nothing should be persisted on upstream failure")
	}
}
