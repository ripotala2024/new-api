package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
)

func TestChannelGetEstimateTokenBilling(t *testing.T) {
	var nilChannel *Channel
	assert.True(t, nilChannel.GetEstimateTokenBilling())

	defaultChannel := &Channel{}
	assert.True(t, defaultChannel.GetEstimateTokenBilling())

	enabledChannel := &Channel{EstimateTokenBilling: common.GetPointer(true)}
	assert.True(t, enabledChannel.GetEstimateTokenBilling())

	disabledChannel := &Channel{EstimateTokenBilling: common.GetPointer(false)}
	assert.False(t, disabledChannel.GetEstimateTokenBilling())
}
