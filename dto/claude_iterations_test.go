package dto

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const documentedAdvisorIterations = `[{"type":"message","input_tokens":412,"output_tokens":89,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},{"type":"advisor_message","model":"claude-opus-5-5","input_tokens":823,"output_tokens":1612,"cache_read_input_tokens":0,"cache_creation_input_tokens":0},{"type":"message","input_tokens":1348,"output_tokens":442,"cache_read_input_tokens":412,"cache_creation_input_tokens":0}]`

func TestClaudeIterationSnapshotCumulative(t *testing.T) {
	var s ClaudeIterationSnapshot
	s.Observe(json.RawMessage(documentedAdvisorIterations))
	require.Len(t, s.Items, 3)
	s.Observe(json.RawMessage(documentedAdvisorIterations))
	require.Len(t, s.Items, 3)
	s.Observe(nil)
	require.Len(t, s.Items, 3)
	s.Finish(json.RawMessage(documentedAdvisorIterations), true)
	assert.True(t, s.TerminalReported)
	assert.False(t, s.Invalid)
	assert.False(t, s.Conflict)
	assert.Equal(t, "advisor_message", s.Items[1].Type)
	assert.Equal(t, "claude-opus-5-5", s.Items[1].Model)
	assert.EqualValues(t, 823, *s.Items[1].InputTokens)
	assert.EqualValues(t, 1612, *s.Items[1].OutputTokens)
}

func TestClaudeIterationSnapshotPresenceAndConflict(t *testing.T) {
	t.Run("missing vs empty", func(t *testing.T) {
		var missing, empty ClaudeIterationSnapshot
		missing.Finish(nil, true)
		empty.Finish(json.RawMessage(`[]`), true)
		assert.False(t, missing.Reported)
		assert.False(t, missing.TerminalReported)
		assert.True(t, empty.Reported)
		assert.True(t, empty.TerminalReported)
		assert.NotNil(t, empty.Items)
	})
	t.Run("truncated or changed history", func(t *testing.T) {
		var s ClaudeIterationSnapshot
		s.Observe(json.RawMessage(documentedAdvisorIterations))
		s.Finish(json.RawMessage(`[]`), true)
		assert.True(t, s.Conflict)
		assert.False(t, s.TerminalReported)
		require.Len(t, s.Items, 3)
	})
	t.Run("unknown reserved type", func(t *testing.T) {
		var s ClaudeIterationSnapshot
		s.Finish(json.RawMessage(`[{"type":"compaction","input_tokens":5,"output_tokens":1}]`), true)
		assert.True(t, s.UnrecognizedType)
		assert.False(t, s.Invalid)
		require.Len(t, s.Items, 1)
	})
}

func TestClaudeIterationRejectsInvalidEvidence(t *testing.T) {
	for _, raw := range []string{
		`null`,
		`{}`,
		`[{"type":"advisor_message","model":"opus","input_tokens":-1,"output_tokens":1}]`,
		`[{"type":"advisor_message","model":"opus","input_tokens":1}]`,
		`[{"type":"advisor_message","input_tokens":1,"output_tokens":1}]`,
		`[{"type":"message","input_tokens":1000000001,"output_tokens":1}]`,
		`[{"type":"advisor_message","model":"opus","input_tokens":1,"output_tokens":1,"cache_creation_input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":3}}]`,
	} {
		t.Run(raw, func(t *testing.T) {
			var s ClaudeIterationSnapshot
			s.Finish(json.RawMessage(raw), true)
			assert.True(t, s.Invalid)
			assert.False(t, s.TerminalReported)
			assert.Nil(t, s.Items)
		})
	}
}

func TestClaudeUsagePreservesRawIterations(t *testing.T) {
	var usage ClaudeUsage
	require.NoError(t, common.Unmarshal([]byte(`{"input_tokens":3,"iterations":[{"type":"future","vendor_extra":{"a":1}}]}`), &usage))
	encoded, err := common.Marshal(usage)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"vendor_extra":{"a":1}`)
	var empty ClaudeUsage
	require.NoError(t, common.Unmarshal([]byte(`{"iterations":[]}`), &empty))
	encoded, err = common.Marshal(empty)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"iterations":[]`)
}

func TestClaudeAdvisorResponseEvidence(t *testing.T) {
	var s ClaudeIterationSnapshot
	var start, delta, stop ClaudeResponse
	require.NoError(t, common.Unmarshal([]byte(`{"type":"content_block_start","content_block":{"type":"server_tool_use","name":"advisor"}}`), &start))
	s.ObserveResponse(&start)
	assert.True(t, s.AdvisorToolSeen)
	require.NoError(t, common.Unmarshal([]byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"iterations":`+documentedAdvisorIterations+`}}`), &delta))
	s.ObserveResponse(&delta)
	require.NoError(t, common.Unmarshal([]byte(`{"type":"message_stop"}`), &stop))
	s.ObserveResponse(&stop)
	assert.True(t, s.Terminal)
	assert.True(t, s.TerminalReported)
	require.Len(t, s.Items, 3)
}
