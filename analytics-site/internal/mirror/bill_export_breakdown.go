package mirror

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

const (
	billGroupSummary     = "group-summary"
	billTokenSummary     = "token-summary"
	maxBillBreakdownRows = 50000
)

// Level distinguishes rollups from children even when the source name is empty.
type billBreakdownKey struct {
	kind               string
	level              int
	user, token        int64
	name, group, model string
}

type billBreakdown map[billBreakdownKey]AnalyticsBillModel

func (b billBreakdown) add(r Record) error {
	group, model, name := textValue(r["group_name"]), textValue(r["model_name"]), textValue(r["token_name"])
	user, token := intValue(r["user_id"]), intValue(r["token_id"])
	v := AnalyticsBillModel{Rows: 1}
	if intValue(r["type"]) == 2 {
		v.Consume = intValue(r["quota"])
		v.Prompt, v.Completion = intValue(r["prompt_tokens"]), intValue(r["completion_tokens"])
		v.CacheRead, v.CacheWrite = intValue(r["cache_tokens"]), intValue(r["cache_creation_tokens"])
	} else {
		v.Refund = intValue(r["quota"])
	}
	for _, key := range [...]billBreakdownKey{
		{kind: billGroupSummary, group: group},
		{kind: billGroupSummary, level: 1, group: group, model: model},
		{kind: billTokenSummary, user: user, token: token, name: name},
		{kind: billTokenSummary, level: 1, user: user, token: token, name: name, group: group},
		{kind: billTokenSummary, level: 2, user: user, token: token, name: name, group: group, model: model},
	} {
		total, exists := b[key]
		if !exists && len(b) >= maxBillBreakdownRows {
			return errors.New("bill breakdown exceeds row limit")
		}
		if err := mergeBillPreviewModel(&total, v); err != nil {
			return err
		}
		b[key] = total
	}
	return nil
}

func (r *AnalyticsBillRunner) writeBillBreakdown(ctx context.Context, dir, kind string, totals billBreakdown, currency Currency, budget *analyticsBillBudget) (AnalyticsBillArtifact, error) {
	tokenTable := kind == billTokenSummary
	name := "分组汇总.csv"
	header := []string{"层级", "分组", "模型"}
	labels := []string{"分组汇总", "模型汇总"}
	if tokenTable {
		name = "令牌汇总.csv"
		header = []string{"层级", "用户 ID", "令牌 ID", "令牌名称", "归属分组", "模型"}
		labels = []string{"令牌汇总", "归属分组汇总", "模型汇总"}
	}
	header = append(header, "行数", "消费 quota", "退款 quota", "净消费 quota", "消费金额（人民币）", "退款金额（人民币）", "净消费金额（人民币）", "输入 Token", "输出 Token", "缓存读取 Token", "缓存创建 Token")
	keys := make([]billBreakdownKey, 0)
	for key := range totals {
		if key.kind == kind {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b billBreakdownKey) int {
		if n := cmp.Compare(a.user, b.user); n != 0 {
			return n
		}
		if n := cmp.Compare(a.token, b.token); n != 0 {
			return n
		}
		if n := cmp.Compare(a.name, b.name); n != 0 {
			return n
		}
		// A token's parent row precedes its groups, even for unnamed groups.
		if tokenTable && (a.level == 0 || b.level == 0) {
			return cmp.Compare(a.level, b.level)
		}
		if n := cmp.Compare(a.group, b.group); n != 0 {
			return n
		}
		if n := cmp.Compare(a.level, b.level); n != 0 {
			return n
		}
		return cmp.Compare(a.model, b.model)
	})
	path := filepath.Join(dir, name)
	w, err := newAnalyticsBillBudgetWriter(path, r.maxBytes, budget)
	if err != nil {
		return AnalyticsBillArtifact{}, err
	}
	var completed bool
	defer func() {
		if !completed {
			w.discard()
			_ = os.Remove(path)
		}
	}()
	if _, err = w.Write([]byte{0xef, 0xbb, 0xbf}); err != nil {
		return AnalyticsBillArtifact{}, err
	}
	cw := csv.NewWriter(w)
	if err = cw.Write(header); err != nil {
		return AnalyticsBillArtifact{}, err
	}
	integer := func(n int64) string { return strconv.FormatInt(n, 10) }
	amount := func(n int64) string {
		return strconv.FormatFloat(float64(n)/currency.QuotaPerUnit*currency.Rate, 'f', 6, 64)
	}
	for _, key := range keys {
		if err = ctx.Err(); err != nil {
			return AnalyticsBillArtifact{}, err
		}
		row := []string{labels[key.level], safeCell(key.group), safeCell(key.model)}
		if tokenTable {
			row = []string{labels[key.level], integer(key.user), integer(key.token), safeCell(key.name), safeCell(key.group), safeCell(key.model)}
		}
		v := totals[key]
		row = append(row, integer(v.Rows), integer(v.Consume), integer(v.Refund), integer(v.Net), amount(v.Consume), amount(v.Refund), amount(v.Net), integer(v.Prompt), integer(v.Completion), integer(v.CacheRead), integer(v.CacheWrite))
		if err = cw.Write(row); err != nil {
			return AnalyticsBillArtifact{}, err
		}
	}
	cw.Flush()
	if err = cw.Error(); err != nil {
		return AnalyticsBillArtifact{}, err
	}
	size, digest, err := w.finish()
	if err != nil {
		return AnalyticsBillArtifact{}, err
	}
	completed = true
	return AnalyticsBillArtifact{ID: kind, Kind: kind, Name: name, Rows: int64(len(keys)), Bytes: size, SHA256: digest}, nil
}
