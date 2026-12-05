package mirror

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const analyticsBillDetailPartLimit = 500000

type AnalyticsBillRunner struct {
	store     *Store
	jobs      *AnalyticsBillJobStore
	retention time.Duration
	maxBytes  int64
	// Zero uses production defaults. Tests may lower the per-file/volume limits.
	detailPartRows int64
	excelVolumeRows int64
 // Test seam for a process loss after rename but before the terminal journal.
 afterRename func()error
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
	// Keep the staging tree across process shutdown only for a confirmed,
	// versioned job. Explicit cancellation and terminal errors remove it.
	root := r.store.Root
	finalDir := filepath.Join(root, "exports", "bills", job.ID)
	stagingDir := analyticsBillStagingDir(root, job.ID)
	resumable:=billResumable(job)
	committed:=false
	defer func(){
		if committed{return}
		current,ok:=r.jobs.Get(job.ID)
		if resumable&&ok&&!isAnalyticsBillTerminal(current.State){return}
		if e:=removeBillStaging(root,job.ID);e!=nil{log.Printf("analytics bill %s staging cleanup: %v",job.ID,e)}
	}()
	fail:=func(e error)error{return r.failRun(ctx,job.ID,e)}
	if job.CancelRequested{return fail(context.Canceled)}
	if e:=validateAnalyticsBillScope(job.Scope);e!=nil{return fail(e)}
	start,end,err:=analyticsBillPeriod(job.Scope.StartDate,job.Scope.EndDate)
	if err!=nil{return fail(err)}
	for _,dir:=range []string{filepath.Join(root,"exports"),filepath.Dir(finalDir)}{
  if err=os.Mkdir(dir,0700);err!=nil&&!errors.Is(err,os.ErrExist){return fail(err)}
  if ok,e:=realExportDir(dir);e!=nil||!ok{return fail(errBillResumeCheckpoint)}
 }
	// A directory may have been renamed successfully before the job journal
	// was updated. Never regenerate or overwrite it; verify its receipt.
	if found,e:=realExportDir(finalDir);e!=nil{return fail(e)}else if found{
		if !resumable{return fail(errors.New("bill export output already exists"))}
		cp,_,_,e:=openBillResume(ctx,finalDir,job,start,end,&analyticsBillBudget{limit:r.maxBytes},true)
		if e!=nil{return fail(e)}
		if e=cp.verifyPublication(ctx);e!=nil{return fail(e)}
		if e=r.beginBillPublication(job.ID);e!=nil{return fail(e)}
		if e=syncBillDir(filepath.Dir(finalDir));e!=nil{return e}
		if e=r.finishBillPublication(job.ID,cp.index.Totals,cp.index.Publication.Artifacts,cp.index.Publication.ExcelWarning);e!=nil{return e}
		committed=true
		if e=cleanupPublishedBillCheckpoint(root,job.ID);e!=nil{log.Printf("analytics bill %s checkpoint cleanup: %v",job.ID,e)}
		return nil
	}
	var manifest Manifest
	manifest,err=r.store.Version(job.Scope.SnapshotID)
	if resumable{
		// Fresh jobs can use the verified version cache. A recovered job or
		// evicted version must verify its admitted fingerprint and facts.
		if job.Restarts>0||err!=nil{
			manifest,err=r.store.loadPinnedExportManifest(ctx,job.Scope.SnapshotID,start.Unix(),end.Unix(),job.SnapshotHash)
   if errors.Is(err,errLogExportSnapshot){err=ErrAnalyticsBillUnavailable}
		}else{
			hash,e:=exportFingerprint(manifest)
			if e!=nil||hash!=job.SnapshotHash{err=ErrAnalyticsBillUnavailable}
		}
	}
	if err!=nil{return fail(err)}
	if manifest.ID!=job.Scope.SnapshotID{return fail(ErrAnalyticsBillUnavailable)}
	if !job.Scope.AllowIncomplete&&(manifest.CoverageStart<=0||manifest.DataAsOf<=0||start.Unix()<manifest.CoverageStart||end.Unix()>manifest.DataAsOf){return fail(ErrAnalyticsBillIncomplete)}
	var totals analyticsBillTotals
	breakdown:=make(billBreakdown)
	budget:=&analyticsBillBudget{limit:r.maxBytes}
	artifacts:=make([]AnalyticsBillArtifact,0)
	next:=start
	var cp *billResumeCheckpoint
	if resumable{
		cp,breakdown,next,err=openBillResume(ctx,stagingDir,job,start,end,budget,false)
		if err!=nil{return fail(err)}
		totals=cp.index.Totals
		artifacts=append(artifacts,cp.index.Details...)
	}else{
		if err=os.RemoveAll(stagingDir);err!=nil{return fail(err)}
		if err=os.MkdirAll(stagingDir,0700);err!=nil{return fail(err)}
	}
	if err=r.jobs.SetProgress(job.ID,"starting",totals.Rows,totals.NetQuota,next.Format(time.DateOnly));err!=nil{return fail(err)}
	for day:=next;day.Before(end);day=day.AddDate(0,0,1){
		if err=ctx.Err();err!=nil{return fail(err)}
		dayEnd:=day.AddDate(0,0,1)
		current,parts,e:=r.writeBillDay(ctx,job.ID,manifest,job.Scope,day,dayEnd,stagingDir,budget,breakdown,totals)
		if e!=nil{return fail(e)}
		for _,artifact:=range parts{
			artifact.Path=billCheckpointPath(job.ID,artifact.Name)
			artifact.ExpiresAt=time.Now().Add(r.retention).Unix()
			artifacts=append(artifacts,artifact)
		}
		totals=current
		if cp!=nil{
			if e=cp.commitDay(ctx,dayEnd,totals,artifacts,breakdown);e!=nil{return fail(e)}
		}
		if e=r.jobs.SetProgress(job.ID,"generating",totals.Rows,totals.NetQuota,day.Format(time.DateOnly));e!=nil{return fail(e)}
	}
	// Refresh detail expiry consistently before the ZIP manifest is written.
	if cp!=nil{
		expires:=time.Now().Add(r.retention).Unix()
		for i:=range artifacts{artifacts[i].ExpiresAt=expires}
	}

 totals.NetQuota = totals.ConsumeQuota - totals.RefundQuota
	summaryName := "汇总.csv"
	summaryPath := filepath.Join(stagingDir, summaryName)
	summary, err := r.writeBillSummaryWithBudget(summaryPath, job.Scope, manifest, totals, budget)
	if err != nil {
		return fail(err)
	}
	summary.Path = filepath.ToSlash(filepath.Join("exports", "bills", job.ID, summaryName))
	summary.ExpiresAt = time.Now().Add(r.retention).Unix()
	artifacts = append(artifacts, summary)
 for _,kind:=range []string{billGroupSummary,billTokenSummary}{
  artifact,e:=r.writeBillBreakdown(ctx,stagingDir,kind,breakdown,job.Scope.Currency,budget)
  if e!=nil{return fail(e)}
  artifact.Path=filepath.ToSlash(filepath.Join("exports","bills",job.ID,artifact.Name))
  artifact.ExpiresAt=summary.ExpiresAt
  artifacts=append(artifacts,artifact)
 }
 // CSV and the archive manifest are the primary, exact accounting output.
 // Excel is derived from the same CSV files, and is not part of the ZIP index.
 csvArtifacts:=append([]AnalyticsBillArtifact(nil),artifacts...)

	manifestData := analyticsBillManifest{
		Version: 1, JobID: job.ID, SnapshotID: manifest.ID,
		SnapshotDataAsOf: manifest.DataAsOf, SnapshotGeneratedAt: manifest.GeneratedAt,
		GeneratedAt: time.Now().Unix(), Scope: job.Scope, Totals: totals, Artifacts: csvArtifacts,
	}
	manifestPath := filepath.Join(stagingDir, "manifest.json")
	data, err := json.MarshalIndent(manifestData, "", "  ")
	if err != nil {
		return fail(err)
	}
	if err := budget.reserve(int64(len(data))); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(manifestPath, data, 0600); err != nil {
		return fail(err)
	}
	if err := syncFile(manifestPath); err != nil {
		return fail(err)
	}
	manifestArtifact := AnalyticsBillArtifact{
		ID: "manifest", Kind: "manifest", Name: "manifest.json",
		Path:  filepath.ToSlash(filepath.Join("exports", "bills", job.ID, "manifest.json")),
		Bytes: int64(len(data)), SHA256: digestBytes(data), ExpiresAt: time.Now().Add(r.retention).Unix(),
	}
	artifacts = append(artifacts, manifestArtifact)
	if err:=r.jobs.SetProgress(job.ID,"archive",totals.Rows,totals.NetQuota,"");err!=nil{return fail(err)}
	archiveArtifact, err := r.writeBillArchive(ctx, stagingDir, append(csvArtifacts,manifestArtifact), budget)
	if err != nil {
		return fail(err)
	}
	archiveArtifact.Path = filepath.ToSlash(filepath.Join("exports", "bills", job.ID, archiveArtifact.Name))
	archiveArtifact.ExpiresAt = time.Now().Add(r.retention).Unix()
	artifacts = append(artifacts, archiveArtifact)
	// An Excel-only failure must not discard the already complete CSV/ZIP.
	// Cancellation of the bill itself still cancels publication.
	if err:=r.jobs.SetProgress(job.ID,"excel",totals.Rows,totals.NetQuota,"");err!=nil{return fail(err)}
	excelWarning:=""
	excels,excelErr:=r.writeBillExcelVolumes(ctx,stagingDir,csvArtifacts,budget)
	if excelErr!=nil {
		if ctx.Err()!=nil{return fail(ctx.Err())}
		log.Printf("analytics bill %s Excel generation failed: %v",job.ID,excelErr)
		excelWarning="BILL_EXCEL_GENERATION_FAILED"
	}else{
		for _,excel:=range excels{
			excel.Path=filepath.ToSlash(filepath.Join("exports","bills",job.ID,excel.Name))
			excel.ExpiresAt=archiveArtifact.ExpiresAt
			artifacts=append(artifacts,excel)
		}
	}
	if err=ctx.Err();err!=nil{return fail(err)}
	if found,e:=realExportDir(finalDir);e!=nil{return fail(e)}else if found{return fail(errors.New("bill export output already exists"))}
	if cp!=nil{
		if err=cp.preparePublication(artifacts,excelWarning);err!=nil{return fail(err)}
	}
	// Serialize the cancel request with the durable publication transition.
	// After this boundary the rename/terminal journal must finish.
	if err=ctx.Err();err!=nil{return fail(err)}
	if err=r.beginBillPublication(job.ID);err!=nil{return fail(err)}
	if err=os.Rename(stagingDir,finalDir);err!=nil{return fail(err)}
	committed=true
	if err=syncBillDir(filepath.Dir(finalDir));err!=nil{
		if resumable{return err}
		return fail(err)
	}
 if r.afterRename!=nil{if err=r.afterRename();err!=nil{return err}}
	if err=r.finishBillPublication(job.ID,totals,artifacts,excelWarning);err!=nil{return err}
	if resumable{
		if e:=cleanupPublishedBillCheckpoint(root,job.ID);e!=nil{log.Printf("analytics bill %s checkpoint cleanup: %v",job.ID,e)}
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
			_, err = io.Copy(entry, billArchiveReader{ctx:ctx,root:stagingDir,reader:source})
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

// Check cancellation and free disk between bounded archive reads, not only
// between files (a single detail part can be large).
type billArchiveReader struct{
 ctx context.Context
 root string
 reader io.Reader
}
func (r billArchiveReader) Read(p []byte)(int,error){
 if e:=r.ctx.Err();e!=nil{return 0,e}
 if e:=checkFree(r.root);e!=nil{return 0,e}
 return r.reader.Read(p)
}

func (r *AnalyticsBillRunner) writeBillDay(ctx context.Context, jobID string, manifest Manifest, scope AnalyticsBillScope, day, end time.Time, dir string, budget *analyticsBillBudget, breakdown billBreakdown, prior analyticsBillTotals) (analyticsBillTotals, []AnalyticsBillArtifact, error) {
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
	partRows:=r.detailPartRows
	if partRows<=0||partRows>analyticsBillDetailPartLimit{partRows=analyticsBillDetailPartLimit}
	current:=prior
	parts,err:=writeBillDetailParts(ctx,dir,day.Format(time.DateOnly),partRows,r.maxBytes,budget,func(emit func([]string)error)error{
		return r.store.exportOrderedRows(ctx,manifest,exportScanSpec{start:day.Unix(),end:end.Unix(),predicate:where,args:args,bill:true},dir,budget,func(record Record)error{
			quota:=intValue(record["quota"])
			var total *int64
			switch intValue(record["type"]){
			case 2:total=&current.ConsumeQuota
			case 6:total=&current.RefundQuota
			default:return errors.New("invalid bill log type")
			}
			if e:=addBillPreviewInt(total,quota);e!=nil{return e}
			if e:=addBillPreviewInt(&current.Rows,1);e!=nil{return e}
			current.NetQuota=current.ConsumeQuota-current.RefundQuota
			if e:=breakdown.add(record);e!=nil{return e}
			line:=append(csvRow(record,scope.Currency),strconv.FormatInt(quota,10))
			if e:=emit(line);e!=nil{return e}
			if (current.Rows-prior.Rows)%1000==0{
				if e:=r.jobs.SetProgress(jobID,"generating",current.Rows,current.NetQuota,day.Format(time.DateOnly));e!=nil{return e}
			}
			return nil
		})
	})
	if err!=nil{return prior,nil,err}
	return current,parts,nil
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

func (r *AnalyticsBillRunner) failRun(ctx context.Context,jobID string,err error)error{
	// Do not confuse a user cancellation with service shutdown. Persisting
	// the intent in the job journal makes the distinction survive SIGKILL.
	job,ok:=r.jobs.Get(jobID)
	if ok&&job.CancelRequested{return r.fail(jobID,context.Canceled)}
	if ok&&billResumable(job)&&errors.Is(ctx.Err(),context.Canceled){
		_ = r.jobs.Update(jobID,func(j *AnalyticsBillJob)error{
			if isAnalyticsBillTerminal(j.State){return nil}
			if j.CancelRequested{j.State,j.Phase,j.Error=analyticsBillStateCanceled,"canceled",context.Canceled.Error()}else{j.Phase,j.Error="recovering",""}
			return nil
		})
		return ctx.Err()
	}
	return r.fail(jobID,err)
}
func(r *AnalyticsBillRunner)beginBillPublication(id string)error{
	return r.jobs.Update(id,func(j *AnalyticsBillJob)error{
		if j.CancelRequested||j.State==analyticsBillStateCanceled{return context.Canceled}
		if j.State!=analyticsBillStatePending&&j.State!=analyticsBillStateRunning{return ErrAnalyticsBillInvalid}
		j.State,j.Phase=analyticsBillStateRunning,"publishing"
		return nil
	})
}
func(r *AnalyticsBillRunner)finishBillPublication(id string,totals analyticsBillTotals,artifacts []AnalyticsBillArtifact,warning string)error{
	return r.jobs.Update(id,func(j *AnalyticsBillJob)error{
		if j.State!=analyticsBillStateRunning||j.Phase!="publishing"||j.CancelRequested{return ErrAnalyticsBillInvalid}
		j.State,j.Phase,j.Error=analyticsBillStateSucceeded,"published",""
		j.Rows,j.Quota,j.CurrentDate=totals.Rows,totals.NetQuota,""
		j.Artifacts=append([]AnalyticsBillArtifact(nil),artifacts...)
		j.ExcelWarning=warning
		return nil
	})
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
