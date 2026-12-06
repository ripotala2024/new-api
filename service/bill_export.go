package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var (
	ErrBillExportUnavailable   = errors.New("账单存储目录或日志源标识未正确配置，或当前日志库不支持导出")
	ErrBillInvalidPeriod       = errors.New("请选择有效的北京时间账期，最长 366 天且不能跨入未来月份")
	ErrBillInvalidScope        = errors.New("账单范围无效")
	ErrBillInvalidAction       = errors.New("当前状态不支持此账单操作")
	ErrBillSnapshotInvalid     = errors.New("原快照无法校验，请重新生成账单")
	ErrBillFilesExpired        = errors.New("账单文件已过期")
	errBillSourceConflict      = errors.New("日志来源标签与归档记录冲突，不能出账")
	errBillUnsupportedSource   = errors.New("日志库不支持当前账单的一致性读取配置")
	errBillDiskBudget          = errors.New("账单超出单次导出磁盘预算")
	errBillAmountInvalid       = errors.New("日志金额无法按账务口径核对")
	errBillSnapshotRowTooLarge = errors.New("账单日志单行超过快照大小限制")
)

// Project logs postdate China's last DST transition. A fixed offset keeps the
// calendar boundary available even in images that do not ship zoneinfo.
var billLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

const (
	billFormatVersion = 1
	billSnapshotTTL   = 7 * 24 * time.Hour
)

type BillRetentionConfirmation struct {
	ConfirmRetainedFrom int64 `json:"confirm_retained_from,omitempty"`
}

// BillCoverageWarning describes the known retention boundary. A fresh attempt
// must acknowledge this exact boundary; a newer cleanup needs new consent.
type BillCoverageWarning struct {
	RetainedFrom     int64 `json:"retained_from"`
	IncompleteBefore int64 `json:"incomplete_before"`
}

func (w *BillCoverageWarning) Error() string {
	return "所选账期与已记录的日志清理范围重叠，数据可能不完整"
}

type BillExportRequest struct {
	BillRetentionConfirmation
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	UserID    int    `json:"user_id,omitempty"`
	TokenID   int    `json:"token_id,omitempty"`
	Group     string `json:"group,omitempty"`
}

type billMoney struct {
	QuotaPerUnit decimal.Decimal `json:"quota_per_unit"`
	Symbol       string          `json:"symbol"`
	DisplayType  string          `json:"display_type"`
	Rate         decimal.Decimal `json:"rate"`
	Precision    int32           `json:"precision"`
}

func (m billMoney) amount(quota int64) string {
	if m.DisplayType == operation_setting.QuotaDisplayTypeTokens {
		return decimal.NewFromInt(quota).StringFixed(m.Precision)
	}
	return m.Symbol + decimal.NewFromInt(quota).Mul(m.Rate).DivRound(m.QuotaPerUnit, m.Precision).StringFixed(m.Precision)
}

func (m billMoney) displayUSD(usd float64) string {
	if math.IsNaN(usd) || math.IsInf(usd, 0) {
		return ""
	}
	amount := decimal.NewFromFloat(usd)
	if m.DisplayType == operation_setting.QuotaDisplayTypeTokens {
		return amount.Mul(m.QuotaPerUnit).StringFixed(m.Precision)
	}
	return m.Symbol + amount.Mul(m.Rate).StringFixed(m.Precision)
}

type billCondition struct {
	BillExportRequest
	SourceKey    string    `json:"source_key"`
	Source       string    `json:"source"`
	Sites        []string  `json:"sites,omitempty"` // 仅用于保留既有账单冻结的筛选范围。
	RetainedFrom int64     `json:"retained_from,omitempty"`
	StartAt      int64     `json:"start_at"`
	EndAt        int64     `json:"end_at"`
	OpenPeriod   bool      `json:"open_period"`
	Money        billMoney `json:"money"`
	Format       int       `json:"format"`
}

type billExportConfig struct {
	dir       string
	sourceKey string
	source    string
	retention time.Duration
	maxBytes  int64
}

func loadBillExportConfig() (billExportConfig, error) {
	cfg := billExportConfig{
		dir: filepath.Clean(os.Getenv("BILL_EXPORT_DIR")), sourceKey: os.Getenv("BILL_EXPORT_SOURCE_KEY"),
		source: common.SiteName, retention: 90 * 24 * time.Hour, maxBytes: 48 << 30,
	}
	if cfg.source == "" {
		cfg.source = "本站"
	}
	if !filepath.IsAbs(cfg.dir) || cfg.sourceKey == "" || len(cfg.sourceKey) > 64 || strings.ContainsAny(cfg.sourceKey, ":/@\\ \t\r\n") {
		return cfg, ErrBillExportUnavailable
	}
	if s := os.Getenv("BILL_EXPORT_RETENTION_DAYS"); s != "" {
		days, err := strconv.Atoi(s)
		if err != nil || days < 1 || days > 3650 {
			return cfg, ErrBillExportUnavailable
		}
		cfg.retention = time.Duration(days) * 24 * time.Hour
	}
	if s := os.Getenv("BILL_EXPORT_MAX_BYTES"); s != "" {
		bytes, err := strconv.ParseInt(s, 10, 64)
		if err != nil || bytes < 32<<20 {
			return cfg, ErrBillExportUnavailable
		}
		cfg.maxBytes = bytes
	}
	info, err := os.Stat(cfg.dir)
	if err != nil || !info.IsDir() || model.LOG_DB == nil || common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return cfg, ErrBillExportUnavailable
	}
	return cfg, nil
}

func billPreviousMonth(now time.Time) (startDate, endDate string) {
	now = now.In(billLocation)
	thisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, billLocation)
	return thisMonth.AddDate(0, -1, 0).Format(time.DateOnly), thisMonth.AddDate(0, 0, -1).Format(time.DateOnly)
}

func billPeriod(startDate, endDate string, now time.Time) (time.Time, time.Time, error) {
	start, err := time.ParseInLocation(time.DateOnly, startDate, billLocation)
	if err != nil || start.Year() < 1992 {
		return time.Time{}, time.Time{}, ErrBillInvalidPeriod
	}
	endDay, err := time.ParseInLocation(time.DateOnly, endDate, billLocation)
	now = now.In(billLocation)
	nextMonth := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, billLocation)
	if err != nil || endDay.Before(start) || !endDay.Before(nextMonth) || endDay.Sub(start) >= 366*24*time.Hour {
		return time.Time{}, time.Time{}, ErrBillInvalidPeriod
	}
	return start, endDay.AddDate(0, 0, 1), nil
}

func billConditionFor(ctx context.Context, cfg billExportConfig, req BillExportRequest, now time.Time) (billCondition, error) {
	start, end, err := billPeriod(req.StartDate, req.EndDate, now)
	if err != nil {
		return billCondition{}, err
	}
	req.Group = strings.TrimSpace(req.Group)
	if req.UserID < 0 || req.TokenID < 0 || len(req.Group) > 256 {
		return billCondition{}, ErrBillInvalidScope
	}
	display := operation_setting.GetQuotaDisplayType()
	rate := operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate)
	precision := int32(6)
	if display == operation_setting.QuotaDisplayTypeTokens {
		rate, precision = 1, 2
	}
	quotaPerUnit := common.QuotaPerUnit
	if quotaPerUnit <= 0 || rate <= 0 || math.IsNaN(quotaPerUnit) || math.IsNaN(rate) || math.IsInf(quotaPerUnit, 0) || math.IsInf(rate, 0) {
		return billCondition{}, ErrBillExportUnavailable
	}
	now = now.In(billLocation)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, billLocation)
	req.BillRetentionConfirmation = BillRetentionConfirmation{}
	condition := billCondition{
		BillExportRequest: req, SourceKey: cfg.sourceKey, Source: cfg.source,
		StartAt: start.Unix(), EndAt: end.Unix(), OpenPeriod: end.After(month), Format: billFormatVersion,
		Money: billMoney{QuotaPerUnit: decimal.NewFromFloat(quotaPerUnit), Symbol: operation_setting.GetCurrencySymbol(), DisplayType: display, Rate: decimal.NewFromFloat(rate), Precision: precision},
	}
	if err := condition.readRetentionBoundary(ctx); err != nil {
		return billCondition{}, err
	}
	return condition, nil
}

func (c *billCondition) readRetentionBoundary(ctx context.Context) error {
	retainedFrom, err := model.BillLogRetainedFrom(ctx)
	if err != nil {
		return err
	}
	if retainedFrom > c.StartAt && retainedFrom > c.RetainedFrom {
		c.RetainedFrom = retainedFrom
	}
	return nil
}

func (c billCondition) incompleteBefore() int64 {
	if c.RetainedFrom <= c.StartAt {
		return 0
	}
	return min(c.RetainedFrom, c.EndAt)
}

func (c billCondition) coverageNote() string {
	if before := c.incompleteBefore(); before != 0 {
		return fmt.Sprintf("数据可能不完整：本账期在北京时间 %s 之前的流水可能已被清理。已确认仅导出当前保留的流水。", time.Unix(before, 0).In(billLocation).Format(time.DateTime))
	}
	return "按快照时点保留的流水生成，未核验完整历史覆盖。"
}

func (c billCondition) requireRetentionConfirmation(confirmed int64) error {
	if c.incompleteBefore() == 0 || confirmed == c.RetainedFrom {
		return nil
	}
	return &BillCoverageWarning{RetainedFrom: c.RetainedFrom, IncompleteBefore: c.incompleteBefore()}
}

func (c billCondition) checkRetentionBoundary(ctx context.Context) error {
	confirmed := c.RetainedFrom
	if err := c.readRetentionBoundary(ctx); err != nil {
		return err
	}
	if c.RetainedFrom != confirmed {
		return model.ErrBillLogIncomplete
	}
	return nil
}

func (c billCondition) totalDays() int { return int((c.EndAt - c.StartAt) / 86400) }

func newBillExport(owner int, condition billCondition, seriesID string, now time.Time) (*model.BillExport, error) {
	body, err := common.Marshal(condition)
	if err != nil {
		return nil, err
	}
	// The label, open-period badge and retention warning are not query filters.
	identity := condition
	identity.Source, identity.OpenPeriod, identity.RetainedFrom = "", false, 0
	key, err := common.Marshal(identity)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(key)
	keyID, err := common.GenerateRandomCharsKey(24)
	if err != nil {
		return nil, err
	}
	id := "bill_" + keyID
	if seriesID == "" {
		seriesID = id
	}
	return &model.BillExport{ID: id, CreatorID: owner, SeriesID: seriesID, ConditionHash: hex.EncodeToString(hash[:]),
		SourceKey: condition.SourceKey, StartAt: condition.StartAt, EndAt: condition.EndAt, CreatedAt: now.Unix(), Scope: string(body)}, nil
}

func CreateBillExport(ctx context.Context, owner int, req BillExportRequest) (*model.BillExport, error) {
	cfg, err := loadBillExportConfig()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	condition, err := billConditionFor(ctx, cfg, req, now)
	if err != nil {
		return nil, err
	}
	bill, err := newBillExport(owner, condition, "", now)
	if err != nil {
		return nil, err
	}
	active, err := model.GetActiveBillExport(ctx)
	if err != nil {
		return nil, err
	}
	if active != nil && active.CreatorID == owner && active.ConditionHash == bill.ConditionHash {
		return active, nil
	}
	if existing, err := model.FindReusableBillExport(ctx, owner, bill.ConditionHash, now.Unix()); err != nil || existing != nil {
		return existing, err
	}
	if active != nil {
		return nil, model.ErrBillExportBusy
	}
	if err := condition.requireRetentionConfirmation(req.ConfirmRetainedFrom); err != nil {
		return nil, err
	}
	return enqueueBillExport(ctx, bill, "", true)
}

func enqueueBillExport(ctx context.Context, bill *model.BillExport, retryTaskID string, reuse bool) (*model.BillExport, error) {
	if err := model.QueueBillExport(ctx, bill, retryTaskID); err != nil {
		if active, activeErr := model.GetActiveBillExport(ctx); activeErr == nil && active != nil {
			if reuse && active.CreatorID == bill.CreatorID && active.ConditionHash == bill.ConditionHash {
				return active, nil
			}
			return nil, model.ErrBillExportBusy
		}
		return nil, err
	}
	notifySystemTaskRunner()
	return bill, nil
}

func GetOwnedBillExport(ctx context.Context, id string, owner int) (*model.BillExport, error) {
	bill, err := model.GetBillExport(ctx, id)
	if err != nil {
		return nil, err
	}
	if bill.CreatorID != owner {
		return nil, gorm.ErrRecordNotFound
	}
	return bill, nil
}

func UpdateBillExport(ctx context.Context, bill *model.BillExport, action string, confirmation BillRetentionConfirmation) (*model.BillExport, error) {
	if action == "cancel" {
		if bill.Task.Status != model.SystemTaskStatusPending && bill.Task.Status != model.SystemTaskStatusRunning {
			return nil, ErrBillInvalidAction
		}
		if err := model.RequestBillExportCancel(ctx, bill); err != nil {
			return nil, err
		}
		return model.GetBillExport(ctx, bill.ID)
	}
	cfg, err := loadBillExportConfig()
	if err != nil {
		return nil, err
	}
	var condition billCondition
	if err := common.UnmarshalJsonStr(bill.Scope, &condition); err != nil {
		return nil, err
	}
	switch action {
	case "retry":
		if bill.Task.Status != model.SystemTaskStatusFailed && bill.Task.Status != model.SystemTaskStatusCanceled {
			return nil, ErrBillInvalidAction
		}
		if bill.SnapshotTaskID == "" {
			if cfg.sourceKey != condition.SourceKey {
				return nil, ErrBillExportUnavailable
			}
			previous := condition.RetainedFrom
			if err := condition.readRetentionBoundary(ctx); err != nil {
				return nil, err
			}
			if condition.RetainedFrom != previous {
				if err := condition.requireRetentionConfirmation(confirmation.ConfirmRetainedFrom); err != nil {
					return nil, err
				}
				body, err := common.Marshal(condition)
				if err != nil {
					return nil, err
				}
				bill.Scope = string(body)
			}
		} else if time.Since(time.Unix(bill.SnapshotAt, 0)) > billSnapshotTTL || bill.Task.Error == ErrBillSnapshotInvalid.Error() {
			return nil, ErrBillSnapshotInvalid
		}
		return enqueueBillExport(ctx, bill, bill.TaskID, false)
	case "regenerate":
		if bill.Task.Status != model.SystemTaskStatusSucceeded && bill.Task.Status != model.SystemTaskStatusFailed && bill.Task.Status != model.SystemTaskStatusCanceled {
			return nil, ErrBillInvalidAction
		}
		if cfg.sourceKey != condition.SourceKey {
			return nil, ErrBillExportUnavailable
		}
		now := time.Now()
		updated, err := billConditionFor(ctx, cfg, condition.BillExportRequest, now)
		if err != nil {
			return nil, err
		}
		if err := updated.requireRetentionConfirmation(confirmation.ConfirmRetainedFrom); err != nil {
			return nil, err
		}
		next, err := newBillExport(bill.CreatorID, updated, bill.SeriesID, now)
		if err != nil {
			return nil, err
		}
		return enqueueBillExport(ctx, next, "", false)
	default:
		return nil, ErrBillInvalidAction
	}
}

type BillExportView struct {
	BillExportRequest
	ID               string                 `json:"id"`
	Status           model.SystemTaskStatus `json:"status"`
	Phase            string                 `json:"phase"`
	Source           string                 `json:"source"`
	CreatedAt        int64                  `json:"created_at"`
	CreatedBy        int                    `json:"created_by"`
	SnapshotAt       int64                  `json:"snapshot_at,omitempty"`
	Version          int                    `json:"version"`
	CurrentDate      string                 `json:"current_date,omitempty"`
	DaysCompleted    int                    `json:"days_completed"`
	TotalDays        int                    `json:"total_days"`
	RowsProcessed    int64                  `json:"rows_processed"`
	Error            string                 `json:"error,omitempty"`
	OpenPeriod       bool                   `json:"open_period"`
	IncompleteBefore int64                  `json:"incomplete_before,omitempty"`
	Expired          bool                   `json:"expired"`
	CancelRequested  bool                   `json:"cancel_requested"`
	Files            []BillExportFile       `json:"files"`
}

type BillExportList struct {
	Enabled           bool             `json:"enabled"`
	UnavailableReason string           `json:"unavailable_reason,omitempty"`
	Source            string           `json:"source"`
	StartDate         string           `json:"start_date"`
	EndDate           string           `json:"end_date"`
	Items             []BillExportView `json:"items"`
}

func GetBillExportList(ctx context.Context, owner int) (BillExportList, error) {
	now := time.Now()
	cfg, unavailable := loadBillExportConfig()
	start, end := billPreviousMonth(now)
	list := BillExportList{Enabled: unavailable == nil, Source: cfg.source, StartDate: start, EndDate: end, Items: []BillExportView{}}
	if unavailable != nil {
		list.UnavailableReason = unavailable.Error()
	}
	bills, err := model.ListBillExports(ctx, owner)
	if err != nil {
		return list, err
	}
	for i := range bills {
		view, err := ViewBillExport(&bills[i], now)
		if err != nil {
			return list, err
		}
		list.Items = append(list.Items, view)
	}
	return list, nil
}

func ViewBillExport(bill *model.BillExport, now time.Time) (BillExportView, error) {
	var condition billCondition
	if err := common.UnmarshalJsonStr(bill.Scope, &condition); err != nil {
		return BillExportView{}, err
	}
	p := model.BillExportProgress{Phase: "pending"}
	if err := bill.Task.DecodeState(&p); err != nil {
		return BillExportView{}, err
	}
	view := BillExportView{BillExportRequest: condition.BillExportRequest, ID: bill.ID,
		Status: bill.Task.Status, Phase: p.Phase, Source: condition.Source, CreatedAt: bill.CreatedAt,
		CreatedBy: bill.CreatorID, SnapshotAt: bill.SnapshotAt, Version: bill.Version,
		CurrentDate: p.CurrentDate, DaysCompleted: p.DaysCompleted, RowsProcessed: p.RowsProcessed,
		TotalDays: condition.totalDays(), Error: bill.Task.Error, OpenPeriod: condition.OpenPeriod, IncompleteBefore: condition.incompleteBefore(),
		CancelRequested: bill.CancelRequested && bill.Task.Status == model.SystemTaskStatusRunning, Files: []BillExportFile{},
	}
	if view.Status == model.SystemTaskStatusSucceeded {
		view.Phase = "completed"
		view.Expired = bill.ExpiresAt <= now.Unix()
		if !view.Expired {
			if err := common.UnmarshalJsonStr(bill.Artifacts, &view.Files); err != nil {
				return BillExportView{}, err
			}
		}
	}
	return view, nil
}

type billExportHandler struct{}

func (billExportHandler) Type() string { return model.SystemTaskTypeBillExport }

func (billExportHandler) Run(parent context.Context, task *model.SystemTask, runnerID string) {
	startedAt := time.Now()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	logger.LogInfo(ctx, fmt.Sprintf("bill export started: task_id=%q", task.TaskID))

	var payload model.BillExportTaskPayload
	step := "decode_task_payload"
	err := task.DecodePayload(&payload)
	var bill *model.BillExport
	if err == nil {
		step = "load_bill"
		bill, err = model.GetBillExport(ctx, payload.BillID)
	}
	if err == nil && bill.TaskID != task.TaskID {
		step = "verify_attempt"
		err = model.ErrSystemTaskLockLost
	}
	if err == nil {
		step = "execute"
		go watchBillCancellation(ctx, cancel, bill.ID, task.TaskID)
		err = executeBillExport(ctx, bill, runnerID)
	}
	if err == nil {
		logger.LogInfo(ctx, fmt.Sprintf("bill export completed: task_id=%q bill_id=%q elapsed_ms=%d", task.TaskID, payload.BillID, time.Since(startedAt).Milliseconds()))
		return
	}
	status, message := model.SystemTaskStatusFailed, "账单生成失败，请检查服务端任务日志"
	if requested, _ := model.BillExportCancelRequested(context.Background(), payload.BillID, task.TaskID); requested || errors.Is(err, model.ErrBillExportCanceled) {
		status, message = model.SystemTaskStatusCanceled, ""
	} else {
		for _, public := range []error{ErrBillExportUnavailable, model.ErrBillLogIncomplete, errBillSourceConflict, errBillUnsupportedSource, errBillDiskBudget, errBillAmountInvalid, ErrBillSnapshotInvalid} {
			if errors.Is(err, public) {
				message = public.Error()
				break
			}
		}
	}
	fields := fmt.Sprintf("task_id=%q bill_id=%q step=%s elapsed_ms=%d %s", task.TaskID, payload.BillID, step, time.Since(startedAt).Milliseconds(), billExportErrorFields(err))
	if status == model.SystemTaskStatusCanceled {
		logger.LogInfo(ctx, "bill export canceled: "+fields)
	} else {
		logger.LogError(ctx, "bill export failed: "+fields)
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, status, nil, message); finishErr != nil {
		logger.LogWarn(ctx, fmt.Sprintf("bill export failed to persist task status: task_id=%q bill_id=%q status=%s %s",
			task.TaskID, payload.BillID, status, billExportErrorFields(finishErr)))
	}
}

func watchBillCancellation(ctx context.Context, cancel context.CancelFunc, billID, taskID string) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		requested, err := model.BillExportCancelRequested(ctx, billID, taskID)
		if requested || errors.Is(err, gorm.ErrRecordNotFound) {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func init() { RegisterSystemTaskHandler(billExportHandler{}) }
