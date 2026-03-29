package store

import (
	"github.com/jmoiron/sqlx"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// ErrorLog 对应 new-api 的 logs 表（type=5 的错误日志）
type ErrorLog struct {
	ID        int    `db:"id"           json:"id"`
	CreatedAt int64  `db:"created_at"   json:"created_at"`
	Content   string `db:"content"      json:"content"`
	ChannelID int    `db:"channel_id"   json:"channel_id"`
	ModelName string `db:"model_name"   json:"model_name"`
	TokenName string `db:"token_name"   json:"token_name"`
	Username  string `db:"username"     json:"username"`
	GroupName string `db:"group"        json:"group"`
	RequestID string `db:"request_id"   json:"request_id"`
	Other     string `db:"other"        json:"other"`
}

func InitPG(dsn string) (*sqlx.DB, error) {
	db, err := sqlx.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(3)
	db.SetMaxIdleConns(1)
	return db, db.Ping()
}

// FetchNewErrors 查询 id > lastSeenID 的错误日志
func FetchNewErrors(db *sqlx.DB, lastSeenID int) ([]ErrorLog, error) {
	var logs []ErrorLog
	err := db.Select(&logs,
		`SELECT id, created_at, content, channel_id, model_name,
		        token_name, username, "group", request_id, other
		 FROM logs
		 WHERE type = 5 AND id > $1
		 ORDER BY id ASC
		 LIMIT 500`, lastSeenID)
	return logs, err
}
