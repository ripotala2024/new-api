package datasourcestore

import (
	"database/sql"
	"time"
)

// 用途标记（Purpose）取值。空串表示「无用途」，绝大多数站点都是空。
//
// 用途是显式的功能寻址标记，与 Name 解耦：移动端「监控」tab 靠它定位要内嵌的外站。
// 早先的实现按站点名关键词（cctest/测评/智力）猜，站点一改名就失配，
// 而名称是给人看的、随时会改，不该承担寻址职责。
const (
	PurposeModelIntel   = "model_intel"  // 模型智力监控（移动端「监控」tab 默认子视图）
	PurposeAvailability = "availability" // 可用性监控（移动端「监控」tab 第二子视图）
)

// LinkedSite 是一个关联系统书签（无凭据，明文存储）。Region 标识站点所属地域，可空。
// Purpose 是可选的用途标记，取值见上方常量；只对 Category=="linked" 有意义。
type LinkedSite struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Icon     string `json:"icon"`
	Region   string `json:"region"`
	Sort     int    `json:"sort"`
	Enabled  bool   `json:"enabled"`
	Category string `json:"category"`
	Purpose  string `json:"purpose"`
}

// ListLinked 返回指定 category 的书签，按 sort,id 升序。category 传 "linked" 或 "ops"。
func (s *Store) ListLinked(category string) ([]LinkedSite, error) {
	rows, err := s.db.Query(`SELECT id,name,url,icon,region,sort,enabled,category,purpose FROM ds_linked_sites WHERE category=? ORDER BY sort, id`, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LinkedSite{}
	for rows.Next() {
		var r LinkedSite
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled, &r.Category, &r.Purpose); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetLinked 按 id 取单个关联系统书签。found=false 表示不存在（非错误）。
func (s *Store) GetLinked(id int64) (LinkedSite, bool, error) {
	var r LinkedSite
	err := s.db.QueryRow(`SELECT id,name,url,icon,region,sort,enabled,category,purpose FROM ds_linked_sites WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled, &r.Category, &r.Purpose)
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
	res, err := s.db.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,category,purpose,updated_at) VALUES (?,?,?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, site.Purpose, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateLinkedTx 同 CreateLinked，但在调用方给定的事务内执行，供迁移绑定单个事务保证原子性。
func (s *Store) CreateLinkedTx(tx *sql.Tx, site LinkedSite) (int64, error) {
	res, err := tx.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,category,purpose,updated_at) VALUES (?,?,?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, site.Purpose, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateLinked 按 id 更新关联系统书签；第二返回值表示是否命中行。
func (s *Store) UpdateLinked(site LinkedSite) (bool, error) {
	res, err := s.db.Exec(`UPDATE ds_linked_sites SET name=?,url=?,icon=?,region=?,sort=?,enabled=?,category=?,purpose=?,updated_at=? WHERE id=?`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, site.Purpose, time.Now().Unix(), site.ID)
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
