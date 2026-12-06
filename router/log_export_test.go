package router

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Exercise SetApiRouter, not a copy of its routes. Each test owns a disposable
// SQL database, disables external caches/limiters, and restores global state.
// No browser cookie or legacy access token is needed for scoped PAT requests.
func newUsagePATRouteFixture(t *testing.T) (*gorm.DB, *gin.Engine) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	require.NoError(t, i18n.Init())
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserAccessToken{}, &model.Token{},
		&model.Log{}, &model.UsageReconciliation{}, &model.AuditLog{}, &model.Channel{}))
	oldDB, oldLogs := model.DB, model.LOG_DB
	oldRedis, oldMemory, oldBatch := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled
	oldMaster := common.IsMasterNode
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldGlobalLimit, oldCriticalLimit := common.GlobalApiRateLimitEnable, common.CriticalRateLimitEnable
	model.DB, model.LOG_DB = db, db
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = false, false, false
	common.IsMasterNode = true
	common.GlobalApiRateLimitEnable, common.CriticalRateLimitEnable = false, false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitCol()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogs
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = oldRedis, oldMemory, oldBatch
		common.IsMasterNode = oldMaster
		common.GlobalApiRateLimitEnable, common.CriticalRateLimitEnable = oldGlobalLimit, oldCriticalLimit
		common.SetDatabaseTypes(oldMainType, oldLogType)
		model.InitCol()
	})
	require.NoError(t, db.Create(&[]model.User{
		{Id: 1, Username: "usage-admin", AffCode: "usage-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1, Group: "default"},
		{Id: 2, Username: "usage-user", AffCode: "usage-user", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1, Group: "default"},
		{Id: 3, Username: "usage-root", AffCode: "usage-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1, Group: "default"},
	}).Error)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.RequestId())
	SetApiRouter(engine)
	return db, engine
}

func usageRoutePAT(t *testing.T, userID int, expiresAt int64, scopes ...string) (string, *model.UserAccessToken) {
	t.Helper()
	suffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	raw := model.AccessTokenPrefix + suffix
	token := &model.UserAccessToken{Name: "usage route fixture", TokenHash: model.AccessTokenFingerprint(raw),
		TokenHint: model.AccessTokenHint(raw), ExpiresAt: expiresAt}
	require.NoError(t, token.SetScopes(scopes))
	require.NoError(t, model.CreateUserAccessToken(userID, token, service.AccessTokenMaxPerUser))
	return raw, token
}

func callUsagePATRoute(engine http.Handler, method, path, credential, uid, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	if uid != "" {
		req.Header.Set("New-Api-User", uid)
	}
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)
	return resp
}

func assertUsagePATDenied(t *testing.T, resp *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	require.Equal(t, status, resp.Code, resp.Body.String())
	var denial struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &denial))
	assert.False(t, denial.Success)
	assert.Equal(t, code, denial.Code)
	assert.Empty(t, resp.Header().Get("Content-Disposition"))
}

func TestUsageLogCSVExportRequiresAdminAndExportsAllMatches(t *testing.T) {
	db, engine := newUsagePATRouteFixture(t)
	admin, _ := usageRoutePAT(t, 1, 0, "log:read")
	user, _ := usageRoutePAT(t, 2, 0, "log:read")
	root, _ := usageRoutePAT(t, 3, 0, "log:read")
	billing, _ := usageRoutePAT(t, 3, 0, "billing:write")
	expired, _ := usageRoutePAT(t, 1, time.Now().Add(-time.Minute).Unix(), "log:read")
	revoked, token := usageRoutePAT(t, 1, 0, "log:read")
	_, err := model.DeleteUserAccessToken(1, token.Id)
	require.NoError(t, err)
	now := time.Now().Unix()
	require.NoError(t, db.Create(&[]model.Log{
		{CreatedAt: now, Type: model.LogTypeConsume, ModelName: "my_model", Username: "ops-team", RequestId: "matched-team"},
		{CreatedAt: now, Type: model.LogTypeConsume, ModelName: "my_model", Username: "ops-finance", RequestId: "matched-finance"},
		{CreatedAt: now, Type: model.LogTypeConsume, ModelName: "myXmodel", Username: "ops-team", RequestId: "other-model"},
		{CreatedAt: now, Type: model.LogTypeConsume, ModelName: "my_model", Username: "guest", RequestId: "other-user"},
		{CreatedAt: now, Type: model.LogTypeRefund, ModelName: "my_model", Username: "ops-team", RequestId: "other-type"},
	}).Error)
	params := url.Values{
		"type": {fmt.Sprint(model.LogTypeConsume)}, "model_name": {"my_model"}, "username": {"ops%"},
		"p": {"2"}, "page_size": {"1"},
		"start_timestamp": {fmt.Sprint(now - 60)}, "end_timestamp": {fmt.Sprint(now + 60)},
	}
	for _, tc := range []struct {
		name, raw, uid, code string
		status               int
	}{
		{"anonymous", "", "", "AUTH_UNAUTHORIZED", 401},
		{"ordinary user", user, "2", "AUTH_INSUFFICIENT_PRIVILEGE", 403},
		{"root without log scope", billing, "3", "ACCESS_TOKEN_SCOPE_DENIED", 403},
		{"wrong UID", admin, "2", "ACCESS_TOKEN_USER_MISMATCH", 403},
		{"expired", expired, "1", "ACCESS_TOKEN_EXPIRED", 401},
		{"revoked", revoked, "1", "AUTH_UNAUTHORIZED", 401},
		{"administrator", admin, "1", "", 200},
		{"root reader", root, "3", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The upstream /export endpoint is NDJSON. The retained private
			// CSV export deliberately lives on /export/csv, with the same scope.
			csvResp := callUsagePATRoute(engine, http.MethodGet, "/api/log/export/csv?"+params.Encode(), tc.raw, tc.uid, "")
			ndjsonResp := callUsagePATRoute(engine, http.MethodGet, "/api/log/export?"+params.Encode(), tc.raw, tc.uid, "")
			if tc.status != 200 {
				assertUsagePATDenied(t, csvResp, tc.status, tc.code)
				assertUsagePATDenied(t, ndjsonResp, tc.status, tc.code)
				return
			}
			require.Equal(t, http.StatusOK, csvResp.Code, csvResp.Body.String())
			assert.Contains(t, csvResp.Header().Get("Content-Type"), "text/csv")
			assert.Contains(t, csvResp.Header().Get("Content-Disposition"), "logs_export.csv")
			csvBody := bytes.TrimPrefix(csvResp.Body.Bytes(), []byte("\xef\xbb\xbf"))
			rows, err := csv.NewReader(bytes.NewReader(csvBody)).ReadAll()
			require.NoError(t, err)
			require.Len(t, rows, 3)
			requestID := slices.Index(rows[0], "请求ID")
			require.NotEqual(t, -1, requestID)
			assert.ElementsMatch(t, []string{"matched-team", "matched-finance"}, []string{rows[1][requestID], rows[2][requestID]})

			require.Equal(t, http.StatusOK, ndjsonResp.Code, ndjsonResp.Body.String())
			assert.Contains(t, ndjsonResp.Header().Get("Content-Type"), "application/x-ndjson")
			lines := strings.Split(strings.TrimSpace(ndjsonResp.Body.String()), "\n")
			require.Len(t, lines, 3)
			ids := make([]string, 0, 2)
			for _, line := range lines[:2] {
				var log model.Log
				require.NoError(t, common.UnmarshalJsonStr(line, &log))
				ids = append(ids, log.RequestId)
			}
			assert.ElementsMatch(t, []string{"matched-team", "matched-finance"}, ids)
			var tail struct {
				Success bool `json:"success"`
				Data struct { Count int `json:"count"` } `json:"data"`
			}
			require.NoError(t, common.UnmarshalJsonStr(lines[2], &tail))
			assert.True(t, tail.Success)
			assert.Equal(t, 2, tail.Data.Count)
		})
	}
}
