package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeAdvisorToolsRepresentations(t *testing.T) {
	raw := json.RawMessage(`[{"type":"advisor_20260301","name":"advisor","model":"opus-alias","max_uses":2,"max_tokens":2048},{"name":"advisor","input_schema":{"type":"object"}}]`)
	for _, tools := range []any{raw, []any{map[string]any{"type": ClaudeAdvisorToolType, "name": "advisor", "model": "opus-alias", "max_uses": 2, "max_tokens": 2048}}} {
		parsed, err := ClaudeAdvisorTools(tools)
		require.NoError(t, err)
		require.Len(t, parsed, 1)
		assert.Equal(t, "opus-alias", parsed[0].Model)
		assert.EqualValues(t, 2, *parsed[0].MaxUses)
		assert.EqualValues(t, 2048, *parsed[0].MaxTokens)
	}
}

func TestMapClaudeAdvisorToolModels(t *testing.T) {
	raw := json.RawMessage(`[{"type":"advisor_20260301","name":"advisor","model":"alias","strict":true},{"name":"ordinary","model":"alias","input_schema":{"type":"object"}}]`)
	mapped, tools, err := MapClaudeAdvisorToolModels(raw, map[string]string{"alias":"middle","middle":"upstream","upstream":"upstream"})
	require.NoError(t, err)
	require.Len(t, tools, 1)
	assert.Equal(t, "upstream", tools[0].Model)
	assert.Equal(t, `[{"type":"advisor_20260301","name":"advisor","model":"upstream","strict":true},{"name":"ordinary","model":"alias","input_schema":{"type":"object"}}]`, string(mapped))
	assert.Contains(t, string(raw), `"model":"alias"`)
	_, _, err = MapClaudeAdvisorToolModels(raw, map[string]string{"alias":"middle","middle":"alias"})
	require.Error(t, err)
}

func TestAdvisorClosedUntilSettlementIsReady(t *testing.T) {
	require.NoError(t, RejectClaudeAdvisorUntilBillingReady(nil))
	require.NoError(t, RejectClaudeAdvisorUntilBillingReady([]any{map[string]any{"name":"advisor","input_schema":map[string]any{"type":"object"}}}))
	require.ErrorIs(t, RejectClaudeAdvisorUntilBillingReady(json.RawMessage(`[{"type":"advisor_20260301","name":"advisor","model":"opus"}]`)), ErrClaudeAdvisorBillingNotReady)
	require.Error(t, RejectClaudeAdvisorWireUntilBillingReady([]byte(`{"tools":[{"type":"advisor_future","name":"advisor","model":"opus"}]}`)))
	require.ErrorIs(t, RejectClaudeAdvisorWireUntilBillingReady([]byte(`{"tools":[{"type":"advisor_20260301","name":"advisor","model":"opus"}]}`)), ErrClaudeAdvisorBillingNotReady)
	require.NoError(t, RejectClaudeAdvisorWireUntilBillingReady([]byte(`{"tools":[{"name":"ordinary","input_schema":{"type":"object"}}]}`)))
}
