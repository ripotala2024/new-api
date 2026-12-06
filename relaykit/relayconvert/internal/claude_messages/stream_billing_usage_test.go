package claudemessages

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessageStartZeroOutputSidecarRemainsRefreshable(t *testing.T) {
	t.Parallel()

	info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	ok := FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "message_start",
		Message: &dto.ClaudeMediaMessage{
			Id:    "msg_1",
			Model: "claude-test",
			Usage: &dto.ClaudeUsage{
				InputTokens:  10,
				OutputTokens: 0,
				BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
					InputTokens:  10,
					OutputTokens: 0,
				}),
			},
		},
	}, nil, info)
	require.True(t, ok)

	ok = FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			OutputTokens: 42,
		},
	}, nil, info)
	require.True(t, ok)
	require.NotNil(t, info.Usage.BillingUsage)
	require.NotNil(t, info.Usage.BillingUsage.ClaudeUsage)
	assert.Equal(t, 42, info.Usage.BillingUsage.ClaudeUsage.OutputTokens)
}

func TestTerminalSidecarRemainsAuthoritativeAgainstFinalize(t *testing.T) {
	t.Parallel()

	info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	ok := FormatClaudeResponseInfo(&dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			InputTokens:  10,
			OutputTokens: 7,
			BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
				InputTokens:  10,
				OutputTokens: 7,
			}),
		},
	}, nil, info)
	require.True(t, ok)
	require.NotNil(t, info.Usage.BillingUsage)
	require.NotNil(t, info.Usage.BillingUsage.ClaudeUsage)

	info.Usage.CompletionTokens = 99
	FinalizeClaudeStreamBillingUsage(info)
	assert.Equal(t, 7, info.Usage.BillingUsage.ClaudeUsage.OutputTokens)
}

func TestClaudeStreamUsageSourceRequiresReportedInput(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name  string
		usage dto.ClaudeUsage
		want  string
	}{
		{name: "missing input", usage: dto.ClaudeUsage{OutputTokens: 3}},
		{name: "uncached", usage: dto.ClaudeUsage{InputTokens: 12}, want: "anthropic"},
		{name: "fully cached", usage: dto.ClaudeUsage{CacheReadInputTokens: 12}, want: "anthropic"},
		{name: "aggregate cache creation", usage: dto.ClaudeUsage{CacheCreationInputTokens: 12}, want: "anthropic"},
		{name: "split cache creation", usage: dto.ClaudeUsage{CacheCreation: &dto.ClaudeCacheCreationUsage{Ephemeral5mInputTokens: 12}}, want: "anthropic"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := &ClaudeResponseInfo{Usage: &dto.Usage{}}
			require.True(t, FormatClaudeResponseInfo(&dto.ClaudeResponse{
				Type: "message_start",
				Message: &dto.ClaudeMediaMessage{Usage: &tt.usage},
			}, nil, info))
			assert.Equal(t, tt.want, info.Usage.UsageSource)
			require.True(t, FormatClaudeResponseInfo(&dto.ClaudeResponse{
				Type: "message_delta", Usage: &dto.ClaudeUsage{OutputTokens: 5},
			}, nil, info))
			assert.Equal(t, tt.want, info.Usage.UsageSource, "output-only delta must not change input provenance")
			delta := &ClaudeResponseInfo{Usage: &dto.Usage{}}
			require.True(t, FormatClaudeResponseInfo(&dto.ClaudeResponse{
				Type: "message_delta", Usage: &tt.usage,
			}, nil, delta))
			assert.Equal(t, tt.want, delta.Usage.UsageSource)
		})
	}
}
