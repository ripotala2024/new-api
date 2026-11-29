package service

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

const (
	billBatchSize       = 1000
	billQueryTimeout    = 10 * time.Second
	billBatchPause      = 25 * time.Millisecond
	billReadTimeout     = 30 * time.Minute
	billSnapshotRowSize = 4 << 20
)

type billSnapshot struct {
	TakenAt int64             `json:"taken_at"`
	Format  int               `json:"format"`
	Days    []billSnapshotDay `json:"days"`
}

type billSnapshotDay struct {
	Date   string `json:"date"`
	Rows   int64  `json:"rows"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type billSnapshotRow struct {
	Log      model.Log      `json:"log"`
	Aux      LogExportOther `json:"aux"`
	AuxValid bool           `json:"aux_valid"`
}

type billProgress struct {
	model.BillExportProgress
	taskID, runnerID, billID string
	updated                  time.Time
	step                     string
	batch                    billSnapshotBatchLog
	snapshotContextErr       error
}

func (p *billProgress) update(force bool) error {
	if !force && time.Since(p.updated) < time.Second {
		return nil
	}
	p.updated = time.Now()
	err := model.UpdateSystemTaskState(p.taskID, p.runnerID, p.BillExportProgress)
	if err != nil {
		p.step = "update_progress"
	}
	return err
}

func executeBillExport(ctx context.Context, bill *model.BillExport, runnerID string) (runErr error) {
	started := time.Now()
	progress := billProgress{taskID: bill.TaskID, runnerID: runnerID, billID: bill.ID, step: "load_config"}
	progress.Phase = "checking"
	budget := &billDiskBudget{}
	defer func() {
		if runErr != nil {
			logger.LogWarn(ctx, fmt.Sprintf("bill export execution stopped: %s elapsed_ms=%d used_bytes=%d limit_bytes=%d %s",
				progress.logFields(), time.Since(started).Milliseconds(), budget.used, budget.limit, billExportErrorFields(runErr)))
		}
	}()
	cfg, err := loadBillExportConfig()
	if err != nil {
		return err
	}
	budget.limit = cfg.maxBytes
	progress.step = "decode_scope"
	var condition billCondition
	if err := common.UnmarshalJsonStr(bill.Scope, &condition); err != nil {
		return err
	}
	progress.step = "validate_scope"
	if condition.Format != billFormatVersion || !condition.Money.QuotaPerUnit.IsPositive() || !condition.Money.Rate.IsPositive() {
		return ErrBillExportUnavailable
	}
	logger.LogInfo(ctx, fmt.Sprintf("bill export scope loaded: %s start=%q end=%q days=%d log_db=%s reuse_snapshot=%t",
		progress.logFields(), condition.StartDate, condition.EndDate, condition.totalDays(), common.LogDatabaseType(), bill.SnapshotTaskID != ""))
	progress.step = "open_storage"
	root, err := os.OpenRoot(cfg.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	attempt := filepath.Join(bill.ID, bill.TaskID)
	progress.step = "create_attempt_directory"
	if err := root.MkdirAll(attempt, 0700); err != nil {
		return err
	}
	if err := progress.update(true); err != nil {
		return err
	}

	var snapshot billSnapshot
	snapshotDir := filepath.Join(attempt, "snapshot")
	if bill.SnapshotTaskID == "" {
		progress.step = "verify_source"
		if cfg.sourceKey != condition.SourceKey {
			return ErrBillExportUnavailable
		}
		progress.step = "create_snapshot_directory"
		if err := root.Mkdir(snapshotDir, 0700); err != nil {
			return err
		}
		snapshot, err = extractBillSnapshot(ctx, root, snapshotDir, budget, condition, &progress)
		if err != nil {
			if cleanupErr := root.RemoveAll(snapshotDir); cleanupErr != nil {
				logger.LogWarn(ctx, fmt.Sprintf("bill export snapshot cleanup failed: %s %s", progress.logFields(), billExportErrorFields(cleanupErr)))
			}
			return err
		}
		progress.step = "save_snapshot_state"
		if err := model.SaveBillExportSnapshot(ctx, bill.ID, bill.TaskID, runnerID, snapshot.TakenAt); err != nil {
			return err
		}
	} else {
		progress.step = "load_snapshot"
		snapshotDir = filepath.Join(bill.ID, bill.SnapshotTaskID, "snapshot")
		snapshot, err = loadBillSnapshot(root, snapshotDir, bill.SnapshotAt, condition, budget)
		if err != nil {
			return err
		}
	}
	logger.LogInfo(ctx, fmt.Sprintf("bill export snapshot ready: %s days=%d used_bytes=%d", progress.logFields(), len(snapshot.Days), budget.used))

	progress.Phase, progress.CurrentDate, progress.DaysCompleted, progress.RowsProcessed = "generating", "", 0, 0
	progress.batch = billSnapshotBatchLog{}
	progress.step = "enter_generation"
	if err := progress.update(true); err != nil {
		return err
	}
	filesDir := filepath.Join(attempt, "files")
	progress.step = "create_files_directory"
	if err := root.Mkdir(filesDir, 0700); err != nil {
		return err
	}
	expiresAt := time.Now().Add(cfg.retention).Unix()
	logger.LogInfo(ctx, "bill export generating files: "+progress.logFields())
	files, err := generateBillFiles(ctx, root, cfg.dir, snapshotDir, filesDir, budget, bill, condition, snapshot, expiresAt, &progress)
	if err != nil {
		if cleanupErr := root.RemoveAll(filesDir); cleanupErr != nil {
			logger.LogWarn(ctx, fmt.Sprintf("bill export file cleanup failed: %s %s", progress.logFields(), billExportErrorFields(cleanupErr)))
		}
		return err
	}
	progress.step = "encode_artifacts"
	encoded, err := common.Marshal(files)
	if err != nil {
		return err
	}
	progress.step = "publish_artifacts"
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := model.PublishBillExport(bill.ID, bill.TaskID, runnerID, string(encoded), expiresAt); err != nil {
		return err
	}
	logger.LogInfo(ctx, fmt.Sprintf("bill export artifacts published: %s files=%d used_bytes=%d", progress.logFields(), len(files), budget.used))
	return nil
}

func extractBillSnapshot(parent context.Context, root *os.Root, dir string, budget *billDiskBudget, condition billCondition, progress *billProgress) (billSnapshot, error) {
	var snapshot billSnapshot
	progress.Phase, progress.step = "extracting", "check_retention"
	if err := condition.checkRetentionBoundary(parent); err != nil {
		return snapshot, err
	}
	progress.step = "check_consume_logging"
	if !common.LogConsumeEnabled && condition.OpenPeriod {
		return snapshot, ErrBillExportUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, billReadTimeout)
	defer func() {
		progress.snapshotContextErr = ctx.Err()
		cancel()
	}()
	progress.step = "open_database_pools"
	logDB := model.LOG_DB
	pool, err := model.DB.DB()
	if err != nil {
		return snapshot, err
	}
	logPool, err := logDB.DB()
	if err != nil {
		return snapshot, err
	}
	sharedPool := logPool == pool
	if sharedPool && pool.Stats().MaxOpenConnections == 1 {
		return snapshot, errBillUnsupportedSource
	}

	progress.step = "check_snapshot_support"
	opts := sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	checkCtx, checkCancel := context.WithTimeout(ctx, billQueryTimeout)
	switch {
	case common.UsingLogDatabase(common.DatabaseTypeSQLite):
		var mode string
		err = logDB.WithContext(checkCtx).Raw("PRAGMA journal_mode").Scan(&mode).Error
		if err == nil && !strings.EqualFold(mode, "wal") {
			err = errBillUnsupportedSource
		}
		// The SQLite driver doesn't expose an isolation setting. It takes one
		// WAL read snapshot on the first SELECT; this path performs no writes.
		opts = sql.TxOptions{ReadOnly: true}
	case common.UsingLogDatabase(common.DatabaseTypeMySQL):
		var engine string
		err = logDB.WithContext(checkCtx).Raw("SELECT engine FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", "logs").Scan(&engine).Error
		if err == nil && !strings.EqualFold(engine, "InnoDB") {
			err = errBillUnsupportedSource
		}
	case !common.UsingLogDatabase(common.DatabaseTypePostgreSQL):
		err = errBillUnsupportedSource
	}
	checkCancel()
	if err != nil {
		return snapshot, err
	}
	progress.step = "begin_snapshot_transaction"
	tx := logDB.WithContext(ctx).Begin(&opts)
	if tx.Error != nil {
		return snapshot, tx.Error
	}
	defer tx.Rollback()
	if len(condition.Sites) != 0 {
		// 既有账单仍按创建时冻结的来源范围提取。
		progress.step = "check_archive_source"
		checkCtx, checkCancel = context.WithTimeout(ctx, billQueryTimeout)
		var archived []int
		err = tx.WithContext(checkCtx).Model(&model.Log{}).Where("site IN ? AND source_id <> 0", condition.Sites).Limit(1).Pluck("id", &archived).Error
		checkCancel()
		if err != nil {
			return snapshot, err
		}
		if len(archived) != 0 {
			return snapshot, errBillSourceConflict
		}
	}
	snapshot = billSnapshot{TakenAt: time.Now().Unix(), Format: billFormatVersion, Days: make([]billSnapshotDay, 0, condition.totalDays())}
	logger.LogInfo(ctx, fmt.Sprintf("bill export snapshot started: %s batch_size=%d batch_timeout_ms=%d snapshot_timeout_ms=%d batch_pause_ms=%d shared_db_pool=%t",
		progress.logFields(), billBatchSize, billQueryTimeout.Milliseconds(), billReadTimeout.Milliseconds(), billBatchPause.Milliseconds(), sharedPool))
	channelsDB := model.DB
	if sharedPool {
		channelsDB = tx
	}
	for d := time.Unix(condition.StartAt, 0).In(billLocation); d.Unix() < condition.EndAt; d = d.AddDate(0, 0, 1) {
		day := billSnapshotDay{Date: d.Format(time.DateOnly)}
		progress.CurrentDate, progress.step = day.Date, "start_snapshot_day"
		progress.batch = billSnapshotBatchLog{}
		if err := progress.update(true); err != nil {
			return snapshot, err
		}
		dayStarted := time.Now()
		nextReport := dayStarted.Add(15 * time.Second)
		logger.LogInfo(ctx, "bill export snapshot day started: "+progress.logFields())
		query := model.BillExportQuery{Sites: condition.Sites, UserID: condition.UserID, TokenID: condition.TokenID, Group: condition.Group,
			DayStart: d.Unix(), DayEnd: d.AddDate(0, 0, 1).Unix(), CursorAt: d.Unix(), BatchSize: billBatchSize}
		progress.step = "open_snapshot_file"
		file, err := writeBillFile(root, filepath.Join(dir, day.Date+".jsonl"), budget, func(w io.Writer) error {
			buf := bufio.NewWriterSize(w, 64<<10)
			for {
				progress.step = "start_snapshot_batch"
				if err := ctx.Err(); err != nil {
					return err
				}
				progress.batch = billSnapshotBatchLog{
					number: progress.batch.number + 1, cursorAt: query.CursorAt, cursorID: query.CursorID, started: time.Now(),
				}
				batch := &progress.batch
				progress.step = "query_logs"
				pageCtx, stop := context.WithTimeout(ctx, billQueryTimeout)
				page, err := model.QueryBillExportBatch(pageCtx, tx, query)
				batch.queryElapsed, batch.returned = time.Since(batch.started), len(page)
				if err == nil {
					progress.step = "lookup_channels"
					channelsStarted := time.Now()
					err = loadBillChannels(pageCtx, channelsDB, page)
					batch.channelsElapsed = time.Since(channelsStarted)
				}
				if err != nil {
					batch.contextErr = pageCtx.Err()
				}
				stop()
				if err != nil {
					return err
				}
				progress.step = "write_snapshot_rows"
				for _, row := range page {
					if err := ctx.Err(); err != nil {
						return err
					}
					query.CursorAt, query.CursorID = row.CreatedAt, row.Id
					// MySQL may use a case-insensitive collation. Keep exact labels.
					if (len(condition.Sites) != 0 && !slices.Contains(condition.Sites, row.Site)) || (condition.Group != "" && row.Group != condition.Group) {
						continue
					}
					var aux LogExportOther
					valid := row.Other != "" && common.UnmarshalJsonStr(row.Other, &aux) == nil
					if !valid {
						aux = LogExportOther{}
					}
					row.Other = ""
					data, err := common.Marshal(billSnapshotRow{Log: row, Aux: aux, AuxValid: valid})
					if err != nil {
						progress.step = "encode_snapshot_row"
						batch.rowID, batch.rowAt = row.Id, row.CreatedAt
						return err
					}
					if len(data) >= billSnapshotRowSize-1 {
						progress.step = "check_snapshot_row_size"
						batch.rowID, batch.rowAt, batch.rowBytes = row.Id, row.CreatedAt, len(data)
						return errBillSnapshotRowTooLarge
					}
					if _, err := buf.Write(data); err != nil {
						batch.rowID, batch.rowAt, batch.rowBytes = row.Id, row.CreatedAt, len(data)
						return err
					}
					if err := buf.WriteByte('\n'); err != nil {
						batch.rowID, batch.rowAt, batch.rowBytes = row.Id, row.CreatedAt, len(data)
						return err
					}
					day.Rows++
					progress.RowsProcessed++
				}
				if err := progress.update(false); err != nil {
					return err
				}
				if now := time.Now(); !now.Before(nextReport) {
					logger.LogInfo(ctx, fmt.Sprintf("bill export snapshot progress: %s day_rows=%d used_bytes=%d",
						progress.logFields(), day.Rows, budget.used))
					nextReport = now.Add(15 * time.Second)
				}
				if len(page) < billBatchSize {
					progress.step = "flush_snapshot_file"
					if err := buf.Flush(); err != nil {
						return err
					}
					progress.step = "seal_snapshot_file"
					return nil
				}
				progress.step = "wait_next_snapshot_batch"
				timer := time.NewTimer(billBatchPause)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
		})
		if err != nil {
			return snapshot, fmt.Errorf("提取 %s: %w", day.Date, err)
		}
		day.Bytes, day.SHA256 = file.Bytes, file.SHA256
		snapshot.Days = append(snapshot.Days, day)
		progress.DaysCompleted++
		logger.LogInfo(ctx, fmt.Sprintf("bill export snapshot day completed: %s day_rows=%d day_bytes=%d day_elapsed_ms=%d",
			progress.logFields(), day.Rows, day.Bytes, time.Since(dayStarted).Milliseconds()))
	}
	progress.batch = billSnapshotBatchLog{}
	progress.step = "commit_snapshot_transaction"
	if err := tx.Commit().Error; err != nil {
		return snapshot, err
	}
	progress.step = "recheck_retention"
	if err := condition.checkRetentionBoundary(parent); err != nil {
		return snapshot, err
	}
	progress.step = "encode_snapshot_manifest"
	data, err := common.Marshal(snapshot)
	if err != nil {
		return snapshot, err
	}
	progress.step = "write_snapshot_manifest"
	_, err = writeBillFile(root, filepath.Join(dir, "snapshot.json"), budget, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
	return snapshot, err
}

func loadBillChannels(ctx context.Context, db *gorm.DB, logs []model.Log) error {
	ids := map[int]string{}
	for _, row := range logs {
		if row.ChannelId != 0 {
			ids[row.ChannelId] = ""
		}
	}
	keys := make([]int, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	// Keep SQLite's parameter limit even when the batch spans many channels.
	for batch := range slices.Chunk(keys, 500) {
		var channels []struct {
			Id   int
			Name string
		}
		if err := db.WithContext(ctx).Model(&model.Channel{}).Select("id", "name").Where("id IN ?", batch).Find(&channels).Error; err != nil {
			return err
		}
		for _, channel := range channels {
			ids[channel.Id] = channel.Name
		}
	}
	for i := range logs {
		logs[i].ChannelName = ids[logs[i].ChannelId]
	}
	return nil
}

func loadBillSnapshot(root *os.Root, dir string, at int64, condition billCondition, budget *billDiskBudget) (billSnapshot, error) {
	var snapshot billSnapshot
	file, err := root.Open(filepath.Join(dir, "snapshot.json"))
	if err != nil {
		return snapshot, ErrBillSnapshotInvalid
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil || common.Unmarshal(data, &snapshot) != nil || snapshot.TakenAt != at || snapshot.Format != condition.Format || len(snapshot.Days) != condition.totalDays() {
		return snapshot, ErrBillSnapshotInvalid
	}
	budget.used = int64(len(data))
	for i, day := range snapshot.Days {
		expected := time.Unix(condition.StartAt, 0).In(billLocation).AddDate(0, 0, i).Format(time.DateOnly)
		if day.Date != expected || day.Rows < 0 || day.Bytes < 0 || len(day.SHA256) != 64 {
			return snapshot, ErrBillSnapshotInvalid
		}
		if day.Bytes > budget.limit-budget.used {
			return snapshot, errBillDiskBudget
		}
		budget.used += day.Bytes
	}
	return snapshot, nil
}
