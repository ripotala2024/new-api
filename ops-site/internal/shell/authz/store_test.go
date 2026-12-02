package authz

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := NewStore(db, []string{"channel", "logaggr"})
	require.NoError(t, err)
	return s
}

func TestNewStoreSeedsReadonlyRole(t *testing.T) {
	s := newTestStore(t)
	roles, err := s.ListRoles()
	require.NoError(t, err)
	require.Len(t, roles, 1)
	assert.Equal(t, "只读", roles[0].Name)
	perms, err := s.RolePerms(roles[0].ID)
	require.NoError(t, err)
	assert.ElementsMatch(t,
		[]Perm{{"channel", LevelRead}, {"logaggr", LevelRead}}, perms)
}

func TestCreateUserAndLogin(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("alice", "secret123", roles[0].ID))

	u, ok := s.VerifyLogin("alice", "secret123")
	require.True(t, ok)
	assert.Equal(t, "alice", u.Username)

	_, ok = s.VerifyLogin("alice", "wrong")
	assert.False(t, ok)
}

func TestPermLevelAndDisable(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("bob", "pass", roles[0].ID))

	level, ok := s.PermLevel("bob", "channel")
	require.True(t, ok)
	assert.Equal(t, LevelRead, level)

	level, ok = s.PermLevel("bob", "logaggr")
	require.True(t, ok)
	assert.Equal(t, LevelRead, level)

	// 禁用用户后 userOK=false
	users, err := s.ListUsers()
	require.NoError(t, err)
	require.Len(t, users, 1)
	require.NoError(t, s.SetUserStatus(users[0].ID, 0))
	_, ok = s.PermLevel("bob", "channel")
	assert.False(t, ok)
	// 用不存在的用户
	_, ok = s.PermLevel("nobody", "channel")
	assert.False(t, ok)
}

func TestRoleCRUD(t *testing.T) {
	s := newTestStore(t)

	// CreateRole
	id, err := s.CreateRole("运维", []Perm{
		{"channel", LevelWrite},
		{"logaggr", LevelRead},
	})
	require.NoError(t, err)
	assert.Greater(t, id, int64(0))

	// ListRoles — 应有 2 个（只读 + 运维）
	roles, err := s.ListRoles()
	require.NoError(t, err)
	assert.Len(t, roles, 2)

	// RolePerms
	perms, err := s.RolePerms(id)
	require.NoError(t, err)
	assert.ElementsMatch(t, []Perm{
		{"channel", LevelWrite},
		{"logaggr", LevelRead},
	}, perms)

	// UpdateRole
	require.NoError(t, s.UpdateRole(id, "运维2", []Perm{{"channel", LevelWrite}}))
	perms, err = s.RolePerms(id)
	require.NoError(t, err)
	assert.Len(t, perms, 1)
	assert.Equal(t, "channel", perms[0].FeatureID)

	// DeleteRole 无用户时成功
	require.NoError(t, s.DeleteRole(id))
	roles, err = s.ListRoles()
	require.NoError(t, err)
	assert.Len(t, roles, 1)
}

func TestDeleteRoleInUse(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("alice", "secret", roles[0].ID))

	err := s.DeleteRole(roles[0].ID)
	assert.ErrorIs(t, err, ErrRoleInUse)
}

func TestUserCRUD(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	roleID := roles[0].ID

	// CreateUser
	require.NoError(t, s.CreateUser("alice", "pw1", roleID))

	// ListUsers
	users, err := s.ListUsers()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "alice", users[0].Username)
	assert.Equal(t, "只读", users[0].RoleName)

	// SetUserStatus
	require.NoError(t, s.SetUserStatus(users[0].ID, 0))
	_, ok := s.VerifyLogin("alice", "pw1")
	assert.False(t, ok) // 禁用后登录失败

	// SetUserStatus 启用
	require.NoError(t, s.SetUserStatus(users[0].ID, 1))
	_, ok = s.VerifyLogin("alice", "pw1")
	assert.True(t, ok)

	// ResetPassword
	require.NoError(t, s.ResetPassword(users[0].ID, "newpw"))
	_, ok = s.VerifyLogin("alice", "pw1")
	assert.False(t, ok)
	_, ok = s.VerifyLogin("alice", "newpw")
	assert.True(t, ok)

	// CreateRole 新角色 + SetUserRole
	newRoleID, err := s.CreateRole("管理员", []Perm{{"channel", LevelWrite}})
	require.NoError(t, err)
	require.NoError(t, s.SetUserRole(users[0].ID, newRoleID))

	level, ok := s.PermLevel("alice", "channel")
	require.True(t, ok)
	assert.Equal(t, LevelWrite, level)

	// DeleteUser
	require.NoError(t, s.DeleteUser(users[0].ID))
	users, err = s.ListUsers()
	require.NoError(t, err)
	assert.Len(t, users, 0)
}

func TestDuplicateUsername(t *testing.T) {
	s := newTestStore(t)
	roles, _ := s.ListRoles()
	require.NoError(t, s.CreateUser("alice", "pw", roles[0].ID))
	err := s.CreateUser("alice", "pw2", roles[0].ID)
	assert.ErrorIs(t, err, ErrDuplicate)
}

func TestUserRealNamePermsAndAuditJoin(t *testing.T) {
	s := newTestStore(t)
	roleID, err := s.CreateRole("运营专员", []Perm{
		{"analytics-overview", LevelRead},
		{"linked-site:1", LevelWrite},
	})
	require.NoError(t, err)

	require.NoError(t, s.CreateUserWithRealName("zhangsan", "  张三  ", "pass1234", roleID))

	u, ok := s.VerifyLogin("zhangsan", "pass1234")
	require.True(t, ok)
	assert.Equal(t, "张三", u.RealName)

	info, found := s.UserByUsername("zhangsan")
	require.True(t, found)
	assert.Equal(t, "张三", info.RealName)
	assert.Equal(t, "运营专员", info.RoleName)

	perms, permsOK := s.UserPerms("zhangsan")
	require.True(t, permsOK)
	assert.Equal(t, LevelRead, perms["analytics-overview"])
	assert.Equal(t, LevelWrite, perms["linked-site:1"])

	// 修改真实姓名并校验审计列表联表返回最新姓名
	require.NoError(t, s.UpdateUserRealName(info.ID, "张小三"))
	users, err := s.ListUsers()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "张小三", users[0].RealName)

	require.NoError(t, s.WriteAudit(AuditEntry{
		Username:   "zhangsan",
		FeatureID:  "linked-site:1",
		Method:     "POST",
		Path:       "/f/datasource/proxy/1/api/test",
		StatusCode: 200,
	}))
	entries, err := s.ListAudit(AuditFilter{Username: "zhangsan", Limit: 10})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "张小三", entries[0].RealName)

	// 禁用账号后 UserPerms 返回 false
	require.NoError(t, s.SetUserStatus(info.ID, 0))
	_, permsOK = s.UserPerms("zhangsan")
	assert.False(t, permsOK)
}
