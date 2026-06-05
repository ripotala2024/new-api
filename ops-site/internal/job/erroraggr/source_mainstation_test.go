package erroraggr

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// fakeSQLExecClient 按 (name, page) 顺序返回预设结果。
// 同一 name 的多次调用按调用次数取下一项；不足报错。
type fakeSQLExecClient struct {
	t        *testing.T
	pages    [][]map[string]interface{} // 每页一个 []map（按 col->val）
	cols     []string
	calls    int
	failOn   int   // 第 N 次调用返回 error
	failWith error
}

func (f *fakeSQLExecClient) Exec(_ context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error) {
	f.t.Helper()
	if name != "logs_list_recent_errors" {
		return nil, errors.New("unexpected template: " + name)
	}
	idx := f.calls
	f.calls++
	if f.failOn > 0 && f.calls == f.failOn {
		return nil, f.failWith
	}
	if idx >= len(f.pages) {
		return &sqlexecclient.QueryResult{Columns: f.cols, Rows: [][]interface{}{}}, nil
	}
	rows := make([][]interface{}, 0, len(f.pages[idx]))
	for _, m := range f.pages[idx] {
		row := make([]interface{}, len(f.cols))
		for i, c := range f.cols {
			row[i] = m[c]
		}
		rows = append(rows, row)
	}
	return &sqlexecclient.QueryResult{Columns: f.cols, Rows: rows}, nil
}

func sampleRow(id, channel, ts int64, content, other string) map[string]interface{} {
	return map[string]interface{}{
		"id":         float64(id),
		"channel_id": float64(channel),
		"content":    content,
		"other":      other,
		"created_at": float64(ts),
	}
}

func TestMainStationSource_FetchSince_SinglePage(t *testing.T) {
	cols := []string{"id", "channel_id", "content", "other", "created_at"}
	cli := &fakeSQLExecClient{
		t:    t,
		cols: cols,
		pages: [][]map[string]interface{}{
			{
				sampleRow(1, 100, 1700000001, "boom", `{"e":"x"}`),
				sampleRow(2, 101, 1700000002, "kaboom", ""),
			},
		},
	}
	src := NewMainStationSource(cli)

	got, err := src.FetchSince(context.Background(), time.Unix(1, 0), time.Unix(2_000_000_000, 0))
	if err != nil {
		t.Fatalf("FetchSince err=%v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}
	if got[0].ChannelID != 100 || got[1].ChannelID != 101 {
		t.Fatalf("channel mapping wrong: %+v", got)
	}
	if got[0].Source != "mainstation" {
		t.Fatalf("source field=%q, want mainstation", got[0].Source)
	}
	if cli.calls != 1 {
		t.Fatalf("expect 1 page call, got %d", cli.calls)
	}
}

func TestMainStationSource_FetchSince_PaginatesUntilShortPage(t *testing.T) {
	cols := []string{"id", "channel_id", "content", "other", "created_at"}
	full := make([]map[string]interface{}, mainStationFetchLimit)
	for i := range full {
		full[i] = sampleRow(int64(i+1), 1, 1700000000+int64(i), "x", "")
	}
	short := []map[string]interface{}{sampleRow(9999, 2, 1700099999, "tail", "")}
	cli := &fakeSQLExecClient{t: t, cols: cols, pages: [][]map[string]interface{}{full, short}}
	src := NewMainStationSource(cli)

	got, err := src.FetchSince(context.Background(), time.Unix(0, 0), time.Unix(2_000_000_000, 0))
	if err != nil {
		t.Fatalf("FetchSince err=%v", err)
	}
	if len(got) != mainStationFetchLimit+1 {
		t.Fatalf("got %d rows, want %d", len(got), mainStationFetchLimit+1)
	}
	if cli.calls != 2 {
		t.Fatalf("expect 2 page calls, got %d", cli.calls)
	}
}

func TestMainStationSource_FetchSince_ExecErrorPropagates(t *testing.T) {
	cli := &fakeSQLExecClient{
		t:        t,
		cols:     []string{"id", "channel_id", "content", "other", "created_at"},
		failOn:   1,
		failWith: errors.New("upstream 503"),
	}
	src := NewMainStationSource(cli)
	_, err := src.FetchSince(context.Background(), time.Unix(0, 0), time.Unix(1, 0))
	if err == nil || !errors.Is(err, cli.failWith) && !contains(err.Error(), "upstream 503") {
		t.Fatalf("expect Exec error to bubble, got %v", err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || (len(sub) > 0 && (indexOf(s, sub) >= 0)))
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
