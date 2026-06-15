package modeltest

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type auditCall struct {
	actor       string
	action      string
	objectType  string
	objectID    string
	beforeJSON  string
	afterJSON   string
	contextJSON string
}

type fakeAuditor struct {
	entries []auditCall
}

func (f *fakeAuditor) Write(ctx context.Context, actor, action, objectType, objectID, beforeJSON, afterJSON, contextJSON string) error {
	f.entries = append(f.entries, auditCall{
		actor:       actor,
		action:      action,
		objectType:  objectType,
		objectID:    objectID,
		beforeJSON:  beforeJSON,
		afterJSON:   afterJSON,
		contextJSON: contextJSON,
	})
	return nil
}

func newSvcTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

func newSvc(t *testing.T) (Service, *opsdb.ModelTestSessionRepo, *fakeAuditor, []byte) {
	t.Helper()
	db := newSvcTestDB(t)
	if err := db.AutoMigrate(&models.ModelTestSession{}, &models.ModelTestStep{}, &opsdb.SystemConfig{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	a := &fakeAuditor{}
	master := bytes.Repeat([]byte{0x01}, 32)
	sess := opsdb.NewModelTestSessionRepo(db)
	step := opsdb.NewModelTestStepRepo(db)
	cfg := opsdb.NewSystemConfigRepo(db)
	svc := New(Deps{
		SessionRepo: sess,
		StepRepo:    step,
		ConfigRepo:  cfg,
		Auditor:     a,
		Client:      nil,
		MasterKey:   master,
		Timeout:     time.Second,
		Concurrency: 2,
	})
	return svc, sess, a, master
}

func TestCreateSession_PersistsEncryptedAndAudits(t *testing.T) {
	svc, sess, a, master := newSvc(t)

	created, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai-compatible",
		BaseURL:      "https://api.example.com/v1",
		APIKey:       "sk-secret-123456",
		Model:        "gpt-4o",
		Label:        "x",
		Actor:        audit.UserActor(1),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == 0 || created.APIKeyMasked == "" || created.APIKeyEncrypted == "" {
		t.Fatalf("session fields missing: %+v", created)
	}
	if strings.Contains(created.APIKeyEncrypted, "sk-secret") {
		t.Fatalf("api key should not be plain: %s", created.APIKeyEncrypted)
	}
	plain, err := secret.DecryptWithMaster(master, created.APIKeyEncrypted)
	if err != nil || plain != "sk-secret-123456" {
		t.Fatalf("decrypt mismatch: plain=%q err=%v", plain, err)
	}
	row, err := sess.GetByID(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.Step1Result != "pending" {
		t.Fatalf("default step1 must be pending, got %q", row.Step1Result)
	}
	if len(a.entries) != 1 || a.entries[0].action != "modeltest_session.create" {
		t.Fatalf("audit not written: %+v", a.entries)
	}
}

func TestCreateSession_RejectsInvalidProvider(t *testing.T) {
	svc, _, _, _ := newSvc(t)
	_, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "bogus", BaseURL: "https://x", APIKey: "k", Model: "m",
		Actor: audit.UserActor(1),
	})
	if err == nil || !strings.Contains(err.Error(), "provider") {
		t.Fatalf("expect provider error, got %v", err)
	}
}

func TestCreateSession_RejectsInvalidURL(t *testing.T) {
	svc, _, _, _ := newSvc(t)
	_, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai", BaseURL: "ftp://nope", APIKey: "k", Model: "m",
		Actor: audit.UserActor(1),
	})
	if err == nil {
		t.Fatalf("expect url error")
	}
}

func TestCloneSession_CopiesCipherAndResetsResults(t *testing.T) {
	svc, sess, a, _ := newSvc(t)
	parent, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai", BaseURL: "https://x/v1", APIKey: "k1",
		Model: "m", Actor: audit.UserActor(1),
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := sess.UpdateFields(context.Background(), parent.ID, map[string]any{
		"step1_result": "pass", "final_result": "pass",
	}); err != nil {
		t.Fatalf("update parent: %v", err)
	}

	clone, err := svc.CloneSession(context.Background(), parent.ID, audit.UserActor(2))
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	if clone.ID == parent.ID {
		t.Fatalf("clone should have new id")
	}
	if clone.APIKeyEncrypted != parent.APIKeyEncrypted {
		t.Fatalf("cipher should be copied")
	}
	if clone.Step1Result != "pending" || clone.FinalResult != "pending" {
		t.Fatalf("clone results should be pending")
	}
	if a.entries[len(a.entries)-1].action != "modeltest_session.clone" {
		t.Fatalf("audit clone missing")
	}
}

func TestRevealAPIKey_ReturnsPlainAndAudits(t *testing.T) {
	svc, _, a, _ := newSvc(t)
	created, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai", BaseURL: "https://x/v1", APIKey: "PLAIN-789",
		Model: "m", Actor: audit.UserActor(1),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	plain, ttl, err := svc.RevealAPIKey(context.Background(), created.ID, audit.UserActor(1))
	if err != nil || plain != "PLAIN-789" || ttl.IsZero() {
		t.Fatalf("reveal: plain=%q ttl=%v err=%v", plain, ttl, err)
	}
	if a.entries[len(a.entries)-1].action != "modeltest_session.reveal" {
		t.Fatalf("reveal not audited")
	}
}

func TestRevealAPIKey_RejectsNonOwner(t *testing.T) {
	svc, _, _, _ := newSvc(t)
	created, err := svc.CreateSession(context.Background(), CreateSessionInput{
		ProviderType: "openai", BaseURL: "https://x/v1", APIKey: "k",
		Model: "m", Actor: audit.UserActor(1),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, _, err = svc.RevealAPIKey(context.Background(), created.ID, audit.UserActor(2))
	if err == nil {
		t.Fatalf("expect forbidden error")
	}
}

func TestMaskAPIKey_ShortKey(t *testing.T) {
	got := maskAPIKey("sk-abc12")
	if strings.Contains(got, "abc") || strings.Contains(got, "12") {
		t.Fatalf("short key should be fully masked, got %q", got)
	}
}
