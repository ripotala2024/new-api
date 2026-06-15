package modeltest

import (
	"net/http"

	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/gin-gonic/gin"
)

// GetQuestions GET /questions
// 返回当前模型测试题库，按三步测试流程分组。
func (h *Handler) GetQuestions(c *gin.Context) {
	qb, err := h.svc.GetQuestions(c.Request.Context())
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapQuestionBankToResponse(qb))
}

// UpdateQuestions PUT /questions
// 全量替换模型测试题库，并返回更新后的完整题库。
func (h *Handler) UpdateQuestions(c *gin.Context) {
	var req UpdateQuestionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_BODY", err.Error())
		return
	}

	if err := h.svc.UpdateQuestions(c.Request.Context(), mapUpdateQuestionsRequest(req), actorFromCtx(c)); err != nil {
		writeServiceError(c, err)
		return
	}

	qb, err := h.svc.GetQuestions(c.Request.Context())
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapQuestionBankToResponse(qb))
}

func mapQuestionBankToResponse(qb *modeltestsvc.QuestionBank) QuestionBankResponse {
	if qb == nil {
		return QuestionBankResponse{
			Step1Identity:      []QuestionItem{},
			Step2Intelligence:  []QuestionItem{},
			Step3OutputControl: []QuestionItem{},
		}
	}
	return QuestionBankResponse{
		Step1Identity:      mapQuestionsToItems(qb.Step1Identity),
		Step2Intelligence:  mapQuestionsToItems(qb.Step2Intelligence),
		Step3OutputControl: mapQuestionsToItems(qb.Step3OutputControl),
	}
}

func mapUpdateQuestionsRequest(req UpdateQuestionsRequest) modeltestsvc.QuestionBank {
	return modeltestsvc.QuestionBank{
		Step1Identity:      mapItemsToQuestions(req.Step1Identity),
		Step2Intelligence:  mapItemsToQuestions(req.Step2Intelligence),
		Step3OutputControl: mapItemsToQuestions(req.Step3OutputControl),
	}
}

func mapQuestionsToItems(questions []modeltestsvc.Question) []QuestionItem {
	items := make([]QuestionItem, 0, len(questions))
	for _, q := range questions {
		items = append(items, QuestionItem{ID: q.ID, Category: q.Category, Prompt: q.Prompt})
	}
	return items
}

func mapItemsToQuestions(items []QuestionItem) []modeltestsvc.Question {
	questions := make([]modeltestsvc.Question, 0, len(items))
	for _, item := range items {
		questions = append(questions, modeltestsvc.Question{ID: item.ID, Category: item.Category, Prompt: item.Prompt})
	}
	return questions
}
