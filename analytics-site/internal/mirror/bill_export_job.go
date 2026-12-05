package mirror

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	analyticsBillStatePending   = "pending"
	analyticsBillStateRunning   = "running"
	analyticsBillStateSucceeded = "succeeded"
	analyticsBillStateFailed    = "failed"
	analyticsBillStateCanceled  = "canceled"
	analyticsBillStateVoided    = "voided"
)

var (
	ErrAnalyticsBillBusy       = errors.New("another bill export is already running")
	ErrAnalyticsBillNotFound   = errors.New("bill export not found")
	ErrAnalyticsBillInvalid    = errors.New("invalid bill export scope")
	ErrAnalyticsBillUnavailable = errors.New("bill export is unavailable for the selected snapshot")
	ErrAnalyticsBillIncomplete = errors.New("selected snapshot does not fully cover the bill period")
	ErrAnalyticsBillSubjectRequired = errors.New("bill requires a user, token or channel")
	ErrAnalyticsBillPreviewConfirmationRequired = errors.New("bill preview must be confirmed before creation")
)

type AnalyticsBillScope struct {
	SnapshotID string  `json:"snapshot_id"`
	StartDate  string  `json:"start_date"`
	EndDate    string  `json:"end_date"`
	UserID     int64   `json:"user_id,omitempty"`
	TokenID    int64   `json:"token_id,omitempty"`
	ChannelID  int64   `json:"channel_id,omitempty"`
	UserName   string  `json:"user_name,omitempty"`
	TokenName  string  `json:"token_name,omitempty"`
	Group      string  `json:"group,omitempty"`
	Currency       Currency `json:"currency"`
	AllowIncomplete  bool     `json:"allow_incomplete,omitempty"`
	PreviewConfirmed bool     `json:"preview_confirmed,omitempty"`
}

type AnalyticsBillArtifact struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	Rows       int64  `json:"rows,omitempty"`
	Bytes      int64  `json:"bytes"`
	SHA256     string `json:"sha256"`
	ExpiresAt  int64  `json:"expires_at"`
}

type AnalyticsBillJob struct {
	ID           string                `json:"id"`
	Scope        AnalyticsBillScope    `json:"scope"`
	ConditionHash string                `json:"condition_hash"`
	State        string                `json:"state"`
	Phase        string                `json:"phase,omitempty"`
	Rows         int64                 `json:"rows"`
	Quota        int64                 `json:"quota"`
	CurrentDate  string                `json:"current_date,omitempty"`
	Error        string                `json:"error,omitempty"`
	ExcelWarning string                `json:"excel_warning,omitempty"`
	Artifacts    []AnalyticsBillArtifact `json:"artifacts,omitempty"`
	CreatedAt    int64                 `json:"created_at"`
	UpdatedAt    int64                 `json:"updated_at"`
	FinishedAt   int64                 `json:"finished_at,omitempty"`
	PreviewConfirmed bool              `json:"preview_confirmed"`
 ResumeVersion int `json:"resume_version,omitempty"`
 SnapshotHash string `json:"snapshot_sha256,omitempty"`
 Restarts int `json:"restarts,omitempty"`
 CancelRequested bool `json:"cancel_requested,omitempty"`
}

type analyticsBillJournal struct {
	Version int                  `json:"version"`
	Jobs    []AnalyticsBillJob   `json:"jobs"`
}

type AnalyticsBillJobStore struct {
	root string
	mu   sync.Mutex
	jobs map[string]AnalyticsBillJob
}

func analyticsBillMetadataPath(root string) string {
	return filepath.Join(root, "bill-exports", "jobs.json")
}

// analyticsBillStagingDir holds a bill's files until the runner publishes them.
func analyticsBillStagingDir(root, jobID string) string {
	return filepath.Join(root, "exports", ".bill-"+jobID+".tmp")
}

func NewAnalyticsBillJobStore(root string) (*AnalyticsBillJobStore, error) {
	if strings.TrimSpace(root) == "" {
		return nil, ErrAnalyticsBillInvalid
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	store := &AnalyticsBillJobStore{root: root, jobs: map[string]AnalyticsBillJob{}}
	raw, err := os.ReadFile(analyticsBillMetadataPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	var journal analyticsBillJournal
	if err := json.Unmarshal(raw, &journal); err != nil || journal.Version != 1 {
		return nil, errors.New("invalid bill export journal")
	}
	// Entries written before preview confirmation was recorded have no
	// preview_confirmed key. They keep the download access they had when they
	// were created; an explicit false is kept as recorded.
	var recorded struct {
		Jobs []struct {
			PreviewConfirmed *bool `json:"preview_confirmed"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &recorded); err != nil || len(recorded.Jobs) != len(journal.Jobs) {
		return nil, errors.New("invalid bill export journal")
	}
	for i, job := range journal.Jobs {
		if !validAnalyticsBillID(job.ID) || job.ConditionHash == "" {
			return nil, errors.New("invalid bill export journal entry")
		}
		if recorded.Jobs[i].PreviewConfirmed == nil {
			job.PreviewConfirmed = true
		}
		store.jobs[job.ID] = job
	}
	return store, nil
}

func (s *AnalyticsBillJobStore) CreateOrReuse(scope AnalyticsBillScope) (AnalyticsBillJob, bool, error) {
 return s.createOrReuse(scope,"")
}

// Only a confirmed HTTP admission with the actual pinned manifest enables
// restart recovery. Existing low-level/legacy callers retain their contract.
func (s *AnalyticsBillJobStore) CreateOrReusePinned(scope AnalyticsBillScope,m Manifest)(AnalyticsBillJob,bool,error){
 if !scope.PreviewConfirmed||m.ID!=scope.SnapshotID||m.ID==""||m.Bulk!=nil{return AnalyticsBillJob{},false,ErrAnalyticsBillInvalid}
 hash,e:=exportFingerprint(m);if e!=nil{return AnalyticsBillJob{},false,e}
 return s.createOrReuse(scope,hash)
}
func (s *AnalyticsBillJobStore) createOrReuse(scope AnalyticsBillScope,snapshotHash string)(AnalyticsBillJob,bool,error){
	if err := validateAnalyticsBillScope(scope); err != nil {
		return AnalyticsBillJob{}, false, err
	}
	hash, err := analyticsBillScopeHash(scope)
	if err != nil {
		return AnalyticsBillJob{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.jobs {
		if job.ConditionHash != hash {
			continue
		}
		if job.State == analyticsBillStateSucceeded && !analyticsBillArtifactsExpired(job, time.Now().Unix()) {
			return cloneAnalyticsBillJob(job), true, nil
		}
		if job.State == analyticsBillStatePending || job.State == analyticsBillStateRunning {
			return cloneAnalyticsBillJob(job), true, nil
		}
	}
	for _, job := range s.jobs {
		if job.State == analyticsBillStatePending || job.State == analyticsBillStateRunning {
			return AnalyticsBillJob{}, false, ErrAnalyticsBillBusy
		}
	}
	now := time.Now().Unix()
	job := AnalyticsBillJob{
		ID: newAnalyticsBillID(),
		Scope: scope,
		ConditionHash: hash,
		State: analyticsBillStatePending,
		Phase: "queued",
		CreatedAt: now,
		UpdatedAt: now,
		PreviewConfirmed: scope.PreviewConfirmed,
	}
 if snapshotHash!=""{job.ResumeVersion=billResumeVersion;job.SnapshotHash=snapshotHash}
	s.jobs[job.ID] = job
	if err := s.persistLocked(); err != nil {
		delete(s.jobs, job.ID)
		return AnalyticsBillJob{}, false, err
	}
	return cloneAnalyticsBillJob(job), false, nil
}

func (s *AnalyticsBillJobStore) Get(id string) (AnalyticsBillJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return AnalyticsBillJob{}, false
	}
	return cloneAnalyticsBillJob(job), true
}

func (s *AnalyticsBillJobStore) List() []AnalyticsBillJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AnalyticsBillJob, 0, len(s.jobs))
	for _, job := range s.jobs {
		out = append(out, cloneAnalyticsBillJob(job))
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].CreatedAt != out[k].CreatedAt {
			return out[i].CreatedAt > out[k].CreatedAt
		}
		return out[i].ID > out[k].ID
	})
	return out
}

func (s *AnalyticsBillJobStore) Update(id string, fn func(*AnalyticsBillJob) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return ErrAnalyticsBillNotFound
	}
	updated := cloneAnalyticsBillJob(job)
	if err := fn(&updated); err != nil {
		return err
	}
	if updated.ID != id || !validAnalyticsBillID(updated.ID) {
		return ErrAnalyticsBillInvalid
	}
	updated.UpdatedAt = time.Now().Unix()
	if isAnalyticsBillTerminal(updated.State) && updated.FinishedAt == 0 {
		updated.FinishedAt = updated.UpdatedAt
	}
	s.jobs[id] = updated
	if err := s.persistLocked(); err != nil {
		s.jobs[id] = job
		return err
	}
	return nil
}

func (s *AnalyticsBillJobStore) SetProgress(id, phase string, rows, quota int64, currentDate string) error {
	return s.Update(id, func(job *AnalyticsBillJob) error {
		if job.CancelRequested||job.State==analyticsBillStateCanceled{return context.Canceled}
		if isAnalyticsBillTerminal(job.State) {
			return nil
		}
		job.Phase, job.Rows, job.Quota, job.CurrentDate = phase, rows, quota, currentDate
		if job.State == analyticsBillStatePending {
			job.State = analyticsBillStateRunning
		}
		return nil
	})
}

func (s *AnalyticsBillJobStore) Void(id string) error {
	return s.Update(id, func(job *AnalyticsBillJob) error {
		if !isAnalyticsBillTerminal(job.State) || job.State == analyticsBillStateVoided {
			return ErrAnalyticsBillInvalid
		}
		job.State, job.Phase, job.Error = analyticsBillStateVoided, "voided", ""
		return nil
	})
}

func (s *AnalyticsBillJobStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[id]
	if !ok {
		return ErrAnalyticsBillNotFound
	}
	if !isAnalyticsBillTerminal(job.State) {
		return ErrAnalyticsBillInvalid
	}
	delete(s.jobs, id)
	if err := s.persistLocked(); err != nil {
		s.jobs[id] = job
		return err
	}
	return nil
}

func (s *AnalyticsBillJobStore) Finish(id, state, phase, message string, artifacts []AnalyticsBillArtifact) error {
	return s.finishWithExcelWarning(id,state,phase,message,artifacts,"")
}

func (s *AnalyticsBillJobStore) finishWithExcelWarning(id, state, phase, message string, artifacts []AnalyticsBillArtifact, excelWarning string) error {
	if state != analyticsBillStateSucceeded && state != analyticsBillStateFailed && state != analyticsBillStateCanceled {
		return ErrAnalyticsBillInvalid
	}
	return s.Update(id, func(job *AnalyticsBillJob) error {
		job.State, job.Phase, job.Error = state, phase, message
		job.ExcelWarning = excelWarning
		job.Artifacts = append([]AnalyticsBillArtifact(nil), artifacts...)
		return nil
	})
}

func (s *AnalyticsBillJobStore) persistLocked() error {
	journal := analyticsBillJournal{Version: 1, Jobs: make([]AnalyticsBillJob, 0, len(s.jobs))}
	for _, job := range s.jobs {
		journal.Jobs = append(journal.Jobs, cloneAnalyticsBillJob(job))
	}
	sort.Slice(journal.Jobs, func(i, k int) bool { return journal.Jobs[i].ID < journal.Jobs[k].ID })
	data, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(analyticsBillMetadataPath(s.root))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".jobs-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, analyticsBillMetadataPath(s.root)); err != nil {
		_ = os.Remove(name)
		return err
	}
	return syncBillDir(dir)
}

func validateAnalyticsBillScope(scope AnalyticsBillScope) error {
	if !validAnalyticsBillID(scope.SnapshotID) || scope.StartDate == "" || scope.EndDate == "" {
		return ErrAnalyticsBillInvalid
	}
	if scope.UserID < 0 || scope.TokenID < 0 || scope.ChannelID < 0 || len(scope.Group) > 256 {
		return ErrAnalyticsBillInvalid
	}
	if scope.UserID == 0 && scope.TokenID == 0 && scope.ChannelID == 0 {
		return ErrAnalyticsBillSubjectRequired
	}
	if scope.Currency.QuotaPerUnit <= 0 || scope.Currency.Rate <= 0 {
		return ErrAnalyticsBillInvalid
	}
	start, err := time.ParseInLocation("2006-01-02", scope.StartDate, tz)
	if err != nil {
		return ErrAnalyticsBillInvalid
	}
	end, err := time.ParseInLocation("2006-01-02", scope.EndDate, tz)
	if err != nil || end.Before(start) || end.Sub(start) >= 366*24*time.Hour {
		return ErrAnalyticsBillInvalid
	}
	return nil
}

func analyticsBillScopeHash(scope AnalyticsBillScope) (string, error) {
	// Confirmation is an execution permission, not part of the bill identity.
	// The preview and the confirmed job must share the same condition hash.
	scope.AllowIncomplete = false
	scope.PreviewConfirmed = false
	scope.UserName, scope.TokenName = "", ""
	data, err := json.Marshal(scope)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func analyticsBillArtifactsExpired(job AnalyticsBillJob, now int64) bool {
	if len(job.Artifacts) == 0 {
		return true
	}
	for _, artifact := range job.Artifacts {
		if artifact.ExpiresAt > 0 && artifact.ExpiresAt <= now {
			return true
		}
	}
	return false
}

func cloneAnalyticsBillJob(job AnalyticsBillJob) AnalyticsBillJob {
	job.Artifacts = append([]AnalyticsBillArtifact(nil), job.Artifacts...)
	return job
}

func validAnalyticsBillID(value string) bool {
	if len(value) < 3 || len(value) > 128 {
		return false
	}
	for i, r := range value {
		if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') || (i == 0 && r == '-') {
			return false
		}
	}
	return true
}

func newAnalyticsBillID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("bill-%d", time.Now().UnixNano())
	}
	return "bill-" + hex.EncodeToString(raw[:])
}

func isAnalyticsBillTerminal(state string) bool {
	return state == analyticsBillStateSucceeded || state == analyticsBillStateFailed || state == analyticsBillStateCanceled || state == analyticsBillStateVoided
}

func syncBillDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
