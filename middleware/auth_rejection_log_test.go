package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTokenAuthRejectionsRecordIdentityWithoutCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name                                               string
		userStatus, tokenStatus, deptStatus, quota, status int
		missing, unknown, deleted, readOnly, logsOff       bool
	}{
		{name: "user_disabled", userStatus: 2, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 403},
		{name: "department_disabled", userStatus: 1, tokenStatus: 1, deptStatus: 2, quota: 1000, status: 403},
		{name: "token_disabled", userStatus: 1, tokenStatus: 2, deptStatus: 1, quota: 1000, status: 401},
		{name: "token_exhausted", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 0, status: 401},
		{name: "unknown_token", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 401, unknown: true},
		{name: "missing_token", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 401, missing: true},
		{name: "read_only_token_disabled", userStatus: 1, tokenStatus: 2, deptStatus: 1, quota: 1000, status: 401, readOnly: true},
		{name: "read_only_user_disabled", userStatus: 2, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 403, readOnly: true},
		{name: "read_only_user_deleted", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 401, deleted: true, readOnly: true},
		{name: "read_only_unknown", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 401, readOnly: true, unknown: true},
		{name: "read_only_missing", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 401, readOnly: true, missing: true},
		{name: "logging_off_keeps_container_diagnostic", userStatus: 2, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 403, logsOff: true},
		{name: "success_has_no_error_log", userStatus: 1, tokenStatus: 1, deptStatus: 1, quota: 1000, status: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			defer sqlDB.Close()
			require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.TokenDept{}, &model.Log{}))
			oldDB, oldLogDB, oldRedis, oldEnabled := model.DB, model.LOG_DB, common.RedisEnabled, constant.ErrorLogEnabled
			oldType := common.MainDatabaseType()
			oldWriter := gin.DefaultErrorWriter
			var output bytes.Buffer
			gin.DefaultErrorWriter = &output
			model.DB, model.LOG_DB, common.RedisEnabled, constant.ErrorLogEnabled = db, db, false, !tc.logsOff
			common.SetMainDatabaseType(common.DatabaseTypeSQLite)
			model.InitCol()
			defer func() {
				model.DB, model.LOG_DB, common.RedisEnabled, constant.ErrorLogEnabled = oldDB, oldLogDB, oldRedis, oldEnabled
				common.SetMainDatabaseType(oldType)
				model.InitCol()
				gin.DefaultErrorWriter = oldWriter
			}()
			user := model.User{Id: 39, Username: "audit-user", AffCode: "audit-user", Status: tc.userStatus, Group: "default", Quota: 10000}
			token := model.Token{Id: 610, UserId: 39, Key: "authauditsecret20261117", Name: "audit-token", Status: tc.tokenStatus, DeptId: 7, RemainQuota: tc.quota, ExpiredTime: -1}
			dept := model.TokenDept{Id: 7, UserId: 39, Name: "audit-dept", Status: tc.deptStatus}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&token).Error)
			require.NoError(t, db.Create(&dept).Error)
			if tc.deleted {
				require.NoError(t, db.Delete(&user).Error)
			}
			r := gin.New()
			r.Use(RequestId())
			auth := TokenAuth()
			if tc.readOnly {
				auth = TokenAuthReadOnly()
			}
			r.GET("/v1/chat/completions", auth, func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
			key := token.Key
			if tc.unknown {
				key = "nonexistentsecret20261117"
			}
			req := httptest.NewRequest("GET", "/v1/chat/completions?key=do-not-log-query-secret", nil)
			if !tc.missing {
				req.Header.Set("Authorization", "Bearer sk-"+key)
			}
			req.Header.Set("User-Agent", "audit-client/1.0")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			var logs []model.Log
			require.NoError(t, db.Find(&logs).Error)
			if tc.status == 200 || tc.logsOff {
				assert.Empty(t, logs)
			} else {
				require.Len(t, logs, 1)
				log := logs[0]
				assert.Equal(t, model.LogTypeError, log.Type)
				assert.Equal(t, w.Header().Get(common.RequestIdKey), log.RequestId)
				assert.Equal(t, 0, log.Quota)
				assert.Equal(t, 0, log.ChannelId)
				var other map[string]interface{}
				require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))
				assert.Equal(t, float64(tc.status), other["status_code"])
				assert.Equal(t, "/v1/chat/completions", other["request_path"])
				admin := other["admin_info"].(map[string]interface{})
				if tc.unknown || tc.missing {
					assert.Zero(t, log.UserId)
					assert.Zero(t, log.TokenId)
				} else {
					assert.Equal(t, 39, log.UserId)
					assert.Equal(t, 610, log.TokenId)
					assert.Equal(t, "audit-token", log.TokenName)
					assert.Equal(t, float64(7), admin["token_dept_id"])
				}
				if !tc.missing {
					assert.Equal(t, common.GenerateHMAC(key)[:16], admin["token_fingerprint"])
				}
				assert.NotContains(t, log.Other, key)
				assert.NotContains(t, log.Other, "do-not-log-query-secret")
			}
			if tc.status != 200 {
				assert.Contains(t, output.String(), "request rejected:")
				assert.Contains(t, output.String(), w.Header().Get(common.RequestIdKey))
			}
			assert.NotContains(t, output.String(), token.Key)
			assert.NotContains(t, output.String(), "do-not-log-query-secret")
			assert.NotContains(t, w.Body.String(), "token_fingerprint", "diagnostic data must not change the client response")
		})
	}
}
