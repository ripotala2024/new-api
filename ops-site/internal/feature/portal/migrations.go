package portal

// NS 是 portal 的本地 SQLite 命名空间（data/portal.db）。
const NS = "portal"

// Migrations 返回 portal 站点表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS portal_site (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL,
			url        TEXT    NOT NULL,
			icon       TEXT,
			sort       INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
	}
}
