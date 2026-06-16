package modeltest

import (
	"context"
	"database/sql"
	"time"
)

// Template 是可编辑测试模板（不含任何凭证）。
type Template struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Prompt    string `json:"prompt"`
	Params    string `json:"params"`
	Expect    string `json:"expect"`
	Sort      int    `json:"sort"`
	CreatedAt int64  `json:"created_at"`
}

type TemplateStore struct{ db *sql.DB }

func NewTemplateStore(db *sql.DB) *TemplateStore { return &TemplateStore{db: db} }

func (s *TemplateStore) Create(ctx context.Context, t Template) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO modeltest_template(name, category, prompt, params, expect, sort, created_at)
		 VALUES(?,?,?,?,?,?,?)`,
		t.Name, t.Category, t.Prompt, t.Params, t.Expect, t.Sort, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *TemplateStore) List(ctx context.Context) ([]Template, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, category, prompt, params, expect, sort, created_at
		 FROM modeltest_template ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Template{}
	for rows.Next() {
		var t Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Category, &t.Prompt, &t.Params, &t.Expect, &t.Sort, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *TemplateStore) Update(ctx context.Context, t Template) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE modeltest_template SET name=?, category=?, prompt=?, params=?, expect=?, sort=? WHERE id=?`,
		t.Name, t.Category, t.Prompt, t.Params, t.Expect, t.Sort, t.ID)
	return err
}

func (s *TemplateStore) Delete(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM modeltest_template WHERE id=?`, id)
	return err
}
