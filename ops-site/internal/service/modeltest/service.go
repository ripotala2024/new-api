package modeltest

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/modeltestclient"
)

// Service 模型测试业务服务（Story 5.1）。
// 所有具体方法在 session.go / runner.go / report.go / question.go 各自实现。
type Service interface {
	CreateSession(ctx context.Context, in CreateSessionInput) (*models.ModelTestSession, error)
	GetSession(ctx context.Context, id int64) (*SessionDetail, error)
	ListSessions(ctx context.Context, f opsdb.ModelTestSessionFilter) (items []models.ModelTestSession, total int64, err error)
	CloneSession(ctx context.Context, id int64, actor audit.Actor) (*models.ModelTestSession, error)
	RevealAPIKey(ctx context.Context, id int64, actor audit.Actor) (string, time.Time, error)
	RunLLM(ctx context.Context, in RunLLMInput) (*models.ModelTestStep, error)
	UpdateStepJudgement(ctx context.Context, stepID int64, judgement, note string) error
	UpdateStepResult(ctx context.Context, sessionID int64, stepNo int, result, note string) error
	Finalize(ctx context.Context, in FinalizeInput) (*models.ModelTestSession, error)

	GetQuestions(ctx context.Context) (*QuestionBank, error)
	UpdateQuestions(ctx context.Context, qb QuestionBank, actor audit.Actor) error
}

// Deps 依赖容器：所有依赖注入便于测试。
type Deps struct {
	SessionRepo *opsdb.ModelTestSessionRepo
	StepRepo    *opsdb.ModelTestStepRepo
	ConfigRepo  *opsdb.SystemConfigRepo
	Auditor     audit.Auditor
	Client      modeltestclient.Client
	MasterKey   []byte        // OPS_SITE_SECRET_KEY 解码后的 32 字节
	Timeout     time.Duration
	Concurrency int
}

type serviceImpl struct {
	d        Deps
	semapool sync.Map // sessionID -> chan struct{}，runner 并发限流
}

func New(d Deps) Service {
	if d.Timeout <= 0 {
		d.Timeout = 30 * time.Second
	}
	if d.Concurrency <= 0 {
		d.Concurrency = 2
	}
	return &serviceImpl{d: d}
}

// ---- 占位类型，C2/C3/C4/C5 会重新声明并扩展 ----

// CreateSessionInput C2 会扩展
type CreateSessionInput struct {
	ProviderType string
	BaseURL      string
	APIKey       string
	Model        string
	Label        string
	Actor        audit.Actor
}

// SessionDetail C2 会扩展（session + steps + question_id 元信息）
type SessionDetail struct {
	Session *models.ModelTestSession
	Steps   []models.ModelTestStep
}

// RunLLMInput C3 会扩展
type RunLLMInput struct {
	SessionID  int64
	StepNo     int
	Seq        int
	QuestionID string
	Prompt     string
	Actor      audit.Actor
}

// FinalizeInput C4 会扩展
type FinalizeInput struct {
	SessionID   int64
	FinalMode   string
	FinalResult string
	FinalNote   string
	Actor       audit.Actor
}

// QuestionBank C5 会扩展
type QuestionBank struct {
	Items []QuestionItem
}

// QuestionItem C5 会扩展
type QuestionItem struct {
	ID     string
	Step   int
	Prompt string
}

// ---- C1 占位实现（C2/C3/C4/C5 会替换）----
// 这些占位让 service.go commit 可独立编译，避免半成品。

var errNotImpl = errors.New("not implemented (C1 stub)")

func (s *serviceImpl) CreateSession(ctx context.Context, in CreateSessionInput) (*models.ModelTestSession, error) {
	return nil, errNotImpl
}
func (s *serviceImpl) GetSession(ctx context.Context, id int64) (*SessionDetail, error) {
	return nil, errNotImpl
}
func (s *serviceImpl) ListSessions(ctx context.Context, f opsdb.ModelTestSessionFilter) ([]models.ModelTestSession, int64, error) {
	return nil, 0, errNotImpl
}
func (s *serviceImpl) CloneSession(ctx context.Context, id int64, actor audit.Actor) (*models.ModelTestSession, error) {
	return nil, errNotImpl
}
func (s *serviceImpl) RevealAPIKey(ctx context.Context, id int64, actor audit.Actor) (string, time.Time, error) {
	return "", time.Time{}, errNotImpl
}
func (s *serviceImpl) RunLLM(ctx context.Context, in RunLLMInput) (*models.ModelTestStep, error) {
	return nil, errNotImpl
}
func (s *serviceImpl) UpdateStepJudgement(ctx context.Context, stepID int64, judgement, note string) error {
	return errNotImpl
}
func (s *serviceImpl) UpdateStepResult(ctx context.Context, sessionID int64, stepNo int, result, note string) error {
	return errNotImpl
}
func (s *serviceImpl) Finalize(ctx context.Context, in FinalizeInput) (*models.ModelTestSession, error) {
	return nil, errNotImpl
}
func (s *serviceImpl) GetQuestions(ctx context.Context) (*QuestionBank, error) {
	return nil, errNotImpl
}
func (s *serviceImpl) UpdateQuestions(ctx context.Context, qb QuestionBank, actor audit.Actor) error {
	return errNotImpl
}
