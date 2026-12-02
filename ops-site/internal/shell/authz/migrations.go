// Package authz 承载 ops-site 用户/角色/权限/审计的本地存储与判定。
// 与 internal/shell/auth 分工：auth 只签发/校验 cookie，authz 管账号与授权。
package authz

// NS 是本地 SQLite 命名空间（data/authz.db）。
const NS = "authz"

// Migrations 返回 4 表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS ops_role (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL UNIQUE,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ops_user (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			username      TEXT    NOT NULL UNIQUE,
			password_hash TEXT    NOT NULL,
			role_id       INTEGER NOT NULL,
			status        INTEGER NOT NULL DEFAULT 1,
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ops_role_perm (
			role_id    INTEGER NOT NULL,
			feature_id TEXT    NOT NULL,
			level      TEXT    NOT NULL,
			UNIQUE(role_id, feature_id)
		)`,
		`CREATE TABLE IF NOT EXISTS ops_audit (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			ts          INTEGER NOT NULL,
			username    TEXT    NOT NULL,
			feature_id  TEXT,
			method      TEXT    NOT NULL,
			path        TEXT    NOT NULL,
			station     TEXT,
			status_code INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ops_audit_ts ON ops_audit(ts)`,
		`CREATE INDEX IF NOT EXISTS idx_ops_audit_user ON ops_audit(username, ts)`,
		// 增量迁移：为 ops_audit 加 detail 列（用于存储额度调整等操作的详细信息 JSON）。
		// localstore.DB 已容忍 "duplicate column name"，故直接 ALTER 即幂等。
		`ALTER TABLE ops_audit ADD COLUMN detail TEXT`,
		// 增量迁移：为 ops_user 加 real_name 列（用于标识员工真实姓名）。
		`ALTER TABLE ops_user ADD COLUMN real_name TEXT NOT NULL DEFAULT ''`,
	}
}
