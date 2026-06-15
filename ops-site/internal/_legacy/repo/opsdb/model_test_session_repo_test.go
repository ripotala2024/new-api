package opsdb

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

func TestModelTestSessionRepo_InsertAndGet(t *testing.T) {
	db := openTestDB(t)
	if err := db.AutoMigrate(&models.ModelTestSession{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	repo := NewModelTestSessionRepo(db)
	ctx := context.Background()

	s := &models.ModelTestSession{
		ProviderType:    "openai-compatible",
		BaseURL:         "https://api.example.com/v1",
		APIKeyEncrypted: "ENC",
		APIKeyMasked:    "sk-...abcd",
		Model:           "gpt-4o",
		Label:           "test",
		CreatedBy:       1,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	if err := repo.Insert(ctx, s); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if s.ID == 0 {
		t.Fatalf("insert should set ID")
	}

	got, err := repo.GetByID(ctx, s.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Step1Result != "pending" || got.FinalResult != "pending" {
		t.Fatalf("default step/final result should be 'pending', got %q/%q", got.Step1Result, got.FinalResult)
	}
}

func TestModelTestSessionRepo_ListWithFilter(t *testing.T) {
	db := openTestDB(t)
	if err := db.AutoMigrate(&models.ModelTestSession{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	repo := NewModelTestSessionRepo(db)
	ctx := context.Background()

	mk := func(model, final string) {
		if err := repo.Insert(ctx, &models.ModelTestSession{
			ProviderType:    "openai",
			BaseURL:         "u",
			APIKeyEncrypted: "e",
			APIKeyMasked:    "m",
			Model:           model,
			FinalResult:     final,
			CreatedBy:       1,
			CreatedAt:       time.Now(),
			UpdatedAt:       time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("gpt-4o", "pass")
	mk("gpt-4o-mini", "fail")
	mk("claude-3-5", "pending")

	items, total, err := repo.List(ctx, ModelTestSessionFilter{FinalResult: "pass", Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].Model != "gpt-4o" {
		t.Fatalf("unexpected: total=%d items=%d", total, len(items))
	}
}
