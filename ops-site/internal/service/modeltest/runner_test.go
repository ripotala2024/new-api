package modeltest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/modeltestclient"
)

func newRunLLMTestSvc(t *testing.T, srv *httptest.Server) (svc Service, actor audit.Actor, sid int64, sessRepo *opsdb.ModelTestSessionRepo, a *fakeAuditor) {
	t.Helper()
	svc, sessRepo, a, _ = newSvc(t)
	si := svc.(*serviceImpl)
	si.d.Client = modeltestclient.NewWithHTTPClient(srv.Client())

	actor = audit.UserActor(1)
	created, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai",
		BaseURL:      srv.URL,
		APIKey:       "K-PLAIN",
		Model:        "m",
		Actor:        actor,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return svc, actor, created.ID, sessRepo, a
}

func TestRunLLM_PassesDecryptedKeyAndPersistsStep(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	svc, actor, sid, _, _ := newRunLLMTestSvc(t, srv)
	step, err := svc.RunLLM(context.Background(), RunLLMInput{
		SessionID: sid,
		StepNo:    1,
		Seq:       1,
		Prompt:    "hi",
		Actor:     actor,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if gotAuth != "Bearer K-PLAIN" {
		t.Fatalf("decrypted key not passed, got %q", gotAuth)
	}
	if step.ID == 0 || step.StatusCode != http.StatusOK || step.Response != "ok" || step.Judgement != "pending" {
		t.Fatalf("step persist mismatch: %+v", step)
	}

	detail, err := svc.GetSession(context.Background(), sid)
	if err != nil {
		t.Fatalf("get session detail: %v", err)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].ID != step.ID {
		t.Fatalf("persisted steps mismatch: %+v", detail.Steps)
	}
}

func TestRunLLM_RejectsStep3(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("upstream should not be called")
	}))
	defer srv.Close()

	svc, actor, sid, _, _ := newRunLLMTestSvc(t, srv)
	_, err := svc.RunLLM(context.Background(), RunLLMInput{
		SessionID: sid,
		StepNo:    3,
		Seq:       1,
		Prompt:    "x",
		Actor:     actor,
	})
	if err == nil || !strings.Contains(err.Error(), "step_no") {
		t.Fatalf("expect step_no error, got %v", err)
	}
}

func TestRunLLM_ConcurrencyLimit(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	svc, actor, sid, _, _ := newRunLLMTestSvc(t, srv)
	si := svc.(*serviceImpl)
	si.d.Concurrency = 1

	release, err := si.acquireSlot(sid)
	if err != nil {
		t.Fatalf("pre-acquire slot: %v", err)
	}
	defer release()

	_, err = svc.RunLLM(context.Background(), RunLLMInput{
		SessionID: sid,
		StepNo:    1,
		Seq:       99,
		Prompt:    "x",
		Actor:     actor,
	})
	if err != ErrConcurrencyLimit {
		t.Fatalf("expect ErrConcurrencyLimit, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("upstream should not be called when slot is full")
	}
}

func TestUpdateStepJudgement_ValidatesAndPersists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	svc, actor, sid, _, _ := newRunLLMTestSvc(t, srv)
	step, err := svc.RunLLM(context.Background(), RunLLMInput{
		SessionID: sid,
		StepNo:    2,
		Seq:       1,
		Prompt:    "judge me",
		Actor:     actor,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if err := svc.UpdateStepJudgement(context.Background(), step.ID, "pass", "looks good"); err != nil {
		t.Fatalf("update judgement: %v", err)
	}

	detail, err := svc.GetSession(context.Background(), sid)
	if err != nil {
		t.Fatalf("get session detail: %v", err)
	}
	if detail.Steps[0].Judgement != "pass" || detail.Steps[0].JudgeNote != "looks good" {
		t.Fatalf("judgement not persisted: %+v", detail.Steps[0])
	}

	err = svc.UpdateStepJudgement(context.Background(), step.ID, "maybe", "")
	if err == nil || !strings.Contains(err.Error(), "invalid judgement") {
		t.Fatalf("expect invalid judgement error, got %v", err)
	}
}

// TestRunLLM_WritesAudit 验证传入 Actor 时 RunLLM 在成功落 step 后会写入一条审计。
func TestRunLLM_WritesAudit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	svc, actor, sid, _, a := newRunLLMTestSvc(t, srv)
	createCount := len(a.entries)

	step, err := svc.RunLLM(context.Background(), RunLLMInput{
		SessionID:  sid,
		StepNo:     1,
		Seq:        7,
		QuestionID: "q-001",
		Prompt:     "hi",
		Actor:      actor,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(a.entries) != createCount+1 {
		t.Fatalf("expect 1 new audit entry, got %d (total %d)", len(a.entries)-createCount, len(a.entries))
	}
	last := a.entries[len(a.entries)-1]
	if last.action != "modeltest_session.run_llm" {
		t.Fatalf("audit action mismatch: %s", last.action)
	}
	if last.objectType != "model_test_session" || last.objectID != fmt.Sprintf("%d", sid) {
		t.Fatalf("audit object mismatch: type=%s id=%s want_id=%d", last.objectType, last.objectID, sid)
	}
	if last.actor != actor.String() {
		t.Fatalf("audit actor mismatch: %s vs %s", last.actor, actor.String())
	}
	// after 中应包含 step_id / step_no / seq / question_id / status_code
	for _, sub := range []string{
		fmt.Sprintf("\"step_id\":%d", step.ID),
		"\"step_no\":1",
		"\"seq\":7",
		"\"question_id\":\"q-001\"",
		"\"status_code\":200",
	} {
		if !strings.Contains(last.afterJSON, sub) {
			t.Fatalf("audit afterJSON missing %s: %s", sub, last.afterJSON)
		}
	}
}

// TestRunLLM_NilActorSkipsAudit 验证 Actor 为 nil 时 RunLLM 不会 panic 且不写审计。
func TestRunLLM_NilActorSkipsAudit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	svc, _, sid, _, a := newRunLLMTestSvc(t, srv)
	createCount := len(a.entries)

	step, err := svc.RunLLM(context.Background(), RunLLMInput{
		SessionID: sid,
		StepNo:    1,
		Seq:       1,
		Prompt:    "hi",
		// Actor: nil（兜底分支）
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if step.ID == 0 {
		t.Fatalf("step not persisted")
	}
	if len(a.entries) != createCount {
		t.Fatalf("expect no new audit entry for nil actor, got %d", len(a.entries)-createCount)
	}
}
