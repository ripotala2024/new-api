package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupUserControllerTestDB 在内存 SQLite 中初始化 User/Log 表，供 UpdateUser 端到端测试使用。
func setupUserControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	model.DB = db
	model.LOG_DB = db
	model.InitCol()

	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}, &model.CasbinRule{}))

	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func rootAdminUpdateUserContext(t *testing.T, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/user/", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("role", common.RoleAdminUser)
	c.Set("id", 999) // 操作者（管理员），与被编辑用户不同
	return c, w
}

// TestUpdateUser_RecordIpLogPersisted 锁定核心契约：管理员通过 UpdateUser 修改 record_ip_log
// 后，该值必须真正落库，重新读取时保持一致（回归 EditWithTx 不写 setting 列导致开关不生效的 bug）。
func TestUpdateUser_RecordIpLogPersisted(t *testing.T) {
	setupUserControllerTestDB(t)

	// 初始用户：record_ip_log = false，且带有一个 webhook 字段用于验证不被误伤。
	target := &model.User{
		Username: "ip_log_user",
		Password: "placeholder",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	target.SetSetting(dto.UserSetting{RecordIpLog: false, WebhookUrl: "https://hook.example.com"})
	require.NoError(t, model.DB.Create(target).Error)

	// 管理员把开关打开。
	body := fmt.Sprintf(`{"id":%d,"username":"ip_log_user","group":"default","record_ip_log":true}`, target.Id)
	c, w := rootAdminUpdateUserContext(t, body)
	UpdateUser(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"success":true`)

	// 重新从库中读取，验证 record_ip_log 落库为 true，且 webhook 字段未被清空。
	reloaded, err := model.GetUserById(target.Id, false)
	require.NoError(t, err)
	setting := reloaded.GetSetting()
	assert.True(t, setting.RecordIpLog, "record_ip_log 应落库为 true")
	assert.Equal(t, "https://hook.example.com", setting.WebhookUrl, "其它 setting 字段不应被误伤")
}

// TestUpdateUser_RecordIpLogAbsentKeepsExisting 验证：请求未携带 record_ip_log 时，
// 已有的 setting（含 record_ip_log）保持不变。
func TestUpdateUser_RecordIpLogAbsentKeepsExisting(t *testing.T) {
	setupUserControllerTestDB(t)

	target := &model.User{
		Username: "keep_user",
		Password: "placeholder",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	target.SetSetting(dto.UserSetting{RecordIpLog: true, WebhookUrl: "https://keep.example.com"})
	require.NoError(t, model.DB.Create(target).Error)

	// 请求不带 record_ip_log 字段。
	body := fmt.Sprintf(`{"id":%d,"username":"keep_user","group":"default","display_name":"changed"}`, target.Id)
	c, w := rootAdminUpdateUserContext(t, body)
	UpdateUser(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"success":true`)

	reloaded, err := model.GetUserById(target.Id, false)
	require.NoError(t, err)
	setting := reloaded.GetSetting()
	assert.True(t, setting.RecordIpLog, "未传字段时 record_ip_log 应保持原值")
	assert.Equal(t, "https://keep.example.com", setting.WebhookUrl)
	assert.Equal(t, "changed", reloaded.DisplayName, "其它字段仍应正常更新")
}
