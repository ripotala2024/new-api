package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelEstimateTokenBillingDefaultAndExplicitFalse(t *testing.T) {
	assert.True(t, (&Channel{}).GetEstimateTokenBilling())
	assert.True(t, (*Channel)(nil).GetEstimateTokenBilling())
	assert.False(t, (&Channel{EstimateTokenBilling: common.GetPointer(false)}).GetEstimateTokenBilling())
	require.True(t, (&Channel{EstimateTokenBilling: common.GetPointer(true)}).GetEstimateTokenBilling())
}
