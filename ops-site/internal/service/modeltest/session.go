package modeltest

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	common "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/modeltestclient"
)

const revealTTL = 5 * time.Minute

var validProviders = map[string]bool{
	modeltestclient.ProviderOpenAI:           true,
	modeltestclient.ProviderOpenAICompatible: true,
	modeltestclient.ProviderClaude:           true,
	modeltestclient.ProviderGemini:           true,
}

type CreateSessionInput struct {
	ProviderType string
	BaseURL      string
	APIKey       string
	Model        string
	Label        string
	Actor        audit.Actor
}

type SessionDetail struct {
	Session *models.ModelTestSession
	Steps   []models.ModelTestStep
}

func (s *serviceImpl) CreateSession(ctx context.Context, in CreateSessionInput) (*models.ModelTestSession, error) {
	if err := validateCreateSession(in); err != nil {
		return nil, err
	}

	cipher, err := secret.EncryptWithMaster(s.d.MasterKey, in.APIKey)
	if err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	masked := maskAPIKey(in.APIKey)
	now := time.Now().UTC()
	row := &models.ModelTestSession{
		ProviderType:    in.ProviderType,
		BaseURL:         in.BaseURL,
		APIKeyEncrypted: cipher,
		APIKeyMasked:    masked,
		Model:           in.Model,
		Label:           in.Label,
		Step1Result:     "pending",
		Step2Result:     "pending",
		Step3Result:     "pending",
		FinalResult:     "pending",
		CreatedBy:       actorUserID(in.Actor),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.d.SessionRepo.Insert(ctx, row); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, in.Actor, "modeltest_session.create", row.ID, nil, map[string]any{
		"base_url":      in.BaseURL,
		"masked_key":    masked,
		"model":         in.Model,
		"provider_type": in.ProviderType,
	}, nil); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *serviceImpl) GetSession(ctx context.Context, id int64) (*SessionDetail, error) {
	row, err := s.d.SessionRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	steps, err := s.d.StepRepo.ListBySession(ctx, id)
	if err != nil {
		return nil, err
	}
	return &SessionDetail{Session: row, Steps: steps}, nil
}

func (s *serviceImpl) ListSessions(ctx context.Context, f opsdb.ModelTestSessionFilter) ([]models.ModelTestSession, int64, error) {
	return s.d.SessionRepo.List(ctx, f)
}

func (s *serviceImpl) CloneSession(ctx context.Context, id int64, actor audit.Actor) (*models.ModelTestSession, error) {
	if actor == nil {
		return nil, errors.New("actor required")
	}
	parent, err := s.d.SessionRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	clone := &models.ModelTestSession{
		ProviderType:    parent.ProviderType,
		BaseURL:         parent.BaseURL,
		APIKeyEncrypted: parent.APIKeyEncrypted,
		APIKeyMasked:    parent.APIKeyMasked,
		Model:           parent.Model,
		Label:           parent.Label,
		Step1Result:     "pending",
		Step2Result:     "pending",
		Step3Result:     "pending",
		FinalResult:     "pending",
		CreatedBy:       actorUserID(actor),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.d.SessionRepo.Insert(ctx, clone); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, actor, "modeltest_session.clone", clone.ID, nil, nil, map[string]any{
		"parent_id": parent.ID,
	}); err != nil {
		return nil, err
	}
	return clone, nil
}

func (s *serviceImpl) RevealAPIKey(ctx context.Context, id int64, actor audit.Actor) (string, time.Time, error) {
	if actor == nil {
		return "", time.Time{}, errors.New("actor required")
	}
	row, err := s.d.SessionRepo.GetByID(ctx, id)
	if err != nil {
		return "", time.Time{}, err
	}
	if row.CreatedBy != actorUserID(actor) {
		return "", time.Time{}, errors.New("forbidden: only creator can reveal api key")
	}
	plain, err := secret.DecryptWithMaster(s.d.MasterKey, row.APIKeyEncrypted)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("decrypt: %w", err)
	}
	if err := s.writeAudit(ctx, actor, "modeltest_session.reveal", row.ID, nil, nil, nil); err != nil {
		return "", time.Time{}, err
	}
	return plain, time.Now().UTC().Add(revealTTL), nil
}

func validateCreateSession(in CreateSessionInput) error {
	if in.Actor == nil {
		return errors.New("actor required")
	}
	if !validProviders[in.ProviderType] {
		return fmt.Errorf("invalid provider_type: %s", in.ProviderType)
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("invalid base_url: must be http(s)")
	}
	if strings.TrimSpace(in.APIKey) == "" {
		return errors.New("api_key required")
	}
	if strings.TrimSpace(in.Model) == "" {
		return errors.New("model required")
	}
	if len(in.Label) > 200 {
		return errors.New("label too long")
	}
	return nil
}

func (s *serviceImpl) writeAudit(ctx context.Context, actor audit.Actor, action string, objectID int64, before, after any, auditContext map[string]any) error {
	if s.d.Auditor == nil {
		return nil
	}
	beforeJSON, err := marshalAuditPayload(before)
	if err != nil {
		return err
	}
	afterJSON, err := marshalAuditPayload(after)
	if err != nil {
		return err
	}
	contextJSON, err := marshalAuditPayload(auditContext)
	if err != nil {
		return err
	}
	return s.d.Auditor.Write(ctx, actor.String(), action, "model_test_session", fmt.Sprintf("%d", objectID), beforeJSON, afterJSON, contextJSON)
}

func marshalAuditPayload(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	b, err := common.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("marshal audit payload: %w", err)
	}
	return string(b), nil
}

func actorUserID(actor audit.Actor) int64 {
	if actor == nil {
		return 0
	}
	const prefix = "ops-site:user:"
	if !strings.HasPrefix(actor.String(), prefix) {
		return 0
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(actor.String(), prefix), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func maskAPIKey(k string) string {
	if len(k) <= 12 {
		return strings.Repeat("*", len(k))
	}
	prefix := ""
	tail := k[len(k)-4:]
	if i := strings.Index(k, "-"); i >= 0 && i <= 5 {
		prefix = k[:i+1]
	}
	return prefix + "..." + tail
}
