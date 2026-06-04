package modeltest

import (
	"net/http"
	"strconv"

	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/gin-gonic/gin"
)

// RunLLM POST /sessions/:id/run-llm
// 向上游 LLM 发起一次调用，写入 step 记录后返回结果摘要。
func (h *Handler) RunLLM(c *gin.Context) {
	id, ok := parseInt64Param(c, "id")
	if !ok {
		return
	}
	var req RunLLMRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_BODY", err.Error())
		return
	}
	step, err := h.svc.RunLLM(c.Request.Context(), modeltestsvc.RunLLMInput{
		SessionID:  id,
		StepNo:     req.StepNo,
		Seq:        req.Seq,
		QuestionID: req.QuestionID,
		Prompt:     req.Prompt,
		Actor:      actorFromCtx(c),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, RunLLMResponse{
		StepID:       step.ID,
		StatusCode:   step.StatusCode,
		LatencyMs:    step.LatencyMs,
		Response:     step.Response,
		ErrorMessage: step.ErrorMessage,
	})
}

// UpdateJudgement PATCH /steps/:step_id
// 更新单条 step 的人工评审结论（judgement + judge_note）。
func (h *Handler) UpdateJudgement(c *gin.Context) {
	stepID, err := strconv.ParseInt(c.Param("step_id"), 10, 64)
	if err != nil || stepID <= 0 {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_ID", "step_id must be a positive int")
		return
	}
	var req UpdateJudgementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_BODY", err.Error())
		return
	}
	if err := h.svc.UpdateStepJudgement(c.Request.Context(), stepID, req.Judgement, req.JudgeNote); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"step_id": stepID, "judgement": req.Judgement})
}

// UpdateStepResult PATCH /sessions/:id/step-result
// 记录某步骤的人工测试结论（result + note）。
func (h *Handler) UpdateStepResult(c *gin.Context) {
	id, ok := parseInt64Param(c, "id")
	if !ok {
		return
	}
	var req UpdateStepResultRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_BODY", err.Error())
		return
	}
	if err := h.svc.UpdateStepResult(c.Request.Context(), id, req.StepNo, req.Result, req.Note); err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"step_no": req.StepNo, "result": req.Result})
}

// Finalize PATCH /sessions/:id/final
// 完成会话：写入最终判定（final_mode / final_result / final_note）并打 finalized_at 时间戳。
// 返回完整 SessionResponse，便于前端直接刷新会话视图。
func (h *Handler) Finalize(c *gin.Context) {
	id, ok := parseInt64Param(c, "id")
	if !ok {
		return
	}
	var req FinalizeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_BODY", err.Error())
		return
	}
	row, err := h.svc.Finalize(c.Request.Context(), modeltestsvc.FinalizeInput{
		SessionID:   id,
		FinalMode:   req.FinalMode,
		FinalResult: req.FinalResult,
		FinalNote:   req.FinalNote,
		Actor:       actorFromCtx(c),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapSessionToResponse(*row))
}
