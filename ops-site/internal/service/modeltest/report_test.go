package modeltest

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// mkSessionWithSteps 快速创建 session 并强制写入三步结果（绕过业务层，直接 UpdateFields）。
func mkSessionWithSteps(t *testing.T, s1, s2, s3 string) (Service, *opsdb.ModelTestSessionRepo, int64, audit.Actor) {
	t.Helper()
	svc, sess, _, _ := newSvc(t)
	actor := audit.UserActor(1)
	row, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai", BaseURL: "https://x/v1", APIKey: "k-testkey-0000",
		Model: "m", Actor: actor,
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := sess.UpdateFields(context.Background(), row.ID, map[string]any{
		"step1_result": s1, "step2_result": s2, "step3_result": s3,
	}); err != nil {
		t.Fatalf("UpdateFields steps: %v", err)
	}
	return svc, sess, row.ID, actor
}

// ----- Finalize 测试 -----

func TestFinalize_AutoAllPass(t *testing.T) {
	svc, sess, id, actor := mkSessionWithSteps(t, "pass", "pass", "pass")
	out, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "auto", FinalNote: "ok", Actor: actor,
	})
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if out.FinalResult != "pass" {
		t.Fatalf("expect pass, got %q", out.FinalResult)
	}
	row, _ := sess.GetByID(context.Background(), id)
	if row.FinalizedAt == nil {
		t.Fatalf("finalized_at should be set")
	}
}

func TestFinalize_AutoAnyFail(t *testing.T) {
	svc, _, id, actor := mkSessionWithSteps(t, "pass", "fail", "pass")
	out, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "auto", FinalNote: "x", Actor: actor,
	})
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if out.FinalResult != "fail" {
		t.Fatalf("expect fail, got %q", out.FinalResult)
	}
}

func TestFinalize_AutoSkipPlusPassesIsPass(t *testing.T) {
	svc, _, id, actor := mkSessionWithSteps(t, "pass", "skip", "pass")
	out, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "auto", FinalNote: "x", Actor: actor,
	})
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if out.FinalResult != "pass" {
		t.Fatalf("skip+passes should be pass, got %q", out.FinalResult)
	}
}

func TestFinalize_AutoRejectsPending(t *testing.T) {
	svc, _, id, actor := mkSessionWithSteps(t, "pending", "pass", "pass")
	_, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "auto", FinalNote: "x", Actor: actor,
	})
	if err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("expect pending error, got %v", err)
	}
}

func TestFinalize_ManualRequiresResult(t *testing.T) {
	svc, _, id, actor := mkSessionWithSteps(t, "pass", "pass", "pass")
	// 没有 FinalResult 应该失败
	_, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "manual", FinalNote: "x", Actor: actor,
	})
	if err == nil {
		t.Fatalf("manual without final_result should fail")
	}
	// 有合法 FinalResult 应该成功
	out, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "manual", FinalResult: "fail", FinalNote: "x", Actor: actor,
	})
	if err != nil || out.FinalResult != "fail" {
		t.Fatalf("manual fail should succeed: out=%+v err=%v", out, err)
	}
}

func TestFinalize_InvalidMode(t *testing.T) {
	svc, _, id, actor := mkSessionWithSteps(t, "pass", "pass", "pass")
	_, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "unknown", Actor: actor,
	})
	if err == nil || !strings.Contains(err.Error(), "invalid final_mode") {
		t.Fatalf("expect invalid_mode error, got %v", err)
	}
}

func TestFinalize_NoteTooLong(t *testing.T) {
	svc, _, id, actor := mkSessionWithSteps(t, "pass", "pass", "pass")
	_, err := svc.Finalize(context.Background(), FinalizeInput{
		SessionID: id, FinalMode: "auto", FinalNote: strings.Repeat("x", 2001), Actor: actor,
	})
	if err == nil || !strings.Contains(err.Error(), "final_note too long") {
		t.Fatalf("expect note-too-long error, got %v", err)
	}
}

// ----- UpdateStepResult 测试 -----

func TestUpdateStepResult_Step3RequiresNote(t *testing.T) {
	svc, _, id, _ := mkSessionWithSteps(t, "pending", "pending", "pending")
	// 短备注（< 10 rune）应拒绝
	if err := svc.UpdateStepResult(context.Background(), id, 3, "pass", "短"); err == nil {
		t.Fatalf("step3 short note should fail")
	}
	// 足够长的备注应成功
	if err := svc.UpdateStepResult(context.Background(), id, 3, "pass", "深度测试 5 题全 pass"); err != nil {
		t.Fatalf("step3 valid note should succeed: %v", err)
	}
}

func TestUpdateStepResult_InvalidResult(t *testing.T) {
	svc, _, id, _ := mkSessionWithSteps(t, "pending", "pending", "pending")
	if err := svc.UpdateStepResult(context.Background(), id, 1, "unknown", ""); err == nil {
		t.Fatalf("invalid result should fail")
	}
}

func TestUpdateStepResult_InvalidStepNo(t *testing.T) {
	svc, _, id, _ := mkSessionWithSteps(t, "pending", "pending", "pending")
	if err := svc.UpdateStepResult(context.Background(), id, 0, "pass", ""); err == nil {
		t.Fatalf("stepNo 0 should fail")
	}
	if err := svc.UpdateStepResult(context.Background(), id, 4, "pass", ""); err == nil {
		t.Fatalf("stepNo 4 should fail")
	}
}

func TestUpdateStepResult_Step1And2NoNoteRequired(t *testing.T) {
	svc, sess, id, _ := mkSessionWithSteps(t, "pending", "pending", "pending")
	if err := svc.UpdateStepResult(context.Background(), id, 1, "pass", ""); err != nil {
		t.Fatalf("step1 pass no note should succeed: %v", err)
	}
	if err := svc.UpdateStepResult(context.Background(), id, 2, "fail", ""); err != nil {
		t.Fatalf("step2 fail no note should succeed: %v", err)
	}
	row, _ := sess.GetByID(context.Background(), id)
	if row.Step1Result != "pass" || row.Step2Result != "fail" {
		t.Fatalf("unexpected results: step1=%s step2=%s", row.Step1Result, row.Step2Result)
	}
}

func TestUpdateStepResult_SkipNoNoteRequired(t *testing.T) {
	svc, _, id, _ := mkSessionWithSteps(t, "pending", "pending", "pending")
	// step3 skip 不要求备注
	if err := svc.UpdateStepResult(context.Background(), id, 3, "skip", ""); err != nil {
		t.Fatalf("step3 skip no note should succeed: %v", err)
	}
}

func TestUpdateStepResult_Step3NoteStoredInDB(t *testing.T) {
	svc, sess, id, _ := mkSessionWithSteps(t, "pending", "pending", "pending")
	note := "全量回归测试通过，无遗留问题"
	if err := svc.UpdateStepResult(context.Background(), id, 3, "pass", note); err != nil {
		t.Fatalf("UpdateStepResult: %v", err)
	}
	row, _ := sess.GetByID(context.Background(), id)
	if row.Step3Note != note {
		t.Fatalf("step3_note not persisted: got %q", row.Step3Note)
	}
}
