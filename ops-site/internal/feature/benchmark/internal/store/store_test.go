package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStore_InsertAndRecent(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.UpsertRun(Run{ID: "run-1", StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	rec := Request{
		RunID: "run-1", Model: "m1", Category: "art", TemplateID: "t1", Stream: false,
		StatusCode: 200, Success: true, LatencyMs: 123,
		PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500,
		CreatedAt: now,
	}
	if err := s.InsertBatch([]Request{rec, rec, rec}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Recent(10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Errorf("len = %d", len(got))
	}
	gotM, err := s.Recent(10, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotM) != 3 {
		t.Errorf("by model len = %d", len(gotM))
	}
}

func TestStore_PruneBefore(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "b.sqlite"))
	defer s.Close()
	now := time.Now().UnixMilli()
	old := Request{RunID: "r", Model: "m", CreatedAt: now - 7*24*3600*1000}
	new := Request{RunID: "r", Model: "m", CreatedAt: now}
	if err := s.InsertBatch([]Request{old, new}); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneBefore(now - 24*3600*1000); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Recent(100, "")
	if len(got) != 1 {
		t.Errorf("after prune len = %d", len(got))
	}
}

// IterateRun 只回放指定 run 的行，且按写入顺序（id ASC）输出。
// 这是重启回灌 Aggregator 的基础：跨重启延续累计。
func TestStore_IterateRun(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, id := range []string{"r1", "r2"} {
		if err := s.UpsertRun(Run{ID: id, StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UnixMilli()
	batch := []Request{
		{RunID: "r1", Model: "m", Success: true, TotalTokens: 10, CreatedAt: now},
		{RunID: "r2", Model: "m", Success: true, TotalTokens: 99, CreatedAt: now},
		{RunID: "r1", Model: "m", Success: false, ErrorKind: "5xx", CreatedAt: now + 1000},
		{RunID: "r1", Model: "m", Success: false, ErrorKind: "canceled", CreatedAt: now + 2000},
	}
	if err := s.InsertBatch(batch); err != nil {
		t.Fatal(err)
	}

	var got []Request
	if err := s.IterateRun("r1", func(r Request) error {
		got = append(got, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 (r2 must be excluded)", len(got))
	}
	if got[0].TotalTokens != 10 || got[1].ErrorKind != "5xx" || got[2].ErrorKind != "canceled" {
		t.Errorf("order or content mismatch: %+v", got)
	}
}
