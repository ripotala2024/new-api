package modeltest

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// newSvcWithCfg 与 newSvc 行为一致，但额外返回底层 SystemConfigRepo
// 供需要直接读写 system_config 的题库测试使用。
func newSvcWithCfg(t *testing.T) (Service, *opsdb.SystemConfigRepo, *fakeAuditor) {
	t.Helper()
	db := newSvcTestDB(t)
	if err := db.AutoMigrate(&models.ModelTestSession{}, &models.ModelTestStep{}, &opsdb.SystemConfig{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	a := &fakeAuditor{}
	master := bytes.Repeat([]byte{0x01}, 32)
	cfg := opsdb.NewSystemConfigRepo(db)
	svc := New(Deps{
		SessionRepo: opsdb.NewModelTestSessionRepo(db),
		StepRepo:    opsdb.NewModelTestStepRepo(db),
		ConfigRepo:  cfg,
		Auditor:     a,
		MasterKey:   master,
		Timeout:     time.Second,
		Concurrency: 2,
	})
	return svc, cfg, a
}

func TestGetQuestions_FallbackToDefault(t *testing.T) {
	// 空库：GetQuestions 应回退到 DefaultQuestions
	svc, _, _, _ := newSvc(t)
	qb, err := svc.GetQuestions(context.Background())
	if err != nil {
		t.Fatalf("GetQuestions: %v", err)
	}
	if len(qb.Step1Identity) == 0 {
		t.Fatal("expect default step1_identity seeded, got empty")
	}
	if len(qb.Step2Intelligence) == 0 {
		t.Fatal("expect default step2_intelligence seeded, got empty")
	}
}

func TestUpdateQuestions_RejectsDuplicateIDs(t *testing.T) {
	svc, _, _, _ := newSvc(t)
	bad := QuestionBank{
		Step1Identity: []Question{
			{ID: "x", Prompt: "p1"},
			{ID: "x", Prompt: "p2"}, // 重复 ID
		},
	}
	err := svc.UpdateQuestions(context.Background(), bad, audit.UserActor(1))
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expect duplicate error, got %v", err)
	}
}

func TestUpdateQuestions_RejectsEmptyPrompt(t *testing.T) {
	svc, _, _, _ := newSvc(t)
	bad := QuestionBank{
		Step1Identity: []Question{{ID: "x", Prompt: ""}},
	}
	err := svc.UpdateQuestions(context.Background(), bad, audit.UserActor(1))
	if err == nil {
		t.Fatal("expect empty prompt error, got nil")
	}
}

func TestUpdateQuestions_RejectsInvalidCategory(t *testing.T) {
	svc, _, _, _ := newSvc(t)
	bad := QuestionBank{
		Step2Intelligence: []Question{{ID: "x", Category: "nope", Prompt: "p"}},
	}
	err := svc.UpdateQuestions(context.Background(), bad, audit.UserActor(1))
	if err == nil {
		t.Fatal("expect category error, got nil")
	}
}

func TestUpdateQuestions_AuditsChange(t *testing.T) {
	svc, _, a, _ := newSvc(t)
	good := QuestionBank{
		Step1Identity:     []Question{{ID: "i1", Prompt: "p1"}},
		Step2Intelligence: []Question{{ID: "q1", Category: "math", Prompt: "1+1?"}},
	}
	if err := svc.UpdateQuestions(context.Background(), good, audit.UserActor(1)); err != nil {
		t.Fatalf("UpdateQuestions: %v", err)
	}
	if len(a.entries) == 0 {
		t.Fatal("expect audit entry, got none")
	}
	last := a.entries[len(a.entries)-1]
	if last.action != "modeltest_questions.update" {
		t.Fatalf("audit action: got %q, want %q", last.action, "modeltest_questions.update")
	}
}

func TestGetQuestions_ReturnsPersisted(t *testing.T) {
	// 写入 → 再读，应读到写入值，不走默认
	svc, _, _, _ := newSvc(t)
	want := QuestionBank{
		Step1Identity:     []Question{{ID: "a1", Prompt: "who are you?"}},
		Step2Intelligence: []Question{{ID: "b1", Category: "logic", Prompt: "solve it"}},
	}
	if err := svc.UpdateQuestions(context.Background(), want, audit.UserActor(1)); err != nil {
		t.Fatalf("UpdateQuestions: %v", err)
	}
	got, err := svc.GetQuestions(context.Background())
	if err != nil {
		t.Fatalf("GetQuestions: %v", err)
	}
	if len(got.Step1Identity) != 1 || got.Step1Identity[0].ID != "a1" {
		t.Fatalf("persisted step1_identity not returned: %+v", got.Step1Identity)
	}
}

func TestDefaultQuestions_HasStep3(t *testing.T) {
	// 默认题库每个 step 至少 3 题
	if got := len(DefaultQuestions.Step1Identity); got < 3 {
		t.Fatalf("step1_identity: want >=3, got %d", got)
	}
	if got := len(DefaultQuestions.Step2Intelligence); got < 3 {
		t.Fatalf("step2_intelligence: want >=3, got %d", got)
	}
	if got := len(DefaultQuestions.Step3OutputControl); got < 3 {
		t.Fatalf("step3_output_control: want >=3, got %d", got)
	}
}

func TestGetQuestions_ReSeedsOnCorruptJSON(t *testing.T) {
	// system_config 中存放损坏 JSON 时，GetQuestions 应：
	//  1. 返回内置默认题库
	//  2. 把默认值写回 system_config，覆盖损坏值
	svc, cfg, _ := newSvcWithCfg(t)
	ctx := context.Background()

	// 直接埋一个损坏的 JSON
	if err := cfg.SetValue(ctx, questionsConfigKey, "{invalid", "system"); err != nil {
		t.Fatalf("seed corrupt: %v", err)
	}

	got, err := svc.GetQuestions(ctx)
	if err != nil {
		t.Fatalf("GetQuestions: %v", err)
	}
	if len(got.Step1Identity) != len(DefaultQuestions.Step1Identity) ||
		len(got.Step3OutputControl) != len(DefaultQuestions.Step3OutputControl) {
		t.Fatalf("expect default returned, got: %+v", got)
	}

	// 损坏值应已被默认值覆盖：再次 GetValue 必须能反序列化为 QuestionBank
	raw, err := cfg.GetValue(ctx, questionsConfigKey)
	if err != nil {
		t.Fatalf("GetValue after re-seed: %v", err)
	}
	if raw == "" || raw == "{invalid" {
		t.Fatalf("expect corrupt value to be overwritten, got %q", raw)
	}
	var qb QuestionBank
	if err := common.UnmarshalJsonStr(raw, &qb); err != nil {
		t.Fatalf("re-seeded value is not valid JSON: %v (raw=%s)", err, raw)
	}
	if len(qb.Step3OutputControl) < 3 {
		t.Fatalf("re-seeded value missing step3, got: %+v", qb)
	}
}
