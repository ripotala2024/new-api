package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTokenControllerDB(t *testing.T) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.QueryEscape(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))

	prevDB, prevLogDB := model.DB, model.LOG_DB
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() { model.DB, model.LOG_DB = prevDB, prevLogDB })
}

// callAdjustSelf 以 userId 身份对 tokenId 发起一次自助调额，返回响应体。
func callAdjustSelf(t *testing.T, userId, tokenId int, body string) (int, bool, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userId)
	ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(tokenId)}}
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/token/%d/quota", tokenId),
		bytes.NewBufferString(body),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	AdjustTokenQuotaSelf(ctx)

	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
	return recorder.Code, resp.Success, resp.Message
}

// TestAdjustTokenQuotaSelf_RejectsOtherUsersToken 锁定越权防护：用户只能调自己
// 名下的令牌。归属校验靠 GetTokenByIds 的 user_id 条件，而非信任请求体——否则
// 任何登录用户都能按 id 遍历改他人令牌额度。
func TestAdjustTokenQuotaSelf_RejectsOtherUsersToken(t *testing.T) {
	setupTokenControllerDB(t)
	// 令牌属于 user 1，由 user 2 发起调整。
	require.NoError(t, model.DB.Create(&model.Token{
		Id: 1, UserId: 1, Key: "k-victim", Name: "victim", RemainQuota: 1000,
	}).Error)

	_, success, _ := callAdjustSelf(t, 2, 1, `{"mode":"add","value":500}`)
	assert.False(t, success, "不得允许调整他人令牌")

	var got model.Token
	require.NoError(t, model.DB.First(&got, 1).Error)
	assert.Equal(t, 1000, got.RemainQuota, "越权请求不得产生任何写入")
}

// TestAdjustTokenQuotaSelf_AdjustsOwnToken 覆盖正常路径：调自己的令牌成功，
// 且走的是增量语义。
func TestAdjustTokenQuotaSelf_AdjustsOwnToken(t *testing.T) {
	setupTokenControllerDB(t)
	require.NoError(t, model.DB.Create(&model.Token{
		Id: 1, UserId: 7, Key: "k-own", Name: "mine", RemainQuota: 1000, UsedQuota: 200,
	}).Error)

	code, success, msg := callAdjustSelf(t, 7, 1, `{"mode":"add","value":500}`)
	require.Equal(t, http.StatusOK, code)
	require.True(t, success, "调整自己的令牌应成功: %s", msg)

	var got model.Token
	require.NoError(t, model.DB.First(&got, 1).Error)
	assert.Equal(t, 1500, got.RemainQuota)
	assert.Equal(t, 200, got.UsedQuota, "已用额度不受余额调整影响")
}

// TestAdjustTokenQuotaSelf_RejectsInvalidRequests 覆盖参数校验的三个早退分支。
// value 必须为正数、方向由 mode 决定——这样「扣减」不会因为传了负数而变成增加。
func TestAdjustTokenQuotaSelf_RejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "value 为 0", body: `{"mode":"add","value":0}`},
		{name: "value 为负数", body: `{"mode":"add","value":-100}`},
		{name: "mode 非法", body: `{"mode":"override","value":100}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTokenControllerDB(t)
			require.NoError(t, model.DB.Create(&model.Token{
				Id: 1, UserId: 7, Key: "k-inv", RemainQuota: 1000,
			}).Error)

			_, success, _ := callAdjustSelf(t, 7, 1, tt.body)
			assert.False(t, success)

			var got model.Token
			require.NoError(t, model.DB.First(&got, 1).Error)
			assert.Equal(t, 1000, got.RemainQuota, "非法请求不得写入")
		})
	}
}

// TestAdjustTokenQuotaSelf_RejectsUnlimitedToken 无限额度令牌没有余额闸门，
// 调整它没有意义，必须早退而不是悄悄改一个不生效的字段。
func TestAdjustTokenQuotaSelf_RejectsUnlimitedToken(t *testing.T) {
	setupTokenControllerDB(t)
	require.NoError(t, model.DB.Create(&model.Token{
		Id: 1, UserId: 7, Key: "k-unl", RemainQuota: 0, UnlimitedQuota: true,
	}).Error)

	_, success, _ := callAdjustSelf(t, 7, 1, `{"mode":"add","value":500}`)
	assert.False(t, success, "无限额度令牌应拒绝调整")
}
