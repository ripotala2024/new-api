package service

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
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
	taskID, runnerID string
	updated          time.Time
}

func (p *billProgress) update(force bool) error {
	if !force && time.Since(p.updated) < time.Second {
		return nil
	}
	p.updated = time.Now()
	return model.UpdateSystemTaskState(p.taskID, p.runnerID, p.BillExportProgress)
}

func executeBillExport(ctx context.Context, bill *model.BillExport, runnerID string) error {
	cfg, err := loadBillExportConfig()
	if err != nil {
		return err
	}
	var condition billCondition
	if err := common.UnmarshalJsonStr(bill.Scope, &condition); err != nil {
		return err
	}
	if condition.Format != billFormatVersion || !condition.Money.QuotaPerUnit.IsPositive() || !condition.Money.Rate.IsPositive() {
		return ErrBillExportUnavailable
	}
	root, err := os.OpenRoot(cfg.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	attempt := filepath.Join(bill.ID, bill.TaskID)
	if err := root.MkdirAll(attempt, 0700); err != nil {
		return err
	}
	budget := &billDiskBudget{limit: cfg.maxBytes}
	progress := billProgress{taskID: bill.TaskID, runnerID: runnerID}
	progress.Phase = "checking"
	if err := progress.update(true); err != nil {
		return err
	}

	var snapshot billSnapshot
	snapshotDir := filepath.Join(attempt, "snapshot")
	if bill.SnapshotTaskID == "" {
		if cfg.sourceKey != condition.SourceKey || !slices.Equal(cfg.sites, condition.Sites) {
			return ErrBillExportUnavailable
		}
		if err := root.Mkdir(snapshotDir, 0700); err != nil {
			return err
		}
		snapshot, err = extractBillSnapshot(ctx, cfg, root, snapshotDir, budget, condition, &progress)
		if err != nil {
			_ = root.RemoveAll(snapshotDir)
			return err
		}
		if err := model.SaveBillExportSnapshot(ctx, bill.ID, bill.TaskID, runnerID, snapshot.TakenAt); err != nil {
			return err
		}
	} else {
		snapshotDir = filepath.Join(bill.ID, bill.SnapshotTaskID, "snapshot")
		snapshot, err = loadBillSnapshot(root, snapshotDir, bill.SnapshotAt, condition, budget)
		if err != nil {
			return err
		}
	}

	progress.Phase, progress.CurrentDate, progress.DaysCompleted, progress.RowsProcessed = "generating", "", 0, 0
	if err := progress.update(true); err != nil {
		return err
	}
	filesDir := filepath.Join(attempt, "files")
	if err := root.Mkdir(filesDir, 0700); err != nil {
		return err
	}
	expiresAt := time.Now().Add(cfg.retention).Unix()
	files, err := generateBillFiles(ctx, root, cfg.dir, snapshotDir, filesDir, budget, bill, condition, snapshot, expiresAt, &progress)
	if err != nil {
		_ = root.RemoveAll(filesDir)
		return err
	}
	encoded, err := common.Marshal(files)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return model.PublishBillExport(bill.ID, bill.TaskID, runnerID, string(encoded), expiresAt)
}

func extractBillSnapshot(parent context.Context, cfg billExportConfig, root *os.Root, dir string, budget *billDiskBudget, condition billCondition, progress *billProgress) (billSnapshot, error) {
	var snapshot billSnapshot
	if err := checkBillCoverage(parent, cfg, condition.StartAt); err != nil {
		return snapshot, err
	}
	if !common.LogConsumeEnabled && condition.OpenPeriod {
		return snapshot, ErrBillExportUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, billReadTimeout)
	defer cancel()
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
	tx := logDB.WithContext(ctx).Begin(&opts)
	if tx.Error != nil {
		return snapshot, tx.Error
	}
	defer tx.Rollback()
	checkCtx, checkCancel = context.WithTimeout(ctx, billQueryTimeout)
	var archived []int
	// This is a bounded probe, not a COUNT. Zero-ID archives with a matching
	// label cannot be mechanically distinguished; deployment must verify aliases.
	err = tx.WithContext(checkCtx).Model(&model.Log{}).Where("site IN ? AND source_id <> 0", condition.Sites).Limit(1).Pluck("id", &archived).Error
	checkCancel()
	if err != nil {
		return snapshot, err
	}
	if len(archived) != 0 {
		return snapshot, errBillSourceConflict
	}
	snapshot = billSnapshot{TakenAt: time.Now().Unix(), Format: billFormatVersion, Days: make([]billSnapshotDay, 0, condition.totalDays())}
	progress.Phase = "extracting"
	channelsDB := model.DB
	if sharedPool {
		channelsDB = tx
	}
	for d := time.Unix(condition.StartAt, 0).In(billLocation); d.Unix() < condition.EndAt; d = d.AddDate(0, 0, 1) {
		day := billSnapshotDay{Date: d.Format(time.DateOnly)}
		progress.CurrentDate = day.Date
		if err := progress.update(true); err != nil {
			return snapshot, err
		}
		query := model.BillExportQuery{Sites: condition.Sites, UserID: condition.UserID, TokenID: condition.TokenID, Group: condition.Group,
			DayStart: d.Unix(), DayEnd: d.AddDate(0, 0, 1).Unix(), CursorAt: d.Unix(), BatchSize: billBatchSize}
		file, err := writeBillFile(root, filepath.Join(dir, day.Date+".jsonl"), budget, func(w io.Writer) error {
			buf := bufio.NewWriterSize(w, 64<<10)
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				pageCtx, stop := context.WithTimeout(ctx, billQueryTimeout)
				page, err := model.QueryBillExportBatch(pageCtx, tx, query)
				if err == nil {
					err = loadBillChannels(pageCtx, channelsDB, page)
				}
				stop()
				if err != nil {
					return err
				}
				for _, row := range page {
					if err := ctx.Err(); err != nil {
						return err
					}
					query.CursorAt, query.CursorID = row.CreatedAt, row.Id
					// MySQL may use a case-insensitive collation. Keep exact labels.
					if !slices.Contains(condition.Sites, row.Site) || (condition.Group != "" && row.Group != condition.Group) {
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
						return err
					}
					if len(data) >= billSnapshotRowSize-1 {
						return errors.New("账单日志单行超过快照大小限制")
					}
					if _, err := buf.Write(data); err != nil {
						return err
					}
					if err := buf.WriteByte('\n'); err != nil {
						return err
					}
					day.Rows++
					progress.RowsProcessed++
				}
				if err := progress.update(false); err != nil {
					return err
				}
				if len(page) < billBatchSize {
					return buf.Flush()
				}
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
	}
	if err := tx.Commit().Error; err != nil {
		return snapshot, err
	}
	if err := checkBillCoverage(parent, cfg, condition.StartAt); err != nil {
		return snapshot, err
	}
	data, err := common.Marshal(snapshot)
	if err != nil {
		return snapshot, err
	}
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
