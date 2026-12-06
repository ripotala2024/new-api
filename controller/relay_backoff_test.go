package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
)

func channelWithBackoff(override *bool) *model.Channel {
	ch := &model.Channel{}
	ch.SetSetting(dto.ChannelSettings{BackoffRetryEnabled: override})
	return ch
}

func TestBackoffRetryEnabled_ChannelOverride(t *testing.T) {
	orig := operation_setting.RetryBackoffEnabled
	t.Cleanup(func() { operation_setting.RetryBackoffEnabled = orig })

	tru, fls := true, false

	// Global disabled, channel explicitly enables -> enabled.
	operation_setting.RetryBackoffEnabled = false
	assert.True(t, backoffRetryEnabled(channelWithBackoff(&tru)))

	// Global enabled, channel explicitly disables -> disabled.
	operation_setting.RetryBackoffEnabled = true
	assert.False(t, backoffRetryEnabled(channelWithBackoff(&fls)))

	// Channel unset (nil) -> follows global.
	operation_setting.RetryBackoffEnabled = true
	assert.True(t, backoffRetryEnabled(channelWithBackoff(nil)))
	operation_setting.RetryBackoffEnabled = false
	assert.False(t, backoffRetryEnabled(channelWithBackoff(nil)))
}

func TestBackoffRetryEnabled_NilChannelFollowsGlobal(t *testing.T) {
	orig := operation_setting.RetryBackoffEnabled
	t.Cleanup(func() { operation_setting.RetryBackoffEnabled = orig })

	operation_setting.RetryBackoffEnabled = true
	assert.True(t, backoffRetryEnabled(nil))
	operation_setting.RetryBackoffEnabled = false
	assert.False(t, backoffRetryEnabled(nil))
}
