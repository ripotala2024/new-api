package modeltest

import (
	"context"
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
	MasterKey   []byte // OPS_SITE_SECRET_KEY 解码后的 32 字节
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

