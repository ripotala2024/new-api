package controller

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// seedUserForGroupTest 建一个带 group/tag 的用户，供跨用户令牌分组校验使用。
func seedUserForGroupTest(t *testing.T, db *gorm.DB, id int, username string, group string, tag string) *model.User {
	t.Helper()

	require.NoError(t, db.AutoMigrate(&model.User{}))
	user := &model.User{
		Id:       id,
		Username: username,
		Password: "placeholder-hash",
		Group:    group,
		Tag:      tag,
		Status:   common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)
	return user
}

// updateTokenGroupsBody 构造「仅改可用分组」的请求体，字段口径与前端
// AvailableGroupsModal 的 payload 一致（group 恒等于 groups 首位）。
func updateTokenGroupsBody(tokenId int, ordered []string) map[string]any {
	groupsJSON, _ := common.Marshal(ordered)
	return map[string]any{
		"id":                   tokenId,
		"name":                 "token-under-test",
		"expired_time":         -1,
		"remain_quota":         100,
		"unlimited_quota":      true,
		"model_limits_enabled": false,
		"model_limits":         "",
		"group":                ordered[0],
		"groups":               string(groupsJSON),
		"smart_route_enabled":  true,
		"cross_group_retry":    false,
	}
}

// TestUpdateTokenRejectsCrossUserToken 锁定 self 接口的所有权边界：
// /api/token/ 按 (id, 当前登录用户) 查令牌，管理员用它改他人令牌只能得到
// record not found。这是「所有令牌」页可用分组弹窗曾经报错的直接原因，
// 该边界必须保持，跨用户修改只能走 /api/token/all。
func TestUpdateTokenRejectsCrossUserToken(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	// 令牌归属用户 2，调用者是管理员用户 1
	token := seedToken(t, db, 2, "owned-by-other", "cross1234user5678")

	ctx, recorder := newAdminContext(t, http.MethodPut, "/api/token/",
		updateTokenGroupsBody(token.Id, []string{"default"}), 1)
	UpdateToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	require.False(t, resp.Success, "self 接口不得允许跨用户修改令牌")
	assert.Contains(t, resp.Message, "record not found")

	var stored model.Token
	require.NoError(t, db.First(&stored, token.Id).Error)
	assert.Equal(t, "", stored.Groups, "失败请求不得落库")
}

// TestUpdateTokenAdminUpdatesCrossUserGroups 锁定修复后的主路径：
// 管理员经 /api/token/all 可为他人令牌写入多分组，且 group 与 groups[0] 对齐。
func TestUpdateTokenAdminUpdatesCrossUserGroups(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	// 令牌所有者 group=default，可用分组集合来自 default
	seedUserForGroupTest(t, db, 2, "token-owner", "default", "")
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(
		`{"default":"默认","vip":"VIP"}`))

	token := seedToken(t, db, 2, "owned-by-other", "admin1234write5678")

	ctx, recorder := newAdminContext(t, http.MethodPut, "/api/token/all",
		updateTokenGroupsBody(token.Id, []string{"vip", "default"}), 1)
	UpdateTokenAdmin(ctx)

	resp := decodeAPIResponse(t, recorder)
	require.True(t, resp.Success, "管理员跨用户改分组应成功，实际: %s", resp.Message)

	var stored model.Token
	require.NoError(t, db.First(&stored, token.Id).Error)
	assert.Equal(t, `["vip","default"]`, stored.Groups)
	assert.Equal(t, "vip", stored.Group, "group 必须等于 groups 首位")
	assert.True(t, stored.SmartRouteEnabled)
	assert.Equal(t, 2, stored.UserId, "不得改写令牌归属")
}

func TestUpdateTokenAdminPersistsTraceDisabled(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	seedUserForGroupTest(t, db, 2, "token-owner", "default", "")
	token := seedToken(t, db, 2, "owned-by-other", "admin1234trace5678")
	body := updateTokenGroupsBody(token.Id, []string{"default"})
	body["trace_disabled"] = true

	ctx, recorder := newAdminContext(t, http.MethodPut, "/api/token/all", body, 1)
	UpdateTokenAdmin(ctx)

	resp := decodeAPIResponse(t, recorder)
	require.True(t, resp.Success, "管理员应能为令牌关闭会话轨迹，实际: %s", resp.Message)

	var stored model.Token
	require.NoError(t, db.First(&stored, token.Id).Error)
	assert.True(t, stored.TraceDisabled)
}

// TestUpdateTokenAdminValidatesAgainstOwnerGroups 锁定校验口径：
// 分组白名单取自令牌所有者，而非调用的管理员。这是前端下拉必须请求
// /api/user/:id/groups 而不是 /api/user/self/groups 的原因。
func TestUpdateTokenAdminValidatesAgainstOwnerGroups(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	// 所有者 tag=basic，其可用分组只有 default；管理员自身不参与该判定
	seedUserForGroupTest(t, db, 2, "restricted-owner", "default", "basic")
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(
		`{"default":"默认","vip":"VIP"}`))
	require.NoError(t, setting.UpdateTagUsableGroupsByJSONString(
		`{"basic":{"default":"默认"}}`))
	t.Cleanup(func() {
		_ = setting.UpdateTagUsableGroupsByJSONString(`{}`)
	})

	token := seedToken(t, db, 2, "owned-by-other", "owner1234limit5678")

	ctx, recorder := newAdminContext(t, http.MethodPut, "/api/token/all",
		updateTokenGroupsBody(token.Id, []string{"vip"}), 1)
	UpdateTokenAdmin(ctx)

	resp := decodeAPIResponse(t, recorder)
	require.False(t, resp.Success, "所有者不可用的分组必须被拒绝")
	assert.Contains(t, resp.Message, "vip")

	var stored model.Token
	require.NoError(t, db.First(&stored, token.Id).Error)
	assert.Equal(t, "", stored.Groups, "校验失败不得落库")
}

// TestGetUserGroupsByAdminReturnsOwnerScope 锁定新接口的口径：
// 返回的是路径参数指定用户的可用分组，与 UpdateTokenAdmin 的校验依据同源。
func TestGetUserGroupsByAdminReturnsOwnerScope(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	seedUserForGroupTest(t, db, 2, "restricted-owner", "default", "basic")
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(
		`{"default":"默认","vip":"VIP"}`))
	require.NoError(t, setting.UpdateTagUsableGroupsByJSONString(
		`{"basic":{"default":"默认"}}`))
	t.Cleanup(func() {
		_ = setting.UpdateTagUsableGroupsByJSONString(`{}`)
	})

	ctx, recorder := newAdminContext(t, http.MethodGet, "/api/user/2/groups", nil, 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(2)}}
	GetUserGroupsByAdmin(ctx)

	var payload struct {
		Success bool                              `json:"success"`
		Data    map[string]map[string]interface{} `json:"data"`
		Order   []string                          `json:"order"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	assert.Contains(t, payload.Data, "default")
	assert.NotContains(t, payload.Data, "vip",
		"不得返回所有者无权使用的分组，否则下拉可选项与保存校验会不一致")
	assert.Equal(t, []string{"default"}, payload.Order)
}
