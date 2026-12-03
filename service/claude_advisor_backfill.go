package service

import (
	"errors"
	"fmt"
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
)

func advisorUsageNeedsBackfill(plan *ClaudeAdvisorBillingPlan, s dto.ClaudeIterationSnapshot) bool {
	if plan == nil { return false }
	if !s.Terminal || s.Invalid || s.Conflict || s.UnrecognizedType { return true }
	n := 0
	for _, it := range s.Items {
		if it.Type != "advisor_message" { continue }
		n++
		if _, ok := plan.Prices[it.Model]; !ok { return true }
		if _, err := normalizeAdvisorTokens(it); err != nil { return true }
	}
	if len(s.AdvisorResultIDs) > n { return true }
	return hasAdvisorEvidence(s) && (!s.TerminalReported || n == 0)
}

// validateRecoveredAdvisorUsage accepts only a complete usage-only report
// from an authorized upstream lookup. Keep any already observed evidence
// consistent, and never import upstream selling prices or account charges.
func validateRecoveredAdvisorUsage(plan *ClaudeAdvisorBillingPlan, old dto.ClaudeIterationSnapshot, lookup *dto.MultiModelUsageLookup) (dto.ClaudeIterationSnapshot, error) {
	var result dto.ClaudeIterationSnapshot
	if plan == nil || lookup == nil || lookup.Version != dto.MultiModelBillingVersion ||
		lookup.Status != dto.MultiModelComplete || lookup.AdvisorCalls < 0 ||
		lookup.AdvisorCalls != len(lookup.Items) || len(lookup.Items) > 128 {
		return result, errors.New("complete multi-model usage lookup unavailable")
	}
	if len(old.AdvisorResultIDs) > lookup.AdvisorCalls || (old.AdvisorToolSeen && lookup.AdvisorCalls == 0) {
		return result, errors.New("recovered Advisor usage contradicts observed tool evidence")
	}
	rows := append([]dto.MultiModelUsageLookupItem(nil), lookup.Items...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].IterationIndex < rows[j].IterationIndex })
	positions := make([]int, 0, len(rows))
	iterations := make([]dto.ClaudeUsageIteration, 0, len(rows))
	byPosition := map[int]dto.ClaudeUsageIteration{}
	for _, row := range rows {
		if row.IterationIndex < 0 || row.IterationIndex >= 128 || row.Type != "advisor_message" {
			return result, errors.New("invalid recovered Advisor identity")
		}
		if _, duplicate := byPosition[row.IterationIndex]; duplicate {
			return result, errors.New("duplicate recovered Advisor iteration")
		}
		if _, allowed := plan.Prices[row.Model]; !allowed {
			return result, errors.New("recovered Advisor model has no admitted price")
		}
		if _, err := normalizeAdvisorTokens(row.ClaudeUsageIteration); err != nil {
			return result, err
		}
		byPosition[row.IterationIndex] = row.ClaudeUsageIteration
		positions = append(positions, row.IterationIndex)
		iterations = append(iterations, row.ClaudeUsageIteration)
	}
	for i, seen := range old.Items {
		if seen.Type != "advisor_message" { continue }
		position := old.IterationPosition(i)
		got, ok := byPosition[position]
		priorPrice, priorOK := plan.Prices[seen.Model]
		gotPrice, gotOK := plan.Prices[got.Model]
		if !ok || !priorOK || !gotOK || priorPrice.BillingModel != gotPrice.BillingModel {
			return result, fmt.Errorf("recovered Advisor identity conflicts at iteration %d", position)
		}
		// Known counters may have grown between a partial native frame
		// and the authoritative terminal lookup, but never disappeared.
		for _, pair := range [][2]*int64{
			{seen.InputTokens, got.InputTokens}, {seen.OutputTokens, got.OutputTokens},
			{seen.CacheReadInputTokens, got.CacheReadInputTokens}, {seen.CacheCreationInputTokens, got.CacheCreationInputTokens},
		} {
			if pair[0] != nil && (pair[1] == nil || *pair[1] < *pair[0]) {
				return result, fmt.Errorf("recovered Advisor counters regressed at iteration %d", position)
			}
		}
	}
	raw, err := common.Marshal(iterations)
	if err != nil { return result, err }
	result.Finish(raw, true)
	if result.Invalid || result.Conflict || !result.TerminalReported {
		return dto.ClaudeIterationSnapshot{}, errors.New("invalid recovered Advisor usage")
	}
	result.Positions = positions
	result.AdvisorToolSeen = old.AdvisorToolSeen || len(rows) > 0
	result.AdvisorResultIDs = old.AdvisorResultIDs
	return result, nil
}
