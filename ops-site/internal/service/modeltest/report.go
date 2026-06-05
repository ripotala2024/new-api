package modeltest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// FinalizeInput 是 Finalize 的入参。
type FinalizeInput struct {
	SessionID   int64
	FinalMode   string // auto | manual
	FinalResult string // manual 时必填 (pass|fail)
	FinalNote   string
	Actor       audit.Actor
}

// UpdateStepResult 更新指定 session 的某步结果。
// step3 pass/fail 时要求 note 至少 10 个 rune（中文友好）。
func (s *serviceImpl) UpdateStepResult(ctx context.Context, sessionID int64, stepNo int, result, note string) error {
	if result != "pass" && result != "fail" && result != "skip" && result != "pending" {
		return errors.New("invalid result: must be pass|fail|skip|pending")
	}
	if stepNo < 1 || stepNo > 3 {
		return errors.New("invalid step_no: must be 1-3")
	}
	// step3 非 skip/pending 要求有意义的备注
	if stepNo == 3 && (result == "pass" || result == "fail") && len([]rune(note)) < 10 {
		return errors.New("step3 note required (min 10 chars)")
	}
	fields := map[string]any{
		fmt.Sprintf("step%d_result", stepNo): result,
		"updated_at":                         time.Now().UTC(),
	}
	if stepNo == 3 {
		fields["step3_note"] = note
	}
	return s.d.SessionRepo.UpdateFields(ctx, sessionID, fields)
}

// validateFinalizeInput 检查 Finalize 入参有效性。
func validateFinalizeInput(in FinalizeInput) error {
	if len(in.FinalNote) > 2000 {
		return errors.New("final_note too long (max 2000)")
	}
	if in.FinalMode != "auto" && in.FinalMode != "manual" {
		return errors.New("invalid final_mode: must be auto|manual")
	}
	if in.FinalMode == "manual" && in.FinalResult != "pass" && in.FinalResult != "fail" {
		return errors.New("manual mode requires final_result in {pass, fail}")
	}
	return nil
}

// Finalize 计算最终结论并写入 session，同时写审计日志。
func (s *serviceImpl) Finalize(ctx context.Context, in FinalizeInput) (*models.ModelTestSession, error) {
	if err := validateFinalizeInput(in); err != nil {
		return nil, err
	}

	row, err := s.d.SessionRepo.GetByID(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}

	var finalResult string
	if in.FinalMode == "auto" {
		finalResult, err = computeAuto(row.Step1Result, row.Step2Result, row.Step3Result)
		if err != nil {
			return nil, err
		}
	} else {
		finalResult = in.FinalResult
	}

	now := time.Now().UTC()
	before := *row // 浅拷贝快照，写 audit 用
	if err := s.d.SessionRepo.UpdateFields(ctx, in.SessionID, map[string]any{
		"final_result": finalResult,
		"final_mode":   in.FinalMode,
		"final_note":   in.FinalNote,
		"finalized_at": now,
		"updated_at":   now,
	}); err != nil {
		return nil, err
	}

	updated, err := s.d.SessionRepo.GetByID(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}

	if err := s.finalizeAudit(ctx, in.SessionID, in.Actor, &before, updated, in); err != nil {
		return nil, err
	}

	return updated, nil
}

// finalizeAudit 构造 finalize 的 before/after map 并调 writeAudit。
func (s *serviceImpl) finalizeAudit(ctx context.Context, sessionID int64, actor audit.Actor, before, after *models.ModelTestSession, in FinalizeInput) error {
	beforeMap := map[string]any{
		"final_result": before.FinalResult,
		"final_mode":   before.FinalMode,
	}
	afterMap := map[string]any{
		"final_result": after.FinalResult,
		"final_mode":   after.FinalMode,
		"final_note":   in.FinalNote,
	}
	return s.writeAudit(ctx, actor, "modeltest_session.finalize", sessionID, beforeMap, afterMap, nil)
}

// computeAuto 根据三步结果计算自动结论：
//   - 任一 pending → 报错（不允许未完成时自动汇总）
//   - 任一 fail → fail
//   - 其余（pass/skip 组合）→ pass
func computeAuto(s1, s2, s3 string) (string, error) {
	for _, v := range []string{s1, s2, s3} {
		if v == "pending" {
			return "", errors.New("auto mode: step result still pending")
		}
	}
	for _, v := range []string{s1, s2, s3} {
		if v == "fail" {
			return "fail", nil
		}
	}
	return "pass", nil
}
