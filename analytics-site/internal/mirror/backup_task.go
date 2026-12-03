package mirror

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

const backupTaskTimeout = 24 * time.Hour

const (
	backupOperationCreate  = "backup"
	backupOperationTask    = "backup_task"
	backupOperationVerify  = "backup_verify"
	backupOperationRestore = "backup_restore"
 backupOperationDelete = "backup_delete"
	backupOperationPG      = "pg_maintenance"
)

type backupRequest struct {
	SnapshotID string `json:"snapshot_id"`
	Format     string `json:"format,omitempty"`
}

func (r *backupRequest) normalize(target string) bool {
	if r.SnapshotID == "" {
		r.SnapshotID = "latest"
	}
	if r.Format == "" {
		r.Format = "archive"
	}
	return r.Format == "archive" || (r.Format == "objects" && target == "s3")
}

type backupActivity struct {
	Kind    string `json:"kind"`
	Started int64  `json:"started"`
	TaskID  string `json:"task_id,omitempty"`
}

type backupProgress struct {
	TotalFiles         int   `json:"total_files"`
	HashedFiles        int   `json:"hashed_files"`
	ProcessedFiles     int   `json:"processed_files"`
	UploadedFiles      int   `json:"uploaded_files"`
	ReusedFiles        int   `json:"reused_files"`
	RemainingFiles     int   `json:"remaining_files"`
	UnclassifiedFiles  int   `json:"unclassified_files"`
	PendingUploadFiles int   `json:"pending_upload_files"`
	UploadedBytes      int64 `json:"uploaded_bytes"`
	ReusedBytes        int64 `json:"reused_bytes"`
}

type backupTask struct {
	ID         string `json:"id"`
	SnapshotID string `json:"snapshot_id"`
	Format     string `json:"format"`
	Target     string `json:"target"`
	State      string `json:"state"`
	Phase      string `json:"phase"`
	Started    int64  `json:"started"`
	Updated    int64  `json:"updated"`
	Finished   int64  `json:"finished,omitempty"`
	Error      string `json:"error,omitempty"`
	BackupID   string `json:"backup_id,omitempty"`
	backupProgress
}

type backupTaskStatus struct {
	Active *backupActivity `json:"active"`
	Task   *backupTask     `json:"task"`
}

// 同一门禁记录所有占用者。状态锁只保护内存元数据，不跨越磁盘或网络操作。
type backupGate struct {
	mu     sync.Mutex
	active *backupActivity
	task   *backupTask
	cancel context.CancelFunc
	done   chan struct{}
}

func (g *backupGate) tryAcquire(kind string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active != nil {
		return false
	}
	g.active = &backupActivity{Kind: kind, Started: time.Now().Unix()}
	return true
}

func (g *backupGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active = nil
}

func (g *backupGate) status() backupTaskStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	view := backupTaskStatus{Active: g.active}
	if g.task != nil {
		task := *g.task
		view.Task = &task
	}
	return view
}

func (g *backupGate) wait(ctx context.Context) error {
	g.mu.Lock()
	done := g.done
	g.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) backupTaskStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.backups.status())
}

func (s *Server) startBackupTask(w http.ResponseWriter, r *http.Request) {
	if s.opt.Backup.Target == "none" {
		fail(w, http.StatusConflict, "BACKUP_NOT_CONFIGURED")
		return
	}
	var req backupRequest
	retryID := r.PathValue("id")
	if retryID == "" && (decode(w, r, &req) != nil || !req.normalize(s.opt.Backup.Target) ||
		(req.SnapshotID != "latest" && !validBackupSnapshotID(req.SnapshotID))) {
		fail(w, http.StatusBadRequest, "INVALID_BACKUP_REQUEST")
		return
	}
	task, active, code := s.admitBackupTask(req, retryID)
	if code == "BACKUP_BUSY" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": code, "active": active})
		return
	}
	if code != "" {
		fail(w, http.StatusConflict, code)
		return
	}
	writeJSON(w, http.StatusAccepted, task)
}

func (s *Server) admitBackupTask(req backupRequest, retryID string) (backupTask, *backupActivity, string) {
	g := &s.backups
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active != nil {
		return backupTask{}, g.active, "BACKUP_BUSY"
	}
	if retryID != "" {
		if g.task == nil || g.task.ID != retryID || (g.task.State != "failed" && g.task.State != "canceled") {
			return backupTask{}, nil, "BACKUP_TASK_NOT_RETRYABLE"
		}
		req = backupRequest{SnapshotID: g.task.SnapshotID, Format: g.task.Format}
	}
	if s.jobContext.Err() != nil {
		return backupTask{}, nil, "BACKUP_CANCELED"
	}
	// 固定接单时的快照。后续正常同步发布的新版本不会替换这轮输入。
	m := s.store.Current()
	if req.SnapshotID != "latest" && req.SnapshotID != m.ID {
		return backupTask{}, nil, "BACKUP_SNAPSHOT_CHANGED"
	}
	if !validBackupSnapshotID(m.ID) {
		return backupTask{}, nil, "SNAPSHOT_NOT_READY"
	}
	if req.Format == "objects" && m.Bulk != nil {
		return backupTask{}, nil, "BACKUP_SNAPSHOT_INCOMPLETE"
	}
	now := time.Now().Unix()
	task := backupTask{ID: rand.Text(), SnapshotID: m.ID, Format: req.Format, Target: s.opt.Backup.Target,
		State: "running", Phase: "preparing", Started: now, Updated: now}
	g.active = &backupActivity{Kind: backupOperationTask, Started: now, TaskID: task.ID}
	g.task = &task
	ctx, cancel := context.WithTimeout(s.jobContext, backupTaskTimeout)
	g.cancel = cancel
	g.done = make(chan struct{})
	releaseSnapshot:=s.store.beginGCScope(m.ID)
	go func(){defer releaseSnapshot();s.runBackupTask(ctx,cancel,m,&task)}()
	return task, nil, ""
}

func (s *Server) cancelBackupTask(w http.ResponseWriter, r *http.Request) {
	g := &s.backups
	g.mu.Lock()
	if g.task == nil || g.task.ID != r.PathValue("id") || g.cancel == nil {
		g.mu.Unlock()
		fail(w, http.StatusConflict, "BACKUP_TASK_NOT_ACTIVE")
		return
	}
	if g.task.Phase == "publishing" {
		g.mu.Unlock()
		fail(w, http.StatusConflict, "BACKUP_TASK_PUBLISHING")
		return
	}
	if g.task.State != "canceling" {
		g.task.State = "canceling"
		g.task.Updated = time.Now().Unix()
		g.cancel()
	}
	task := *g.task
	g.mu.Unlock()
	writeJSON(w, http.StatusAccepted, task)
}

type backupProgressKey struct{}

type backupObserver struct {
	update       func(string, backupProgress)
	beginPublish func() error
}

func reportBackupProgress(ctx context.Context, phase string, progress backupProgress) {
	if observer, ok := ctx.Value(backupProgressKey{}).(backupObserver); ok {
		observer.update(phase, progress)
	}
}

func beginBackupPublish(ctx context.Context) error {
	if observer, ok := ctx.Value(backupProgressKey{}).(backupObserver); ok {
		return observer.beginPublish()
	}
	return ctx.Err()
}

func (s *Server) runBackupTask(ctx context.Context, cancel context.CancelFunc, m Manifest, job *backupTask) {
	defer cancel()
	g := &s.backups
	workerCtx := context.WithValue(ctx, backupProgressKey{}, backupObserver{
		update: func(phase string, progress backupProgress) {
			g.mu.Lock()
			defer g.mu.Unlock()
			job.Phase = phase
			job.Updated = time.Now().Unix()
			job.backupProgress = progress
		},
		beginPublish: func() error {
			g.mu.Lock()
			defer g.mu.Unlock()
			// 取消与开始发布串行决策，不在清单 PUT 或归档更名时接受取消。
			if err := ctx.Err(); err != nil {
				return err
			}
			job.Phase = "publishing"
			job.Updated = time.Now().Unix()
			return nil
		},
	})
	log.Printf("analytics backup task %s started: snapshot=%s format=%s", job.ID, job.SnapshotID, job.Format)
	cfg := s.opt.Backup
	cfg.reserveBytes = s.backupReserve
	var record BackupRecord
	var err error
	if job.Format == "objects" {
		record, err = s.store.backupObjectSnapshot(workerCtx, cfg, m)
	} else {
		record, err = s.store.backupArchive(workerCtx, cfg, m, true)
	}
	g.mu.Lock()
	job.Finished = time.Now().Unix()
	job.Updated = job.Finished
	switch {
	case err == nil:
		job.State, job.Phase, job.BackupID = "success", "done", record.BackupID
	case job.Phase != "publishing" && (job.State == "canceling" || errors.Is(ctx.Err(), context.Canceled)):
		job.State, job.Error = "canceled", "BACKUP_CANCELED"
	default:
		job.State, job.Error = "failed", backupTaskError(ctx, job.Phase, err)
	}
	outcome := *job
	g.active, g.cancel = nil, nil
	close(g.done)
	g.done = nil
	g.mu.Unlock()
	log.Printf("analytics backup task %s finished: state=%s phase=%s processed=%d/%d error=%s", outcome.ID, outcome.State, outcome.Phase, outcome.ProcessedFiles, outcome.TotalFiles, outcome.Error)
}

func backupTaskError(ctx context.Context, phase string, err error) string {
	switch {
	case phase == "publishing":
		return "BACKUP_PUBLISH_FAILED"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "BACKUP_TIMEOUT"
	case errors.Is(err, errBackupDisk):
		return "BACKUP_DISK_BUDGET"
	case errors.Is(err, errBackupArchiveLimit):
		return "BACKUP_ARCHIVE_LIMIT"
	case strings.Contains(err.Error(), "SNAPSHOT_EXPIRED"):
		return "SNAPSHOT_EXPIRED"
	}
	switch phase {
	case "checking_objects":
		return "BACKUP_OBJECT_LOOKUP_FAILED"
	case "uploading_object":
		return "BACKUP_OBJECT_UPLOAD_FAILED"
	case "verifying_object", "verifying_upload", "verifying_archive":
		return "BACKUP_VERIFY_FAILED"
	default:
		return "BACKUP_FAILED"
	}
}
