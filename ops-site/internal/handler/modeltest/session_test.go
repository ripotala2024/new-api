package modeltest

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeModelTestService struct {
	createInput modeltestsvc.CreateSessionInput
	listFilter  opsdb.ModelTestSessionFilter
	cloneActor  audit.Actor
	revealActor audit.Actor

	createSession       func(context.Context, modeltestsvc.CreateSessionInput) (*models.ModelTestSession, error)
	getSession          func(context.Context, int64) (*modeltestsvc.SessionDetail, error)
	listSessions        func(context.Context, opsdb.ModelTestSessionFilter) ([]models.ModelTestSession, int64, error)
	cloneSession        func(context.Context, int64, audit.Actor) (*models.ModelTestSession, error)
	revealAPIKey        func(context.Context, int64, audit.Actor) (string, time.Time, error)
	runLLM              func(context.Context, modeltestsvc.RunLLMInput) (*models.ModelTestStep, error)
	updateStepJudgement func(context.Context, int64, string, string) error
	updateStepResult    func(context.Context, int64, int, string, string) error
	finalize            func(context.Context, modeltestsvc.FinalizeInput) (*models.ModelTestSession, error)
	getQuestions        func(context.Context) (*modeltestsvc.QuestionBank, error)
	updateQuestions     func(context.Context, modeltestsvc.QuestionBank, audit.Actor) error
}

func (f *fakeModelTestService) CreateSession(ctx context.Context, in modeltestsvc.CreateSessionInput) (*models.ModelTestSession, error) {
	f.createInput = in
	return f.createSession(ctx, in)
}

func (f *fakeModelTestService) GetSession(ctx context.Context, id int64) (*modeltestsvc.SessionDetail, error) {
	return f.getSession(ctx, id)
}

func (f *fakeModelTestService) ListSessions(ctx context.Context, filter opsdb.ModelTestSessionFilter) ([]models.ModelTestSession, int64, error) {
	f.listFilter = filter
	return f.listSessions(ctx, filter)
}

func (f *fakeModelTestService) CloneSession(ctx context.Context, id int64, actor audit.Actor) (*models.ModelTestSession, error) {
	f.cloneActor = actor
	return f.cloneSession(ctx, id, actor)
}

func (f *fakeModelTestService) RevealAPIKey(ctx context.Context, id int64, actor audit.Actor) (string, time.Time, error) {
	f.revealActor = actor
	return f.revealAPIKey(ctx, id, actor)
}

func (f *fakeModelTestService) RunLLM(ctx context.Context, in modeltestsvc.RunLLMInput) (*models.ModelTestStep, error) {
	if f.runLLM != nil {
		return f.runLLM(ctx, in)
	}
	return nil, nil
}

func (f *fakeModelTestService) UpdateStepJudgement(ctx context.Context, stepID int64, judgement, note string) error {
	if f.updateStepJudgement != nil {
		return f.updateStepJudgement(ctx, stepID, judgement, note)
	}
	return nil
}

func (f *fakeModelTestService) UpdateStepResult(ctx context.Context, sessionID int64, stepNo int, result, note string) error {
	if f.updateStepResult != nil {
		return f.updateStepResult(ctx, sessionID, stepNo, result, note)
	}
	return nil
}

func (f *fakeModelTestService) Finalize(ctx context.Context, in modeltestsvc.FinalizeInput) (*models.ModelTestSession, error) {
	if f.finalize != nil {
		return f.finalize(ctx, in)
	}
	return nil, nil
}

func (f *fakeModelTestService) GetQuestions(ctx context.Context) (*modeltestsvc.QuestionBank, error) {
	if f.getQuestions != nil {
		return f.getQuestions(ctx)
	}
	return nil, nil
}

func (f *fakeModelTestService) UpdateQuestions(ctx context.Context, qb modeltestsvc.QuestionBank, actor audit.Actor) error {
	if f.updateQuestions != nil {
		return f.updateQuestions(ctx, qb, actor)
	}
	return nil
}

func newSessionTestRouter(svc modeltestsvc.Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("id", 42)
		c.Next()
	})
	NewHandler(svc).Register(r.Group("/api/modeltest"))
	return r
}

// newSessionTestRouterWithUserID 用于覆盖未鉴权场景：id=0 时 actor 落到 user:0，
// service 层会回 "actor required"。
func newSessionTestRouterWithUserID(svc modeltestsvc.Service, userID int) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Next()
	})
	NewHandler(svc).Register(r.Group("/api/modeltest"))
	return r
}

func decodeSessionTestJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	return got
}

func TestCreateSession_ReturnsCreatedResponseAndActor(t *testing.T) {
	now := time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC)
	svc := &fakeModelTestService{
		createSession: func(_ context.Context, in modeltestsvc.CreateSessionInput) (*models.ModelTestSession, error) {
			require.Equal(t, "openai", in.ProviderType)
			require.Equal(t, "https://api.example.com", in.BaseURL)
			require.Equal(t, "sk-test", in.APIKey)
			require.Equal(t, "gpt-4o", in.Model)
			require.Equal(t, "smoke", in.Label)
			require.Equal(t, "ops-site:user:42", in.Actor.String())
			return &models.ModelTestSession{ID: 1001, APIKeyMasked: "sk-...test", CreatedAt: now}, nil
		},
	}
	router := newSessionTestRouter(svc)
	body := []byte(`{"provider_type":"openai","base_url":"https://api.example.com","api_key":"sk-test","model":"gpt-4o","label":"smoke"}`)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, float64(1001), got["session_id"])
	require.Equal(t, "sk-...test", got["api_key_masked"])
	require.Equal(t, now.Format(time.RFC3339), got["created_at"])
}

func TestListSessions_AppliesPaginationAndFilters(t *testing.T) {
	now := time.Date(2026, 6, 4, 11, 0, 0, 0, time.UTC)
	finalized := now.Add(time.Hour)
	svc := &fakeModelTestService{
		listSessions: func(_ context.Context, f opsdb.ModelTestSessionFilter) ([]models.ModelTestSession, int64, error) {
			require.Equal(t, "openai", f.ProviderType)
			require.Equal(t, "pass", f.FinalResult)
			require.Equal(t, "gpt", f.Keyword)
			require.Equal(t, 200, f.Limit)
			require.Equal(t, 200, f.Offset)
			require.NotNil(t, f.CreatedFrom)
			require.NotNil(t, f.CreatedTo)
			return []models.ModelTestSession{{
				ID: 7, ProviderType: "openai", BaseURL: "https://api.example.com",
				APIKeyMasked: "sk-...abcd", Model: "gpt-4o", Label: "case",
				Step1Result: "pass", Step2Result: "pass", Step3Result: "skip",
				FinalResult: "pass", CreatedBy: 42, CreatedAt: now, FinalizedAt: &finalized,
			}}, 101, nil
		},
	}
	router := newSessionTestRouter(svc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/modeltest/sessions?page=2&size=500&provider_type=openai&final_result=pass&q=gpt&created_from=2026-06-01T00:00:00Z&created_to=2026-06-05T00:00:00Z", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, float64(101), got["total"])
	require.Equal(t, float64(2), got["page"])
	require.Equal(t, float64(200), got["size"])
	items := got["items"].([]any)
	first := items[0].(map[string]any)
	require.Equal(t, "user:42", first["created_by_name"])
	require.Equal(t, finalized.Format(time.RFC3339), first["finalized_at"])
}

func TestGetSession_DoesNotLeakEncryptedAPIKey(t *testing.T) {
	now := time.Date(2026, 6, 4, 12, 0, 0, 0, time.UTC)
	svc := &fakeModelTestService{
		getSession: func(_ context.Context, id int64) (*modeltestsvc.SessionDetail, error) {
			require.Equal(t, int64(9), id)
			return &modeltestsvc.SessionDetail{
				Session: &models.ModelTestSession{
					ID: 9, ProviderType: "openai", BaseURL: "https://api.example.com",
					APIKeyEncrypted: "ciphertext", APIKeyMasked: "sk-...abcd", Model: "gpt-4o",
					Label: "case", Step1Result: "pass", Step2Result: "pending", Step3Result: "pending",
					FinalResult: "pending", CreatedBy: 42, CreatedAt: now, UpdatedAt: now,
				},
				Steps: []models.ModelTestStep{{ID: 1, SessionID: 9, StepNo: 1, Seq: 1, Prompt: "hello", Response: "world", StatusCode: 200, CreatedAt: now}},
			}, nil
		},
	}
	router := newSessionTestRouter(svc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/modeltest/sessions/9", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	require.NotContains(t, w.Body.String(), "APIKeyEncrypted")
	require.NotContains(t, w.Body.String(), "api_key_encrypted")
	require.NotContains(t, w.Body.String(), "ciphertext")
	got := decodeSessionTestJSON(t, w)
	session := got["session"].(map[string]any)
	require.Equal(t, "sk-...abcd", session["api_key_masked"])
	steps := got["steps"].([]any)
	require.Len(t, steps, 1)
}

func TestCloneSession_ReturnsCreatedSessionID(t *testing.T) {
	now := time.Date(2026, 6, 4, 13, 0, 0, 0, time.UTC)
	svc := &fakeModelTestService{
		cloneSession: func(_ context.Context, id int64, actor audit.Actor) (*models.ModelTestSession, error) {
			require.Equal(t, int64(9), id)
			require.Equal(t, "ops-site:user:42", actor.String())
			return &models.ModelTestSession{ID: 10, CreatedAt: now}, nil
		},
	}
	router := newSessionTestRouter(svc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/9/clone", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, float64(10), got["session_id"])
	require.Equal(t, now.Format(time.RFC3339), got["created_at"])
}

func TestRevealAPIKey_ReturnsPlainKeyAndTTL(t *testing.T) {
	validUntil := time.Date(2026, 6, 4, 14, 5, 0, 0, time.UTC)
	svc := &fakeModelTestService{
		revealAPIKey: func(_ context.Context, id int64, actor audit.Actor) (string, time.Time, error) {
			require.Equal(t, int64(9), id)
			require.Equal(t, "ops-site:user:42", actor.String())
			return "sk-plain", validUntil, nil
		},
	}
	router := newSessionTestRouter(svc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/9/api-key", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, "sk-plain", got["api_key"])
	require.Equal(t, validUntil.Format(time.RFC3339), got["valid_until"])
}

func TestSessionHandlers_MapErrors(t *testing.T) {
	svc := &fakeModelTestService{
		getSession: func(context.Context, int64) (*modeltestsvc.SessionDetail, error) {
			return nil, errors.New("record not found")
		},
	}
	router := newSessionTestRouter(svc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/modeltest/sessions/9", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusNotFound, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, "MODELTEST_SESSION_NOT_FOUND", got["code"])
}

func TestCreateSession_InvalidProviderType(t *testing.T) {
	svc := &fakeModelTestService{
		createSession: func(context.Context, modeltestsvc.CreateSessionInput) (*models.ModelTestSession, error) {
			return nil, errors.New("invalid provider_type: foo")
		},
	}
	router := newSessionTestRouter(svc)
	body := []byte(`{"provider_type":"foo","base_url":"https://api.example.com","api_key":"sk-test","model":"gpt-4o"}`)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, "invalid_request", got["code"])
}

func TestRevealAPIKey_Forbidden(t *testing.T) {
	svc := &fakeModelTestService{
		revealAPIKey: func(context.Context, int64, audit.Actor) (string, time.Time, error) {
			return "", time.Time{}, errors.New("forbidden: only creator can reveal api key")
		},
	}
	router := newSessionTestRouter(svc)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/9/api-key", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestCreateSession_NoActor(t *testing.T) {
	svc := &fakeModelTestService{
		createSession: func(_ context.Context, in modeltestsvc.CreateSessionInput) (*models.ModelTestSession, error) {
			// 模拟 service 层对 actor id=0 的拒绝路径。
			require.Equal(t, "ops-site:user:0", in.Actor.String())
			return nil, errors.New("actor required")
		},
	}
	router := newSessionTestRouterWithUserID(svc, 0)
	body := []byte(`{"provider_type":"openai","base_url":"https://api.example.com","api_key":"sk-test","model":"gpt-4o"}`)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusUnauthorized, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, "unauthorized", got["code"])
}
