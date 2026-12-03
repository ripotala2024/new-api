package mirror

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const analyticsBillDetailLimit = 500000

type AnalyticsBillRunner struct {
	store     *Store
	jobs      *AnalyticsBillJobStore
	retention time.Duration
	maxBytes  int64
	mu        sync.Mutex
}

type analyticsBillManifest struct {
	Version             int                     `json:"version"`
	JobID               string                  `json:"job_id"`
	SnapshotID          string                  `json:"snapshot_id"`
	SnapshotDataAsOf    int64                   `json:"snapshot_data_as_of"`
	SnapshotGeneratedAt int64                   `json:"snapshot_generated_at"`
	GeneratedAt         int64                   `json:"generated_at"`
	Scope               AnalyticsBillScope      `json:"scope"`
	Totals              analyticsBillTotals     `json:"totals"`
	Artifacts           []AnalyticsBillArtifact `json:"artifacts"`
}

type analyticsBillTotals struct {
	Rows         int64 `json:"rows"`
	ConsumeQuota int64 `json:"consume_quota"`
	RefundQuota  int64 `json:"refund_quota"`
	NetQuota     int64 `json:"net_quota"`
}

type analyticsBillBudget struct {
	limit int64
	used  int64
}

func (b *analyticsBillBudget) reserve(n int64) error {
	if n < 0 || (b.limit > 0 && b.used > b.limit-n) {
		return errors.New("bill export exceeds disk budget")
	}
	b.used += n
	return nil
}

func (b *analyticsBillBudget) release(n int64) {
	if n > 0 && n <= b.used {
		b.used -= n
	}
}

type analyticsBillFileWriter struct {
	file   *os.File
	hash   hash.Hash
	bytes  int64
	limit  int64
	budget *analyticsBillBudget
}

func newAnalyticsBillFileWriter(path string, limit int64) (*analyticsBillFileWriter, error) {
	return newAnalyticsBillBudgetWriter(path, limit, nil)
}

func newAnalyticsBillBudgetWriter(path string, limit int64, budget *analyticsBillBudget) (*analyticsBillFileWriter, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	return &analyticsBillFileWriter{file: file, hash: sha256.New(), limit: limit, budget: budget}, nil
}

func (w *analyticsBillFileWriter) Write(p []byte) (int, error) {
	if w.limit > 0 && w.bytes > w.limit-int64(len(p)) {
		return 0, errors.New("bill export exceeds disk budget")
	}
	if w.budget != nil {
		if err := w.budget.reserve(int64(len(p))); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	if w.budget != nil && n < len(p) {
		w.budget.release(int64(len(p) - n))
	}
	if n > 0 {
		_, _ = w.hash.Write(p[:n])
		w.bytes += int64(n)
	}
	return n, err
}

func (w *analyticsBillFileWriter) finish() (int64, string, error) {
	if err := w.file.Sync(); err != nil {
		_ = w.file.Close()
		return 0, "", err
	}
	if err := w.file.Close(); err != nil {
		return 0, "", err
	}
	return w.bytes, hex.EncodeToString(w.hash.Sum(nil)), nil
}

func (w *analyticsBillFileWriter) discard() {
	_ = w.file.Close()
	if w.budget != nil {
		w.budget.release(w.bytes)
	}
}

func NewAnalyticsBillRunner(store *Store, jobs *AnalyticsBillJobStore) (*AnalyticsBillRunner, error) {
	if store == nil || jobs == nil {
		return nil, ErrAnalyticsBillInvalid
	}
	return &AnalyticsBillRunner{
		store:     store,
		jobs:      jobs,
		retention: 90 * 24 * time.Hour,
		maxBytes:  48 << 30,
	}, nil
}

func (r *AnalyticsBillRunner) Run(ctx context.Context, jobID string) (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	job, ok := r.jobs.Get(jobID)
	if !ok {
		return ErrAnalyticsBillNotFound
	}
	if job.State == analyticsBillStateSucceeded {
		return nil
	}
	if job.State != analyticsBillStatePending && job.State != analyticsBillStateRunning {
		return ErrAnalyticsBillInvalid
	}
	if err := validateAnalyticsBillScope(job.Scope); err != nil {
		return r.fail(job.ID, err)
	}
	manifest, err := r.store.Version(job.Scope.SnapshotID)
	if err != nil {
		return r.fail(job.ID, err)
	}
	if manifest.ID != job.Scope.SnapshotID {
		return r.fail(job.ID, ErrAnalyticsBillUnavailable)
	}
	start, end, err := analyticsBillPeriod(job.Scope.StartDate, job.Scope.EndDate)
	if err != nil {
		return r.fail(job.ID, err)
	}
	if !job.Scope.AllowIncomplete {
		if manifest.CoverageStart <= 0 || manifest.DataAsOf <= 0 ||
			start.Unix() < manifest.CoverageStart || end.Unix() > manifest.DataAsOf {
			return r.fail(job.ID, ErrAnalyticsBillIncomplete)
		}
	}
	if err := r.jobs.SetProgress(job.ID, "starting", 0, 0, ""); err != nil {
		return r.fail(job.ID, err)
	}

	root := r.store.Root
	finalDir := filepath.Join(root, "exports", "bills", job.ID)
	stagingDir := analyticsBillStagingDir(root, job.ID)
	if err := os.MkdirAll(filepath.Dir(finalDir), 0700); err != nil {
		return r.fail(job.ID, err)
	}
	if err := os.RemoveAll(stagingDir); err != nil {
		return r.fail(job.ID, err)
	}
	if err := os.MkdirAll(stagingDir, 0700); err != nil {
		return r.fail(job.ID, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	var totals analyticsBillTotals
 breakdown:=make(billBreakdown)
	budget := &analyticsBillBudget{limit: r.maxBytes}
	artifacts := make([]AnalyticsBillArtifact, 0)
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
  err = r.store.ReadContext(ctx,func(ctx context.Context,dbCtxDB *sql.DB)error{
			if err := ctx.Err(); err != nil {
				return err
			}
			dayEnd := day.AddDate(0, 0, 1)
			name := day.Format("2006-01-02") + ".csv"
			path := filepath.Join(stagingDir, name)
			rows, consume, refund, artifact, err := r.writeBillDay(ctx, dbCtxDB, job.ID, manifest, job.Scope, day, dayEnd, path, budget, breakdown)
			if errors.Is(err, errAnalyticsBillEmptyDay) {
				return nil
			}
			if err != nil {
				return err
			}
			artifact.Path = filepath.ToSlash(filepath.Join("exports", "bills", job.ID, name))
			artifact.ExpiresAt = time.Now().Add(r.retention).Unix()
			artifacts = append(artifacts, artifact)
			totals.Rows += rows
			totals.ConsumeQuota += consume
			totals.RefundQuota += refund
			if err := r.jobs.SetProgress(job.ID, "generating", totals.Rows, totals.ConsumeQuota-totals.RefundQuota, day.Format("2006-01-02")); err != nil {
				return err
			}
		return nil
  })
  if err!=nil{return r.fail(job.ID,err)}
 }
 totals.NetQuota = totals.ConsumeQuota - totals.RefundQuota
	summaryName := "汇总.csv"
	summaryPath := filepath.Join(stagingDir, summaryName)
	summary, err := r.writeBillSummaryWithBudget(summaryPath, job.Scope, manifest, totals, budget)
	if err != nil {
		return r.fail(job.ID, err)
	}
	summary.Path = filepath.ToSlash(filepath.Join("exports", "bills", job.ID, summaryName))
	summary.ExpiresAt = time.Now().Add(r.retention).Unix()
	artifacts = append(artifacts, summary)
 for _,kind:=range []string{billGroupSummary,billTokenSummary}{
  artifact,e:=r.writeBillBreakdown(ctx,stagingDir,kind,breakdown,job.Scope.Currency,budget)
  if e!=nil{return r.fail(job.ID,e)}
  artifact.Path=filepath.ToSlash(filepath.Join("exports","bills",job.ID,artifact.Name))
  artifact.ExpiresAt=summary.ExpiresAt
  artifacts=append(artifacts,artifact)
 }
 if err:=r.jobs.SetProgress(job.ID,"excel",totals.Rows,totals.NetQuota,"");err!=nil{return r.fail(job.ID,err)}
 excel,err:=r.writeBillExcel(ctx,stagingDir,artifacts,budget)
 if err!=nil{return r.fail(job.ID,err)}
 excel.Path=filepath.ToSlash(filepath.Join("exports","bills",job.ID,excel.Name))
 excel.ExpiresAt=time.Now().Add(r.retention).Unix()
 // Keep the CSV archive compatible; Excel is a separate downloadable
 // artifact generated from those exact files, never another DB scan.
 csvArtifacts:=append([]AnalyticsBillArtifact(nil),artifacts...)
 artifacts=append(artifacts,excel)

	manifestData := analyticsBillManifest{
		Version: 1, JobID: job.ID, SnapshotID: manifest.ID,
		SnapshotDataAsOf: manifest.DataAsOf, SnapshotGeneratedAt: manifest.GeneratedAt,
		GeneratedAt: time.Now().Unix(), Scope: job.Scope, Totals: totals, Artifacts: csvArtifacts,
	}
	manifestPath := filepath.Join(stagingDir, "manifest.json")
	data, err := json.MarshalIndent(manifestData, "", "  ")
	if err != nil {
		return r.fail(job.ID, err)
	}
	if err := budget.reserve(int64(len(data))); err != nil {
		return r.fail(job.ID, err)
	}
	if err := os.WriteFile(manifestPath, data, 0600); err != nil {
		return r.fail(job.ID, err)
	}
	if err := syncFile(manifestPath); err != nil {
		return r.fail(job.ID, err)
	}
	manifestArtifact := AnalyticsBillArtifact{
		ID: "manifest", Kind: "manifest", Name: "manifest.json",
		Path:  filepath.ToSlash(filepath.Join("exports", "bills", job.ID, "manifest.json")),
		Bytes: int64(len(data)), SHA256: digestBytes(data), ExpiresAt: time.Now().Add(r.retention).Unix(),
	}
	artifacts = append(artifacts, manifestArtifact)
	archiveArtifact, err := r.writeBillArchive(ctx, stagingDir, append(csvArtifacts,manifestArtifact), budget)
	if err != nil {
		return r.fail(job.ID, err)
	}
	archiveArtifact.Path = filepath.ToSlash(filepath.Join("exports", "bills", job.ID, archiveArtifact.Name))
	archiveArtifact.ExpiresAt = time.Now().Add(r.retention).Unix()
	artifacts = append(artifacts, archiveArtifact)
	if err := ctx.Err(); err != nil {
		return r.fail(job.ID, err)
	}
	if _, err := os.Stat(finalDir); err == nil {
		return r.fail(job.ID, errors.New("bill export output already exists"))
	} else if !errors.Is(err, os.ErrNotExist) {
		return r.fail(job.ID, err)
	}
	if err := os.Rename(stagingDir, finalDir); err != nil {
		return r.fail(job.ID, err)
	}
	committed = true
	if err := syncBillDir(filepath.Dir(finalDir)); err != nil {
		return r.fail(job.ID, err)
	}
	if err := r.jobs.Finish(job.ID, analyticsBillStateSucceeded, "published", "", artifacts); err != nil {
		return err
	}
	return nil
}

func (r *AnalyticsBillRunner) writeBillArchive(ctx context.Context, stagingDir string, files []AnalyticsBillArtifact, budget *analyticsBillBudget) (AnalyticsBillArtifact, error) {
	path := filepath.Join(stagingDir, "bill.zip")
	writer, err := newAnalyticsBillBudgetWriter(path, r.maxBytes, budget)
	if err != nil {
		return AnalyticsBillArtifact{}, err
	}
	keep := true
	defer func() {
		if keep {
			writer.discard()
			_ = os.Remove(path)
		}
	}()
	archive := zip.NewWriter(writer)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return AnalyticsBillArtifact{}, err
		}
		source, err := os.Open(filepath.Join(stagingDir, file.Name))
		if err != nil {
			return AnalyticsBillArtifact{}, err
		}
		entry, err := archive.Create(file.Name)
		if err == nil {
			_, err = io.Copy(entry, source)
		}
		closeErr := source.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return AnalyticsBillArtifact{}, err
		}
	}
	if err := archive.Close(); err != nil {
		return AnalyticsBillArtifact{}, err
	}
	bytes, digest, err := writer.finish()
	if err != nil {
		return AnalyticsBillArtifact{}, err
	}
	keep = false
	return AnalyticsBillArtifact{
		ID: "archive", Kind: "archive", Name: "bill.zip",
		Bytes: bytes, SHA256: digest,
	}, nil
}

var errAnalyticsBillEmptyDay = errors.New("empty bill day")

func (r *AnalyticsBillRunner) writeBillDay(ctx context.Context, db *sql.DB, jobID string, manifest Manifest, scope AnalyticsBillScope, day, end time.Time, path string, budget *analyticsBillBudget, breakdown billBreakdown) (int64, int64, int64, AnalyticsBillArtifact, error) {
	base := r.store.relation(manifest, "common", day.Unix(), end.Unix(), false)
	where := "created_at >= ? AND created_at < ? AND type IN (2, 6)"
	args := []any{day.Unix(), end.Unix()}
	if scope.UserID != 0 {
		where += " AND user_id = ?"
		args = append(args, scope.UserID)
	}
	if scope.TokenID != 0 {
		where += " AND token_id = ?"
		args = append(args, scope.TokenID)
	}
	if scope.ChannelID != 0 {
		where += " AND channel_id = ?"
		args = append(args, scope.ChannelID)
	}
	if scope.Group != "" {
		where += " AND group_name = ?"
		args = append(args, scope.Group)
	}
	query := "SELECT " + listColumns + ",detail FROM " + base + " WHERE " + where + " ORDER BY created_at,id,site,source_id"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	defer rows.Close()
	writer, err := newAnalyticsBillBudgetWriter(path, r.maxBytes, budget)
	if err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	keep := true
	discard := func() {
		if keep {
			writer.discard()
			_ = os.Remove(path)
		}
	}
	defer discard()
	csvWriter := csv.NewWriter(writer)
	if _, err := writer.Write([]byte{0xef, 0xbb, 0xbf}); err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	header := append(append([]string(nil), exportHeader...), "原始 quota")
	if err := csvWriter.Write(header); err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	columns, err := rows.Columns()
	if err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	var count, consume, refund int64
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return 0, 0, 0, AnalyticsBillArtifact{}, err
		}
		values := make([]any, len(columns))
		assignments := make([]any, len(values))
		for i := range values {
			assignments[i] = &values[i]
		}
		if err := rows.Scan(assignments...); err != nil {
			return 0, 0, 0, AnalyticsBillArtifact{}, err
		}
		record := make(Record, len(values))
		for i, name := range columns {
			record[name] = values[i]
		}
		if quota := intValue(record["quota"]); quota < 0 {
			return 0, 0, 0, AnalyticsBillArtifact{}, errors.New("negative log quota")
		} else if intValue(record["type"]) == 2 {
			consume += quota
		} else {
			refund += quota
		}
  if err:=breakdown.add(record);err!=nil{return 0,0,0,AnalyticsBillArtifact{},err}
		line := csvRow(record, scope.Currency)
		line = append(line, strconv.FormatInt(intValue(record["quota"]), 10))
		if err := csvWriter.Write(line); err != nil {
			return 0, 0, 0, AnalyticsBillArtifact{}, err
		}
		count++
		if count%1000 == 0 {
			if err := r.jobs.SetProgress(jobID, "generating", count, consume-refund, day.Format("2006-01-02")); err != nil && !errors.Is(err, ErrAnalyticsBillNotFound) {
				return 0, 0, 0, AnalyticsBillArtifact{}, err
			}
		}
		if count > analyticsBillDetailLimit {
			return 0, 0, 0, AnalyticsBillArtifact{}, errors.New("bill day exceeds row limit")
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	csvWriter.Flush()
	if err := csvWriter.Error(); err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	if count == 0 {
		return 0, 0, 0, AnalyticsBillArtifact{}, errAnalyticsBillEmptyDay
	}
	bytes, sum, err := writer.finish()
	keep = false
	if err != nil {
		return 0, 0, 0, AnalyticsBillArtifact{}, err
	}
	return count, consume, refund, AnalyticsBillArtifact{
		ID: "detail-" + day.Format("2006-01-02"), Kind: "detail",
		Name: filepath.Base(path), Rows: count, Bytes: bytes, SHA256: sum,
	}, nil
}

func (r *AnalyticsBillRunner) writeBillSummary(path string, scope AnalyticsBillScope, manifest Manifest, totals analyticsBillTotals) (AnalyticsBillArtifact, error) {
	return r.writeBillSummaryWithBudget(path, scope, manifest, totals, nil)
}

func (r *AnalyticsBillRunner) writeBillSummaryWithBudget(path string, scope AnalyticsBillScope, manifest Manifest, totals analyticsBillTotals, budget *analyticsBillBudget) (AnalyticsBillArtifact, error) {
	writer, err := newAnalyticsBillBudgetWriter(path, r.maxBytes, budget)
	if err != nil {
		return AnalyticsBillArtifact{}, err
	}
	keep := true
	defer func() {
		if keep {
			writer.discard()
			_ = os.Remove(path)
		}
	}()
	cw := csv.NewWriter(writer)
	if err := cw.Write([]string{"项目", "值"}); err != nil {
		return AnalyticsBillArtifact{}, err
	}
	rows := [][]string{
		{"账单任务", "analytics-site"},
		{"快照 ID", manifest.ID},
		{"快照数据截至", time.Unix(manifest.DataAsOf, 0).In(tz).Format(time.RFC3339)},
		{"账期开始", scope.StartDate},
		{"账期结束", scope.EndDate},
		{"消费 quota", strconv.FormatInt(totals.ConsumeQuota, 10)},
		{"退款 quota", strconv.FormatInt(totals.RefundQuota, 10)},
		{"净消费 quota", strconv.FormatInt(totals.NetQuota, 10)},
		{"明细行数", strconv.FormatInt(totals.Rows, 10)},
	}
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return AnalyticsBillArtifact{}, err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return AnalyticsBillArtifact{}, err
	}
	bytes, sum, err := writer.finish()
	keep = false
	if err != nil {
		return AnalyticsBillArtifact{}, err
	}
	return AnalyticsBillArtifact{ID: "summary", Kind: "summary", Name: filepath.Base(path), Bytes: bytes, SHA256: sum}, nil
}

func (r *AnalyticsBillRunner) fail(jobID string, err error) error {
	state := analyticsBillStateFailed
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		state = analyticsBillStateCanceled
	}
	_ = r.jobs.Finish(jobID, state, state, err.Error(), nil)
	return err
}

func analyticsBillPeriod(startDate, endDate string) (time.Time, time.Time, error) {
	start, err := time.ParseInLocation("2006-01-02", startDate, tz)
	if err != nil {
		return time.Time{}, time.Time{}, ErrAnalyticsBillInvalid
	}
	endDay, err := time.ParseInLocation("2006-01-02", endDate, tz)
	if err != nil || endDay.Before(start) {
		return time.Time{}, time.Time{}, ErrAnalyticsBillInvalid
	}
	return start, endDay.AddDate(0, 0, 1), nil
}

func syncFile(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
