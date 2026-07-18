package datasourcestore

import (
	"database/sql"
	"time"
)

// LinkedSite 是一个关联系统书签（无凭据，明文存储）。Region 标识站点所属地域，可空。
type LinkedSite struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Icon     string `json:"icon"`
	Region   string `json:"region"`
	Sort     int    `json:"sort"`
	Enabled  bool   `json:"enabled"`
	Category string `json:"category"`
}

// ListLinked 返回指定 category 的书签，按 sort,id 升序。category 传 "linked" 或 "ops"。
func (s *Store) ListLinked(category string) ([]LinkedSite, error) {
	rows, err := s.db.Query(`SELECT id,name,url,icon,region,sort,enabled,category FROM ds_linked_sites WHERE category=? ORDER BY sort, id`, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LinkedSite{}
	for rows.Next() {
		var r LinkedSite
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled, &r.Category); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetLinked 按 id 取单个关联系统书签。found=false 表示不存在（非错误）。
func (s *Store) GetLinked(id int64) (LinkedSite, bool, error) {
	var r LinkedSite
	err := s.db.QueryRow(`SELECT id,name,url,icon,region,sort,enabled,category FROM ds_linked_sites WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled, &r.Category)
	if err == sql.ErrNoRows {
		return LinkedSite{}, false, nil
	}
	if err != nil {
		return LinkedSite{}, false, err
	}
	return r, true, nil
}

// CreateLinked 插入新关联系统书签，返回自增 id。
func (s *Store) CreateLinked(site LinkedSite) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,category,updated_at) VALUES (?,?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateLinkedTx 同 CreateLinked，但在调用方给定的事务内执行，供迁移绑定单个事务保证原子性。
func (s *Store) CreateLinkedTx(tx *sql.Tx, site LinkedSite) (int64, error) {
	res, err := tx.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,category,updated_at) VALUES (?,?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateLinked 按 id 更新关联系统书签；第二返回值表示是否命中行。
func (s *Store) UpdateLinked(site LinkedSite) (bool, error) {
	res, err := s.db.Exec(`UPDATE ds_linked_sites SET name=?,url=?,icon=?,region=?,sort=?,enabled=?,category=?,updated_at=? WHERE id=?`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, time.Now().Unix(), site.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// DeleteLinked 按 id 删除关联系统书签。
func (s *Store) DeleteLinked(id int64) error {
	_, err := s.db.Exec(`DELETE FROM ds_linked_sites WHERE id=?`, id)
	return err
}
