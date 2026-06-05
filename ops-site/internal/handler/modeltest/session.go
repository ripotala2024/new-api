package modeltest

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/gin-gonic/gin"
)

const maxListSessionSize = 200

func (h *Handler) CreateSession(c *gin.Context) {
	var req CreateSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_BODY", err.Error())
		return
	}
	row, err := h.svc.CreateSession(c.Request.Context(), modeltestsvc.CreateSessionInput{
		ProviderType: req.ProviderType,
		BaseURL:      req.BaseURL,
		APIKey:       req.APIKey,
		Model:        req.Model,
		Label:        req.Label,
		Actor:        actorFromCtx(c),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, CreateSessionResponse{
		SessionID:    row.ID,
		APIKeyMasked: row.APIKeyMasked,
		CreatedAt:    formatTime(row.CreatedAt),
	})
}

func (h *Handler) ListSessions(c *gin.Context) {
	page := parsePositiveQuery(c, "page", 1)
	size := parsePositiveQuery(c, "size", 20)
	if size > maxListSessionSize {
		size = maxListSessionSize
	}
	filter := opsdb.ModelTestSessionFilter{
		ProviderType: c.Query("provider_type"),
		FinalResult:  c.Query("final_result"),
		Keyword:      c.Query("q"),
		Limit:        size,
		Offset:       (page - 1) * size,
	}
	filter.CreatedFrom = parseOptionalRFC3339(c.Query("created_from"))
	filter.CreatedTo = parseOptionalRFC3339(c.Query("created_to"))

	items, total, err := h.svc.ListSessions(c.Request.Context(), filter)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	out := ListSessionsResponse{Total: total, Page: page, Size: size, Items: []ListSessionItem{}}
	for _, item := range items {
		out.Items = append(out.Items, mapSessionToListItem(item))
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) GetSession(c *gin.Context) {
	id, ok := parseInt64Param(c, "id")
	if !ok {
		return
	}
	detail, err := h.svc.GetSession(c.Request.Context(), id)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapSessionDetail(detail))
}

func (h *Handler) CloneSession(c *gin.Context) {
	id, ok := parseInt64Param(c, "id")
	if !ok {
		return
	}
	clone, err := h.svc.CloneSession(c.Request.Context(), id, actorFromCtx(c))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"session_id": clone.ID,
		"created_at": formatTime(clone.CreatedAt),
	})
}

func (h *Handler) RevealAPIKey(c *gin.Context) {
	id, ok := parseInt64Param(c, "id")
	if !ok {
		return
	}
	plain, validUntil, err := h.svc.RevealAPIKey(c.Request.Context(), id, actorFromCtx(c))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, RevealKeyResponse{
		APIKey:     plain,
		ValidUntil: formatTime(validUntil),
	})
}

func parseInt64Param(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_ID", name+" must be a positive int")
		return 0, false
	}
	return id, true
}

func parsePositiveQuery(c *gin.Context, name string, fallback int) int {
	value, err := strconv.Atoi(c.DefaultQuery(name, strconv.Itoa(fallback)))
	if err != nil || value < 1 {
		return fallback
	}
	return value
}

func parseOptionalRFC3339(raw string) *time.Time {
	if raw == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	return &parsed
}

func writeError(c *gin.Context, status int, code, msg string) {
	c.JSON(status, ErrorResponse{Code: code, Message: msg})
}

func writeServiceError(c *gin.Context, err error) {
	if errors.Is(err, modeltestsvc.ErrConcurrencyLimit) {
		writeError(c, http.StatusTooManyRequests, "MODELTEST_CONCURRENCY_LIMIT", err.Error())
		return
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "actor required"):
		writeError(c, http.StatusUnauthorized, "unauthorized", msg)
	case strings.Contains(msg, "forbidden"):
		writeError(c, http.StatusForbidden, "MODELTEST_FORBIDDEN", msg)
	case strings.Contains(msg, "provider"):
		writeError(c, http.StatusBadRequest, "invalid_request", msg)
	case strings.Contains(msg, "base_url") || strings.Contains(msg, "url"):
		writeError(c, http.StatusBadRequest, "MODELTEST_INVALID_URL", msg)
	case strings.Contains(msg, "pending") && strings.Contains(msg, "auto"):
		writeError(c, http.StatusConflict, "MODELTEST_FINAL_PENDING", msg)
	case strings.Contains(msg, "manual"):
		writeError(c, http.StatusBadRequest, "MODELTEST_FINAL_INVALID", msg)
	case strings.Contains(msg, "duplicate") || strings.Contains(msg, "category") || strings.Contains(msg, "prompt"):
		writeError(c, http.StatusBadRequest, "MODELTEST_QUESTION_INVALID", msg)
	case strings.Contains(msg, "step not found"):
		writeError(c, http.StatusNotFound, "MODELTEST_STEP_NOT_FOUND", msg)
	case strings.Contains(msg, "record not found"):
		writeError(c, http.StatusNotFound, "MODELTEST_SESSION_NOT_FOUND", msg)
	default:
		writeError(c, http.StatusInternalServerError, "MODELTEST_INTERNAL", msg)
	}
}

func actorFromCtx(c *gin.Context) audit.Actor {
	return audit.UserActor(c.GetInt("id"))
}

func mapSessionDetail(detail *modeltestsvc.SessionDetail) SessionDetailResponse {
	if detail == nil {
		return SessionDetailResponse{Steps: []StepResponse{}}
	}
	out := SessionDetailResponse{Steps: []StepResponse{}}
	if detail.Session != nil {
		out.Session = mapSessionToResponse(*detail.Session)
	}
	for _, step := range detail.Steps {
		out.Steps = append(out.Steps, mapStepToResponse(step))
	}
	return out
}

func mapSessionToResponse(s models.ModelTestSession) SessionResponse {
	out := SessionResponse{
		ID:            s.ID,
		ProviderType:  s.ProviderType,
		BaseURL:       s.BaseURL,
		APIKeyMasked:  s.APIKeyMasked,
		Model:         s.Model,
		Label:         s.Label,
		Step1Result:   s.Step1Result,
		Step2Result:   s.Step2Result,
		Step3Result:   s.Step3Result,
		Step3Note:     s.Step3Note,
		FinalResult:   s.FinalResult,
		FinalMode:     s.FinalMode,
		FinalNote:     s.FinalNote,
		CreatedBy:     s.CreatedBy,
		CreatedByName: fmt.Sprintf("user:%d", s.CreatedBy),
		CreatedAt:     formatTime(s.CreatedAt),
		UpdatedAt:     formatTime(s.UpdatedAt),
	}
	if s.FinalizedAt != nil {
		out.FinalizedAt = formatTime(*s.FinalizedAt)
	}
	return out
}

func mapStepToResponse(s models.ModelTestStep) StepResponse {
	return StepResponse{
		ID:           s.ID,
		SessionID:    s.SessionID,
		StepNo:       s.StepNo,
		Seq:          s.Seq,
		QuestionID:   s.QuestionID,
		Prompt:       s.Prompt,
		Response:     s.Response,
		RawBody:      s.RawBody,
		StatusCode:   s.StatusCode,
		LatencyMs:    s.LatencyMs,
		ErrorMessage: s.ErrorMessage,
		Judgement:    s.Judgement,
		JudgeNote:    s.JudgeNote,
		CreatedAt:    formatTime(s.CreatedAt),
	}
}

func mapSessionToListItem(s models.ModelTestSession) ListSessionItem {
	out := ListSessionItem{
		ID:            s.ID,
		ProviderType:  s.ProviderType,
		BaseURL:       s.BaseURL,
		APIKeyMasked:  s.APIKeyMasked,
		Model:         s.Model,
		Label:         s.Label,
		Step1Result:   s.Step1Result,
		Step2Result:   s.Step2Result,
		Step3Result:   s.Step3Result,
		FinalResult:   s.FinalResult,
		CreatedByName: fmt.Sprintf("user:%d", s.CreatedBy),
		CreatedAt:     formatTime(s.CreatedAt),
	}
	if s.FinalizedAt != nil {
		out.FinalizedAt = formatTime(*s.FinalizedAt)
	}
	return out
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
