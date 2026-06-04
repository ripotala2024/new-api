package opsdb

import (
	"context"
	"testing"
)

func TestSystemConfigRepo_SetThenGet(t *testing.T) {
	db := openTestDB(t)
	if err := db.AutoMigrate(&SystemConfig{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	r := NewSystemConfigRepo(db)
	ctx := context.Background()

	got, err := r.GetValue(ctx, "absent")
	if err != nil {
		t.Fatalf("get absent: %v", err)
	}
	if got != "" {
		t.Fatalf("expect empty for absent key, got %q", got)
	}

	if err := r.SetValue(ctx, "k1", "v1", "1"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, _ := r.GetValue(ctx, "k1"); got != "v1" {
		t.Fatalf("after insert: %q", got)
	}

	if err := r.SetValue(ctx, "k1", "v2", "1"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, _ := r.GetValue(ctx, "k1"); got != "v2" {
		t.Fatalf("after update: %q", got)
	}
}
