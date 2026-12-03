package controller

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFailedUsageBackfillLogsRequiresAdminAndLogScope(t *testing.T) {
	admin, legacy := setupAccessTokenAudit(t)
	now := time.Now().Unix()
	read, _ := createScopedAccessToken(t, admin.Id, now+3600, "log:read")
	unrelated, _ := createScopedAccessToken(t, admin.Id, now+3600, "profile:read")
	user := &model.User{Username: "backfill-ordinary", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "backfill-ordinary"}
	require.NoError(t, model.DB.Create(user).Error)
	ordinary, _ := createScopedAccessToken(t, user.Id, now+3600, "log:read")
	require.NoError(t, model.LOG_DB.Create(&model.Log{RequestId: "failed-local", Type: model.LogTypeConsume, CreatedAt: now-1, UsageBackfillStatus: "failed", Other: `{"admin_info":{"usage_backfill":{"status":"failed"}},"root_info":{"fixture":"root-only-marker"}}`}).Error)
	require.NoError(t, model.LOG_DB.Create(&model.Log{RequestId: "failed-archived", Type: model.LogTypeConsume, CreatedAt: now-1, SourceId: 42, UsageBackfillStatus: "failed"}).Error)

	router := gin.New()
	router.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	router.GET("/api/log/usage_backfill/failed", middleware.DisableCache(), middleware.AdminAuth(), GetFailedUsageBackfillLogs)
	path := fmt.Sprintf("/api/log/usage_backfill/failed?start_timestamp=%d&end_timestamp=%d&limit=10", now-60, now)
	for _, tc := range []struct {
		name, credential string
		want             bool
	}{
		{"anonymous", "", false},
		{"ordinary", ordinary, false},
		{"unrelated scope", unrelated, false},
		{"scoped admin", read, true},
		{"legacy admin", legacy, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := accessTokenRequest(router, http.MethodGet, path, tc.credential, "", "")
			var response struct {
				Success bool `json:"success"`
				Data struct {
					Items []model.Log `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, tc.want, response.Success, w.Body.String())
			if !tc.want {
				assert.Empty(t, response.Data.Items)
				return
			}
			require.Equal(t, http.StatusOK, w.Code)
			require.Len(t, response.Data.Items, 1)
			assert.Equal(t, "failed-local", response.Data.Items[0].RequestId)
			assert.Contains(t, response.Data.Items[0].Other, "usage_backfill")
			assert.NotContains(t, response.Data.Items[0].Other, "root-only-marker")
		})
	}
	w := accessTokenRequest(router, http.MethodGet, "/api/log/usage_backfill/failed?start_timestamp=1&end_timestamp=400", read, "", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}
