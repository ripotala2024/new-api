package router

import (
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalyticsSelfRankingAuthMatchesSourceScope(t *testing.T) {
	db, engine := newUsagePATRouteFixture(t)
	profile, _ := usageRoutePAT(t, 3, 0, "profile:read")
	log, _ := usageRoutePAT(t, 1, 0, "log:read")
	usage, token := usageRoutePAT(t, 2, 0, "usage:read")
	expired, _ := usageRoutePAT(t, 2, time.Now().Add(-time.Minute).Unix(), "usage:read")
	const path = "/api/analytics/auth/self-ranking"
	for _, tc := range []struct {
		name, token, uid, code string
		status int
	}{
		{"usage only", usage, "", "", 200},
		{"bound UID", usage, "2", "", 200},
		{"profile root cannot read rankings", profile, "3", "ACCESS_TOKEN_SCOPE_DENIED", 403},
		{"log does not imply usage", log, "1", "ACCESS_TOKEN_SCOPE_DENIED", 403},
		{"mismatch", usage, "1", "ACCESS_TOKEN_USER_MISMATCH", 403},
		{"expired", expired, "2", "ACCESS_TOKEN_EXPIRED", 401},
		{"anonymous", "", "", "AUTH_UNAUTHORIZED", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := callUsagePATRoute(engine, http.MethodGet, path+"?user_id=999", tc.token, tc.uid, "")
			if tc.status != 200 {
				assertUsagePATDenied(t, res, tc.status, tc.code)
				return
			}
			require.Equal(t, 200, res.Code)
			var out struct {
				Success bool `json:"success"`
				Data map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(res.Body.Bytes(), &out))
			require.True(t, out.Success)
			assert.EqualValues(t, 2, out.Data["id"])
			assert.Equal(t, "self-ranking:v1", out.Data["authorization"])
			assert.Len(t, out.Data, 4)
			assert.Contains(t, res.Header().Get("Cache-Control"), "no-store")
		})
	}
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 2).Update("status", common.UserStatusDisabled).Error)
	assertUsagePATDenied(t, callUsagePATRoute(engine, http.MethodGet, path, usage, "2", ""), 401, "AUTH_USER_DISABLED")
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 2).Update("status", common.UserStatusEnabled).Error)
	_, err := model.UpdateUserAccessToken(2, token.Id, "removed usage scope", []string{"profile:read"})
	require.NoError(t, err)
	assertUsagePATDenied(t, callUsagePATRoute(engine, http.MethodGet, path, usage, "2", ""), 403, "ACCESS_TOKEN_SCOPE_DENIED")
}
