package router

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUsageLogCSVExportRequiresAdminAndExportsAllMatches(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}))

	oldDB, oldLogs, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	oldMainType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB, common.RedisEnabled = db, db, false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitCol()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLogs, oldRedis
		common.SetDatabaseTypes(oldMainType, oldLogType)
		model.InitCol()
		_ = pool.Close()
	})
	adminKey, userKey := "csv-test-admin", "csv-test-user"
	require.NoError(t, db.Create(&[]model.User{
		{Id: 1, Username: "csv-admin", AffCode: "csv-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AccessToken: &adminKey},
		{Id: 2, Username: "csv-user", AffCode: "csv-user", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AccessToken: &userKey},
	}).Error)
	require.NoError(t, db.Create(&[]model.Log{
		{Type: model.LogTypeConsume, ModelName: "my_model", Username: "ops-team", RequestId: "matched-team"},
		{Type: model.LogTypeConsume, ModelName: "my_model", Username: "ops-finance", RequestId: "matched-finance"},
		{Type: model.LogTypeConsume, ModelName: "myXmodel", Username: "ops-team", RequestId: "other-model"},
		{Type: model.LogTypeConsume, ModelName: "my_model", Username: "guest", RequestId: "other-user"},
		{Type: model.LogTypeRefund, ModelName: "my_model", Username: "ops-team", RequestId: "other-type"},
	}).Error)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(sessions.Sessions("session", cookie.NewStore([]byte("csv-export-test-session-secret"))))
	SetApiRouter(engine)
	params := url.Values{
		"type":       {fmt.Sprint(model.LogTypeConsume)},
		"model_name": {"my_model"},
		"username":   {"ops%"},
		"p":          {"2"},
		"page_size":  {"1"},
	}
	for _, tc := range []struct {
		name, key string
		id        int
		allowed   bool
	}{
		{name: "anonymous"},
		{name: "ordinary user", key: userKey, id: 2},
		{name: "administrator", key: adminKey, id: 1, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/log/export?"+params.Encode(), nil)
			if tc.key != "" {
				req.Header.Set("Authorization", "Bearer "+tc.key)
				req.Header.Set("New-Api-User", fmt.Sprint(tc.id))
			}
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)
			if !tc.allowed {
				var denial struct {
					Success bool `json:"success"`
				}
				require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &denial))
				assert.False(t, denial.Success)
				assert.Empty(t, resp.Header().Get("Content-Disposition"))
				return
			}
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			assert.Contains(t, resp.Header().Get("Content-Type"), "text/csv")
			assert.Contains(t, resp.Header().Get("Content-Disposition"), "logs_export.csv")
			csvBody := bytes.TrimPrefix(resp.Body.Bytes(), []byte("\xef\xbb\xbf"))
			rows, err := csv.NewReader(bytes.NewReader(csvBody)).ReadAll()
			require.NoError(t, err)
			require.Len(t, rows, 3)
			requestID := slices.Index(rows[0], "请求ID")
			require.NotEqual(t, -1, requestID)
			assert.ElementsMatch(t, []string{"matched-team", "matched-finance"}, []string{rows[1][requestID], rows[2][requestID]})
		})
	}
}
