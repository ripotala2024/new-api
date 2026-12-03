package dto

import (
	"bytes"
	"encoding/json"

	"github.com/QuantumNous/new-api/common"
)

// These bounds protect the accounting path independently of the relay body
// limit. They are input validation limits, not promises about provider quotas.
const (
	claudeIterationMaxBytes = 256 * 1024
	claudeIterationMaxItems = 128
	claudeIterationMaxTokens int64 = 1_000_000_000
)

// ClaudeUsageIteration keeps presence information for usage dimensions.
// Anthropic input_tokens excludes cache reads and writes.
type ClaudeUsageIteration struct {
	Type                     string                    `json:"type"`
	Model                    string                    `json:"model,omitempty"`
	InputTokens              *int64                    `json:"input_tokens,omitempty"`
	OutputTokens             *int64                    `json:"output_tokens,omitempty"`
	CacheReadInputTokens     *int64                    `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens *int64                    `json:"cache_creation_input_tokens,omitempty"`
	CacheCreation            *ClaudeCacheCreationUsage `json:"cache_creation,omitempty"`
}

// ClaudeIterationSnapshot is the latest valid cumulative report for one
// upstream attempt. It is evidence only; it does not change billable totals.
type ClaudeIterationSnapshot struct {
	Items             []ClaudeUsageIteration
	Reported          bool
	Invalid           bool
	Conflict          bool
	Terminal          bool
	TerminalReported  bool
	AdvisorToolSeen   bool
	UnrecognizedType  bool
	// Positions is set only for recovered usage-only records; native arrays
	// use their original array positions directly.
	Positions []int
	AdvisorResultIDs map[string]bool
}

func (s *ClaudeIterationSnapshot) Observe(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	s.Reported = true
	if len(raw) > claudeIterationMaxBytes || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		s.Invalid = true
		return
	}
	var next []ClaudeUsageIteration
	if err := common.Unmarshal(raw, &next); err != nil || next == nil || len(next) > claudeIterationMaxItems {
		s.Invalid = true
		return
	}
	for _, item := range next {
		if !validClaudeIteration(item) {
			s.Invalid = true
			return
		}
	}
	// Each array is cumulative. A shorter array or a changed identity is
	// contradictory evidence: retain the previous report for investigation.
	if s.Items != nil {
		if len(next) < len(s.Items) {
			s.Conflict = true
			return
		}
		for i, previous := range s.Items {
			if previous.Type != next[i].Type || previous.Model != next[i].Model {
				s.Conflict = true
				return
			}
			// Earlier completed iterations must not change; the last
			// iteration may gain tokens while the provider is sampling.
			if i < len(s.Items)-1 && !sameClaudeIterationTokens(previous, next[i]) {
				s.Conflict = true
				return
			}
		}
	}
	s.Items = next
	s.Positions = nil
	for _, item := range next {
		switch item.Type {
		case "message", "advisor_message":
		default:
			s.UnrecognizedType = true
		}
	}
}

func validClaudeIteration(item ClaudeUsageIteration) bool {
	if item.Type == "" || len(item.Type) > 64 || len(item.Model) > 256 {
		return false
	}
	if (item.Type == "message" || item.Type == "advisor_message") &&
		(item.InputTokens == nil || item.OutputTokens == nil) {
		return false
	}
	if item.Type == "advisor_message" && item.Model == "" {
		return false
	}
	for _, value := range []*int64{item.InputTokens, item.OutputTokens, item.CacheReadInputTokens, item.CacheCreationInputTokens} {
		if value != nil && (*value < 0 || *value > claudeIterationMaxTokens) {
			return false
		}
	}
	if item.CacheCreation != nil {
		short := int64(item.CacheCreation.Ephemeral5mInputTokens)
		long := int64(item.CacheCreation.Ephemeral1hInputTokens)
		if short < 0 || long < 0 || short > claudeIterationMaxTokens || long > claudeIterationMaxTokens ||
			short+long > claudeIterationMaxTokens {
			return false
		}
		if item.CacheCreationInputTokens != nil && short+long > *item.CacheCreationInputTokens {
			return false
		}
	}
	return true
}

func sameClaudeIterationTokens(a, b ClaudeUsageIteration) bool {
	equal := func(x, y *int64) bool {
		if x == nil || y == nil {
			return x == nil && y == nil
		}
		return *x == *y
	}
	if !equal(a.InputTokens, b.InputTokens) || !equal(a.OutputTokens, b.OutputTokens) ||
		!equal(a.CacheReadInputTokens, b.CacheReadInputTokens) ||
		!equal(a.CacheCreationInputTokens, b.CacheCreationInputTokens) {
		return false
	}
	if a.CacheCreation == nil || b.CacheCreation == nil {
		return a.CacheCreation == nil && b.CacheCreation == nil
	}
	return *a.CacheCreation == *b.CacheCreation
}

// IterationPosition retains a provider's stable array index when a usage
// lookup returns only the additional-model rows.
func (s ClaudeIterationSnapshot) IterationPosition(i int) int {
	if len(s.Positions) == len(s.Items) {
		return s.Positions[i]
	}
	return i
}

// Finish records whether the terminal usage itself carried iterations.
// A missing final report is distinguishable from a valid empty report.
func (s *ClaudeIterationSnapshot) Finish(raw json.RawMessage, terminal bool) {
	s.Observe(raw)
	if terminal {
		s.Terminal = true
		s.TerminalReported = len(raw) != 0 && !s.Invalid && !s.Conflict
	}
}

// ObserveResponse collects raw native usage before translation to another
// protocol. Advisor tool/result blocks alone do not prove billable tokens.
func (s *ClaudeIterationSnapshot) ObserveResponse(response *ClaudeResponse) {
	if response == nil {
		return
	}
	observeBlock := func(block *ClaudeMediaMessage) {
		if block == nil { return }
		if block.Type == "server_tool_use" && block.Name == "advisor" {
			s.AdvisorToolSeen = true
			return
		}
		if block.Type != "advisor_tool_result" { return }
		s.AdvisorToolSeen = true
		// Count only confirmed successful result IDs. Error blocks may have
		// no billable sub-inference. Do not retain any advice or ciphertext.
		var kind string
		if content, ok := block.Content.(map[string]any); ok {
			kind, _ = content["type"].(string)
		}
		if (kind == "advisor_result" || kind == "advisor_redacted_result") && block.ToolUseId != "" {
			if s.AdvisorResultIDs == nil { s.AdvisorResultIDs = map[string]bool{} }
			if len(s.AdvisorResultIDs) < claudeIterationMaxItems {
				s.AdvisorResultIDs[block.ToolUseId] = true
			} else if !s.AdvisorResultIDs[block.ToolUseId] {
				s.Invalid = true
			}
		}
	}
	switch response.Type {
	case "message_start":
		if response.Message != nil && response.Message.Usage != nil {
			s.Observe(response.Message.Usage.Iterations)
		}
	case "message_delta":
		var raw json.RawMessage
		if response.Usage != nil {
			raw = response.Usage.Iterations
		}
		terminal := response.Delta != nil && response.Delta.StopReason != nil && *response.Delta.StopReason != ""
		s.Finish(raw, terminal)
	case "message_stop":
		s.Terminal = true
	case "content_block_start":
		observeBlock(response.ContentBlock)
	default:
		for i := range response.Content {
			observeBlock(&response.Content[i])
		}
	}
}
