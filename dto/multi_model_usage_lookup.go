package dto

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
)

// MultiModelUsageLookup extends the existing token-owned request-ID lookup.
// It intentionally contains no price, quota, provider, or routing snapshot.
type MultiModelUsageLookup struct {
	Version int `json:"version"`
	Status string `json:"status"`
	AdvisorCalls int `json:"advisor_calls"`
	Items []MultiModelUsageLookupItem `json:"items"`
}

type MultiModelUsageLookupItem struct {
	IterationIndex int `json:"iteration_index"`
	ClaudeUsageIteration
}

func DecodeMultiModelBilling(other map[string]any) (*MultiModelBilling, error) {
	value, exists := other[MultiModelBillingKey]
	if !exists { return nil, nil }
	raw, err := common.Marshal(value)
	if err != nil { return nil, err }
	var b MultiModelBilling
	if err := common.Unmarshal(raw, &b); err != nil { return nil, err }
	if b.Version != MultiModelBillingVersion {
		return nil, errors.New("unsupported multi-model billing version")
	}
	return &b, nil
}

// MultiModelUsageForLookup converts only the customer-visible usage rows.
// An old log with no extension is unknown, not a complete zero-Advisor bill.
func MultiModelUsageForLookup(other map[string]any) (*MultiModelUsageLookup, error) {
	b, err := DecodeMultiModelBilling(other)
	if err != nil || b == nil { return nil, err }
	out := &MultiModelUsageLookup{Version: b.Version, Status: b.Status, AdvisorCalls: b.AdvisorCalls,
		Items: make([]MultiModelUsageLookupItem, 0)}
	if len(b.Items) > claudeIterationMaxItems+2 || b.AdvisorCalls < 0 || b.AdvisorCalls > claudeIterationMaxItems {
		return nil, errors.New("invalid multi-model usage size")
	}
	seen := map[int]bool{}
	for _, item := range b.Items {
		if item.Type != "advisor" { continue }
		if item.IterationIndex == nil || *item.IterationIndex < 0 || *item.IterationIndex >= claudeIterationMaxItems || seen[*item.IterationIndex] {
			return nil, errors.New("invalid multi-model usage item identity")
		}
		seen[*item.IterationIndex] = true
		it := ClaudeUsageIteration{Type: "advisor_message", Model: item.Model,
			InputTokens: item.InputTokens, OutputTokens: item.OutputTokens,
			CacheReadInputTokens: item.CacheReadInputTokens, CacheCreationInputTokens: item.CacheCreationInputTokens}
		if item.CacheCreation5mInputTokens != nil || item.CacheCreation1hInputTokens != nil {
			if item.CacheCreation5mInputTokens == nil || item.CacheCreation1hInputTokens == nil ||
				*item.CacheCreation5mInputTokens < 0 || *item.CacheCreation5mInputTokens > claudeIterationMaxTokens ||
				*item.CacheCreation1hInputTokens < 0 || *item.CacheCreation1hInputTokens > claudeIterationMaxTokens {
				return nil, errors.New("invalid multi-model cache dimensions")
			}
			it.CacheCreation = &ClaudeCacheCreationUsage{Ephemeral5mInputTokens: int(*item.CacheCreation5mInputTokens),
				Ephemeral1hInputTokens: int(*item.CacheCreation1hInputTokens)}
		}
		if !validClaudeIteration(it) || item.PricingStatus != "priced" ||
			it.CacheReadInputTokens == nil || (it.CacheCreationInputTokens == nil && it.CacheCreation == nil) {
			// A partial log may contain usage but no safe public model mapping.
			// Do not advertise that row as authoritative recovered evidence.
			out.Status = MultiModelPending
		}
		out.Items = append(out.Items, MultiModelUsageLookupItem{IterationIndex: *item.IterationIndex, ClaudeUsageIteration: it})
	}
	if len(out.Items) != out.AdvisorCalls {
		out.Status = MultiModelPending
	}
	return out, nil
}
