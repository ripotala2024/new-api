package service

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/xuri/excelize/v2"
)

const (
	billConsume = iota
	billRefund
	billRows
	billInput
	billOutput
	billCacheRead
	billCacheCreate
	billUsageRows
	billMissingAux
	billWalletConsume
	billWalletRefund
	billSubscriptionConsume
	billSubscriptionRefund
	billMetricCount
)

const (
	billByGroup = iota + 1
	billByGroupModel
	billByToken
	billByTokenModel
)

const billAggregateBatchSize = 1000

type billCounts [billMetricCount]int64

func (c *billCounts) add(values billCounts) error {
	for i, value := range values {
		if value < 0 || c[i] > math.MaxInt64-value {
			return errBillAmountInvalid
		}
		c[i] += value
	}
	return nil
}

func billRowCounts(row billSnapshotRow) (billCounts, error) {
	var c billCounts
	quota := int64(row.Log.Quota)
	if quota < 0 {
		return c, errBillAmountInvalid
	}
	c[billRows] = 1
	if !row.AuxValid {
		c[billMissingAux] = 1
	}
	switch row.Log.Type {
	case model.LogTypeConsume:
		c[billConsume] = quota
		switch row.Aux.BillingSource {
		case "wallet":
			c[billWalletConsume] = quota
		case "subscription":
			c[billSubscriptionConsume] = quota
		}
	case model.LogTypeRefund:
		c[billRefund] = quota
		switch row.Aux.BillingSource {
		case "wallet":
			c[billWalletRefund] = quota
		case "subscription":
			c[billSubscriptionRefund] = quota
		}
		return c, nil
	default:
		return c, errBillAmountInvalid
	}

	// A task's adjustment row may carry the full usage for a quota delta.
	// Include only per-request token counts with a known cache semantic.
	if !row.AuxValid || row.Aux.TaskID != "" {
		return c, nil
	}
	input := int64(row.Log.PromptTokens)
	output := int64(row.Log.CompletionTokens)
	read := int64(row.Aux.CacheTokens)
	created := int64(row.Aux.CacheCreationTokens)
	if input < 0 || output < 0 || read < 0 || created < 0 {
		return c, nil
	}
	switch {
	case row.Aux.Claude || row.Aux.UsageSemantic == "anthropic":
		// The original prompt count excludes cache usage.
	case row.Aux.UsageSemantic == "openai":
		if read > input || created > input-read {
			return c, nil
		}
		input -= read + created
	default:
		return c, nil
	}
	c[billInput], c[billOutput], c[billCacheRead], c[billCacheCreate] = input, output, read, created
	c[billUsageRows] = 1
	return c, nil
}

var billMetricColumns = [billMetricCount]string{
	"consumed", "refunded", "log_rows", "input_tokens", "output_tokens", "cache_read", "cache_create", "usage_rows", "missing_aux",
	"wallet_consumed", "wallet_refunded", "subscription_consumed", "subscription_refunded",
}

type billAggregateKey struct {
	kind, userID, tokenID int
	group, model          string
}

type billTokenKey struct{ userID, tokenID int }

// The temporary database is purpose-built for this one attempt. It does not use
// any production connection or SQL dialect. The composite primary key supports
// ordered streaming of each view without another in-memory sort or grouping.
type billAggregation struct {
	db       *sql.DB
	budget   *billDiskBudget
	pageSize int64
	bytes    int64
	pending  int
	groups   map[billAggregateKey]billCounts
	labels   map[billTokenKey]string
	upsert   string
}

func openBillAggregation(ctx context.Context, name string, budget *billDiskBudget) (*billAggregation, error) {
	// The sqlite driver is registered by the project's existing GORM dialect.
	db, err := sql.Open("sqlite", name)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	agg := &billAggregation{db: db, budget: budget, groups: map[billAggregateKey]billCounts{}, labels: map[billTokenKey]string{}}
	if err := agg.init(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return agg, nil
}

func (a *billAggregation) init(ctx context.Context) error {
	for _, pragma := range []string{"PRAGMA journal_mode = OFF", "PRAGMA synchronous = OFF", "PRAGMA cache_size = -8192"} {
		if _, err := a.db.ExecContext(ctx, pragma); err != nil {
			return err
		}
	}
	if err := a.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&a.pageSize); err != nil {
		return err
	}
	if err := a.limitSize(ctx); err != nil {
		return err
	}
	metrics := make([]string, 0, len(billMetricColumns))
	updates := make([]string, 0, len(billMetricColumns))
	for _, column := range billMetricColumns {
		metrics = append(metrics, column+" INTEGER NOT NULL")
		updates = append(updates, column+" = "+column+" + excluded."+column)
	}
	const key = "kind, group_name, user_id, token_id, model_name"
	if _, err := a.db.ExecContext(ctx, "CREATE TABLE bill_rollup (kind INTEGER NOT NULL, group_name TEXT NOT NULL, user_id INTEGER NOT NULL, token_id INTEGER NOT NULL, model_name TEXT NOT NULL, "+strings.Join(metrics, ", ")+", PRIMARY KEY ("+key+")) WITHOUT ROWID"); err != nil {
		return err
	}
	if _, err := a.db.ExecContext(ctx, "CREATE TABLE bill_token_label (user_id INTEGER NOT NULL, token_id INTEGER NOT NULL, name TEXT NOT NULL, PRIMARY KEY (user_id, token_id)) WITHOUT ROWID"); err != nil {
		return err
	}
	a.upsert = "INSERT INTO bill_rollup (" + key + ", " + strings.Join(billMetricColumns[:], ", ") + ") VALUES (" +
		strings.Repeat("?,", 4+billMetricCount) + "?) ON CONFLICT (" + key + ") DO UPDATE SET " + strings.Join(updates, ", ")
	return a.accountSize(ctx)
}

func (a *billAggregation) limitSize(ctx context.Context) error {
	pages := (a.budget.limit - a.budget.used + a.bytes) / a.pageSize
	if pages < 3 {
		return errBillDiskBudget
	}
	_, err := a.db.ExecContext(ctx, "PRAGMA max_page_count = "+strconv.FormatInt(pages, 10))
	return err
}

func (a *billAggregation) accountSize(ctx context.Context) error {
	var pages int64
	if err := a.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return err
	}
	bytes := pages * a.pageSize
	if bytes > a.bytes {
		if err := a.budget.reserve(bytes - a.bytes); err != nil {
			return err
		}
	}
	a.bytes = bytes
	return nil
}

func (a *billAggregation) close() { _ = a.db.Close() }

func (a *billAggregation) add(ctx context.Context, row billSnapshotRow, counts billCounts) error {
	log := row.Log
	keys := [...]billAggregateKey{
		{kind: billByGroup, group: log.Group},
		{kind: billByGroupModel, group: log.Group, model: log.ModelName},
		{kind: billByToken, userID: log.UserId, tokenID: log.TokenId},
		{kind: billByTokenModel, userID: log.UserId, tokenID: log.TokenId, model: log.ModelName},
	}
	for _, key := range keys {
		sum := a.groups[key]
		if err := sum.add(counts); err != nil {
			return err
		}
		a.groups[key] = sum
	}
	if log.TokenId > 0 && log.TokenName != "" {
		// Rows are consumed in (created_at, id) order even across day files.
		a.labels[billTokenKey{log.UserId, log.TokenId}] = log.TokenName
	}
	a.pending++
	if a.pending >= billAggregateBatchSize {
		return a.flush(ctx)
	}
	return nil
}

func (a *billAggregation) flush(ctx context.Context) error {
	if a.pending == 0 {
		return nil
	}
	if err := a.limitSize(ctx); err != nil {
		return err
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, a.upsert)
	if err != nil {
		return err
	}
	defer stmt.Close()
	args := make([]any, 5+billMetricCount)
	for key, counts := range a.groups {
		args[0], args[1], args[2], args[3], args[4] = key.kind, key.group, key.userID, key.tokenID, key.model
		for i, n := range counts {
			args[i+5] = n
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return err
		}
	}
	for key, name := range a.labels {
		if _, err := tx.ExecContext(ctx, "INSERT INTO bill_token_label (user_id, token_id, name) VALUES (?, ?, ?) ON CONFLICT (user_id, token_id) DO UPDATE SET name = excluded.name", key.userID, key.tokenID, name); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	clear(a.groups)
	clear(a.labels)
	a.pending = 0
	return a.accountSize(ctx)
}

var billSummaryHeaders = []string{
	"消费", "退款", "净消费", "消费 quota", "退款 quota", "净消费 quota", "流水笔数",
	"非缓存输入 tokens", "输出 tokens", "缓存读取 tokens", "缓存创建 tokens", "已归一用量笔数", "辅助字段缺失笔数",
	"钱包消费 quota", "钱包退款 quota", "订阅消费 quota", "订阅退款 quota", "未标注来源消费 quota", "未标注来源退款 quota",
}

func billSummaryValues(money billMoney, c billCounts) []string {
	net := c[billConsume] - c[billRefund]
	values := []string{money.amount(c[billConsume]), money.amount(c[billRefund]), money.amount(net)}
	for _, n := range []int64{c[billConsume], c[billRefund], net, c[billRows], c[billInput], c[billOutput], c[billCacheRead], c[billCacheCreate], c[billUsageRows], c[billMissingAux],
		c[billWalletConsume], c[billWalletRefund], c[billSubscriptionConsume], c[billSubscriptionRefund],
		c[billConsume] - c[billWalletConsume] - c[billSubscriptionConsume], c[billRefund] - c[billWalletRefund] - c[billSubscriptionRefund]} {
		// Excel only preserves 15 significant digits in numeric cells. Keep quota,
		// token counts and IDs as text so an exact comparison remains possible.
		values = append(values, strconv.FormatInt(n, 10))
	}
	return values
}

func writeBillSummary(ctx context.Context, root *os.Root, name, workDir string, budget *billDiskBudget, bill *model.BillExport, condition billCondition, snapshot billSnapshot, agg *billAggregation, total billCounts) (BillExportFile, error) {
	book := excelize.NewFile(excelize.Options{TmpDir: workDir})
	defer book.Close()
	if err := book.SetSheetName("Sheet1", "账单说明"); err != nil {
		return BillExportFile{}, err
	}
	rows := [][]string{
		{"账单编号", bill.ID}, {"账单版本", strconv.Itoa(bill.Version)}, {"格式版本", strconv.Itoa(condition.Format)},
		{"账期（含首尾）", condition.StartDate + " 至 " + condition.EndDate}, {"时区", billLocation.String()},
		{"来源", condition.Source}, {"历史用户 ID", strconv.Itoa(condition.UserID)}, {"历史令牌 ID", strconv.Itoa(condition.TokenID)}, {"历史计费分组", condition.Group},
		{"范围说明", "ID 为 0 或分组为空表示该条件未限制。令牌以用户 ID 和令牌 ID 区分；名称仅取账期内最新的非空记录。"},
		{"快照时间", time.Unix(snapshot.TakenAt, 0).In(billLocation).Format(time.DateTime)}, {"未结账期", strconv.FormatBool(condition.OpenPeriod)},
		{"日志覆盖", condition.coverageNote()},
		{"核对口径", "仅凭消费日志快照核对；不代表最终业务关账，不包含充值、余额调整或上游采购成本。"},
		{"金额规则", "以历史整数 quota 核对。消费减退款得到净消费，不用显示金额逐行相加，不按当前价格重算历史。"},
		{"额度换算", condition.Money.QuotaPerUnit.String()}, {"显示类型", condition.Money.DisplayType}, {"币种符号", condition.Money.Symbol},
		{"冻结汇率", condition.Money.Rate.String()}, {"金额小数位", strconv.Itoa(int(condition.Money.Precision))},
		{"用量规则", "仅汇总可确定缓存语义的消费行；退款、任务差额及其他无法可靠归一的用量保留明细，不计入用量汇总。"},
		{"流水笔数", "保留每条消费和退款记录，不按请求 ID 去重，不将流水笔数认作调用次数。"},
	}
	for i, row := range rows {
		if err := book.SetSheetRow("账单说明", fmt.Sprintf("A%d", i+1), &row); err != nil {
			return BillExportFile{}, err
		}
	}
	if _, err := book.NewSheet("校验结果"); err != nil {
		return BillExportFile{}, err
	}
	type billSummarySheet struct {
		name    string
		kind    int
		headers []string
	}
	sheets := []billSummarySheet{
		{"分组汇总", billByGroup, []string{"分组"}},
		{"分组模型汇总", billByGroupModel, []string{"分组", "请求模型"}},
		{"令牌汇总", billByToken, []string{"用户 ID", "令牌 ID", "令牌名称"}},
		{"令牌模型汇总", billByTokenModel, []string{"用户 ID", "令牌 ID", "令牌名称", "请求模型"}},
	}
	validation := [][]string{{"数据视图", "结果", "消费 quota", "退款 quota", "净消费 quota", "流水笔数", "辅助字段缺失笔数"}}
	validation = append(validation, billValidationRow("导出详单", total))
	for _, sheet := range sheets {
		counts, err := streamBillSummary(ctx, book, budget, agg, sheet.name, sheet.kind, append(slices.Clone(sheet.headers), billSummaryHeaders...), condition.Money)
		if err != nil {
			return BillExportFile{}, err
		}
		if counts != total {
			return BillExportFile{}, errBillAmountInvalid
		}
		validation = append(validation, billValidationRow(sheet.name, counts))
	}
	for i, row := range validation {
		if err := book.SetSheetRow("校验结果", fmt.Sprintf("A%d", i+1), &row); err != nil {
			return BillExportFile{}, err
		}
	}
	return writeBillFile(root, name, budget, func(w io.Writer) error { return book.Write(w) })
}

func billValidationRow(view string, c billCounts) []string {
	return []string{view, "通过", strconv.FormatInt(c[billConsume], 10), strconv.FormatInt(c[billRefund], 10),
		strconv.FormatInt(c[billConsume]-c[billRefund], 10), strconv.FormatInt(c[billRows], 10), strconv.FormatInt(c[billMissingAux], 10)}
}

func streamBillSummary(ctx context.Context, book *excelize.File, budget *billDiskBudget, agg *billAggregation, name string, kind int, headers []string, money billMoney) (billCounts, error) {
	const maxRows = 1048576
	var total billCounts
	query := "SELECT r.group_name, r.user_id, r.token_id, r.model_name, COALESCE(t.name, ''), r." + strings.Join(billMetricColumns[:], ", r.") +
		" FROM bill_rollup r LEFT JOIN bill_token_label t ON t.user_id = r.user_id AND t.token_id = r.token_id WHERE r.kind = ? ORDER BY r.group_name, r.user_id, r.token_id, r.model_name"
	rows, err := agg.db.QueryContext(ctx, query, kind)
	if err != nil {
		return total, err
	}
	defer rows.Close()
	part, line := 0, 0
	var stream *excelize.StreamWriter
	open := func() error {
		if stream != nil {
			if err := stream.Flush(); err != nil {
				return err
			}
		}
		part++
		label := name
		if part > 1 {
			label = fmt.Sprintf("%s-%d", name, part)
		}
		if _, err := book.NewSheet(label); err != nil {
			return err
		}
		stream, err = book.NewStreamWriter(label)
		if err != nil {
			return err
		}
		line = 1
		return writeBillSheetRow(ctx, stream, budget, line, headers)
	}
	if err := open(); err != nil {
		return total, err
	}
	for rows.Next() {
		var group, modelName, tokenName string
		var uid, tid int64
		var counts billCounts
		dest := []any{&group, &uid, &tid, &modelName, &tokenName}
		for i := range counts {
			dest = append(dest, &counts[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return total, err
		}
		if err := total.add(counts); err != nil {
			return total, err
		}
		if line == maxRows {
			if err := open(); err != nil {
				return total, err
			}
		}
		var labels []string
		switch kind {
		case billByGroup:
			labels = []string{group}
		case billByGroupModel:
			labels = []string{group, modelName}
		case billByToken, billByTokenModel:
			if tid == 0 {
				tokenName = "未关联令牌"
			}
			labels = []string{strconv.FormatInt(uid, 10), strconv.FormatInt(tid, 10), tokenName}
			if kind == billByTokenModel {
				labels = append(labels, modelName)
			}
		}
		line++
		if err := writeBillSheetRow(ctx, stream, budget, line, append(labels, billSummaryValues(money, counts)...)); err != nil {
			return total, err
		}
	}
	if err := rows.Err(); err != nil {
		return total, err
	}
	return total, stream.Flush()
}

func writeBillSheetRow(ctx context.Context, stream *excelize.StreamWriter, budget *billDiskBudget, line int, labels []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Excelize spills worksheet XML to disk before writing the workbook. Reserve
	// an upper bound for escaped text and markup as well as the final ZIP bytes.
	bytes := int64(64 + 128*len(labels))
	cells := make([]any, len(labels))
	for i, label := range labels {
		bytes += 8 * int64(len(label))
		cells[i] = label // String cells, never formulas.
	}
	if err := budget.reserve(bytes); err != nil {
		return err
	}
	return stream.SetRow(fmt.Sprintf("A%d", line), cells)
}
