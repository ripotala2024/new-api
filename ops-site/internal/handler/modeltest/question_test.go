package modeltest

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/stretchr/testify/require"
)

func TestGetQuestions_Success(t *testing.T) {
	svc := &fakeModelTestService{
		getQuestions: func(context.Context) (*modeltestsvc.QuestionBank, error) {
			return &modeltestsvc.QuestionBank{
				Step1Identity:      []modeltestsvc.Question{{ID: "s1-q1", Prompt: "Who are you?"}},
				Step2Intelligence:  []modeltestsvc.Question{{ID: "s2-q1", Category: "math", Prompt: "1+1?"}},
				Step3OutputControl: []modeltestsvc.Question{{ID: "s3-q1", Prompt: "Output JSON only."}},
			}, nil
		},
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/modeltest/questions", nil)
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got QuestionBankResponse
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, []QuestionItem{{ID: "s1-q1", Prompt: "Who are you?"}}, got.Step1Identity)
	require.Equal(t, []QuestionItem{{ID: "s2-q1", Category: "math", Prompt: "1+1?"}}, got.Step2Intelligence)
	require.Equal(t, []QuestionItem{{ID: "s3-q1", Prompt: "Output JSON only."}}, got.Step3OutputControl)
}

func TestUpdateQuestions_Success(t *testing.T) {
	svc := &fakeModelTestService{
		updateQuestions: func(_ context.Context, qb modeltestsvc.QuestionBank, actor audit.Actor) error {
			require.Equal(t, "ops-site:user:42", actor.String())
			require.Equal(t, []modeltestsvc.Question{{ID: "s1-q1", Prompt: "Who are you?"}}, qb.Step1Identity)
			require.Equal(t, []modeltestsvc.Question{{ID: "s2-q1", Category: "logic", Prompt: "A implies B?"}}, qb.Step2Intelligence)
			require.Equal(t, []modeltestsvc.Question{{ID: "s3-q1", Prompt: "Return YAML."}}, qb.Step3OutputControl)
			return nil
		},
		getQuestions: func(context.Context) (*modeltestsvc.QuestionBank, error) {
			return &modeltestsvc.QuestionBank{
				Step1Identity:      []modeltestsvc.Question{{ID: "s1-q1", Prompt: "Who are you?"}},
				Step2Intelligence:  []modeltestsvc.Question{{ID: "s2-q1", Category: "logic", Prompt: "A implies B?"}},
				Step3OutputControl: []modeltestsvc.Question{{ID: "s3-q1", Prompt: "Return YAML."}},
			}, nil
		},
	}
	body := []byte(`{"step1_identity":[{"id":"s1-q1","prompt":"Who are you?"}],"step2_intelligence":[{"id":"s2-q1","category":"logic","prompt":"A implies B?"}],"step3_output_control":[{"id":"s3-q1","prompt":"Return YAML."}]}`)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/modeltest/questions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got QuestionBankResponse
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, "logic", got.Step2Intelligence[0].Category)
	require.Equal(t, "Return YAML.", got.Step3OutputControl[0].Prompt)
}

func TestUpdateQuestions_InvalidBody(t *testing.T) {
	svc := &fakeModelTestService{}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/modeltest/questions", bytes.NewReader([]byte(`not-json`)))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, "MODELTEST_INVALID_BODY", got["code"])
}

func TestUpdateQuestions_ValidationError(t *testing.T) {
	svc := &fakeModelTestService{
		updateQuestions: func(context.Context, modeltestsvc.QuestionBank, audit.Actor) error {
			return errors.New("step2_intelligence: category required for id=s2-q1")
		},
	}
	body := []byte(`{"step2_intelligence":[{"id":"s2-q1","prompt":"missing category"}]}`)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/modeltest/questions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newSessionTestRouter(svc).ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	got := decodeSessionTestJSON(t, w)
	require.Equal(t, "MODELTEST_QUESTION_INVALID", got["code"])
}
