package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestLogCompatQueryAndWire(t *testing.T) {
	p, e := parseLogCompat(url.Values{"request_id": {" req "}, "p": {"2"}, "ps": {"5"}, "group": {"g"}})
	if e != nil || p.Page != 2 || p.PageSize != 5 || p.RequestID != " req " || p.Filters["group_name"] != "g" {
		t.Fatalf("%+v %v", p, e)
	}
	if _, e = parseLogCompat(url.Values{}); e == nil {
		t.Fatal("unbounded scan accepted")
	}
	r := Record{"id": int64(1), "site": "normalized", "source_id": int64(1), "legacy_id": " req ", "channel_id": int64(3), "group_name": "g", "detail": `{"_self_rank_id_kind":"raw","_self_rank_id_raw":" req ","_log_wire_site":"","_log_wire_source_id":0,"cache_tokens":2,"content":"safe"}`}
	row := legacyLogWire(r)
	if row["request_id"] != " req " || row["channel"] != int64(3) || row["group"] != "g" || row["site"] != "" || row["content"] != "safe" {
		t.Fatalf("%+v", row)
	}
	if _, ok := row["source_id"]; ok {
		t.Fatal("local source ID should be omitted")
	}
	var other map[string]any
	if e = json.Unmarshal([]byte(row["other"].(string)), &other); e != nil || other["cache_tokens"] != float64(2) {
		t.Fatalf("%v %v", other, e)
	}
	if _, ok := other["_self_rank_id_raw"]; ok {
		t.Fatal("internal provenance leaked")
	}
}

func TestLogCompatWindowBoundaries(t *testing.T) {
	now := time.Unix(1787000000, 0)
	cov := now.Add(-10 * 86400 * time.Second).Unix()
	asOf := now.Add(-120 * time.Second).Unix()
	m := Manifest{
		Manifest:      snapshot.Manifest{ID: "snap-1", SchemaVersion: 1, RuleVersion: RuleVersion, Timezone: "Asia/Shanghai"},
		CoverageStart: cov,
		DataAsOf:      asOf,
	}
	cfg := SelfRankingConfig{
		SourceFrom:    now.Add(-400 * 86400 * time.Second).Unix(), // older than CoverageStart and >366d
		MaxLagSeconds: 300,
	}

	// 1. Unbounded start (p.Start == 0) clamps to max(SourceFrom, CoverageStart) and stays <366d.
	q, empty, err := logCompatWindow(cfg, m, logCompatRequest{RequestID: "r1"}, now)
	if err != nil || empty || q.Start != cov || q.End != asOf {
		t.Fatalf("unbounded start: q=%+v empty=%v err=%v", q, empty, err)
	}

	// 2. Explicit window whose end falls inside healthy lag [m.DataAsOf, now) clamps to DataAsOf-1.
	q, empty, err = logCompatWindow(cfg, m, logCompatRequest{
		RequestID: "r1",
		Start:     cov + 60,
		End:       asOf + 60,
	}, now)
	if err != nil || empty || q.Start != cov+60 || q.End != asOf {
		t.Fatalf("lag boundary clamp: q=%+v empty=%v err=%v", q, empty, err)
	}

	// 3. Stale mirror rejects unbounded/live end with errSelfStale.
	stale := m
	stale.DataAsOf = now.Add(-600 * time.Second).Unix()
	if _, _, err = logCompatWindow(cfg, stale, logCompatRequest{RequestID: "r1"}, now); !errors.Is(err, errSelfStale) {
		t.Fatalf("stale mirror: got %v want errSelfStale", err)
	}

	// 4. Explicit start before CoverageStart still fails closed with errSelfCoverage.
	if _, _, err = logCompatWindow(cfg, m, logCompatRequest{RequestID: "r1", Start: cov - 10, End: cov + 60}, now); !errors.Is(err, errSelfCoverage) {
		t.Fatalf("explicit out-of-coverage start: got %v want errSelfCoverage", err)
	}
}

func TestLogCompatListNarrowLookupAndProvenance(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	day1 := time.Date(2026, 11, 28, 10, 0, 0, 0, tz).Unix()
	day2 := day1 + 86400
	store, err := NewStore(t.TempDir(), 400, day1-3600)
	if err != nil {
		t.Fatal(err)
	}
	rows := []Row{
		{ID: 1, CreatedAt: day1 + 10, Type: 5, RequestID: "req-hit", UpstreamRequestID: "up-1", UserID: 1, Username: "alice", ChannelID: 7, ModelName: "gpt-4", Content: "first err"},
		{ID: 2, CreatedAt: day1 + 20, Type: 2, RequestID: "req-other", UpstreamRequestID: "up-2", UserID: 1, Username: "alice", ChannelID: 8, ModelName: "gpt-4o", Content: "ok"},
		{ID: 3, CreatedAt: day2 + 10, Type: 2, RequestID: "req-hit", UpstreamRequestID: "up-1", UserID: 1, Username: "alice", ChannelID: 9, ModelName: "gpt-4", Quota: 55, Content: "retry ok"},
		{ID: 4, CreatedAt: day2 + 20, Type: 5, RequestID: "req-unknown", UserID: 1, Username: "alice", ChannelID: 9, ModelName: "gpt-4"},
	}
	for i := range rows[:3] {
		if err = rows[i].Normalize("common", "local", false); err != nil {
			t.Fatal(err)
		}
	}
	// Row 4 lacks legacy provenance in detail; must block only queries matching req-unknown.
	rows[3].Site = "local"
	rows[3].SourceID = 4
	rows[3].Detail = `{"content":"missing prov"}`

	m, err := store.Apply(ctx, map[string][]Row{"common": rows}, nil, day2+3600, nil)
	if err != nil {
		t.Fatal(err)
	}

	req := logCompatRequest{Page: 1, PageSize: 10, RequestID: "req-hit", Filters: map[string]string{}}
	q := Query{Category: "common", SnapshotID: m.ID, Start: day1, End: day2 + 100, Filters: req.Filters}
	got, err := store.logCompatList(ctx, m, q, req)
	if err != nil {
		t.Fatalf("logCompatList request_id: %v", err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("unexpected count/items: %+v", got)
	}
	if got.Items[0]["request_id"] != "req-hit" || got.Items[0]["channel"] != int64(9) || got.Items[1]["channel"] != int64(7) {
		t.Fatalf("unexpected order/fields: %+v", got.Items)
	}

	upReq := logCompatRequest{Page: 1, PageSize: 10, UpstreamID: "up-1", Filters: map[string]string{"upstream_request_id": "up-1"}}
	uq := Query{Category: "common", SnapshotID: m.ID, Start: day1, End: day2 + 100, Filters: upReq.Filters}
	gotUp, err := store.logCompatList(ctx, m, uq, upReq)
	if err != nil || gotUp.Total != 2 || len(gotUp.Items) != 2 {
		t.Fatalf("upstream_request_id lookup failed: %+v err=%v", gotUp, err)
	}

	unkReq := logCompatRequest{Page: 1, PageSize: 10, RequestID: "req-unknown", Filters: map[string]string{}}
	if _, err = store.logCompatList(ctx, m, q, unkReq); !errors.Is(err, errSelfIdentityUnknown) {
		t.Fatalf("unknown provenance should fail: got %v", err)
	}
}
