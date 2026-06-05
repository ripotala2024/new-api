package opsdb

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

func TestModelTestStepRepo_InsertAndListBySession(t *testing.T) {
	db := openTestDB(t)
	if err := db.AutoMigrate(&models.ModelTestStep{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	repo := NewModelTestStepRepo(db)
	ctx := context.Background()

	mk := func(stepNo, seq int) int64 {
		s := &models.ModelTestStep{
			SessionID: 100, StepNo: stepNo, Seq: seq,
			Prompt: "p", Judgement: "pending", CreatedAt: time.Now(),
		}
		if err := repo.Insert(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	mk(1, 1)
	mk(1, 2)
	mk(2, 1)

	steps, err := repo.ListBySession(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 {
		t.Fatalf("expect 3 steps, got %d", len(steps))
	}
	// 验证按 step_no, seq 排序
	if steps[0].StepNo != 1 || steps[0].Seq != 1 ||
		steps[1].StepNo != 1 || steps[1].Seq != 2 ||
		steps[2].StepNo != 2 {
		t.Fatalf("ordering broken: %+v", steps)
	}
}

func TestModelTestStepRepo_UpdateJudgement(t *testing.T) {
	db := openTestDB(t)
	if err := db.AutoMigrate(&models.ModelTestStep{}); err != nil {
		t.Fatal(err)
	}
	repo := NewModelTestStepRepo(db)
	ctx := context.Background()
	s := &models.ModelTestStep{SessionID: 1, StepNo: 1, Seq: 1, Prompt: "p", Judgement: "pending", CreatedAt: time.Now()}
	if err := repo.Insert(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateJudgement(ctx, s.ID, "pass", "ok"); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.GetByID(ctx, s.ID)
	if got.Judgement != "pass" || got.JudgeNote != "ok" {
		t.Fatalf("update failed: %+v", got)
	}
}
