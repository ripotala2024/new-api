package portal

import (
	"context"
	"database/sql"
	"time"
)

// SiteRow 是入库的站点行（含 id/sort，区别于 yaml 的 Site）。
type SiteRow struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Icon      string `json:"icon"`
	Sort      int    `json:"sort"`
	CreatedAt int64  `json:"created_at"`
}

// Store 封装 portal_site 表读写。
type Store struct{ db *sql.DB }

// NewStore 构造 Store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Create(ctx context.Context, r SiteRow) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO portal_site(name, url, icon, sort, created_at) VALUES(?,?,?,?,?)`,
		r.Name, r.URL, r.Icon, r.Sort, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) List(ctx context.Context) ([]SiteRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, url, COALESCE(icon,''), sort, created_at FROM portal_site ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteRow{}
	for rows.Next() {
		var r SiteRow
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Sort, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Update(ctx context.Context, r SiteRow) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE portal_site SET name=?, url=?, icon=?, sort=? WHERE id=?`,
		r.Name, r.URL, r.Icon, r.Sort, r.ID)
	return err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM portal_site WHERE id=?`, id)
	return err
}

// SeedFromYAML 在表为空时把 yaml 站点导入一次（幂等：非空则跳过）。
func (s *Store) SeedFromYAML(ctx context.Context, sites []Site) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM portal_site`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for i, st := range sites {
		if _, err := s.Create(ctx, SiteRow{Name: st.Name, URL: st.URL, Sort: i}); err != nil {
			return err
		}
	}
	return nil
}
