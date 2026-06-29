package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiffRemovedTags(t *testing.T) {
	tests := []struct {
		name    string
		oldJSON string
		newJSON string
		want    []string
	}{
		{
			name:    "delete one tag",
			oldJSON: `{"tagA":{"g1":"d1"},"tagB":{"g2":"d2"}}`,
			newJSON: `{"tagB":{"g2":"d2"}}`,
			want:    []string{"tagA"},
		},
		{
			name:    "rename looks like delete+add",
			oldJSON: `{"tagA":{"g1":"d1"}}`,
			newJSON: `{"tagX":{"g1":"d1"}}`,
			want:    []string{"tagA"},
		},
		{
			name:    "no removal",
			oldJSON: `{"tagA":{"g1":"d1"}}`,
			newJSON: `{"tagA":{"g1":"d1"},"tagB":{"g2":"d2"}}`,
			want:    []string{},
		},
		{
			name:    "default never counted as removed",
			oldJSON: `{"default":{"g1":"d1"},"tagA":{"g1":"d1"}}`,
			newJSON: `{"tagA":{"g1":"d1"}}`,
			want:    []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := diffRemovedTags(tt.oldJSON, tt.newJSON)
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}
