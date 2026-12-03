package mirror

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
 "sort"
	"time"
)

// AnalyticsBillPreflight is a read-only estimate bound to one immutable
// analytics snapshot. Amounts are persisted quota units, not currency values.
type AnalyticsBillPreflight struct {
	SnapshotID    string                 `json:"snapshot_id"`
	ScopeHash     string                 `json:"scope_hash"`
	UserName      string                 `json:"user_name,omitempty"`
	TokenName     string                 `json:"token_name,omitempty"`
	Start         int64                  `json:"start"`
	EndExclusive  int64                 `json:"end_exclusive"`
	CoverageStart int64                 `json:"coverage_start"`
	DataAsOf      int64                  `json:"data_as_of"`
	Rows          int64                  `json:"rows"`
	Consume       int64                  `json:"consume"`
	Refund        int64                  `json:"refund"`
	Net           int64                  `json:"net"`
	Freshness     int64                  `json:"freshness"`
	Incomplete    bool                  `json:"incomplete"`
	Estimate      AnalyticsBillEstimate `json:"estimate"`
 Models []AnalyticsBillModel `json:"models"`
 Groups []AnalyticsBillGroup `json:"groups"`
 Tokens []AnalyticsBillToken `json:"tokens"`
 Currency Currency `json:"currency"`
 ConsumeAmount string `json:"consume_amount"`
 RefundAmount string `json:"refund_amount"`
 NetAmount string `json:"net_amount"`
}

// Model preview uses recorded request model and raw token fields, not
// recomputed prices. Quota remains the authoritative billing quantity.
type AnalyticsBillModel struct {
	Name        string `json:"name"`
	Group       string `json:"group,omitempty"`
	Rows        int64  `json:"rows"`
	Consume     int64  `json:"consume"`
	Refund      int64  `json:"refund"`
	Net         int64  `json:"net"`
	Prompt      int64  `json:"prompt_tokens"`
	Completion  int64  `json:"completion_tokens"`
	CacheRead   int64  `json:"cache_tokens"`
	CacheWrite  int64  `json:"cache_creation_tokens"`
}

type AnalyticsBillGroup struct {
	Name    string `json:"name"`
	Rows    int64  `json:"rows"`
	Consume int64  `json:"consume"`
	Refund  int64  `json:"refund"`
	Net     int64  `json:"net"`
	Models  []AnalyticsBillModel `json:"models"`
}

type AnalyticsBillTokenGroup struct {
	Name    string `json:"name"`
	Rows    int64  `json:"rows"`
	Consume int64  `json:"consume"`
	Refund  int64  `json:"refund"`
	Net     int64  `json:"net"`
	Models  []AnalyticsBillModel `json:"models"`
}

type AnalyticsBillToken struct {
	UserID    int64  `json:"user_id"`
	TokenID   int64  `json:"token_id"`
	Name      string `json:"name"`
	Rows      int64  `json:"rows"`
	Consume   int64  `json:"consume"`
	Refund    int64  `json:"refund"`
	Net       int64  `json:"net"`
	Groups    []AnalyticsBillTokenGroup `json:"groups"`
	Models    []AnalyticsBillModel `json:"models"`
}
const (
	maxBillPreviewModels = 2000
	maxBillPreviewGroups = 2000
	maxBillPreviewTokens = 10000
)

// AnalyticsBillEstimate is deliberately conservative and is only used to
// explain the expected export workload before a durable job is queued.
type AnalyticsBillEstimate struct {
	Rows    int64 `json:"rows"`
	Bytes   int64 `json:"bytes"`
	Seconds int64 `json:"seconds"`
}

func analyticsBillDateRange(startDate, endDate string) (int64, int64, error) {
	start, err := time.ParseInLocation(time.DateOnly, startDate, tz)
	if err != nil {
		return 0, 0, ErrAnalyticsBillInvalid
	}
	endDay, err := time.ParseInLocation(time.DateOnly, endDate, tz)
	if err != nil || endDay.Before(start) || endDay.Sub(start) >= 366*24*time.Hour {
		return 0, 0, ErrAnalyticsBillInvalid
	}
	return start.Unix(), endDay.AddDate(0, 0, 1).Unix(), nil
}

func analyticsBillEstimate(rows int64) AnalyticsBillEstimate {
	if rows < 0 {
		rows = 0
	}
	const bytesPerRow = int64(768)
	bytes := int64(0)
	if rows > math.MaxInt64/bytesPerRow {
		bytes = math.MaxInt64
	} else {
		bytes = rows * bytesPerRow
	}
	seconds := int64(1)
	if bytes > 0 {
		seconds = bytes / (8 << 20)
		if bytes%(8<<20) != 0 {
			seconds++
		}
	}
	rowSeconds := rows / 50000
	if rows%50000 != 0 {
		rowSeconds++
	}
	if rowSeconds > seconds {
		seconds = rowSeconds
	}
	return AnalyticsBillEstimate{Rows: rows, Bytes: bytes, Seconds: seconds}
}

// BillPreflight counts only consume and refund records in the selected
// half-open Beijing-time window. The query uses the requested snapshot's
// immutable Parquet files and never consults the live PostgreSQL source.
func addBillPreviewInt(dst *int64, value int64) error {
	if value < 0 || *dst > math.MaxInt64-value {
		return ErrAnalyticsBillInvalid
	}
	*dst += value
	return nil
}

func mergeBillPreviewModel(dst *AnalyticsBillModel, src AnalyticsBillModel) error {
	for _, pair := range []struct{ target *int64; value int64 }{
		{&dst.Rows, src.Rows}, {&dst.Consume, src.Consume}, {&dst.Refund, src.Refund},
		{&dst.Prompt, src.Prompt}, {&dst.Completion, src.Completion},
		{&dst.CacheRead, src.CacheRead}, {&dst.CacheWrite, src.CacheWrite},
	} {
		if err := addBillPreviewInt(pair.target, pair.value); err != nil {
			return err
		}
	}
	dst.Net = dst.Consume - dst.Refund
	return nil
}

func mergeBillPreviewGroup(dst *AnalyticsBillGroup, src AnalyticsBillGroup) error {
	for _, pair := range []struct{ target *int64; value int64 }{
		{&dst.Rows, src.Rows}, {&dst.Consume, src.Consume}, {&dst.Refund, src.Refund},
	} {
		if err := addBillPreviewInt(pair.target, pair.value); err != nil {
			return err
		}
	}
	dst.Net = dst.Consume - dst.Refund
	return nil
}

func mergeBillPreviewToken(dst *AnalyticsBillToken, src AnalyticsBillToken) error {
	for _, pair := range []struct{ target *int64; value int64 }{
		{&dst.Rows, src.Rows}, {&dst.Consume, src.Consume}, {&dst.Refund, src.Refund},
	} {
		if err := addBillPreviewInt(pair.target, pair.value); err != nil {
			return err
		}
	}
	dst.Net = dst.Consume - dst.Refund
	return nil
}

func (s *Store) BillPreflight(ctx context.Context, m Manifest, scope AnalyticsBillScope, now time.Time) (AnalyticsBillPreflight, error) {
	if err := validateAnalyticsBillScope(scope); err != nil {
		return AnalyticsBillPreflight{}, err
	}
	if scope.SnapshotID != m.ID {
		return AnalyticsBillPreflight{}, errors.New("bill snapshot mismatch")
	}
	start, end, err := analyticsBillDateRange(scope.StartDate, scope.EndDate)
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	filters := map[string]string{}
	if scope.Group != "" {
		filters["group_name"] = scope.Group
	}
	queryPlan, err := plan(Query{Category: "common", Start: start, End: end, Filters: filters})
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	predicate := queryPlan.Predicate
	args := append([]any(nil), queryPlan.Args...)
	if scope.UserID > 0 {
		predicate += " AND user_id = ?"
		args = append(args, scope.UserID)
	}
	if scope.TokenID > 0 {
		predicate += " AND token_id = ?"
		args = append(args, scope.TokenID)
	}
	if scope.ChannelID > 0 {
		predicate += " AND channel_id = ?"
		args = append(args, scope.ChannelID)
	}
	scopeHash, err := analyticsBillScopeHash(scope)
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	result := AnalyticsBillPreflight{
		SnapshotID: scope.SnapshotID, ScopeHash: scopeHash, Start: start, EndExclusive: end,
		CoverageStart: m.CoverageStart, DataAsOf: m.DataAsOf, Currency: scope.Currency,
		Models: []AnalyticsBillModel{}, Groups: []AnalyticsBillGroup{}, Tokens: []AnalyticsBillToken{},
		Incomplete: m.CoverageStart <= 0 || start < m.CoverageStart || m.DataAsOf <= 0 || end > m.DataAsOf,
	}
	if m.DataAsOf > 0 && now.Unix() > m.DataAsOf {
		result.Freshness = now.Unix() - m.DataAsOf
	}

	q := Query{Category: "common", Start: start, End: end, Filters: filters}
	days := logDays(m, q)
	modelTotals := map[string]AnalyticsBillModel{}
	groupTotals := map[string]AnalyticsBillGroup{}
	groupModels := map[string]map[string]AnalyticsBillModel{}
	tokenTotals := map[string]AnalyticsBillToken{}
	tokenGroups := map[string]map[string]AnalyticsBillTokenGroup{}
	tokenModels := map[string]map[string]AnalyticsBillModel{}
	var userNameAt, tokenNameAt int64
	for i, d := range days {
		err = s.readCountSlice(ctx, func(work context.Context, db *sql.DB) error {
			reportQueryPhase(work, "bill_preview", i, len(days))
			base := s.projectedRelation(m, "common", d.start, d.end, false, 1, 0,
				"model_name,type,quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,created_at,user_id,username,token_id,token_name,group_name,channel_id")
			modelRows, e := db.QueryContext(work, `SELECT coalesce(model_name,''),count(*),
				coalesce(sum(quota) FILTER(WHERE type=2),0),coalesce(sum(quota) FILTER(WHERE type=6),0),
				coalesce(sum(prompt_tokens) FILTER(WHERE type=2),0),coalesce(sum(completion_tokens) FILTER(WHERE type=2),0),
				coalesce(sum(cache_tokens) FILTER(WHERE type=2),0),coalesce(sum(cache_creation_tokens) FILTER(WHERE type=2),0),
				count(*) FILTER(WHERE quota<0)
				FROM `+base+" WHERE "+predicate+" AND type IN (2,6) GROUP BY 1 LIMIT 2001", args...)
			if e != nil { return e }
			defer modelRows.Close()
			for modelRows.Next() {
				var v AnalyticsBillModel
				var negative int64
				if e = modelRows.Scan(&v.Name, &v.Rows, &v.Consume, &v.Refund, &v.Prompt, &v.Completion, &v.CacheRead, &v.CacheWrite, &negative); e != nil { return e }
				if negative > 0 || len(v.Name) > 1024 { return ErrAnalyticsBillInvalid }
				prev := modelTotals[v.Name]
				prev.Name = v.Name
				if e = mergeBillPreviewModel(&prev, v); e != nil { return e }
				modelTotals[v.Name] = prev
				if len(modelTotals) > maxBillPreviewModels { return errors.New("bill model preview exceeds limit") }
			}
			if e = modelRows.Err(); e != nil { return e }

			groupRows, e := db.QueryContext(work, `SELECT coalesce(group_name,''),coalesce(model_name,''),count(*),
				coalesce(sum(quota) FILTER(WHERE type=2),0),coalesce(sum(quota) FILTER(WHERE type=6),0),
				coalesce(sum(prompt_tokens) FILTER(WHERE type=2),0),coalesce(sum(completion_tokens) FILTER(WHERE type=2),0),
				coalesce(sum(cache_tokens) FILTER(WHERE type=2),0),coalesce(sum(cache_creation_tokens) FILTER(WHERE type=2),0),
				count(*) FILTER(WHERE quota<0)
				FROM `+base+" WHERE "+predicate+" AND type IN (2,6) GROUP BY 1,2 LIMIT 200001", args...)
			if e != nil { return e }
			defer groupRows.Close()
			for groupRows.Next() {
				var groupName string
				var model AnalyticsBillModel
				var negative int64
				if e = groupRows.Scan(&groupName, &model.Name, &model.Rows, &model.Consume, &model.Refund, &model.Prompt, &model.Completion, &model.CacheRead, &model.CacheWrite, &negative); e != nil { return e }
				if negative > 0 || len(groupName) > 1024 || len(model.Name) > 1024 { return ErrAnalyticsBillInvalid }
				model.Group = groupName
				group := groupTotals[groupName]
				group.Name = groupName
				if e = mergeBillPreviewGroup(&group, AnalyticsBillGroup{Name: groupName, Rows: model.Rows, Consume: model.Consume, Refund: model.Refund}); e != nil { return e }
				groupTotals[groupName] = group
				byModel := groupModels[groupName]
				if byModel == nil { byModel = map[string]AnalyticsBillModel{}; groupModels[groupName] = byModel }
				prev := byModel[model.Name]
				prev.Name, prev.Group = model.Name, groupName
				if e = mergeBillPreviewModel(&prev, model); e != nil { return e }
				byModel[model.Name] = prev
				if len(groupTotals) > maxBillPreviewGroups { return errors.New("bill group preview exceeds limit") }
			}
			if e = groupRows.Err(); e != nil { return e }

			tokenRows, e := db.QueryContext(work, `SELECT coalesce(user_id,0),coalesce(token_id,0),coalesce(token_name,''),coalesce(group_name,''),coalesce(model_name,''),count(*),
				coalesce(sum(quota) FILTER(WHERE type=2),0),coalesce(sum(quota) FILTER(WHERE type=6),0),
				coalesce(sum(prompt_tokens) FILTER(WHERE type=2),0),coalesce(sum(completion_tokens) FILTER(WHERE type=2),0),
				coalesce(sum(cache_tokens) FILTER(WHERE type=2),0),coalesce(sum(cache_creation_tokens) FILTER(WHERE type=2),0),
				count(*) FILTER(WHERE quota<0),
                coalesce(arg_max(username, struct_pack(at:=created_at, label:=username)) FILTER (WHERE username<>''),''),
                coalesce(max(created_at) FILTER (WHERE username<>''),0),max(created_at)
                FROM `+base+" WHERE "+predicate+" AND type IN (2,6) GROUP BY 1,2,3,4,5 LIMIT 500001", args...)
			if e != nil { return e }
			defer tokenRows.Close()
			for tokenRows.Next() {
				var tokenUser, tokenID int64
				var tokenName, groupName, userName string
                var userAt, tokenAt int64
				var model AnalyticsBillModel
				var negative int64
				if e = tokenRows.Scan(&tokenUser, &tokenID, &tokenName, &groupName, &model.Name, &model.Rows, &model.Consume, &model.Refund, &model.Prompt, &model.Completion, &model.CacheRead, &model.CacheWrite, &negative, &userName, &userAt, &tokenAt); e != nil { return e }
				if negative > 0 || len(tokenName) > 1024 || len(groupName) > 1024 || len(model.Name) > 1024 { return ErrAnalyticsBillInvalid }
				model.Group = groupName
                if scope.UserID>0 && tokenUser==scope.UserID && userName!="" && len(userName)<=1024 && (userAt>userNameAt||userAt==userNameAt&&userName>result.UserName) {
                    result.UserName,userNameAt=userName,userAt
                }
                if scope.TokenID>0 && tokenID==scope.TokenID && tokenName!="" && (tokenAt>tokenNameAt||tokenAt==tokenNameAt&&tokenName>result.TokenName) {
                    result.TokenName,tokenNameAt=tokenName,tokenAt
                }
				key := fmt.Sprintf("%d:%d:%s", tokenUser, tokenID, tokenName)
				token := tokenTotals[key]
				token.UserID, token.TokenID, token.Name = tokenUser, tokenID, tokenName
				if e = mergeBillPreviewToken(&token, AnalyticsBillToken{Name: tokenName, Rows: model.Rows, Consume: model.Consume, Refund: model.Refund}); e != nil { return e }
				tokenTotals[key] = token
				byGroup := tokenGroups[key]
				if byGroup == nil { byGroup = map[string]AnalyticsBillTokenGroup{}; tokenGroups[key] = byGroup }
				child := byGroup[groupName]
				child.Name = groupName
				if e = mergeBillPreviewGroup((*AnalyticsBillGroup)(&child), AnalyticsBillGroup{Name: groupName, Rows: model.Rows, Consume: model.Consume, Refund: model.Refund}); e != nil { return e }
				byGroup[groupName] = child
				byModel := tokenModels[key]
				if byModel == nil { byModel = map[string]AnalyticsBillModel{}; tokenModels[key] = byModel }
				modelKey := groupName + "\x00" + model.Name
				prev := byModel[modelKey]
				prev.Name, prev.Group = model.Name, groupName
				if e = mergeBillPreviewModel(&prev, model); e != nil { return e }
				byModel[modelKey] = prev
				if len(tokenTotals) > maxBillPreviewTokens { return errors.New("bill token preview exceeds limit") }
			}
			return tokenRows.Err()
		})
		if err != nil { return AnalyticsBillPreflight{}, err }
	}

	for _, v := range modelTotals {
		if err = addBillPreviewInt(&result.Rows, v.Rows); err != nil { return AnalyticsBillPreflight{}, err }
		if err = addBillPreviewInt(&result.Consume, v.Consume); err != nil { return AnalyticsBillPreflight{}, err }
		if err = addBillPreviewInt(&result.Refund, v.Refund); err != nil { return AnalyticsBillPreflight{}, err }
		result.Models = append(result.Models, v)
	}
	for name, group := range groupTotals {
		for _, model := range groupModels[name] { group.Models = append(group.Models, model) }
		sort.Slice(group.Models, func(i, j int) bool { if group.Models[i].Consume-group.Models[i].Refund != group.Models[j].Consume-group.Models[j].Refund { return group.Models[i].Consume-group.Models[i].Refund > group.Models[j].Consume-group.Models[j].Refund }; return group.Models[i].Name < group.Models[j].Name })
		result.Groups = append(result.Groups, group)
	}
	for key, token := range tokenTotals {
		for _, group := range tokenGroups[key] {
			for _, model := range tokenModels[key] { if model.Group == group.Name { group.Models = append(group.Models, model) } }
			for _, model := range group.Models { token.Models = append(token.Models, model) }
			token.Groups = append(token.Groups, group)
		}
		sort.Slice(token.Groups, func(i, j int) bool { if token.Groups[i].Consume-token.Groups[i].Refund != token.Groups[j].Consume-token.Groups[j].Refund { return token.Groups[i].Consume-token.Groups[i].Refund > token.Groups[j].Consume-token.Groups[j].Refund }; return token.Groups[i].Name < token.Groups[j].Name })
		sort.Slice(token.Models, func(i, j int) bool { if token.Models[i].Consume-token.Models[i].Refund != token.Models[j].Consume-token.Models[j].Refund { return token.Models[i].Consume-token.Models[i].Refund > token.Models[j].Consume-token.Models[j].Refund }; return token.Models[i].Group+token.Models[i].Name < token.Models[j].Group+token.Models[j].Name })
		result.Tokens = append(result.Tokens, token)
	}
	sort.Slice(result.Models, func(i, j int) bool { if result.Models[i].Consume-result.Models[i].Refund != result.Models[j].Consume-result.Models[j].Refund { return result.Models[i].Consume-result.Models[i].Refund > result.Models[j].Consume-result.Models[j].Refund }; return result.Models[i].Name < result.Models[j].Name })
	sort.Slice(result.Groups, func(i, j int) bool { if result.Groups[i].Net != result.Groups[j].Net { return result.Groups[i].Net > result.Groups[j].Net }; return result.Groups[i].Name < result.Groups[j].Name })
	sort.Slice(result.Tokens, func(i, j int) bool { if result.Tokens[i].Net != result.Tokens[j].Net { return result.Tokens[i].Net > result.Tokens[j].Net }; if result.Tokens[i].TokenID != result.Tokens[j].TokenID { return result.Tokens[i].TokenID < result.Tokens[j].TokenID }; return result.Tokens[i].Name < result.Tokens[j].Name })
	result.Net = result.Consume - result.Refund
	result.ConsumeAmount = scope.Currency.amount(float64(result.Consume) / scope.Currency.QuotaPerUnit)
	result.RefundAmount = scope.Currency.amount(float64(result.Refund) / scope.Currency.QuotaPerUnit)
	result.NetAmount = scope.Currency.amount(float64(result.Net) / scope.Currency.QuotaPerUnit)
	reportQueryPhase(ctx, "bill_preview", len(days), len(days))
	result.Estimate = analyticsBillEstimate(result.Rows)
	return result, nil
}
