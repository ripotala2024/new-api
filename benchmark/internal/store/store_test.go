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
