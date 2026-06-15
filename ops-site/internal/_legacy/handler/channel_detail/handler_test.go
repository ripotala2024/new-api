package channeldetail

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// mockSqlExecClient mock sqlexecclient
type mockSqlExecClient struct {
	execFunc func(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error)
}

func (m *mockSqlExecClient) Exec(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error) {
	return m.execFunc(ctx, name, params)
}

// mockProbeRepo mock ProbeRepo
type mockProbeRepo struct {
	latestFunc func(ctx context.Context, channelID int64) (*models.ProbeHistory, error)
}

func (m *mockProbeRepo) LatestSuccessByChannel(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
	return m.latestFunc(ctx, channelID)
}

func TestGetDetail_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Mock sqlexecclient 返回渠道数据
	mockSqlExec := &mockSqlExecClient{
		execFunc: func(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error) {
			return &sqlexecclient.QueryResult{
				Columns: []string{"id", "name", "type", "base_url", "models", "group", "priority", "weight"},
				Rows: [][]interface{}{
					{float64(123), "OpenAI Official", float64(1), "https://api.openai.com", "gpt-4,gpt-3.5-turbo", "default", float64(10), float64(100)},
				},
				RowCount: 1,
			}, nil
		},
	}

	// Mock probeRepo 返回探活记录
	ts := time.Now()
	mockProbe := &mockProbeRepo{
		latestFunc: func(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
			return &models.ProbeHistory{
				ChannelID:    123,
				HTTPStatus:   200,
				TS:           ts,
				MetadataJSON: `{"data":[{"id":"gpt-4"},{"id":"gpt-3.5-turbo"},{"id":"gpt-4-turbo"}],"object":"list"}`,
			}, nil
		},
	}

	handler := New(mockSqlExec, mockProbe, nil, nil, nil, nil)

	// 发送请求
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "123"}}
	c.Request = httptest.NewRequest("GET", "/api/channels/123/detail", nil)

	handler.GetDetail(c)

	// 断言响应
	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]interface{}
	err := common.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)

	success, ok := resp["success"].(bool)
	require.True(t, ok, "success field must be bool")
	assert.True(t, success)

	data, ok := resp["data"].(map[string]interface{})
	require.True(t, ok, "data field must be map")

	system, ok := data["system"].(map[string]interface{})
	require.True(t, ok, "system field must be map")
	assert.Equal(t, float64(123), system["id"])
	assert.Equal(t, "OpenAI Official", system["name"])

	upstream, ok := data["upstream"].(map[string]interface{})
	require.True(t, ok, "upstream field must be map")

	models, ok := upstream["models"].([]interface{})
	require.True(t, ok, "models field must be array")
	assert.Equal(t, 3, len(models))
}

func TestGetDetail_NoProbeHistory(t *testing.T) {
	gin.SetMode(gin.TestMode)

	mockSqlExec := &mockSqlExecClient{
		execFunc: func(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error) {
			return &sqlexecclient.QueryResult{
				Columns:  []string{"id", "name", "type", "base_url", "models", "group", "priority", "weight"},
				Rows:     [][]interface{}{{float64(456), "Claude", float64(14), "https://api.anthropic.com", "claude-3-opus", "premium", float64(20), float64(200)}},
				RowCount: 1,
			}, nil
		},
	}

	mockProbe := &mockProbeRepo{
		latestFunc: func(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}

	handler := New(mockSqlExec, mockProbe, nil, nil, nil, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "456"}}
	c.Request = httptest.NewRequest("GET", "/api/channels/456/detail", nil)

	handler.GetDetail(c)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]interface{}
	err := common.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)

	success, ok := resp["success"].(bool)
	require.True(t, ok, "success field must be bool")
	assert.True(t, success)

	data, ok := resp["data"].(map[string]interface{})
	require.True(t, ok, "data field must be map")
	assert.Nil(t, data["upstream"])
	assert.Nil(t, data["last_probe_ts"])
}

func TestGetDetail_ChannelNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)

	mockSqlExec := &mockSqlExecClient{
		execFunc: func(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error) {
			return &sqlexecclient.QueryResult{RowCount: 0}, nil
		},
	}

	mockProbe := &mockProbeRepo{
		latestFunc: func(ctx context.Context, channelID int64) (*models.ProbeHistory, error) {
			return nil, gorm.ErrRecordNotFound
		},
	}

	handler := New(mockSqlExec, mockProbe, nil, nil, nil, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "999"}}
	c.Request = httptest.NewRequest("GET", "/api/channels/999/detail", nil)

	handler.GetDetail(c)

	assert.Equal(t, http.StatusNotFound, w.Code)
	var resp map[string]interface{}
	err := common.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)

	success, ok := resp["success"].(bool)
	require.True(t, ok, "success field must be bool")
	assert.False(t, success)

	errMsg, ok := resp["error"].(string)
	require.True(t, ok, "error field must be string")
	assert.Equal(t, "channel not found", errMsg)
}
