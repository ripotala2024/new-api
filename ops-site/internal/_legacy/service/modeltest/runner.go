package modeltest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/modeltestclient"
)

// RunLLMInput 描述单次 LLM 调用请求。
// C3 实现；C4/C5 可扩展字段。
type RunLLMInput struct {
	SessionID  int64
	StepNo     int    // 仅允许 1 或 2
	Seq        int    // 同一 step_no 下的序号（多轮/并发）
	QuestionID string // 关联题库条目 ID（可选）
	Prompt     string // 发往上游的 prompt 文本
	Actor      audit.Actor
}

// RunLLM 解密 APIKey、调用上游 LLM、将结果作为 ModelTestStep 落库并返回。
// 每个 sessionID 同时最多 Deps.Concurrency 个并发请求，超出返回 ErrConcurrencyLimit。
func (s *serviceImpl) RunLLM(ctx context.Context, in RunLLMInput) (*models.ModelTestStep, error) {
	if err := validateRunLLMInput(in); err != nil {
		return nil, err
	}

	// 并发槽申请：同 session 超上限立即拒绝
	release, err := s.acquireSlot(in.SessionID)
	if err != nil {
		return nil, err
	}
	defer release()

	// 从 DB 加载 session 元数据（含加密 APIKey）
	sess, err := s.d.SessionRepo.GetByID(ctx, in.SessionID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}

	// 解密 APIKey 再传给上游，绝不在内存外暴露明文
	plain, err := secret.DecryptWithMaster(s.d.MasterKey, sess.APIKeyEncrypted)
	if err != nil {
		return nil, fmt.Errorf("decrypt api key: %w", err)
	}

	// 调用上游 LLM
	res := s.d.Client.Test(ctx, modeltestclient.TestRequest{
		ProviderType: sess.ProviderType,
		BaseURL:      sess.BaseURL,
		APIKey:       plain,
		Model:        sess.Model,
		Prompt:       in.Prompt,
		Timeout:      s.d.Timeout,
	})

	step, err := s.persistStep(ctx, in, res)
	if err != nil {
		return nil, err
	}
	if err := s.auditRunLLM(ctx, in, step, res.StatusCode); err != nil {
		return nil, err
	}
	return step, nil
}

// auditRunLLM 写一条 run_llm 审计；Actor 为 nil 时跳过避免 panic。
func (s *serviceImpl) auditRunLLM(ctx context.Context, in RunLLMInput, step *models.ModelTestStep, statusCode int) error {
	if in.Actor == nil {
		return nil
	}
	return s.writeAudit(ctx, in.Actor, "modeltest_session.run_llm", in.SessionID,
		nil,
		map[string]any{
			"step_id":     step.ID,
			"step_no":     in.StepNo,
			"seq":         in.Seq,
			"question_id": in.QuestionID,
			"status_code": statusCode,
		},
		nil)
}

// validateRunLLMInput 校验 RunLLMInput 的步骤号、prompt 长度等约束。
func validateRunLLMInput(in RunLLMInput) error {
	if in.StepNo != 1 && in.StepNo != 2 {
		return errors.New("invalid step_no: must be 1 or 2")
	}
	if in.Prompt == "" {
		return errors.New("prompt required")
	}
	if len(in.Prompt) > 4000 {
		return errors.New("prompt too long (max 4000)")
	}
	return nil
}

// persistStep 把上游响应组装成 ModelTestStep 并落库。
// 若上游未填 OccurredAt，则用当前 UTC 时间兜底，确保 created_at 始终有值。
func (s *serviceImpl) persistStep(ctx context.Context, in RunLLMInput, res modeltestclient.TestResult) (*models.ModelTestStep, error) {
	createdAt := res.OccurredAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	step := &models.ModelTestStep{
		SessionID:    in.SessionID,
		StepNo:       in.StepNo,
		Seq:          in.Seq,
		QuestionID:   in.QuestionID,
		Prompt:       in.Prompt,
		Response:     res.Response,
		RawBody:      res.RawBody,
		StatusCode:   res.StatusCode,
		LatencyMs:    res.LatencyMs,
		ErrorMessage: res.ErrorMessage,
		Judgement:    "pending",
		CreatedAt:    createdAt,
	}
	if err := s.d.StepRepo.Insert(ctx, step); err != nil {
		return nil, fmt.Errorf("insert step: %w", err)
	}
	return step, nil
}

// UpdateStepJudgement 更新人工判读结果（pass/fail/pending）和备注。
// 校验 judgement 取值并限制 note 长度，避免意外覆盖 LLM 响应字段。
func (s *serviceImpl) UpdateStepJudgement(ctx context.Context, stepID int64, judgement, note string) error {
	if judgement != "pass" && judgement != "fail" && judgement != "pending" {
		return errors.New("invalid judgement: must be pass, fail or pending")
	}
	if len(note) > 500 {
		return errors.New("judge_note too long (max 500)")
	}
	return s.d.StepRepo.UpdateJudgement(ctx, stepID, judgement, note)
}
