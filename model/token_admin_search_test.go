package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchAllTokensForAdminMatchesAnyConfiguredGroup(t *testing.T) {
	truncateTables(t)

	tokens := []*Token{
		{
			UserId: 1, Key: "admin-search-secondary", Name: "secondary-group-token",
			Status: common.TokenStatusEnabled, Group: "primary", Groups: `["primary","secondary"]`,
		},
		{
			UserId: 2, Key: "admin-search-primary", Name: "primary-group-token",
			Status: common.TokenStatusEnabled, Group: "secondary", Groups: `["secondary"]`,
		},
		{
			UserId: 3, Key: "admin-search-prefix", Name: "similar-group-token",
			Status: common.TokenStatusEnabled, Group: "secondary-plus", Groups: `["secondary-plus"]`,
		},
		{
			UserId: 4, Key: "admin-search-special", Name: "special-group-token",
			Status: common.TokenStatusEnabled, Group: "primary", Groups: `["primary","ops_%!"]`,
		},
	}
	for _, token := range tokens {
		require.NoError(t, DB.Create(token).Error)
	}

	tests := []struct {
		name      string
		group     string
		wantIDs   []int
		wantTotal int64
	}{
		{
			name:  "matches primary and secondary positions without prefix false positive",
			group: "secondary", wantIDs: []int{tokens[0].Id, tokens[1].Id}, wantTotal: 2,
		},
		{
			name:  "escapes LIKE metacharacters in a secondary group",
			group: "ops_%!", wantIDs: []int{tokens[3].Id}, wantTotal: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, total, err := SearchAllTokensForAdmin(AdminTokenSearchParams{Group: tt.group}, 0, 10)
			require.NoError(t, err)
			assert.Equal(t, tt.wantTotal, total)
			require.Len(t, got, len(tt.wantIDs))

			gotIDs := make([]int, 0, len(got))
			for _, token := range got {
				gotIDs = append(gotIDs, token.Id)
			}
			assert.ElementsMatch(t, tt.wantIDs, gotIDs)
		})
	}
}
