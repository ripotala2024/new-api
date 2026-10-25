package datasourcestore

import (
	"database/sql"
	"time"
)

// MonitorSite 是一条「监控站点」登记：移动端「监控」tab 的一个分段对应一行。
//
// 它与 LinkedSite（关联系统书签）分表，不是冗余：
//   - 关联系统是「给人点的导航书签」，几十条、随意增删、靠名字认；
//   - 监控站点是「被功能消费的检测端点」，条目少、顺序即分段条顺序、Name 是 UI 标签。
//
// 早先把用途标记（purpose）挂在 LinkedSite 上，导致一个表背两种语义：
// 校验要连带判 category、表格要多一列只对少数行有意义的「用途」、
// 加第三种检测就得再扩白名单常量。拆表后监控站点的增减纯粹是数据操作。
//
// Name 直接当分段条标签用，宜短（390px 下 4 段每段约 97px，12px 字体可容 6-7 个汉字）。
// Note 只在登记页表格里显示，不进移动端 UI。
type MonitorSite struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Note    string `json:"note"`
	Sort    int    `json:"sort"`
	Enabled bool   `json:"enabled"`
}

// ListMonitorSites 返回全部监控站点（含已下线），按 sort,id 升序。
// 不在 SQL 里过滤 enabled：登记页要看全量，移动端自己筛上线项。
func (s *Store) ListMonitorSites() ([]MonitorSite, error) {
	rows, err := s.db.Query(`SELECT id,name,url,note,sort,enabled FROM ds_monitor_sites ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonitorSite{}
	for rows.Next() {
		var r MonitorSite
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Note, &r.Sort, &r.Enabled); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetMonitorSite 按 id 取单个监控站点。found=false 表示不存在（非错误）。
func (s *Store) GetMonitorSite(id int64) (MonitorSite, bool, error) {
	var r MonitorSite
	err := s.db.QueryRow(`SELECT id,name,url,note,sort,enabled FROM ds_monitor_sites WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.URL, &r.Note, &r.Sort, &r.Enabled)
	if err == sql.ErrNoRows {
		return MonitorSite{}, false, nil
	}
	if err != nil {
		return MonitorSite{}, false, err
	}
	return r, true, nil
}

const insertMonitorSiteSQL = `INSERT INTO ds_monitor_sites (name,url,note,sort,enabled,updated_at) VALUES (?,?,?,?,?,?)`

// CreateMonitorSite 插入新监控站点，返回自增 id。
func (s *Store) CreateMonitorSite(site MonitorSite) (int64, error) {
	res, err := s.db.Exec(insertMonitorSiteSQL,
		site.Name, site.URL, site.Note, site.Sort, site.Enabled, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// createMonitorSiteTx 同 CreateMonitorSite，但在调用方给定的事务内执行，
// 供迁移把整段搬运绑定到单个事务以保证原子性。
func createMonitorSiteTx(tx *sql.Tx, site MonitorSite) error {
	_, err := tx.Exec(insertMonitorSiteSQL,
		site.Name, site.URL, site.Note, site.Sort, site.Enabled, time.Now().Unix())
	return err
}

// UpdateMonitorSite 按 id 更新；第二返回值表示是否命中行。
func (s *Store) UpdateMonitorSite(site MonitorSite) (bool, error) {
	res, err := s.db.Exec(`UPDATE ds_monitor_sites SET name=?,url=?,note=?,sort=?,enabled=?,updated_at=? WHERE id=?`,
		site.Name, site.URL, site.Note, site.Sort, site.Enabled, time.Now().Unix(), site.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// DeleteMonitorSite 按 id 删除监控站点。
func (s *Store) DeleteMonitorSite(id int64) error {
	_, err := s.db.Exec(`DELETE FROM ds_monitor_sites WHERE id=?`, id)
	return err
}

// MigrateMonitorSitesFromLinked 把 ds_linked_sites 里带 purpose 标记的行一次性搬进
// ds_monitor_sites，让 purpose 时期已登记的站点升级后无需重新录入。
//
// 幂等水位是「源行的 purpose 是否已清空」，不是「新表是否为空」。后者看着等价，
// 实则有致命缺陷：删除是合法操作，运维判断旧测评站已退役、删掉它之后，表就空了，
// 下次重启水位归零 → 退役站点复活成指向死地址的分段。改用源标注做「已消费」标记，
// 搬完即清，语义上就不可能重放。
//
// 整段搬运 + 清标记在单个事务内完成：任一条插入失败则全部回滚、源标注保持原样，
// 下次启动可重试。否则半截失败后水位已变，剩下的行永远丢失（而失败日志早滚掉了）。
//
// 源行本身保留不删——它们在关联系统里仍是有效书签，只是不再承担寻址职责。
//
// 返回搬运的行数（0 表示已迁移过或源表无 purpose 标注）。
func (s *Store) MigrateMonitorSitesFromLinked() (int, error) {
	// 名称取自 purpose 的固定译名而非源站点名：源名多是「模型智力测评」这类长名，
	// 而这里的 Name 要当分段条标签用，必须短。用户可在登记页改。
	rows, err := s.db.Query(`SELECT name,url,purpose,sort,enabled FROM ds_linked_sites
		WHERE purpose IN ('model_intel','availability') ORDER BY sort, id`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var queue []MonitorSite
	for rows.Next() {
		var name, url, purpose string
		var sort int
		var enabled bool
		if err := rows.Scan(&name, &url, &purpose, &sort, &enabled); err != nil {
			return 0, err
		}
		label := "模型智力"
		if purpose == "availability" {
			label = "可用性"
		}
		queue = append(queue, MonitorSite{
			Name: label, URL: url, Sort: sort, Enabled: enabled,
			Note: "由关联系统「" + name + "」的用途标记自动迁移",
		})
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(queue) == 0 {
		return 0, nil
	}
	err = s.WithTx(func(tx *sql.Tx) error {
		for _, site := range queue {
			if err := createMonitorSiteTx(tx, site); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE ds_linked_sites SET purpose='' WHERE purpose IN ('model_intel','availability')`)
		return err
	})
	if err != nil {
		return 0, err
	}
	return len(queue), nil
}
