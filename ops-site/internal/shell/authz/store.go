package authz

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// isUniqueErr 判断是否为唯一约束冲突（modernc sqlite 报 "UNIQUE constraint failed"）。
func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "unique constraint") || strings.Contains(s, "unique")
}

var (
	ErrRoleInUse = errors.New("role in use")
	ErrDuplicate = errors.New("duplicate")
)

// Role 角色记录。
type Role struct {
	ID        int64
	Name      string
	CreatedAt int64
	UpdatedAt int64
}

// User 用户记录（不含密码哈希，绝不外泄）。
type User struct {
	ID        int64
	Username  string
	RealName  string
	RoleID    int64
	Status    int
	CreatedAt int64
	UpdatedAt int64
}

// UserWithRole 携带角色名的用户视图。
type UserWithRole struct {
	User
	RoleName string
}

// Perm 单条权限条目。
type Perm struct {
	FeatureID string `json:"feature_id"`
	Level     string `json:"level"`
}

// Store 绑定 authz 本地库。
type Store struct{ db *sql.DB }

// NewStore 绑定 db；若 ops_role 为空则预置「只读」角色（对 allFeatureIDs 全授 read）。
func NewStore(db *sql.DB, allFeatureIDs []string) (*Store, error) {
	s := &Store{db: db}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ops_role`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		perms := make([]Perm, 0, len(allFeatureIDs))
		for _, id := range allFeatureIDs {
			perms = append(perms, Perm{FeatureID: id, Level: LevelRead})
		}
		if _, err := s.CreateRole("只读", perms); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// VerifyLogin bcrypt 校验 + status=1，成功返回 User。
func (s *Store) VerifyLogin(username, password string) (*User, bool) {
	var u User
	var hash string
	err := s.db.QueryRow(
		`SELECT id, username, COALESCE(real_name, ''), password_hash, role_id, status, created_at, updated_at
		 FROM ops_user WHERE username = ?`, username,
	).Scan(&u.ID, &u.Username, &u.RealName, &hash, &u.RoleID, &u.Status, &u.CreatedAt, &u.UpdatedAt)
	if err != nil || u.Status != 1 {
		return nil, false
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, false
	}
	return &u, true
}

// UserByUsername 按用户名返回启用用户（含角色名）；不存在或被禁用时返回 false。
func (s *Store) UserByUsername(username string) (*UserWithRole, bool) {
	var u UserWithRole
	var rn sql.NullString
	err := s.db.QueryRow(
		`SELECT u.id, u.username, COALESCE(u.real_name, ''), u.role_id, u.status, u.created_at, u.updated_at, r.name
		 FROM ops_user u LEFT JOIN ops_role r ON r.id = u.role_id WHERE u.username = ?`, username,
	).Scan(&u.ID, &u.Username, &u.RealName, &u.RoleID, &u.Status, &u.CreatedAt, &u.UpdatedAt, &rn)
	if err != nil || u.Status != 1 {
		return nil, false
	}
	u.RoleName = rn.String
	return &u, true
}

// UserPerms 一次性返回启用用户所分配角色的全部权限（feature_id -> level）。
// userOK=false 表示用户不存在或被禁用。
func (s *Store) UserPerms(username string) (map[string]string, bool) {
	var roleID, status int64
	err := s.db.QueryRow(
		`SELECT role_id, status FROM ops_user WHERE username = ?`, username,
	).Scan(&roleID, &status)
	if err != nil || status != 1 {
		return nil, false
	}
	rows, err := s.db.Query(`SELECT feature_id, level FROM ops_role_perm WHERE role_id = ?`, roleID)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var fid, lvl string
		if err := rows.Scan(&fid, &lvl); err != nil {
			return nil, false
		}
		out[fid] = lvl
	}
	if err := rows.Err(); err != nil {
		return nil, false
	}
	return out, true
}

// PermLevel 查用户→role→perm；userOK=false 表示用户不存在或被禁用。
func (s *Store) PermLevel(username, featureID string) (level string, userOK bool) {
	var roleID, status int64
	err := s.db.QueryRow(
		`SELECT role_id, status FROM ops_user WHERE username = ?`, username,
	).Scan(&roleID, &status)
	if err != nil || status != 1 {
		return "", false
	}
	err = s.db.QueryRow(
		`SELECT level FROM ops_role_perm WHERE role_id = ? AND feature_id = ?`,
		roleID, featureID,
	).Scan(&level)
	if errors.Is(err, sql.ErrNoRows) {
		return "", true // 用户有效但对该 feature 无权限
	}
	if err != nil {
		return "", false
	}
	return level, true
}

// RolePerms 返回角色的权限列表。
func (s *Store) RolePerms(roleID int64) ([]Perm, error) {
	rows, err := s.db.Query(
		`SELECT feature_id, level FROM ops_role_perm WHERE role_id = ?`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Perm
	for rows.Next() {
		var p Perm
		if err := rows.Scan(&p.FeatureID, &p.Level); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListRoles 返回所有角色，按 id 升序。
func (s *Store) ListRoles() ([]Role, error) {
	rows, err := s.db.Query(
		`SELECT id, name, created_at, updated_at FROM ops_role ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Name, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateRole 创建角色并批量插入权限，返回新角色 ID。
// ops_role 插入与权限写入在同一事务，保证原子性。
func (s *Store) CreateRole(name string, perms []Perm) (int64, error) {
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	res, err := tx.Exec(
		`INSERT INTO ops_role(name, created_at, updated_at) VALUES(?,?,?)`,
		name, now, now)
	if err != nil {
		if isUniqueErr(err) {
			err = ErrDuplicate
		}
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err = replacePermsInTx(tx, id, perms); err != nil {
		return 0, err
	}
	err = tx.Commit()
	return id, err
}

// UpdateRole 更新角色名并全量替换权限。
func (s *Store) UpdateRole(id int64, name string, perms []Perm) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.Exec(
		`UPDATE ops_role SET name = ?, updated_at = ? WHERE id = ?`,
		name, time.Now().Unix(), id); err != nil {
		if isUniqueErr(err) {
			err = ErrDuplicate
		}
		return err
	}
	if err = replacePermsInTx(tx, id, perms); err != nil {
		return err
	}
	return tx.Commit()
}

// replacePermsInTx 在已有事务内先删后插全量替换角色权限。
func replacePermsInTx(tx *sql.Tx, roleID int64, perms []Perm) error {
	if _, err := tx.Exec(`DELETE FROM ops_role_perm WHERE role_id = ?`, roleID); err != nil {
		return err
	}
	for _, p := range perms {
		if p.Level != LevelRead && p.Level != LevelWrite {
			continue // 无权限的 feature 不落记录
		}
		if _, err := tx.Exec(
			`INSERT INTO ops_role_perm(role_id, feature_id, level) VALUES(?,?,?)`,
			roleID, p.FeatureID, p.Level); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRole 有关联用户时返回 ErrRoleInUse。
func (s *Store) DeleteRole(id int64) error {
	var n int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM ops_user WHERE role_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrRoleInUse
	}
	if _, err := s.db.Exec(`DELETE FROM ops_role_perm WHERE role_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM ops_role WHERE id = ?`, id)
	return err
}

// ListUsers 返回所有用户（含角色名），按 id 升序。
func (s *Store) ListUsers() ([]UserWithRole, error) {
	rows, err := s.db.Query(
		`SELECT u.id, u.username, COALESCE(u.real_name, ''), u.role_id, u.status, u.created_at, u.updated_at, r.name
		 FROM ops_user u LEFT JOIN ops_role r ON r.id = u.role_id ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserWithRole
	for rows.Next() {
		var u UserWithRole
		var rn sql.NullString
		if err := rows.Scan(&u.ID, &u.Username, &u.RealName, &u.RoleID, &u.Status,
			&u.CreatedAt, &u.UpdatedAt, &rn); err != nil {
			return nil, err
		}
		u.RoleName = rn.String
		out = append(out, u)
	}
	return out, rows.Err()
}

// CreateUser 创建用户（real_name 为空），保持旧 3 参签名兼容。
func (s *Store) CreateUser(username, password string, roleID int64) error {
	return s.CreateUserWithRealName(username, "", password, roleID)
}

// CreateUserWithRealName 创建用户并保存员工真实姓名，密码 bcrypt 哈希后存储。
func (s *Store) CreateUserWithRealName(username, realName, password string, roleID int64) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	_, err = s.db.Exec(
		`INSERT INTO ops_user(username, real_name, password_hash, role_id, status, created_at, updated_at)
		 VALUES(?,?,?,?,1,?,?)`,
		username, strings.TrimSpace(realName), string(hash), roleID, now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrDuplicate
		}
		return err
	}
	return nil
}

// UpdateUserRealName 更新员工真实姓名。
func (s *Store) UpdateUserRealName(id int64, realName string) error {
	_, err := s.db.Exec(
		`UPDATE ops_user SET real_name = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(realName), time.Now().Unix(), id)
	return err
}

// SetUserRole 更新用户角色。
func (s *Store) SetUserRole(id, roleID int64) error {
	_, err := s.db.Exec(
		`UPDATE ops_user SET role_id = ?, updated_at = ? WHERE id = ?`,
		roleID, time.Now().Unix(), id)
	return err
}

// SetUserStatus 更新用户状态（1=启用，0=禁用）。
func (s *Store) SetUserStatus(id int64, status int) error {
	_, err := s.db.Exec(
		`UPDATE ops_user SET status = ?, updated_at = ? WHERE id = ?`,
		status, time.Now().Unix(), id)
	return err
}

// ResetPassword 重置用户密码（bcrypt 哈希）。
func (s *Store) ResetPassword(id int64, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`UPDATE ops_user SET password_hash = ?, updated_at = ? WHERE id = ?`,
		string(hash), time.Now().Unix(), id)
	return err
}

// DeleteUser 删除用户。
func (s *Store) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM ops_user WHERE id = ?`, id)
	return err
}
