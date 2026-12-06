package service

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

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
	// Aggregate and TTL fields may describe the same cache writes.
	created := max(int64(row.Aux.CacheCreationTokens), int64(row.Aux.CacheWriteTokens),
		int64(row.Aux.CacheCreation5m)+int64(row.Aux.CacheCreation1h)+int64(row.Aux.CacheCreation12h))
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
type billGroupRatio struct{ group, ratio string }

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
	ratios   map[billGroupRatio]struct{}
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
	agg := &billAggregation{
		db: db, budget: budget,
		groups: make(map[billAggregateKey]billCounts),
		labels: make(map[billTokenKey]string),
		ratios: make(map[billGroupRatio]struct{}),
	}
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
	if _, err := a.db.ExecContext(ctx, "CREATE TABLE bill_group_ratio (group_name TEXT NOT NULL, ratio TEXT NOT NULL, PRIMARY KEY (group_name, ratio)) WITHOUT ROWID"); err != nil {
		return err
	}
	a.upsert = "INSERT INTO bill_rollup (" + key + ", " + strings.Join(billMetricColumns[:], ", ") + ") VALUES (" +
		strings.Repeat("?,", 4+billMetricCount) + "?) ON CONFLICT (" + key + ") DO UPDATE SET " + strings.Join(updates, ", ")
	return a.accountSize(ctx)
}

func (a *billAggregation) limitSize(ctx context.Context) error {
	pages := (a.budget.limit - a.budget.used + a.bytes) / a.pageSize
	if pages < 4 { // SQLite 的 schema 页和三张临时表至少需要四页。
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
	// 与日明细的「专属倍率」使用同一口径和精度，汇总时去掉显示用的尾零。
	if ratio := LogExportGroupRatio(row.Aux); ratio != "" {
		ratio = strings.TrimRight(strings.TrimRight(ratio, "0"), ".")
		a.ratios[billGroupRatio{group: log.Group, ratio: ratio}] = struct{}{}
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
	if len(a.ratios) > 0 {
		ratios, err := tx.PrepareContext(ctx, "INSERT INTO bill_group_ratio (group_name, ratio) VALUES (?, ?) ON CONFLICT (group_name, ratio) DO NOTHING")
		if err != nil {
			return err
		}
		defer ratios.Close()
		for key := range a.ratios {
			if _, err := ratios.ExecContext(ctx, key.group, key.ratio); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	clear(a.groups)
	clear(a.labels)
	clear(a.ratios)
	a.pending = 0
	return a.accountSize(ctx)
}

var billSummaryHeaders = []string{
	"消费", "净消费", "流水笔数", "非缓存输入 tokens", "输出 tokens", "缓存读取 tokens", "缓存创建 tokens",
}

func billSummaryValues(money billMoney, c billCounts) []string {
	values := []string{money.amount(c[billConsume]), money.amount(c[billConsume] - c[billRefund])}
	// 使用文本保留超过 Excel 15 位数字精度的计数。
	for _, n := range []int64{c[billRows], c[billInput], c[billOutput], c[billCacheRead], c[billCacheCreate]} {
		values = append(values, strconv.FormatInt(n, 10))
	}
	return values
}

func writeBillSummary(ctx context.Context, root *os.Root, name, workDir string, budget *billDiskBudget, money billMoney, agg *billAggregation, total billCounts) (BillExportFile, error) {
	book := excelize.NewFile(excelize.Options{TmpDir: workDir})
	defer book.Close()
	type billSummarySheet struct {
		name    string
		kind    int
		headers []string
	}
	sheets := []billSummarySheet{
		{"分组汇总", billByGroup, []string{"分组名称", "消费金额", "倍率"}},
		{"分组模型汇总", billByGroupModel, append([]string{"分组", "请求模型"}, billSummaryHeaders...)},
		{"令牌汇总", billByToken, append([]string{"用户 ID", "令牌 ID", "令牌名称"}, billSummaryHeaders...)},
		{"令牌模型汇总", billByTokenModel, append([]string{"用户 ID", "令牌 ID", "令牌名称", "请求模型"}, billSummaryHeaders...)},
	}
	if err := book.SetSheetName("Sheet1", sheets[0].name); err != nil {
		return BillExportFile{}, err
	}
	for _, sheet := range sheets {
		counts, err := streamBillSummary(ctx, book, budget, agg, sheet.name, sheet.kind, sheet.headers, money)
		if err != nil {
			return BillExportFile{}, err
		}
		if counts != total {
			return BillExportFile{}, errBillAmountInvalid
		}
	}
	return writeBillFile(root, name, budget, func(w io.Writer) error { return book.Write(w) })
}

func streamBillSummary(ctx context.Context, book *excelize.File, budget *billDiskBudget, agg *billAggregation, name string, kind int, headers []string, money billMoney) (billCounts, error) {
	const maxRows = 1048576
	var total billCounts
	var ratiosColumn string
	if kind == billByGroup {
		// 只查询临时 SQLite；最多拼接比单元格能容纳的最短倍率多一项，以检测超限而不无限拼接。
		limit := (excelize.TotalCellChars+1)/2 + 1
		ratiosColumn = fmt.Sprintf(`, COALESCE((SELECT group_concat(ratio, '；') FROM (
			SELECT ratio FROM bill_group_ratio WHERE group_name = r.group_name
			ORDER BY CAST(ratio AS REAL) DESC, ratio DESC LIMIT %d
		)), '')`, limit)
	}
	query := "SELECT r.group_name, r.user_id, r.token_id, r.model_name, COALESCE(t.name, '')" + ratiosColumn + ", r." + strings.Join(billMetricColumns[:], ", r.") +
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
		var group, modelName, tokenName, ratios string
		var uid, tid int64
		var counts billCounts
		dest := []any{&group, &uid, &tid, &modelName, &tokenName}
		if kind == billByGroup {
			dest = append(dest, &ratios)
		}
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
			// 倍率文本只含 ASCII 和全角分号，字符数等于 UTF-16 单元数。
			if utf8.RuneCountInString(ratios) > excelize.TotalCellChars {
				return total, fmt.Errorf("分组 %q 的汇总倍率超出 Excel 单元格长度限制", group)
			}
			labels = []string{group, money.amount(counts[billConsume]), ratios}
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
		if kind != billByGroup {
			labels = append(labels, billSummaryValues(money, counts)...)
		}
		line++
		if err := writeBillSheetRow(ctx, stream, budget, line, labels); err != nil {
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
