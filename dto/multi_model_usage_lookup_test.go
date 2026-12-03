package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiModelUsageLookupIsUsageOnly(t *testing.T) {
	var other map[string]any
	require.NoError(t, common.Unmarshal([]byte(`{
		"multi_model_billing":{"version":1,"status":"complete","advisor_calls":1,"total_quota":999,
		"items":[{"type":"executor","item_id":"executor","model":"executor","quota":100},
		{"type":"advisor","item_id":"iteration:1","iteration_index":1,"model":"public-opus",
		"input_tokens":10,"output_tokens":20,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,
		"cache_creation_5m_input_tokens":0,"cache_creation_1h_input_tokens":0,
		"quota":899,"pricing_status":"priced","pricing":{"model_ratio":37.5}}]},
		"admin_info":{"multi_model_billing_evidence":{"private":"private-wire-id"}}
	}`), &other))
	lookup, err := MultiModelUsageForLookup(other)
	require.NoError(t, err)
	require.NotNil(t, lookup)
	assert.Equal(t, MultiModelComplete, lookup.Status)
	require.Len(t, lookup.Items, 1)
	assert.Equal(t, "public-opus", lookup.Items[0].Model)
	assert.EqualValues(t, 10, *lookup.Items[0].InputTokens)
	encoded, err := common.Marshal(lookup)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "quota")
	assert.NotContains(t, string(encoded), "pricing")
	assert.NotContains(t, string(encoded), "private-wire-id")
}

func TestMultiModelUsageLookupLegacyAndUnknown(t *testing.T) {
	value, err := MultiModelUsageForLookup(map[string]any{})
	require.NoError(t, err)
	assert.Nil(t, value)
	_, err = MultiModelUsageForLookup(map[string]any{MultiModelBillingKey: map[string]any{"version": 99}})
	require.Error(t, err)
}
