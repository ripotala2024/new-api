package modeltest

// NS 是 modeltest 模板的本地 SQLite 命名空间（data/modeltest.db）。
// 铁律8：本表只存模板体，绝无 url/sk/token 任何凭证列。
const NS = "modeltest"

// Migrations 返回模板表 DDL（幂等）。无任何凭证列。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS modeltest_template (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL,
			category   TEXT    NOT NULL DEFAULT '',
			prompt     TEXT    NOT NULL DEFAULT '',
			params     TEXT    NOT NULL DEFAULT '',
			expect     TEXT    NOT NULL DEFAULT '',
			sort       INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
	}
}
