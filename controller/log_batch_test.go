package controller_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupLogBatchDB 指向独立内存库并只迁移 Log 表，避免与其他 controller 测试共享状态。
func setupLogBatchDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}))

	prevLogDB, prevDB := model.LOG_DB, model.DB
	model.LOG_DB = db
	model.DB = db
	t.Cleanup(func() {
		model.LOG_DB = prevLogDB
		model.DB = prevDB
	})
}

// postLogBatch 直接调 handler（鉴权由路由层的 RootAuth 负责，此处只验 handler 契约）。
func postLogBatch(t *testing.T, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/log/batch", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	controller.BatchInsertLogs(c)

	var resp map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
	return w, resp
}

func TestBatchInsertLogs_Success(t *testing.T) {
	setupLogBatchDB(t)

	req := dto.LogBatchRequest{Logs: []dto.LogBatchItem{
		{UserId: 7, CreatedAt: 1700000000, Type: 2, Username: "alice",
			ModelName: "gpt-4o", Quota: 100, RequestId: "req-a", Site: "zy-cn"},
		{UserId: 8, CreatedAt: 1700000001, Type: 2, Username: "bob",
			ModelName: "gpt-4o", Quota: 200, RequestId: "req-b", Site: "zy-cn"},
	}}
	body, err := common.Marshal(req)
	require.NoError(t, err)

	w, resp := postLogBatch(t, string(body))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, true, resp["success"])

	data := resp["data"].(map[string]any)
	assert.EqualValues(t, 2, data["inserted"])
	assert.EqualValues(t, 0, data["skipped"])

	var total int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&total).Error)
	assert.EqualValues(t, 2, total)
}

// 重投已同步日志时 handler 须返回成功且 skipped 计数正确：
// 同步侧靠重叠窗口保证不漏，重复投递是正常态，不能当错误处理。
func TestBatchInsertLogs_ReportsSkippedOnRepost(t *testing.T) {
	setupLogBatchDB(t)

	body, err := common.Marshal(dto.LogBatchRequest{Logs: []dto.LogBatchItem{
		{UserId: 7, CreatedAt: 1700000000, Type: 2, RequestId: "req-a", Site: "zy-cn"},
	}})
	require.NoError(t, err)

	_, resp := postLogBatch(t, string(body))
	require.Equal(t, true, resp["success"])

	_, resp = postLogBatch(t, string(body))
	require.Equal(t, true, resp["success"])
	data := resp["data"].(map[string]any)
	assert.EqualValues(t, 0, data["inserted"])
	assert.EqualValues(t, 1, data["skipped"])
}

func TestBatchInsertLogs_RejectsEmptyLogs(t *testing.T) {
	setupLogBatchDB(t)

	_, resp := postLogBatch(t, `{"logs":[]}`)
	assert.Equal(t, false, resp["success"])
	assert.Contains(t, resp["message"], "logs")
}

func TestBatchInsertLogs_RejectsMalformedBody(t *testing.T) {
	setupLogBatchDB(t)

	_, resp := postLogBatch(t, `{"logs":`)
	assert.Equal(t, false, resp["success"])
}

func TestBatchInsertLogs_RejectsOversizedBatch(t *testing.T) {
	setupLogBatchDB(t)

	logs := make([]dto.LogBatchItem, model.LogBatchMaxSize+1)
	for i := range logs {
		logs[i] = dto.LogBatchItem{
			UserId: 1, CreatedAt: 1700000000, Type: 2,
			RequestId: fmt.Sprintf("req-%d", i), Site: "zy-cn",
		}
	}
	body, err := common.Marshal(dto.LogBatchRequest{Logs: logs})
	require.NoError(t, err)

	_, resp := postLogBatch(t, string(body))
	assert.Equal(t, false, resp["success"])

	var total int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&total).Error)
	assert.EqualValues(t, 0, total, "超限批次不得部分写入")
}

// site 缺失时必须整批拒绝：归档日志无来源标识会与本站自产日志混同。
func TestBatchInsertLogs_RejectsMissingSite(t *testing.T) {
	setupLogBatchDB(t)

	body, err := common.Marshal(dto.LogBatchRequest{Logs: []dto.LogBatchItem{
		{UserId: 7, CreatedAt: 1700000000, Type: 2, RequestId: "req-a"},
	}})
	require.NoError(t, err)

	_, resp := postLogBatch(t, string(body))
	assert.Equal(t, false, resp["success"])
	assert.Contains(t, resp["message"], "site")

	var total int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&total).Error)
	assert.EqualValues(t, 0, total)
}

// 该接口必须豁免鉴权链路的管理操作兜底审计：
// 同步任务高频自动调用，逐次留痕会把审计表淹没在同步噪音里，
// 且审计日志本身是 type=3 管理日志，两站互为目标时会自我繁殖。
func TestBatchInsertLogs_SkipsAdminAudit(t *testing.T) {
	setupLogBatchDB(t)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/log/batch", strings.NewReader(
		`{"logs":[{"user_id":1,"created_at":1700000000,"type":2,"request_id":"r-audit","site":"zy-cn"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")

	controller.BatchInsertLogs(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyAuditLogged),
		"必须设置 ContextKeyAuditLogged，否则同步调用会逐次写入管理审计日志")
}

// 确认请求体走 dto 反序列化后字段映射正确（channel 而非 channel_id 是官方 JSON 名）。
func TestBatchInsertLogs_MapsChannelJSONKey(t *testing.T) {
	setupLogBatchDB(t)

	w, resp := postLogBatch(t, `{"logs":[{"user_id":7,"created_at":1700000000,
		"type":2,"channel":42,"request_id":"req-ch","site":"zy-cn"}]}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, true, resp["success"])

	var got model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "req-ch").First(&got).Error)
	assert.Equal(t, 42, got.ChannelId)
}
