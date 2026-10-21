package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SettingsRevision 是一次配置覆盖的快照。
//
// PayloadJSON 的结构由 config 包定义并解释，store 只负责存取字符串——
// 让 store 懂业务结构会把"加一个可调字段"变成改两个包。
type SettingsRevision struct {
	ID          int64  `json:"id"`
	PayloadJSON string `json:"payload_json"`
	Note        string `json:"note"`
	CreatedAt   int64  `json:"created_at"`
}

// LatestSettings 返回当前生效的覆盖项。从未保存过时返回 (nil, nil)。
//
// nil 与"空 payload 的行"必须可区分：前者表示全部用 yaml 初值，
// 后者表示管理员确实把某些字段清空了。
func (s *Store) LatestSettings(ctx context.Context) (*SettingsRevision, error) {
	var rev SettingsRevision
	err := s.db.QueryRowContext(ctx,
		`SELECT id, payload_json, note, created_at
		   FROM settings_revisions ORDER BY id DESC LIMIT 1`,
	).Scan(&rev.ID, &rev.PayloadJSON, &rev.Note, &rev.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("查询当前配置覆盖: %w", err)
	}
	return &rev, nil
}

// SaveSettings 追加一版配置覆盖并返回新版本。
//
// 只追加不更新：见 Migrations 里 settings_revisions 的说明。
func (s *Store) SaveSettings(ctx context.Context, payloadJSON, note string, createdAt int64) (*SettingsRevision, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO settings_revisions(payload_json, note, created_at) VALUES(?,?,?)`,
		payloadJSON, note, createdAt)
	if err != nil {
		return nil, fmt.Errorf("保存配置覆盖: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("读取配置版本 id: %w", err)
	}
	return &SettingsRevision{ID: id, PayloadJSON: payloadJSON, Note: note, CreatedAt: createdAt}, nil
}

// SettingsHistory 倒序返回最近若干版配置覆盖，供页面展示变更时间线。
func (s *Store) SettingsHistory(ctx context.Context, limit int) ([]SettingsRevision, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, payload_json, note, created_at
		   FROM settings_revisions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("查询配置变更历史: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SettingsRevision
	for rows.Next() {
		var rev SettingsRevision
		if err := rows.Scan(&rev.ID, &rev.PayloadJSON, &rev.Note, &rev.CreatedAt); err != nil {
			return nil, fmt.Errorf("扫描配置变更: %w", err)
		}
		out = append(out, rev)
	}
	return out, rows.Err()
}
