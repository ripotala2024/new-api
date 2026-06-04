package degradationrulehandler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// setupTestDB 创建内存数据库用于测试
func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	// 迁移表结构（需要 audit_log 表以支持 audit.Write）
	err = db.AutoMigrate(&models.DegradationRule{}, &opsdb.AuditLog{})
	require.NoError(t, err)

	// 初始化 audit 包（必须在 Create/Update/Delete 测试前调用）
	audit.Init(db)

	return db
}

// setupTestRouter 创建测试用的 Gin 路由
func setupTestRouter(handler *Handler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	// 模拟中间件设置用户 ID（handler.Create/Delete 依赖此值）
	router.Use(func(c *gin.Context) {
		c.Set("id", 1) // 模拟用户 ID = 1
		c.Next()
	})

	router.GET("/api/degradation-rules", handler.List)
	router.GET("/api/degradation-rules/:id", handler.Get)
	router.POST("/api/degradation-rules", handler.Create)
	router.PUT("/api/degradation-rules/:id", handler.Update)
	router.DELETE("/api/degradation-rules/:id", handler.Delete)

	return router
}

// TestHandler_List_Success 测试 List 成功返回
func TestHandler_List_Success(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	handler := New(db)
	router := setupTestRouter(handler)

	// 插入测试数据
	failCount := int64(3)
	rule := models.DegradationRule{
		Name:      "Test Rule 1",
		Type:      "consecutive_fail",
		FailCount: &failCount,
		Action:    "disable",
		Enabled:   true,
	}
	err := db.Create(&rule).Error
	require.NoError(t, err)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/api/degradation-rules", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Assert
	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	t.Logf("Response: %+v", response) // 调试输出

	assert.True(t, response["success"].(bool))
	data := response["data"].([]interface{})
	assert.Len(t, data, 1)

	firstRule := data[0].(map[string]interface{})
	t.Logf("First rule: %+v", firstRule) // 调试输出
	assert.Equal(t, "Test Rule 1", firstRule["Name"])
	assert.Equal(t, "consecutive_fail", firstRule["Type"])
}

// TestHandler_List_Empty 测试 List 返回空列表
func TestHandler_List_Empty(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	handler := New(db)
	router := setupTestRouter(handler)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/api/degradation-rules", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Assert
	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	assert.True(t, response["success"].(bool))
	data := response["data"].([]interface{})
	assert.Len(t, data, 0)
}

// TestHandler_Create_Success 测试 Create 成功创建规则
func TestHandler_Create_Success(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	handler := New(db)
	router := setupTestRouter(handler)

	failCount := int64(5)
	reqBody := map[string]interface{}{
		"name":       "New Test Rule",
		"type":       "consecutive_fail",
		"fail_count": failCount,
		"action":     "alert",
		"enabled":    true,
	}
	bodyBytes, _ := json.Marshal(reqBody)

	// Act
	req := httptest.NewRequest(http.MethodPost, "/api/degradation-rules", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Assert
	t.Logf("Response code: %d, body: %s", w.Code, w.Body.String()) // 调试输出
	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	assert.True(t, response["success"].(bool))
	data := response["data"].(map[string]interface{})
	assert.Equal(t, "New Test Rule", data["Name"])
	assert.Equal(t, "consecutive_fail", data["Type"])
	assert.NotZero(t, data["ID"])

	// 验证数据库中是否真的创建了
	var dbRule models.DegradationRule
	err = db.First(&dbRule, int64(data["ID"].(float64))).Error
	require.NoError(t, err)
	assert.Equal(t, "New Test Rule", dbRule.Name)
}

// TestHandler_Create_InvalidRequest 测试 Create 参数校验失败
func TestHandler_Create_InvalidRequest(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	handler := New(db)
	router := setupTestRouter(handler)

	// 缺少必填字段 name
	reqBody := map[string]interface{}{
		"type":   "consecutive_fail",
		"action": "alert",
	}
	bodyBytes, _ := json.Marshal(reqBody)

	// Act
	req := httptest.NewRequest(http.MethodPost, "/api/degradation-rules", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Assert
	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	assert.False(t, response["success"].(bool))
	assert.Contains(t, response["error"].(string), "Name")
}

// TestHandler_Delete_Success 测试 Delete 成功删除规则
func TestHandler_Delete_Success(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	handler := New(db)
	router := setupTestRouter(handler)

	// 先创建一条规则
	failCount := int64(3)
	rule := models.DegradationRule{
		Name:      "To Be Deleted",
		Type:      "consecutive_fail",
		FailCount: &failCount,
		Action:    "disable",
		Enabled:   true,
	}
	err := db.Create(&rule).Error
	require.NoError(t, err)

	// Act
	req := httptest.NewRequest(http.MethodDelete, "/api/degradation-rules/"+string(rune(rule.ID+'0')), nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Assert
	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err = json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	assert.True(t, response["success"].(bool))

	// 验证数据库中是否真的删除了
	var dbRule models.DegradationRule
	err = db.First(&dbRule, rule.ID).Error
	assert.Error(t, err) // 应该找不到
	assert.Equal(t, gorm.ErrRecordNotFound, err)
}

// TestHandler_Delete_NotFound 测试 Delete 不存在的规则返回错误
func TestHandler_Delete_NotFound(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	handler := New(db)
	router := setupTestRouter(handler)

	// Act - 删除不存在的 ID
	req := httptest.NewRequest(http.MethodDelete, "/api/degradation-rules/99999", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Assert
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	assert.False(t, response["success"].(bool))
	assert.Contains(t, response["error"].(string), "not found")
}
