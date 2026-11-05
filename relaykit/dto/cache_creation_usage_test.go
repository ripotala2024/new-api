package dto

import (
	"testing"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageCacheCreationAliases(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{"top level fallback", `{"cache_creation_tokens":120}`, 120},
		{"chat stream", `{"prompt_tokens_details":{"cache_write_tokens":120}}`, 120},
		{"responses", `{"input_tokens_details":{"cache_write_tokens":120}}`, 120},
		{"aliases are not additive", `{"cache_creation_tokens":120,"prompt_tokens_details":{"cache_write_tokens":120}}`, 120},
		{"canonical detail wins", `{"cache_creation_tokens":80,"prompt_tokens_details":{"cached_creation_tokens":120,"cache_write_tokens":100}}`, 120},
		{"responses canonical detail", `{"input_tokens_details":{"cached_creation_tokens":120}}`, 120},
		{"cache reads are not writes", `{"prompt_tokens_details":{"cached_tokens":120}}`, 0},
		{"older models without writes", `{"prompt_tokens":120,"prompt_tokens_details":{"cached_tokens":0}}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var usage Usage
			require.NoError(t, kitutil.UnmarshalJsonStr(tt.body, &usage))
			assert.Equal(t, tt.want, usage.GetCacheCreationTokens())
		})
	}
}
