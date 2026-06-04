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
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/stretchr/testify/require"
)

// ---- RunLLM ----------------------------------------------------------------

func TestRunLLM_Success(t *testing.T) {
	now := time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC)
	_ = now
	svc := &fakeModelTestService{
		runLLM: func(_ context.Context, in modeltestsvc.RunLLMInput) (*models.ModelTestStep, error) {
			require.Equal(t, int64(7), in.SessionID)
			require.Equal(t, 1, in.StepNo)
			require.Equal(t, 1, in.Seq)
			require.Equal(t, "q-001", in.QuestionID)
			require.Equal(t, "Hello", in.Prompt)
			require.Equal(t, "ops-site:user:42", in.Actor.String())
			return &models.ModelTestStep{
				ID: 101, StatusCode: 200, LatencyMs: 312, Response: "World",
			}, nil
		},
	}
	body := []byte(`{"step_no":1,"seq":1,"question_id":"q-001","prompt":"Hello"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/7/run-llm", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, float64(101), got["step_id"])
	require.Equal(t, float64(200), got["status_code"])
	require.Equal(t, float64(312), got["latency_ms"])
	require.Equal(t, "World", got["response"])
}

func TestRunLLM_InvalidSessionID(t *testing.T) {
	svc := &fakeModelTestService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/notanid/run-llm",
		bytes.NewReader([]byte(`{"step_no":1,"seq":1,"prompt":"hi"}`)))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_INVALID_ID", got["code"])
}

func TestRunLLM_InvalidBody(t *testing.T) {
	svc := &fakeModelTestService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/7/run-llm",
		bytes.NewReader([]byte(`not-json`)))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_INVALID_BODY", got["code"])
}

func TestRunLLM_ConcurrencyLimit(t *testing.T) {
	svc := &fakeModelTestService{
		runLLM: func(_ context.Context, in modeltestsvc.RunLLMInput) (*models.ModelTestStep, error) {
			return nil, modeltestsvc.ErrConcurrencyLimit
		},
	}
	body := []byte(`{"step_no":1,"seq":1,"prompt":"hi"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/modeltest/sessions/7/run-llm", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusTooManyRequests, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_CONCURRENCY_LIMIT", got["code"])
}

// ---- UpdateJudgement -------------------------------------------------------

func TestUpdateJudgement_Success(t *testing.T) {
	svc := &fakeModelTestService{
		updateStepJudgement: func(_ context.Context, stepID int64, judgement, note string) error {
			require.Equal(t, int64(55), stepID)
			require.Equal(t, "pass", judgement)
			require.Equal(t, "looks good", note)
			return nil
		},
	}
	body := []byte(`{"judgement":"pass","judge_note":"looks good"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/steps/55", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, float64(55), got["step_id"])
	require.Equal(t, "pass", got["judgement"])
}

func TestUpdateJudgement_InvalidStepID(t *testing.T) {
	svc := &fakeModelTestService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/steps/bad",
		bytes.NewReader([]byte(`{"judgement":"pass"}`)))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_INVALID_ID", got["code"])
}

func TestUpdateJudgement_StepNotFound(t *testing.T) {
	svc := &fakeModelTestService{
		updateStepJudgement: func(_ context.Context, stepID int64, judgement, note string) error {
			return errors.New("step not found")
		},
	}
	body := []byte(`{"judgement":"fail"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/steps/99", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusNotFound, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_STEP_NOT_FOUND", got["code"])
}

// ---- UpdateStepResult ------------------------------------------------------

func TestUpdateStepResult_Success(t *testing.T) {
	svc := &fakeModelTestService{
		updateStepResult: func(_ context.Context, sessionID int64, stepNo int, result, note string) error {
			require.Equal(t, int64(7), sessionID)
			require.Equal(t, 1, stepNo)
			require.Equal(t, "pass", result)
			require.Equal(t, "ok", note)
			return nil
		},
	}
	body := []byte(`{"step_no":1,"result":"pass","note":"ok"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/7/step-result", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, float64(1), got["step_no"])
	require.Equal(t, "pass", got["result"])
}

func TestUpdateStepResult_ServiceError(t *testing.T) {
	svc := &fakeModelTestService{
		updateStepResult: func(_ context.Context, sessionID int64, stepNo int, result, note string) error {
			return errors.New("invalid result: must be pass|fail|skip|pending")
		},
	}
	body := []byte(`{"step_no":1,"result":"bad"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/7/step-result", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	// writeServiceError 会落到 500 default（没有 "step not found" / "record not found" 命中）
	require.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestUpdateStepResult_SessionNotFound(t *testing.T) {
	svc := &fakeModelTestService{
		updateStepResult: func(_ context.Context, sessionID int64, stepNo int, result, note string) error {
			return errors.New("record not found")
		},
	}
	body := []byte(`{"step_no":1,"result":"pass"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/999/step-result", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusNotFound, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_SESSION_NOT_FOUND", got["code"])
}

// ---- Finalize --------------------------------------------------------------

func TestFinalize_Success(t *testing.T) {
	finAt := time.Date(2026, 6, 4, 15, 0, 0, 0, time.UTC)
	createdAt := time.Date(2026, 6, 4, 10, 0, 0, 0, time.UTC)
	svc := &fakeModelTestService{
		finalize: func(_ context.Context, in modeltestsvc.FinalizeInput) (*models.ModelTestSession, error) {
			require.Equal(t, int64(7), in.SessionID)
			require.Equal(t, "manual", in.FinalMode)
			require.Equal(t, "pass", in.FinalResult)
			require.Equal(t, "all good", in.FinalNote)
			require.Equal(t, "ops-site:user:42", in.Actor.String())
			return &models.ModelTestSession{
				ID:           7,
				ProviderType: "openai",
				BaseURL:      "https://api.example.com",
				APIKeyMasked: "sk-...test",
				Model:        "gpt-4o",
				Label:        "smoke",
				Step1Result:  "pass",
				Step2Result:  "pass",
				Step3Result:  "pass",
				FinalResult:  "pass",
				FinalMode:    "manual",
				FinalNote:    "all good",
				CreatedBy:    42,
				CreatedAt:    createdAt,
				UpdatedAt:    finAt,
				FinalizedAt:  &finAt,
			}, nil
		},
	}
	body := []byte(`{"final_mode":"manual","final_result":"pass","final_note":"all good"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/7/final", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	// 完整 SessionResponse：核心字段
	require.Equal(t, float64(7), got["id"])
	require.Equal(t, "pass", got["final_result"])
	require.Equal(t, "manual", got["final_mode"])
	require.Equal(t, "all good", got["final_note"])
	require.Equal(t, finAt.UTC().Format(time.RFC3339), got["finalized_at"])
	// 验证非 final_* 字段也透传（确保用的是 mapSessionToResponse 而不是手搓）
	require.Equal(t, "openai", got["provider_type"])
	require.Equal(t, "https://api.example.com", got["base_url"])
	require.Equal(t, "sk-...test", got["api_key_masked"])
	require.Equal(t, "gpt-4o", got["model"])
	require.Equal(t, "smoke", got["label"])
	require.Equal(t, "user:42", got["created_by_name"])
	require.Equal(t, createdAt.UTC().Format(time.RFC3339), got["created_at"])
}

func TestFinalize_FinalizedAtNil(t *testing.T) {
	// auto 模式下 FinalizedAt 可能为 nil（session 尚未完成）
	svc := &fakeModelTestService{
		finalize: func(_ context.Context, in modeltestsvc.FinalizeInput) (*models.ModelTestSession, error) {
			return &models.ModelTestSession{
				ID:           3,
				ProviderType: "openai",
				FinalResult:  "pending",
				FinalizedAt:  nil,
			}, nil
		},
	}
	body := []byte(`{"final_mode":"auto"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/3/final", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, float64(3), got["id"])
	require.Equal(t, "pending", got["final_result"])
	// FinalizedAt nil 时字段被 omitempty 省略
	_, hasFinalized := got["finalized_at"]
	require.False(t, hasFinalized, "finalized_at should be omitted when nil")
}

func TestFinalize_SessionNotFound(t *testing.T) {
	svc := &fakeModelTestService{
		finalize: func(_ context.Context, in modeltestsvc.FinalizeInput) (*models.ModelTestSession, error) {
			return nil, errors.New("record not found")
		},
	}
	body := []byte(`{"final_mode":"auto"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/404/final", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusNotFound, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_SESSION_NOT_FOUND", got["code"])
}

func TestFinalize_InvalidBody(t *testing.T) {
	svc := &fakeModelTestService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/modeltest/sessions/7/final",
		bytes.NewReader([]byte(`not-json`)))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var got map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "MODELTEST_INVALID_BODY", got["code"])
}
