package mirror

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"
)

const billPublicationRecoveryTimeout = 2 * time.Hour
const billPublicationRetryRequired = "BILL_PUBLICATION_RETRY_REQUIRED"

func billPublicationPending(job AnalyticsBillJob) bool {
	return billResumable(job) && !job.CancelRequested && job.State == analyticsBillStateRunning &&
		(job.Phase == "publishing" || job.Phase == "publication_pending")
}

// Only inspect the owned job directory and receipt, never select another
// snapshot. This path must not fall through to SQL or regenerate the bill.
func (r *AnalyticsBillRunner) RecoverPublication(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	job, ok := r.jobs.Get(id)
	if !ok {
		return ErrAnalyticsBillNotFound
	}
	if job.State == analyticsBillStateSucceeded {
		return nil
	}
	if !billPublicationPending(job) {
		return ErrAnalyticsBillInvalid
	}
	return r.reconcilePublication(ctx, job)
}

// Caller holds r.mu. A committed staging receipt can also be retried when
// the rename itself did not finish. A corrupt receipt is terminal, with
// no artifact list; a transient I/O/journal error leaves it retryable.
func (r *AnalyticsBillRunner) reconcilePublication(ctx context.Context, job AnalyticsBillJob) error {
	if !billResumable(job) || job.CancelRequested {
		return ErrAnalyticsBillInvalid
	}
	if e := validateAnalyticsBillScope(job.Scope); e != nil {
		return r.fail(job.ID, e)
	}
	start, end, e := analyticsBillPeriod(job.Scope.StartDate, job.Scope.EndDate)
	if e != nil {
		return r.fail(job.ID, e)
	}
	root := r.store.Root
	finalDir := filepath.Join(root, "exports", "bills", job.ID)
	stage := analyticsBillStagingDir(root, job.ID)
	for _, parent := range []string{filepath.Join(root, "exports"), filepath.Dir(finalDir)} {
		exists, err := realExportDir(parent)
		if err != nil {
			return err
		}
		if !exists {
			return r.fail(job.ID, errBillResumeCheckpoint)
		}
	}
	published, e := realExportDir(finalDir)
	if e != nil {
		return e
	}
	source := stage
	if published {
		source = finalDir
	}
	cp, _, _, e := openBillResume(ctx, source, job, start, end, &analyticsBillBudget{limit: r.maxBytes}, true)
	if e == nil {
		e = cp.verifyPublication(ctx)
	}
	if e != nil {
		if errors.Is(e, errBillResumeCheckpoint) || errors.Is(e, errExportCheckpoint) || errors.Is(e, os.ErrNotExist) {
			// Leave a renamed directory intact for investigation; it is
			// never exposed as a successful bill without verified metadata.
			err := r.fail(job.ID, errBillResumeCheckpoint)
			if current, ok := r.jobs.Get(job.ID); ok && isAnalyticsBillTerminal(current.State) && !published {
				if cleanup := removeBillStaging(root, job.ID); cleanup != nil {
					log.Printf("analytics bill %s staging cleanup: %v", job.ID, cleanup)
				}
			}
			return err
		}
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = r.beginBillPublication(job.ID); e != nil {
		return e
	}
	if !published {
		if e = os.Rename(stage, finalDir); e != nil {
			return e
		}
	}
	// The rename crosses directories on the same data volume. Persist both
	// parent directory updates before exposing terminal success.
	if e = syncBillDir(filepath.Dir(stage)); e != nil {
		return e
	}
	if e = syncBillDir(filepath.Dir(finalDir)); e != nil {
		return e
	}
	if e = r.finishBillPublication(job.ID, cp.index.Totals, cp.index.Publication.Artifacts, cp.index.Publication.ExcelWarning); e != nil {
		return e
	}
	if e = cleanupPublishedBillCheckpoint(root, job.ID); e != nil {
		log.Printf("analytics bill %s checkpoint cleanup: %v", job.ID, e)
	}
	return nil
}
