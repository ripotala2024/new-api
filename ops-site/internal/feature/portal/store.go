package portal

import (
	"database/sql"
	"time"
)

// NS 是 portal 站点在 localstore 中的命名空间。
const NS = "portal"

// SiteRow 是一个关联系统书签（无凭据，明文存储）。
type SiteRow struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Icon string `json:"icon"`
	Sort int    `json:"sort"`
}

// Migrations 返回建表 DDL（幂等）。
func Migrations() []string {
	return []string{`CREATE TABLE IF NOT EXISTS portal_sites (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL,
		url        TEXT NOT NULL,
		icon       TEXT NOT NULL DEFAULT '',
		sort       INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL
	)`}
}

type portalStore struct{ db *sql.DB }

// List 返回全部书签，按 sort,id 升序。
func (s *portalStore) List() ([]SiteRow, error) {
	rows, err := s.db.Query(`SELECT id,name,url,icon,sort FROM portal_sites ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteRow{}
	for rows.Next() {
		var r SiteRow
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Sort); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Create 插入新书签，返回自增 id。
func (s *portalStore) Create(row SiteRow) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO portal_sites (name,url,icon,sort,updated_at) VALUES (?,?,?,?,?)`,
		row.Name, row.URL, row.Icon, row.Sort, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Update 按 id 更新；第二返回值表示是否命中行。
func (s *portalStore) Update(row SiteRow) (bool, error) {
	res, err := s.db.Exec(`UPDATE portal_sites SET name=?,url=?,icon=?,sort=?,updated_at=? WHERE id=?`,
		row.Name, row.URL, row.Icon, row.Sort, time.Now().Unix(), row.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Delete 按 id 删除。
func (s *portalStore) Delete(id int64) error {
	_, err := s.db.Exec(`DELETE FROM portal_sites WHERE id=?`, id)
	return err
}
