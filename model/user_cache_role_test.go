package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGetUserCacheReflectsRoleAfterPromote 保护鉴权按缓存校准 role 的核心不变量：
// 管理员 promote/demote 修改 DB role 后，GetUserCache 必须返回最新 role，
// 否则 authHelper 会继续用旧 role 判权限，导致升级/降级需重登才生效。
// Redis 关闭时走 DB 回源分支（ToBaseUser 填充 Role）。
func TestGetUserCacheReflectsRoleAfterPromote(t *testing.T) {
	setupUserUpdateTestState(t)

	user := User{
		Id:       101,
		Username: "role-cache-user",
		Password: "password",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
	}
	require.NoError(t, DB.Create(&user).Error)

	cache, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, common.RoleCommonUser, cache.Role, "初始应为普通用户")

	// 模拟管理员 promote：仅改 DB role
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).
		Update("role", common.RoleAdminUser).Error)

	promoted, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, common.RoleAdminUser, promoted.Role, "promote 后缓存应返回管理员 role")

	// 模拟 demote：改回普通用户
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).
		Update("role", common.RoleCommonUser).Error)

	demoted, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, common.RoleCommonUser, demoted.Role, "demote 后缓存应返回普通用户 role")
}

// TestToBaseUserFillsRole 保护 ToBaseUser 填充 Role 字段，
// GetUserCache 的 DB 回源分支依赖它带上 role。
func TestToBaseUserFillsRole(t *testing.T) {
	user := User{
		Id:       1,
		Username: "u",
		Role:     common.RoleAdminUser,
		Status:   common.UserStatusEnabled,
		Group:    "default",
	}
	base := user.ToBaseUser()
	require.NotNil(t, base)
	assert.Equal(t, common.RoleAdminUser, base.Role)
	assert.Equal(t, common.UserStatusEnabled, base.Status)
	assert.Equal(t, "default", base.Group)
}
