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
	listRows [][]any
	errRows  [][]any
	sqlErr   error
}

func (f *fakeUpstream) SQLExec(_ context.Context, name string, _ map[string]any) (upstream.SQLResult, error) {
	if f.sqlErr != nil {
		return upstream.SQLResult{}, f.sqlErr
	}
	switch name {
	case "channels_list_all":
		return upstream.SQLResult{Columns: []string{"id", "name", "type", "status", "base_url", "models"}, Rows: f.listRows}, nil
	case "report.error_count_by_channel":
		return upstream.SQLResult{Columns: []string{"channel_id", "error_count"}, Rows: f.errRows}, nil
	}
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) SQLQuery(context.Context, string, int) (upstream.SQLResult, error) {
	return upstream.SQLResult{}, nil
}
func (f *fakeUpstream) DisableChannel(context.Context, int) error { return nil }
func (f *fakeUpstream) EnableChannel(context.Context, int) error  { return nil }
func (f *fakeUpstream) ChannelList(context.Context) ([]upstream.ChannelRow, error) {
	return nil, nil
}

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
		listRows: [][]any{
			{1, "cn-gpt", 1, 1, "https://a", "gpt"},   // enabled
			{2, "cn-claude", 14, 2, "https://b", "c"}, // manual disabled
			{3, "cn-x", 1, 3, "https://c", "x"},       // auto disabled
			{4, "cn-y", 1, 1, "https://d", "y"},       // enabled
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
		listRows: [][]any{{1, "a", 1, 1, "u", "m"}},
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
